package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor"
)

const (
	joinRebuilt = "search: rebuilt demo-both, dropped demo-api, demo-web\n"
	joinHint    = "search: run make reindex\n"
)

// searchable is joinable with a files directory and with the search indexes of
// demo-api and demo-web built. It returns the board too.
func searchable(t *testing.T) (config, *board.Board) {
	t.Helper()
	cfg := joinable(t)
	cfg.FilesDir = filesDir(t)
	db, err := falkor.Connect(cfg.FalkorURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Conn.Close() })
	b, err := board.New(db, cfg.SystemGraph, cfg.WorkspacePrefix)
	if err != nil {
		t.Fatal(err)
	}
	indexed(t, cfg, b, "demo-api", "demo-web")
	return cfg, b
}

// joinNow joins demo-api and demo-web into demo-both.
func joinNow(cfg config) (int, string, string) {
	var out, errOut bytes.Buffer
	code := dispatch(cfg, []string{"join", "--apply", "--into", "demo-both", "--name", "Demo Both",
		"--actor", "tester", "demo-api", "demo-web"}, &out, &errOut)
	return code, out.String(), errOut.String()
}

// wantCollection fails the test when a workspace's collection answers another
// status than want.
func wantCollection(t *testing.T, cfg config, ws string, want int) {
	t.Helper()
	if got := collectionStatus(cfg, ws); got != want {
		t.Errorf("the collection of %s answers %d, want %d", ws, got, want)
	}
}

// wantUnsearched checks a join whose rebuild failed: the join stands and gives
// the hint, the old indexes are still there, and the join built none itself.
func wantUnsearched(t *testing.T, cfg config, b *board.Board, code int, out, errOut string) {
	t.Helper()
	if code != 0 {
		t.Errorf("join exit %d, want 0: %s", code, errOut)
	}
	if !strings.Contains(out, "joined demo-api, demo-web into demo-both") || !strings.HasSuffix(out, joinHint) {
		t.Errorf("the join does not report itself and end with the hint:\n%s", out)
	}
	if strings.Contains(out, "search: rebuilt") {
		t.Errorf("the join says search was rebuilt:\n%s", out)
	}
	if !strings.Contains(errOut, "search was not rebuilt") {
		t.Errorf("stderr does not say why: %q", errOut)
	}
	wantCollection(t, cfg, "demo-api", http.StatusOK)
	wantCollection(t, cfg, "demo-web", http.StatusOK)
	wantCollection(t, cfg, "demo-both", http.StatusNotFound)
	if st, err := b.Stories("demo-both"); err != nil || len(st) != 2 {
		t.Errorf("the new workspace holds %d stories, %v; want 2", len(st), err)
	}
}

// standIn listens where the running service takes reindex requests and gives
// each one answer. It returns what was asked, as "METHOD path workspace".
func standIn(t *testing.T, cfg config, answer http.HandlerFunc) (asked func() []string) {
	t.Helper()
	l, err := net.Listen("unix", filepath.Join(cfg.FilesDir, reindexSocket))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+" "+r.PostFormValue("workspace"))
		mu.Unlock()
		answer(w, r)
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { srv.Close() })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

func wantAskedOnce(t *testing.T, asked []string) {
	t.Helper()
	if want := []string{"POST /reindex demo-both"}; !slices.Equal(asked, want) {
		t.Errorf("the service was asked %q, want %q", asked, want)
	}
}

func reindexedBoth(w http.ResponseWriter, _ *http.Request) {
	_, _ = io.WriteString(w, "reindexed demo-both\n")
}

// relay passes requests on to the real Typesense and keeps each one, as
// "METHOD path", when it arrives and again once it was answered.
type relay struct {
	url string

	mu              sync.Mutex
	asked, answered []string
}

// relaying starts a relay to cfg's Typesense. It answers the calls in refuse
// with a 503 instead of passing them on.
func relaying(t *testing.T, cfg config, refuse ...string) *relay {
	t.Helper()
	to, err := url.Parse(cfg.TypesenseURL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := &httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) { p.SetURL(to) }}
	r := &relay{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		call := q.Method + " " + q.URL.Path
		r.mu.Lock()
		r.asked = append(r.asked, call)
		r.mu.Unlock()
		if slices.Contains(refuse, call) {
			http.Error(w, "invented failure", http.StatusServiceUnavailable)
		} else {
			proxy.ServeHTTP(w, q)
		}
		r.mu.Lock()
		r.answered = append(r.answered, call)
		r.mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	r.url = srv.URL
	return r
}

func (r *relay) calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.asked)
}

func (r *relay) hasAnswered(call string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.answered, call)
}

