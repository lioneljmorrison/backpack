package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// feedSite serves the pages over a board with workspace "demo", holding the
// hub too, so a test can publish to it directly.
func feedSite(t *testing.T) (http.Handler, *board.Board, *live.Hub) {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	hub := live.New()
	b.OnChange(hub.Publish)
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}))
	return New(known, b, nil, hub), b, hub
}

func TestTheCompanyFeedNeedsSigningIn(t *testing.T) {
	h, _ := withDemo(t)
	w := get(h, "/events", "")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/sign-in" {
		t.Fatalf("status %d, location %q", w.Code, w.Header().Get("Location"))
	}
}

// One connection carries the changes of every workspace, each naming the
// workspace it came from.
func TestTheCompanyFeedCarriesAChangeFromEveryWorkspace(t *testing.T) {
	h, b := withDemo(t)
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "other", Name: "Other"}))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")

	must[board.Story](t)(b.AddStory("other", "tester", board.NewStory{Title: "Elsewhere"}))
	if got, want := nextData(t, lines), `{"workspace":"other","kind":"story","id":"S-1"}`; got != want {
		t.Fatalf("data %s, want %s", got, want)
	}
	must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Here"}))
	if got, want := nextData(t, lines), `{"workspace":"demo","kind":"story","id":"S-1"}`; got != want {
		t.Fatalf("data %s, want %s", got, want)
	}
}

// The feed watches the workspaces the board lists when the page connects:
// one created while connected sends nothing on this connection, and is
// carried after reconnecting.
func TestTheCompanyFeedIgnoresAWorkspaceCreatedAfterConnecting(t *testing.T) {
	h, b := withDemo(t)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")

	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "late", Name: "Late"}))
	must[board.Story](t)(b.AddStory("late", "tester", board.NewStory{Title: "Too late"}))
	must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Here"}))
	if got, want := nextData(t, lines), `{"workspace":"demo","kind":"story","id":"S-1"}`; got != want {
		t.Fatalf("the feed carried a workspace it never watched: %s", got)
	}
	// Nothing else arrives on this connection: the new workspace stays quiet.
	deadline := time.After(300 * time.Millisecond)
	for {
		select {
		case l, ok := <-lines:
			if !ok || strings.HasPrefix(l, "data:") {
				t.Fatalf("an event arrived from the workspace created after connecting: %q", l)
			}
		case <-deadline:
			return
		}
	}
}

func TestAWorkspaceCreatedWhileConnectedIsCarriedAfterReconnecting(t *testing.T) {
	h, b := withDemo(t)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)                // after the stream is closed: cleanups run last first
	watch(t, srv, "/events", "bp_good") // the connection made before the workspace
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "late", Name: "Late"}))

	second := watch(t, srv, "/events", "bp_good") // reconnecting
	must[board.Story](t)(b.AddStory("late", "tester", board.NewStory{Title: "Now seen"}))
	if got, want := nextData(t, second), `{"workspace":"late","kind":"story","id":"S-1"}`; got != want {
		t.Fatalf("data %s, want %s", got, want)
	}
}

// A flood of changes far past the hub's buffer drops the watcher whatever
// the handler is doing, so the stream ends, as a workspace's feed does, and
// the page reconnects.
func TestTheCompanyFeedDropsASlowWatcher(t *testing.T) {
	h, _, hub := feedSite(t)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				for range 10 * live.Buffer {
					hub.Publish(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"})
				}
			}
		}
	}()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case _, ok := <-lines:
			if !ok {
				close(stop)
				<-done
				return // the stream ended: the slow watcher was dropped
			}
		case <-deadline:
			close(stop)
			<-done
			t.Fatal("the slow watcher was not dropped")
		}
	}
}
