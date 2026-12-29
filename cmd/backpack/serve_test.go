package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/auth"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// hanging is a Typesense that says it is healthy and never answers anything
// else. asked gets a value when the first such request arrives.
func hanging(t *testing.T) (url string, asked <-chan struct{}) {
	t.Helper()
	c := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Write([]byte(`{"ok":true}`))
			return
		}
		// A server notices its client leave only once the body is read.
		io.Copy(io.Discard, r.Body)
		select {
		case c <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	return srv.URL, c
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func ended(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the service did not stop")
		return nil
	}
}

func TestTheServiceAnswersWhileSearchIsStillRebuildingAndStopsPromptly(t *testing.T) {
	cfg, _ := reindexed(t)
	url, asked := hanging(t)
	cfg.TypesenseURL, cfg.Addr, cfg.FilesDir = url, freeAddr(t), t.TempDir()
	db, _ := falkortest.Prefix(t)
	store, err := auth.NewStore(db.SelectGraph(cfg.SystemGraph))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := store.CreateToken("tester")
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- serve(cfg) }()
	select {
	case <-asked: // the rebuild has started, and hangs
	case err := <-done:
		t.Fatalf("serve ended: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the rebuild never started")
	}

	client := http.Client{Timeout: 5 * time.Second}
	get := func(path string) int {
		req, err := http.NewRequest(http.MethodGet, "http://"+cfg.Addr+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := client.Do(req)
		if err != nil {
			return 0
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, path := range []string{"/healthz", "/v1/workspaces/demo/stories/S-1"} {
		code := 0
		for until := time.Now().Add(5 * time.Second); code != http.StatusOK && time.Now().Before(until); {
			if code = get(path); code != http.StatusOK {
				time.Sleep(20 * time.Millisecond)
			}
		}
		if code != http.StatusOK {
			t.Fatalf("GET %s answers %d while search rebuilds, want 200", path, code)
		}
	}

	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := ended(t, done); err != nil {
		t.Fatalf("serve ended with %v, want a clean stop", err)
	}
}

func TestAPortInUseEndsTheServiceEvenWhileSearchIsRebuilding(t *testing.T) {
	cfg, _ := reindexed(t)
	url, _ := hanging(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	cfg.TypesenseURL, cfg.Addr, cfg.FilesDir = url, l.Addr().String(), t.TempDir()
	done := make(chan error, 1)
	go func() { done <- serve(cfg) }()
	if err := ended(t, done); err == nil {
		t.Fatal("serve ended with no error on a port in use")
	}
}
