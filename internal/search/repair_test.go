package search_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/search"
	"github.com/lioneljmorrison/backpack/internal/search/typesensetest"
)

// outage stands in front of the test Typesense: while down it answers 503,
// and it counts what it let through.
type outage struct {
	proxy http.Handler
	mu    sync.Mutex
	down  bool
	seen  []string // "METHOD path" of every request passed on
}

func (o *outage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	down := o.down
	if !down {
		o.seen = append(o.seen, r.Method+" "+r.URL.Path)
	}
	o.mu.Unlock()
	if down {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	o.proxy.ServeHTTP(w, r)
}

func (o *outage) set(down bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.down = down
}

// count is how many requests got through that contain part, since the last
// reset.
func (o *outage) count(part string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := 0
	for _, s := range o.seen {
		if strings.Contains(s, part) {
			n++
		}
	}
	return n
}

func (o *outage) reset() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.seen = nil
}

// brisk retries soon after a failure, with or without another event.
var brisk = search.Limits{Warm: time.Minute, Rebuild: time.Minute,
	Pause: time.Millisecond, First: 20 * time.Millisecond, Longest: 100 * time.Millisecond}

// eventOnly never gets to its timer: only an event brings a retry.
var eventOnly = search.Limits{Warm: time.Minute, Rebuild: time.Minute,
	Pause: time.Millisecond, First: time.Hour, Longest: time.Hour}

// repairing returns a board with workspaces "demo" and "other", whose index
// goes through an outage switch. start runs the index and returns once its
// first pass is over.
func repairing(t *testing.T) (b *board.Board, x *search.Index, o *outage, ts target, start func(search.Limits)) {
	t.Helper()
	quiet(t, &bytes.Buffer{})
	b, _, ts = newTarget(t)
	workspace(t, b, "demo")
	workspace(t, b, "other")
	addStory(t, b, "demo", board.NewStory{Title: "Export invoices"})
	u, err := url.Parse(ts.url)
	if err != nil {
		t.Fatal(err)
	}
	o = &outage{proxy: httputil.NewSingleHostReverseProxy(u)}
	srv := httptest.NewServer(o)
	t.Cleanup(srv.Close)
	x = search.New(srv.URL, ts.key, ts.prefix, b)
	b.OnChange(x.Report)
	return b, x, o, ts, func(l search.Limits) {
		run, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); x.Run(run, l) }()
		t.Cleanup(func() { stop(); <-done })
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for until := time.Now().Add(15 * time.Second); time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

func finds(x *search.Index, ws, q, title string) bool {
	rs, err := x.Search(ctx, ws, q)
	return err == nil && len(rs) == 1 && rs[0].Title == title
}

// settled waits for the first pass to end: demo is searchable once it has
// begun, and nothing is broken once it is over.
func settled(t *testing.T, x *search.Index) {
	t.Helper()
	eventually(t, "the first pass", func() bool {
		return finds(x, "demo", "invoices", "Export invoices") && !x.Damaged()
	})
}

func repaired(t *testing.T, x *search.Index) {
	t.Helper()
	eventually(t, "the missed story is searchable", func() bool { return finds(x, "demo", "barcodes", "Print barcodes") })
}

func TestAChangeMissedInAnOutageIsRepairedByItself(t *testing.T) {
	b, x, o, _, start := repairing(t)
	start(brisk)
	settled(t, x)
	o.set(true)
	addStory(t, b, "demo", board.NewStory{Title: "Print barcodes"})
	if !x.Damaged() {
		t.Fatal("the missed change was not remembered")
	}
	o.reset()
	o.set(false)
	repaired(t, x)
	if n := o.count("/import"); n != 0 {
		t.Fatalf("one missed story caused %d imports, want only its own entry replaced", n)
	}
}

func TestTheNextSuccessfulSaveBringsTheRepair(t *testing.T) {
	b, x, o, _, start := repairing(t)
	start(eventOnly)
	settled(t, x)
	o.set(true)
	addStory(t, b, "demo", board.NewStory{Title: "Print barcodes"})
	// The one try made straight away meets the outage too.
	time.Sleep(200 * time.Millisecond)
	o.set(false)
	addStory(t, b, "other", board.NewStory{Title: "Water plants"})
	repaired(t, x)
}

func TestTheNextSuccessfulSearchBringsTheRepair(t *testing.T) {
	b, x, o, _, start := repairing(t)
	start(eventOnly)
	settled(t, x)
	o.set(true)
	addStory(t, b, "demo", board.NewStory{Title: "Print barcodes"})
	time.Sleep(200 * time.Millisecond)
	o.set(false)
	if _, err := x.Search(ctx, "other", "anything"); err != nil {
		t.Fatal(err)
	}
	repaired(t, x)
}

