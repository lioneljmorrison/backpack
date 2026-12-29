package search_test

import (
	"bytes"
	"context"
	"errors"
	"io"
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

// gate stands in front of the test Typesense and holds or fails the imports
// into one collection.
type gate struct {
	proxy http.Handler
	path  string // the held collection's import

	mu      sync.Mutex
	imports int
	fail    bool

	arrived chan struct{} // one value as each import arrives
	release chan struct{} // one value, or closing it, lets an import go on
}

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != g.path {
		g.proxy.ServeHTTP(w, r)
		return
	}
	// A server notices its client leave only once the body is read.
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	g.mu.Lock()
	g.imports++
	fail := g.fail
	g.mu.Unlock()
	g.arrived <- struct{}{}
	select {
	case <-g.release:
	case <-r.Context().Done():
		return
	}
	if fail {
		http.Error(w, "import failed", http.StatusInternalServerError)
		return
	}
	g.proxy.ServeHTTP(w, r)
}

func (g *gate) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.imports
}

// gated returns a board with workspaces "demo" and "other", each holding one
// story and already indexed, whose index now reaches Typesense through a
// gate on demo's imports. The board's changes are reported to that index.
func gated(t *testing.T) (*board.Board, *search.Index, *gate) {
	t.Helper()
	b, direct, ts := newTarget(t)
	for _, ws := range []string{"demo", "other"} {
		workspace(t, b, ws)
		addStory(t, b, ws, board.NewStory{Title: "Export invoices"})
		if err := direct.Rebuild(ctx, ws); err != nil {
			t.Fatal(err)
		}
	}
	u, err := url.Parse(ts.url)
	if err != nil {
		t.Fatal(err)
	}
	g := &gate{proxy: httputil.NewSingleHostReverseProxy(u),
		path:    "/collections/" + ts.prefix + "demo/documents/import",
		arrived: make(chan struct{}, 10), release: make(chan struct{}, 10)}
	srv := httptest.NewServer(g)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	x := search.New(srv.URL, ts.key, ts.prefix, b)
	b.OnChange(x.Report)
	return b, x, g
}

func wait[T any](t *testing.T, c <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(20 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// rebuilding starts a rebuild of demo and returns once its import is held.
func rebuilding(t *testing.T, x *search.Index, g *gate) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- x.Rebuild(ctx, "demo") }()
	wait(t, g.arrived, "the import")
	return done
}

func TestAChangeDuringARebuildIsSearchableAfterItAndTheWriteDoesNotWait(t *testing.T) {
	b, x, g := gated(t)
	var logged bytes.Buffer
	quiet(t, &logged)
	done := rebuilding(t, x, g)

	wrote := make(chan error, 1)
	go func() {
		title := "Calibrate telescopes"
		if _, err := b.UpdateStory("demo", actor, "S-1", board.StoryPatch{Title: &title}); err != nil {
			wrote <- err
			return
		}
		_, err := b.AddStory("demo", actor, board.NewStory{Title: "Print barcodes"})
		wrote <- err
	}()
	// The import is still held, so a write that waited for it never returns.
	if err := wait(t, wrote, "the writes"); err != nil {
		t.Fatal(err)
	}

	g.release <- struct{}{}
	if err := wait(t, done, "the rebuild"); err != nil {
		t.Fatal(err)
	}
	// The edit wins over the older text the import carried.
	if got := find(t, x, "demo", "telescopes"); len(got) != 1 || got[0].Title != "Calibrate telescopes" {
		t.Fatalf("after the rebuild, search found %+v, want the edited title", got)
	}
	wantIDs(t, x, "demo", "barcodes", "S-2")
	if logged.Len() > 0 {
		t.Fatalf("logged %q, want nothing", logged.String())
	}
}

func TestSearchDuringARebuildIsUnavailableThereAndWorksElsewhere(t *testing.T) {
	b, x, g := gated(t)
	done := rebuilding(t, x, g)

	if got, err := x.Search(ctx, "demo", "invoices"); !errors.Is(err, search.ErrUnavailable) {
		t.Fatalf("search during the rebuild gave %v, %v; want unavailable", got, err)
	}
	if _, _, err := x.SearchNear(ctx, "demo", "invoices", "S-1"); !errors.Is(err, search.ErrUnavailable) {
		t.Fatalf("search near a story during the rebuild gave %v; want unavailable", err)
	}
	addStory(t, b, "other", board.NewStory{Title: "Print barcodes"})
	wantIDs(t, x, "other", "invoices", "S-1")
	wantIDs(t, x, "other", "barcodes", "S-2")

	g.release <- struct{}{}
	if err := wait(t, done, "the rebuild"); err != nil {
		t.Fatal(err)
	}
	wantIDs(t, x, "demo", "invoices", "S-1")
}

