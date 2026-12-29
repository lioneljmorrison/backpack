package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor"
	"github.com/lioneljmorrison/backpack/internal/search"
)

// reindexSocket is where a running service takes reindex requests, in the
// files directory. Only the service's own user can open it, so it needs no
// token; it is not reachable over the network.
const reindexSocket = "reindex.sock"

// reindex rebuilds one workspace's search index, or every workspace's, from
// the board. A running service does it, so that it never collides with the
// service's own repairs; with none running the command does it itself.
func reindex(cfg config, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("reindex", flag.ContinueOnError)
	flags.SetOutput(errOut)
	ws := flags.String("workspace", "", "only this workspace")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		fmt.Fprint(errOut, usage)
		return 2
	}
	done, err := askService(cfg, *ws)
	if errors.Is(err, errNoService) {
		done, err = reindexHere(cfg, *ws)
	}
	if err != nil {
		return report(errOut, err)
	}
	fmt.Fprint(out, done)
	return 0
}

var errNoService = errors.New("no service is running")

// askService has the running service reindex, and answers what it did.
func askService(cfg config, ws string) (string, error) {
	client := http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", filepath.Join(cfg.FilesDir, reindexSocket))
		},
	}}
	defer client.CloseIdleConnections()
	resp, err := client.PostForm("http://backpack/reindex", url.Values{"workspace": {ws}})
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return "", errNoService
	}
	if err != nil {
		return "", fmt.Errorf("the service did not finish the reindex: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("the service did not finish the reindex: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", errors.New(strings.TrimSpace(string(body)))
	}
	return string(body), nil
}

func reindexHere(cfg config, ws string) (string, error) {
	db, err := falkor.Connect(cfg.FalkorURL)
	if err != nil {
		return "", err
	}
	defer db.Conn.Close()
	b, err := board.New(db, cfg.SystemGraph, cfg.WorkspacePrefix)
	if err != nil {
		return "", err
	}
	x := search.New(cfg.TypesenseURL, cfg.TypesenseKey, cfg.CollectionPrefix, b)
	return rebuildIndex(context.Background(), b, x, ws)
}

// rebuildIndex rebuilds one workspace, or every one when ws is empty, and
// answers the line that says so.
func rebuildIndex(ctx context.Context, b *board.Board, x *search.Index, ws string) (string, error) {
	if ws != "" {
		ctx, cancel := context.WithTimeout(ctx, rebuildTimeout)
		defer cancel()
		if err := x.Rebuild(ctx, ws); err != nil {
			return "", err
		}
		return fmt.Sprintf("reindexed %s\n", ws), nil
	}
	all, err := b.Workspaces()
	if err != nil {
		return "", err
	}
	if err := x.RebuildAll(ctx, rebuildTimeout); err != nil {
		return "", err
	}
	return fmt.Sprintf("reindexed %d workspace(s)\n", len(all)), nil
}

// takeReindexes answers reindex requests on the socket until ctx ends, and
// returns a function that waits for the last one.
func takeReindexes(ctx context.Context, dir string, b *board.Board, x *search.Index) (wait func(), err error) {
	path := filepath.Join(dir, reindexSocket)
	// A service that was killed leaves its socket behind.
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, errors.Join(err, l.Close())
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /reindex", func(w http.ResponseWriter, r *http.Request) {
		done, err := rebuildIndex(r.Context(), b, x, r.PostFormValue("workspace"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, done) // the command may have been stopped
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = srv.Serve(l) // ends with ErrServerClosed, or takes no more requests
	}()
	return func() {
		// ctx has ended, so a reindex still running is on its way out.
		last, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(last)
		<-ended
	}, nil
}