// wantOnlyDrops checks that the join itself sent Typesense nothing but the
// drop of each source's collection.
func wantOnlyDrops(t *testing.T, cfg config, r *relay) {
	t.Helper()
	drop := "DELETE /collections/" + cfg.CollectionPrefix
	if got, want := r.calls(), []string{drop + "demo-api", drop + "demo-web"}; !slices.Equal(got, want) {
		t.Errorf("the join itself sent Typesense %q, want only %q", got, want)
	}
}

func TestJoinHasTheRunningServiceRebuildSearchAndThenDropsTheOldIndexes(t *testing.T) {
	cfg, _ := searchable(t)
	asked := standIn(t, cfg, func(w http.ResponseWriter, r *http.Request) {
		// The new index is not built yet, so the old ones are still there.
		wantCollection(t, cfg, "demo-api", http.StatusOK)
		wantCollection(t, cfg, "demo-web", http.StatusOK)
		reindexedBoth(w, r)
	})

	// A preview and a refused join have nothing to rebuild.
	var out, errOut bytes.Buffer
	preview := []string{"join", "--into", "demo-both", "--name", "Demo Both", "--actor", "tester", "demo-api", "demo-web"}
	if code := dispatch(cfg, preview, &out, &errOut); code != 0 {
		t.Fatalf("preview exit %d: %s", code, errOut.String())
	}
	refused := []string{"join", "--apply", "--into", "demo-both", "--name", "Demo Both", "--actor", "tester", "demo-api", "nowhere"}
	if code := dispatch(cfg, refused, &out, &errOut); code != 1 {
		t.Fatalf("a join of an unknown workspace exit %d, want 1", code)
	}
	if got := asked(); len(got) != 0 {
		t.Fatalf("a preview and a refused join asked the service %q", got)
	}

	code, printed, complaint := joinNow(cfg)
	if code != 0 || complaint != "" {
		t.Fatalf("join exit %d: %q", code, complaint)
	}
	if !strings.HasSuffix(printed, joinRebuilt) || strings.Contains(printed, "make reindex") {
		t.Errorf("the join does not end with %q:\n%s", joinRebuilt, printed)
	}
	wantAskedOnce(t, asked())
	wantCollection(t, cfg, "demo-api", http.StatusNotFound)
	wantCollection(t, cfg, "demo-web", http.StatusNotFound)
	// The stand-in builds nothing, so an index here is one the join built.
	wantCollection(t, cfg, "demo-both", http.StatusNotFound)
}

func TestJoinRebuildsSearchItselfOnlyWhenNoServiceRuns(t *testing.T) {
	for name, c := range map[string]struct {
		before func(t *testing.T, cfg config)
		built  int // what the new workspace's collection answers
	}{
		"no socket": {func(*testing.T, config) {}, http.StatusOK},
		"a socket a killed service left behind": {func(t *testing.T, cfg config) {
			path := filepath.Join(cfg.FilesDir, reindexSocket)
			l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			l.SetUnlinkOnClose(false)
			l.Close()
		}, http.StatusOK},
		// This service only says it rebuilt, so nothing is there.
		"a running service": {func(t *testing.T, cfg config) { standIn(t, cfg, reindexedBoth) }, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, _ := searchable(t)
			c.before(t, cfg)
			code, out, errOut := joinNow(cfg)
			if code != 0 || errOut != "" || !strings.HasSuffix(out, joinRebuilt) {
				t.Errorf("join exit %d, stderr %q:\n%s", code, errOut, out)
			}
			wantCollection(t, cfg, "demo-both", c.built)
			wantCollection(t, cfg, "demo-api", http.StatusNotFound)
			wantCollection(t, cfg, "demo-web", http.StatusNotFound)
		})
	}
}

func TestJoinKeepsTheOldIndexesWhenTheServiceDoesNotFinish(t *testing.T) {
	for name, c := range map[string]struct {
		answer http.HandlerFunc
		reason string
	}{
		"the rebuild failed": {func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "invented failure", http.StatusInternalServerError)
		}, "invented failure"},
		"it stopped before it answered": {func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		}, "the service did not finish"},
		"it stopped inside its answer": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = io.WriteString(w, "reindexed")
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}, "the service did not finish"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, b := searchable(t)
			asked := standIn(t, cfg, c.answer)
			code, out, errOut := joinNow(cfg)
			wantUnsearched(t, cfg, b, code, out, errOut)
			if !strings.Contains(errOut, c.reason) {
				t.Errorf("stderr %q lacks %q", errOut, c.reason)
			}
			wantAskedOnce(t, asked())
		})
	}
}