func TestAWorkspaceChangeDuringARebuildCausesOneMorePass(t *testing.T) {
	_, x, g := gated(t)
	done := rebuilding(t, x, g)

	for range 2 {
		if err := x.Sync(ctx, board.Change{Workspace: "demo", Kind: board.KindWorkspace}); err != nil {
			t.Fatal(err)
		}
	}
	if n := g.count(); n != 1 {
		t.Fatalf("%d imports while the first is held, want 1", n)
	}
	g.release <- struct{}{}
	wait(t, g.arrived, "the second import")
	g.release <- struct{}{}
	if err := wait(t, done, "the rebuild"); err != nil {
		t.Fatal(err)
	}
	if n := g.count(); n != 2 {
		t.Fatalf("%d imports, want 2", n)
	}
	wantIDs(t, x, "demo", "invoices", "S-1")
}

func TestASecondRebuildWaitsForTheFirst(t *testing.T) {
	_, x, g := gated(t)
	first := rebuilding(t, x, g)

	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if err := x.Rebuild(short, "demo"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a second rebuild answered %v while the first was held, want its own deadline", err)
	}
	second := make(chan error, 1)
	go func() { second <- x.Rebuild(ctx, "demo") }()
	close(g.release)
	for _, done := range []<-chan error{first, second} {
		if err := wait(t, done, "a rebuild"); err != nil {
			t.Fatal(err)
		}
	}
	wantIDs(t, x, "demo", "invoices", "S-1")
}

func TestAFailedImportLeavesSearchUnavailableNotPartial(t *testing.T) {
	_, x, g := gated(t)
	g.fail = true
	close(g.release)
	if err := x.Rebuild(ctx, "demo"); !errors.Is(err, search.ErrUnavailable) {
		t.Fatalf("rebuild gave %v, want the failed import", err)
	}
	if got, err := x.Search(ctx, "demo", "invoices"); !errors.Is(err, search.ErrUnavailable) ||
		!strings.Contains(err.Error(), "reindex needed") {
		t.Fatalf("search after a failed rebuild gave %v, %v; want a reindex needed", got, err)
	}
}

func TestACancelledRebuildLeavesNoHalfFilledIndex(t *testing.T) {
	_, x, g := gated(t)
	stop, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- x.Rebuild(stop, "demo") }()
	wait(t, g.arrived, "the import")
	cancel()
	if err := wait(t, done, "the rebuild"); err == nil {
		t.Fatal("a cancelled rebuild answered no error")
	}
	if got, err := x.Search(ctx, "demo", "invoices"); !errors.Is(err, search.ErrUnavailable) {
		t.Fatalf("search gave %v, %v; want unavailable", got, err)
	}
}

func TestASlowWorkspaceDoesNotUseUpTheNextOnesTime(t *testing.T) {
	b, _, ts := newTarget(t)
	workspace(t, b, "demo")
	workspace(t, b, "other")
	addStory(t, b, "other", board.NewStory{Title: "Export invoices"})
	addStory(t, b, "demo", board.NewStory{Title: "Export invoices"})
	u, err := url.Parse(ts.url)
	if err != nil {
		t.Fatal(err)
	}
	// Nothing releases demo's import: it runs into its limit.
	g := &gate{proxy: httputil.NewSingleHostReverseProxy(u),
		path:    "/collections/" + ts.prefix + "demo/documents/import",
		arrived: make(chan struct{}, 10), release: make(chan struct{})}
	srv := httptest.NewServer(g)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	x := search.New(srv.URL, ts.key, ts.prefix, b)

	err = x.RebuildAll(ctx, 3*time.Second)
	if err == nil || !strings.Contains(err.Error(), "demo") || strings.Contains(err.Error(), "other") {
		t.Fatalf("rebuild all gave %v, want only demo's failure", err)
	}
	wantIDs(t, x, "other", "invoices", "S-1")
}

func TestACancelledRebuildAllStopsBeforeTheNextWorkspace(t *testing.T) {
	_, x, g := gated(t)
	stop, cancel := context.WithCancel(ctx)
	cancel()
	if err := x.RebuildAll(stop, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("rebuild all gave %v, want cancelled", err)
	}
	if n := g.count(); n != 0 {
		t.Fatalf("%d imports after a cancel, want none", n)
	}
	wantIDs(t, x, "demo", "invoices", "S-1")
}

func TestWarmWorksAfterOneThatWasCutShort(t *testing.T) {
	_, x, ts := newTarget(t)
	// What a stop between Warm's two steps leaves behind.
	if code := typesensetest.Do(ts.url, ts.key, http.MethodPost, "/collections",
		`{"name":"`+ts.prefix+`_warm","fields":[{"name":"words","type":"string"}]}`); code != http.StatusCreated {
		t.Fatalf("create the leftover collection: %d", code)
	}
	if err := x.Warm(ctx); err != nil {
		t.Fatalf("warm after a cut-short one: %v", err)
	}
}

func TestARebuildImportsInSmallRequestsSoOtherWritesGetATurn(t *testing.T) {
	b, x, g := gated(t)
	b.OnChange(nil)
	for range 24 { // 25 with the one gated adds
		addStory(t, b, "demo", board.NewStory{Title: "Print barcodes"})
	}
	close(g.release)
	if err := x.Rebuild(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if n := g.count(); n != 3 {
		t.Fatalf("25 entries went in %d requests, want 3", n)
	}
	wantIDs(t, x, "demo", "invoices", "S-1")
}
