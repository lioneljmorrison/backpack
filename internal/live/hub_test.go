package live_test

import (
	"sync"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

func change(ws, id string) board.Change {
	return board.Change{Workspace: ws, Kind: board.KindStory, ID: id}
}

// next waits briefly for one change, or reports that none came.
func next(t *testing.T, ch <-chan board.Change) (board.Change, bool) {
	t.Helper()
	select {
	case c, ok := <-ch:
		return c, ok
	case <-time.After(time.Second):
		t.Fatal("no change arrived")
		return board.Change{}, false
	}
}

func TestAChangeReachesEveryWatcherOfItsWorkspaceOnly(t *testing.T) {
	h := live.New()
	a, stopA := h.Subscribe("demo")
	defer stopA()
	b, stopB := h.Subscribe("demo")
	defer stopB()
	other, stopOther := h.Subscribe("other")
	defer stopOther()

	h.Publish(change("demo", "S-1"))
	for _, ch := range []<-chan board.Change{a, b} {
		if c, _ := next(t, ch); c != change("demo", "S-1") {
			t.Fatalf("got %+v", c)
		}
	}
	select {
	case c := <-other:
		t.Fatalf("another workspace got %+v", c)
	default:
	}
}

func TestAWatcherThatStopsHearsNothingMore(t *testing.T) {
	h := live.New()
	ch, stop := h.Subscribe("demo")
	stop()
	stop() // stopping twice is harmless
	h.Publish(change("demo", "S-1"))
	if _, ok := <-ch; ok {
		t.Fatal("a stopped watcher got a change")
	}
}

// A watcher that falls behind is dropped, so a write never waits; it
// reconnects and fetches its page again.
func TestAWatcherThatFallsBehindIsDroppedWithoutHoldingUpOthers(t *testing.T) {
	h := live.New()
	slow, stopSlow := h.Subscribe("demo")
	defer stopSlow()
	fast, stopFast := h.Subscribe("demo")
	defer stopFast()

	for i := range live.Buffer + 1 {
		h.Publish(change("demo", "S-1"))
		if i < live.Buffer {
			next(t, fast)
		}
	}
	if _, ok := next(t, fast); !ok {
		t.Fatal("the watcher keeping up was dropped")
	}
	for range live.Buffer {
		next(t, slow)
	}
	if _, ok := <-slow; ok {
		t.Fatal("the watcher that fell behind was kept")
	}
}

func TestWatchersComeAndGoWhileChangesArePublished(t *testing.T) {
	h := live.New()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 100 {
				h.Publish(change("demo", "S-1"))
			}
		}()
		go func() {
			defer wg.Done()
			for range 100 {
				_, stop := h.Subscribe("demo")
				stop()
			}
		}()
	}
	wg.Wait()
}

// One watcher of several workspaces hears the changes of all of them, and
// only of them: the company feed is one subscription, not one per workspace.
func TestAWatcherOfSeveralWorkspacesHearsThemAll(t *testing.T) {
	h := live.New()
	ch, stop := h.SubscribeAll([]string{"demo", "other"})

	h.Publish(change("demo", "S-1"))
	if c, _ := next(t, ch); c != change("demo", "S-1") {
		t.Fatalf("got %+v", c)
	}
	h.Publish(change("other", "S-2"))
	if c, _ := next(t, ch); c != change("other", "S-2") {
		t.Fatalf("got %+v", c)
	}
	h.Publish(change("elsewhere", "S-3"))
	select {
	case c := <-ch:
		t.Fatalf("a workspace it does not watch got %+v", c)
	default:
	}

	stop()
	stop() // stopping twice is harmless
	h.Publish(change("demo", "S-4"))
	if _, ok := <-ch; ok {
		t.Fatal("a stopped watcher got a change")
	}
}

// A watcher of several workspaces falls behind on one shared buffer: when
// it does on any workspace, the whole watcher is dropped, as a single
// workspace's is, and the others are never held up by it.
func TestAFallingBehindOnAnyWorkspaceDropsTheWholeWatcher(t *testing.T) {
	h := live.New()
	slow, stopSlow := h.SubscribeAll([]string{"demo", "other"})
	defer stopSlow()
	fast, stopFast := h.Subscribe("demo")
	defer stopFast()

	for i := range live.Buffer + 1 {
		h.Publish(change("demo", "S-1"))
		if i < live.Buffer {
			next(t, fast)
		}
	}
	if _, ok := next(t, fast); !ok {
		t.Fatal("the watcher keeping up was dropped")
	}
	for range live.Buffer {
		next(t, slow)
	}
	if _, ok := <-slow; ok {
		t.Fatal("the watcher that fell behind was kept")
	}
	// Its other workspace is dropped with it: nothing arrives, nothing panics.
	h.Publish(change("other", "S-2"))
	if _, ok := <-slow; ok {
		t.Fatal("the dropped watcher's other workspace sent a change")
	}
}

// Closing ends every stream, so the server can shut down without waiting
// for pages that never finish.
func TestClosingEndsEveryWatcher(t *testing.T) {
	h := live.New()
	a, stopA := h.Subscribe("demo")
	b, stopB := h.Subscribe("other")
	h.Close()
	for _, ch := range []<-chan board.Change{a, b} {
		if _, ok := <-ch; ok {
			t.Fatal("a watcher was kept")
		}
	}
	stopA() // stopping after closing is harmless
	stopB()
	h.Publish(change("demo", "S-1"))
}