func TestAnIndexThatWentMissingIsRebuiltOnceASearchFindsOut(t *testing.T) {
	_, x, o, ts, start := repairing(t)
	start(eventOnly)
	settled(t, x)
	if code := typesensetest.Do(ts.url, ts.key, http.MethodDelete, "/collections/"+ts.prefix+"demo", ""); code != http.StatusOK {
		t.Fatalf("drop the collection: %d", code)
	}
	o.reset()
	if _, err := x.Search(ctx, "demo", "invoices"); !errors.Is(err, search.ErrRebuilding) || !errors.Is(err, search.ErrUnavailable) {
		t.Fatalf("search without an index gave %v, want being rebuilt", err)
	}
	eventually(t, "the index is back", func() bool { return finds(x, "demo", "invoices", "Export invoices") })
	if n := o.count("other"); n != 0 {
		t.Fatalf("the other workspace got %d requests, want none", n)
	}
}

func TestAStartWithTypesenseDownIsMadeGoodWhenItComesBack(t *testing.T) {
	_, x, o, _, start := repairing(t)
	o.set(true)
	start(brisk)
	time.Sleep(100 * time.Millisecond)
	if !x.Damaged() {
		t.Fatal("the failed start was not remembered")
	}
	o.set(false)
	settled(t, x)
}

func TestAFailedRebuildIsRetried(t *testing.T) {
	_, x, g := gated(t)
	quiet(t, &bytes.Buffer{})
	g.fail = true
	close(g.release)
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); x.Run(run, brisk) }()
	defer func() { stop(); <-done }()
	wait(t, g.arrived, "the failing import")
	g.mu.Lock()
	g.fail = false
	g.mu.Unlock()
	eventually(t, "the index is back", func() bool { return finds(x, "demo", "invoices", "Export invoices") })
}

func TestARepairTheBoardRefusesIsDropped(t *testing.T) {
	_, x, _, _, start := repairing(t)
	start(brisk)
	settled(t, x)
	x.Report(board.Change{Workspace: "gone", Kind: board.KindStory, ID: "S-1"})
	x.Report(board.Change{Workspace: "gone", Kind: board.KindWorkspace})
	x.Report(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-99"})
	if x.Damaged() {
		t.Fatal("an item that is not on the board waits for repair")
	}
}

func TestRunStopsPromptlyWhileWaitingToRetry(t *testing.T) {
	_, x, o, _, _ := repairing(t)
	o.set(true)
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); x.Run(run, eventOnly) }()
	time.Sleep(50 * time.Millisecond)
	stop()
	wait(t, done, "the stop")
}

func TestSearchDuringARebuildSaysItIsBeingRebuilt(t *testing.T) {
	_, x, g := gated(t)
	done := rebuilding(t, x, g)
	if _, err := x.Search(ctx, "demo", "invoices"); !errors.Is(err, search.ErrRebuilding) {
		t.Fatalf("search gave %v, want being rebuilt", err)
	}
	g.release <- struct{}{}
	if err := wait(t, done, "the rebuild"); err != nil {
		t.Fatal(err)
	}
}

func TestAnItemMissedDuringALongPassIsRepairedSoonAfterIt(t *testing.T) {
	quiet(t, &bytes.Buffer{})
	b, _, ts := newTarget(t)
	workspace(t, b, "demo")
	workspace(t, b, "early") // rebuilt before "late", which is held
	workspace(t, b, "late")
	addStory(t, b, "late", board.NewStory{Title: "Water plants"})
	u, err := url.Parse(ts.url)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	held, release, missed := make(chan struct{}, 10), make(chan struct{}), make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "late/documents/import"):
			held <- struct{}{}
			<-release
		case strings.HasSuffix(r.URL.Path, "early/documents"):
			select {
			case missed <- struct{}{}: // the first one only
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			default:
			}
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	x := search.New(srv.URL, ts.key, ts.prefix, b)
	b.OnChange(x.Report)
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); x.Run(run, brisk) }()
	defer func() { stop(); <-done }()

	wait(t, held, "the held import")
	addStory(t, b, "early", board.NewStory{Title: "Print barcodes"})
	time.Sleep(1500 * time.Millisecond)
	close(release)
	began := time.Now()
	eventually(t, "the missed story is searchable", func() bool { return finds(x, "early", "barcodes", "Print barcodes") })
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("the repair came %v after the pass, as if it had been the slow part", took)
	}
}

func TestARepairOfOneItemStandsAsideForARebuild(t *testing.T) {
	b, x, g := gated(t)
	quiet(t, &bytes.Buffer{})
	b.OnChange(nil)
	addStory(t, b, "demo", board.NewStory{Title: "Print barcodes"})
	done := rebuilding(t, x, g)
	if err := x.RepairOne(ctx, board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-2"}); err != nil {
		t.Fatal(err)
	}
	if n := x.Waiting("demo"); n != 1 {
		t.Fatalf("%d changes wait for the rebuild, want the repaired one", n)
	}
	g.release <- struct{}{}
	if err := wait(t, done, "the rebuild"); err != nil {
		t.Fatal(err)
	}
	wantIDs(t, x, "demo", "barcodes", "S-2")
}
