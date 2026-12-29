package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/search"
)

// filesDir is a directory whose path is short enough to hold a socket.
func filesDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "bp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// serving runs the service until the test ends, and returns once it answers.
func serving(t *testing.T, cfg config) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- serve(cfg) }()
	t.Cleanup(func() {
		if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
			t.Error(err)
		}
		if err := ended(t, done); err != nil {
			t.Errorf("serve ended with %v", err)
		}
	})
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		if resp, err := http.Get("http://" + cfg.Addr + "/healthz"); err == nil {
			resp.Body.Close()
			return
		}
	}
	t.Fatal("the service never answered")
}

func reindexNow(cfg config, args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := dispatch(cfg, append([]string{"reindex"}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestReindexIsDoneByTheRunningService(t *testing.T) {
	cfg, b := reindexed(t)
	cfg.Addr, cfg.FilesDir = freeAddr(t), filesDir(t)
	serving(t, cfg)

	// The command itself cannot reach Typesense here, so only the service can
	// have done it.
	cmd := cfg
	cmd.TypesenseURL = "http://127.0.0.1:1"
	if code, out, errOut := reindexNow(cmd); code != 0 || out != "reindexed 1 workspace(s)\n" {
		t.Fatalf("reindex exit %d: %q %q", code, out, errOut)
	}
	if code, out, errOut := reindexNow(cmd, "--workspace", "demo"); code != 0 || out != "reindexed demo\n" {
		t.Fatalf("reindex of one exit %d: %q %q", code, out, errOut)
	}
	x := search.New(cfg.TypesenseURL, cfg.TypesenseKey, cfg.CollectionPrefix, b)
	if got, err := x.Search(context.Background(), "demo", "invoices"); err != nil || len(got) != 1 {
		t.Fatalf("after reindex, search found %+v, %v", got, err)
	}
	if code, _, errOut := reindexNow(cmd, "--workspace", "nope"); code != 1 || !strings.Contains(errOut, "nope") {
		t.Fatalf("reindex of an unknown workspace exit %d: %q", code, errOut)
	}
	info, err := os.Stat(filepath.Join(cfg.FilesDir, reindexSocket))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the socket is %v, %v; want it private", info, err)
	}
}

func TestReindexWorksWithNoServiceEvenWhenOneLeftItsSocketBehind(t *testing.T) {
	cfg, _ := reindexed(t)
	cfg.FilesDir = filesDir(t)
	if code, out, errOut := reindexNow(cfg); code != 0 || out != "reindexed 1 workspace(s)\n" {
		t.Fatalf("reindex exit %d: %q %q", code, out, errOut)
	}
	path := filepath.Join(cfg.FilesDir, reindexSocket)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false) // as a killed service leaves it
	l.Close()
	if code, _, errOut := reindexNow(cfg); code != 0 {
		t.Fatalf("reindex beside a dead socket exit %d: %q", code, errOut)
	}
	cfg.Addr = freeAddr(t)
	serving(t, cfg)
	cfg.TypesenseURL = "http://127.0.0.1:1"
	if code, _, errOut := reindexNow(cfg); code != 0 {
		t.Fatalf("reindex by a service started over a dead socket exit %d: %q", code, errOut)
	}
}

func TestTheServiceStopsPromptlyDuringAReindex(t *testing.T) {
	cfg, _ := reindexed(t)
	url, asked := hanging(t)
	cfg.TypesenseURL, cfg.Addr, cfg.FilesDir = url, freeAddr(t), filesDir(t)
	code := make(chan int, 1)
	t.Cleanup(func() { // runs after the service was stopped
		select {
		case c := <-code:
			if c != 1 {
				t.Errorf("the cut-off reindex exited %d, want 1", c)
			}
		case <-time.After(5 * time.Second):
			t.Error("the reindex never ended")
		}
	})
	serving(t, cfg)
	<-asked
	go func() {
		c, _, _ := reindexNow(cfg)
		code <- c
	}()
	time.Sleep(200 * time.Millisecond)
}
