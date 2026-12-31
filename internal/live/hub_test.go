package live_test

import (
	"reflect"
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

// Agent watchers are not keyed by a workspace: every one of them hears
// every agent state, whoever it concerns, and a stopped one hears nothing
// more.
func TestAgentStatesReachEveryAgentWatcher(t *testing.T) {
	h := live.New()
	a, stopA := h.SubscribeAgents()
	defer stopA()
	b, stopB := h.SubscribeAgents()
	defer stopB()

	s := board.AgentState{Actor: "prog", AgentID: "a1", Text: "Read the plan"}
	h.PublishAgent(s)
	for _, ch := range []<-chan board.AgentState{a, b} {
		select {
		case got, ok := <-ch:
			if !ok || got != s {
				t.Fatalf("got %+v (open %v), want %+v", got, ok, s)
			}
		case <-time.After(time.Second):
			t.Fatal("no agent state arrived")
		}
	}
	stopA()
	stopA() // stopping twice is harmless
	h.PublishAgent(s)
	if _, ok := <-a; ok {
		t.Fatal("a stopped watcher got a state")
	}
}

// An agent watcher that falls behind on its one buffer is dropped, as a
// workspace watcher is, so a write never waits.
func TestAFallingBehindAgentWatcherIsDropped(t *testing.T) {
	h := live.New()
	slow, stopSlow := h.SubscribeAgents()
	defer stopSlow()
	s := board.AgentState{Actor: "prog", AgentID: "a1"}
	for range live.Buffer {
		h.PublishAgent(s) // nobody reads: the buffer fills
	}
	h.PublishAgent(s) // one past the buffer: the watcher is dropped, and the channel closes
	for range live.Buffer {
		if _, ok := <-slow; !ok {
			t.Fatal("the watcher was dropped inside its buffer")
		}
	}
	if _, ok := <-slow; ok {
		t.Fatal("the watcher that fell behind was kept")
	}
}

// Closing ends the agent watchers with the rest, and publishing after it
// does nothing.
func TestClosingEndsAgentWatchers(t *testing.T) {
	h := live.New()
	ch, stop := h.SubscribeAgents()
	h.Close()
	if _, ok := <-ch; ok {
		t.Fatal("an agent watcher was kept")
	}
	stop() // stopping after closing is harmless
	h.PublishAgent(board.AgentState{Actor: "prog"})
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

// Story-line watchers are keyed by workspace and story: a line of one
// story never reaches a watcher of another.
func TestWorkLinesReachOnlyTheStoryTheyWerePostedFor(t *testing.T) {
	h := live.New()
	a, stopA := h.SubscribeLines("demo", "S-1")
	defer stopA()
	same, stopSame := h.SubscribeLines("demo", "S-2")
	defer stopSame()
	other, stopOther := h.SubscribeLines("other", "S-1")
	defer stopOther()

	ls := []board.WorkLine{{AgentID: "a1", Kind: "step", Text: "Read the plan"}}
	h.PublishLines("demo", "S-1", ls)
	select {
	case got := <-a:
		if len(got) != 1 || !reflect.DeepEqual(got[0], ls[0]) {
			t.Fatalf("got %+v, want %+v", got, ls)
		}
	case <-time.After(time.Second):
		t.Fatal("no work line arrived")
	}
	for _, ch := range []<-chan []board.WorkLine{same, other} {
		select {
		case got := <-ch:
			t.Fatalf("a watcher of another story got %+v", got)
		default:
		}
	}
}

// A stopped story-line watcher hears nothing more, and stopping twice is
// harmless.
func TestAStoppedStoryLinesWatcherHearsNothingMore(t *testing.T) {
	h := live.New()
	ch, stop := h.SubscribeLines("demo", "S-1")
	stop()
	stop()
	h.PublishLines("demo", "S-1", []board.WorkLine{{AgentID: "a1"}})
	if _, ok := <-ch; ok {
		t.Fatal("a stopped watcher got a work line")
	}
}

// A story-line watcher that falls behind is dropped, so a post never waits;
// the page reconnects and catches up from the read route.
func TestAFallingBehindStoryLinesWatcherIsDropped(t *testing.T) {
	h := live.New()
	slow, stopSlow := h.SubscribeLines("demo", "S-1")
	defer stopSlow()
	ls := []board.WorkLine{{AgentID: "a1"}}
	for range live.Buffer {
		h.PublishLines("demo", "S-1", ls) // nobody reads: the buffer fills
	}
	h.PublishLines("demo", "S-1", ls) // one past the buffer: dropped, the channel closes
	for range live.Buffer {
		if _, ok := <-slow; !ok {
			t.Fatal("the watcher was dropped inside its buffer")
		}
	}
	if _, ok := <-slow; ok {
		t.Fatal("the watcher that fell behind was kept")
	}
}

// Closing ends the story-line watchers with the rest, and publishing after
// it does nothing.
func TestClosingEndsStoryLinesWatchers(t *testing.T) {
	h := live.New()
	ch, stop := h.SubscribeLines("demo", "S-1")
	h.Close()
	if _, ok := <-ch; ok {
		t.Fatal("a story-line watcher was kept")
	}
	stop() // stopping after closing is harmless
	h.PublishLines("demo", "S-1", nil)
}

// Alarm watchers are not keyed by a workspace or an agent: every one of
// them hears every alarm raised or cleared, and a stopped one hears nothing
// more.
func TestAlarmsReachEveryAlarmWatcher(t *testing.T) {
	h := live.New()
	a, stopA := h.SubscribeAlarms()
	defer stopA()
	b, stopB := h.SubscribeAlarms()
	defer stopB()

	raised := live.Alarm{Kind: live.AlarmKindSilent, Actor: "prog", AgentID: "a1", Workspace: "demo", Story: "S-1"}
	h.PublishAlarm(raised)
	cleared := raised
	cleared.Cleared = true
	h.PublishAlarm(cleared)
	for _, ch := range []<-chan live.Alarm{a, b} {
		for _, want := range []live.Alarm{raised, cleared} {
			select {
			case got, ok := <-ch:
				if !ok || got != want {
					t.Fatalf("got %+v (open %v), want %+v", got, ok, want)
				}
			case <-time.After(time.Second):
				t.Fatal("no alarm arrived")
			}
		}
	}
	stopA()
	stopA() // stopping twice is harmless
	h.PublishAlarm(raised)
	if _, ok := <-a; ok {
		t.Fatal("a stopped watcher got an alarm")
	}
}

// Closing ends the alarm watchers with the rest, and publishing after it
// does nothing.
func TestClosingEndsAlarmWatchers(t *testing.T) {
	h := live.New()
	ch, stop := h.SubscribeAlarms()
	h.Close()
	if _, ok := <-ch; ok {
		t.Fatal("an alarm watcher was kept")
	}
	stop() // stopping after closing is harmless
	h.PublishAlarm(live.Alarm{Actor: "prog"})
}

// Notable watchers are not keyed by a workspace or a story: every one of
// them hears every notable event, and a stopped one hears nothing more.
func TestNotablesReachEveryNotableWatcher(t *testing.T) {
	h := live.New()
	a, stopA := h.SubscribeNotables()
	defer stopA()
	b, stopB := h.SubscribeNotables()
	defer stopB()

	reviewed := live.Notable{Workspace: "demo", Story: "S-1", StoryTitle: "Watched", Text: "moved to review", At: "2026-12-16T10:00:00Z", ID: "L-1"}
	merged := live.Notable{Workspace: "demo", Story: "S-1", StoryTitle: "Watched", Text: "merged into dev (b6ae87b)", At: "2026-12-16T10:01:00Z", ID: "L-2"}
	h.PublishNotable(reviewed)
	h.PublishNotable(merged)
	for _, ch := range []<-chan live.Notable{a, b} {
		for _, want := range []live.Notable{reviewed, merged} {
			select {
			case got, ok := <-ch:
				if !ok || got != want {
					t.Fatalf("got %+v (open %v), want %+v", got, ok, want)
				}
			case <-time.After(time.Second):
				t.Fatal("no notable arrived")
			}
		}
	}
	stopA()
	stopA() // stopping twice is harmless
	h.PublishNotable(reviewed)
	if _, ok := <-a; ok {
		t.Fatal("a stopped watcher got a notable")
	}
}

// A notable watcher that falls behind is dropped, and its channel closes,
// as the agents' and the alarms' are.
func TestAFallingBehindNotablesWatcherIsDropped(t *testing.T) {
	h := live.New()
	slow, stop := h.SubscribeNotables()
	defer stop()
	nt := live.Notable{Workspace: "demo", Story: "S-1", Text: "moved to review", At: "2026-12-16T10:00:00Z", ID: "L-1"}
	for range live.Buffer {
		h.PublishNotable(nt) // nobody reads: the buffer fills
	}
	h.PublishNotable(nt) // one past the buffer: dropped, the channel closes
	for range live.Buffer {
		if _, ok := <-slow; !ok {
			t.Fatal("the watcher was dropped inside its buffer")
		}
	}
	if _, ok := <-slow; ok {
		t.Fatal("the watcher that fell behind was kept")
	}
}

// Closing ends the notable watchers with the rest, and publishing after it
// does nothing.
func TestClosingEndsNotablesWatchers(t *testing.T) {
	h := live.New()
	ch, stop := h.SubscribeNotables()
	h.Close()
	if _, ok := <-ch; ok {
		t.Fatal("a notable watcher was kept")
	}
	stop() // stopping after closing is harmless
	h.PublishNotable(live.Notable{Workspace: "demo"})
}