func TestJoinReportsAnOldIndexItCannotDropAfterTheServiceRebuilt(t *testing.T) {
	cfg, _ := searchable(t)
	asked := standIn(t, cfg, reindexedBoth)
	command := relaying(t, cfg, "DELETE /collections/"+cfg.CollectionPrefix+"demo-api")
	cmd := cfg
	cmd.TypesenseURL = command.url

	code, out, errOut := joinNow(cmd)
	if code != 0 {
		t.Fatalf("join exit %d, want 0: %s", code, errOut)
	}
	if want := "search: rebuilt demo-both, dropped demo-web\n"; !strings.HasSuffix(out, want) {
		t.Errorf("the join does not end with %q:\n%s", want, out)
	}
	if !strings.Contains(errOut, "the search index of demo-api was not dropped") || strings.Contains(errOut, "demo-web") {
		t.Errorf("stderr %q, want it to name demo-api only", errOut)
	}
	wantAskedOnce(t, asked())
	wantOnlyDrops(t, cfg, command)
	wantCollection(t, cfg, "demo-api", http.StatusOK)
	wantCollection(t, cfg, "demo-web", http.StatusNotFound)
}

func TestJoinSucceedsWhenTheServiceStopsDuringTheRebuild(t *testing.T) {
	cfg, b := searchable(t)
	hangs, asked := hanging(t)
	// Only the service's Typesense hangs: the join could rebuild by itself, and
	// must not.
	svc := cfg
	svc.TypesenseURL, svc.Addr = hangs, freeAddr(t)
	type result struct {
		code        int
		out, errOut string
	}
	joined := make(chan result, 1)
	t.Cleanup(func() { // runs after the service was stopped
		select {
		case r := <-joined:
			wantUnsearched(t, cfg, b, r.code, r.out, r.errOut)
		case <-time.After(10 * time.Second):
			t.Error("the join never ended")
		}
	})
	serving(t, svc)
	<-asked // the start's own rebuild hangs, so the next request is the join's
	go func() {
		code, out, errOut := joinNow(cfg)
		joined <- result{code, out, errOut}
	}()
	select {
	case <-asked:
	case r := <-joined:
		t.Error("the join ended without the service rebuilding")
		joined <- r
	case <-time.After(30 * time.Second):
		t.Error("the service never began the rebuild")
	}
}

func TestSearchesDuringAJoinDoNotCollideWithItsRebuild(t *testing.T) {
	cfg, _ := searchable(t)
	service, command := relaying(t, cfg), relaying(t, cfg)
	svc, cmd := cfg, cfg
	svc.TypesenseURL, svc.Addr = service.url, freeAddr(t)
	cmd.TypesenseURL = command.url

	var tok, errTok bytes.Buffer
	if code := dispatch(cfg, []string{"token", "create", "--actor", "tester"}, &tok, &errTok); code != 0 {
		t.Fatalf("token create exit %d: %s", code, errTok.String())
	}
	serving(t, svc)
	// The start's own rebuild of the sources has to be over first.
	for _, ws := range []string{"demo", "demo-api", "demo-web"} {
		filled := "POST /collections/" + cfg.CollectionPrefix + ws + "/documents/import"
		for until := time.Now().Add(2 * time.Minute); !service.hasAnswered(filled); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(until) {
				t.Fatalf("the service never indexed %s at its start", ws)
			}
		}
	}

	client := http.Client{Timeout: 10 * time.Second}
	// The join note names the source: only demo-web's story (S-2 now) has it.
	path := "/v1/workspaces/demo-both/search?q=" + url.QueryEscape("Joined into demo-both from demo-web")
	search := func() (int, string) {
		req, err := http.NewRequest(http.MethodGet, "http://"+svc.Addr+path, nil)
		if err != nil {
			return 0, err.Error()
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(tok.String()))
		resp, err := client.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return 0, err.Error()
		}
		return resp.StatusCode, string(body)
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
				search()
			}
		}
	}()
	code, out, errOut := joinNow(cmd)
	close(stop)
	<-stopped

	if code != 0 || errOut != "" || !strings.HasSuffix(out, joinRebuilt) {
		t.Errorf("join exit %d, stderr %q:\n%s", code, errOut, out)
	}
	wantOnlyDrops(t, cfg, command)
	wantCollection(t, cfg, "demo-api", http.StatusNotFound)
	wantCollection(t, cfg, "demo-web", http.StatusNotFound)
	// A search that found no index may still have the service repair it once.
	status, body := search()
	for until := time.Now().Add(30 * time.Second); status != http.StatusOK && time.Now().Before(until); {
		time.Sleep(50 * time.Millisecond)
		status, body = search()
	}
	if status != http.StatusOK || !strings.Contains(body, `"S-2"`) {
		t.Errorf("search of the new workspace answers %d %s, want S-2", status, body)
	}
}
