package live

import (
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The idle tests give the tracker its five minutes on the fake clock, so the
// alarm rises exactly when the condition has held for five minutes. The
// test's sleep and the tracker's timer can end at the same fake moment, and
// which of the two runs first is the scheduler's, not the test's: after
// every sleep the test waits for the bubble to settle (synctest.Wait) before
// reading the notes, so a fire that was due has run and one that is not due
// has not.

// idleNotes records what the tracker raises and clears.
type idleNotes struct {
	mu      sync.Mutex
	raised  []Alarm
	cleared []Alarm
}

func (n *idleNotes) raise(a Alarm) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.raised = append(n.raised, a)
}

func (n *idleNotes) clear(a Alarm) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.cleared = append(n.cleared, a)
}

func (n *idleNotes) counts() (raised, cleared int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.raised), len(n.cleared)
}

// idleReads answers the board reads the tracker is given: a program's
// sources, the agents' heartbeats and whether some workspace has a story
// waiting to be built. A test changes the state between events.
type idleReads struct {
	mu         sync.Mutex
	sources    []board.ProgramSources
	heartbeats []board.Heartbeat
	waiting    bool
}

func (r *idleReads) sourcesFn() func() ([]board.ProgramSources, error) {
	return func() ([]board.ProgramSources, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return slices.Clone(r.sources), nil
	}
}

func (r *idleReads) heartbeatsFn() func() []board.Heartbeat {
	return func() []board.Heartbeat {
		r.mu.Lock()
		defer r.mu.Unlock()
		return slices.Clone(r.heartbeats)
	}
}

func (r *idleReads) waitingFn() func() bool {
	return func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.waiting
	}
}

func (r *idleReads) setHeartbeats(hs ...board.Heartbeat) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.heartbeats = hs
}

func (r *idleReads) setWaiting(ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.waiting = ok
}

func (r *idleReads) setSources(ss ...board.ProgramSources) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sources = ss
}

// freeSource is one open, free source of "prog" watched by agents.
func freeSource(name string, agents ...string) board.Source {
	return board.Source{Name: name, State: "open", Free: true, Agents: agents}
}

func wantIdleCounts(t *testing.T, n *idleNotes, raised, cleared int) {
	t.Helper()
	gotR, gotC := n.counts()
	if gotR != raised || gotC != cleared {
		t.Fatalf("raised %d, cleared %d; want %d, %d", gotR, gotC, raised, cleared)
	}
}

func TestAFreeSourceLeftIdleWhileWorkWaitsAlarmsAfterFiveMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &idleNotes{}
		r := &idleReads{
			sources: []board.ProgramSources{{Actor: "prog", Sources: []board.Source{freeSource("claude", "a1")}}},
			waiting: true,
		}
		i := NewIdle(r.sourcesFn(), r.heartbeatsFn(), r.waitingFn(), n.raise, n.clear, IdleAfter)
		i.Start() // start-up evaluation: the heartbeats are empty, so a1 holds nothing yet

		time.Sleep(5*time.Minute - time.Nanosecond)
		synctest.Wait()
		wantIdleCounts(t, n, 0, 0)
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		wantIdleCounts(t, n, 1, 0)

		al := n.raised[0]
		if al.Kind != AlarmKindIdle || al.Actor != "prog" || al.Source != "claude" {
			t.Fatalf("raised %+v, want the idle alarm of prog's claude", al)
		}
		if al.AgentID != "" || al.Workspace != "" || al.Story != "" || al.Since == "" || al.Text == "" {
			t.Fatalf("raised %+v, want no agent, workspace or story, and a since and text", al)
		}
		// Once raised, the alarm stands until the condition breaks.
		time.Sleep(time.Hour)
		wantIdleCounts(t, n, 1, 0)
		if got := i.List(); !slices.Equal(got, []Alarm{al}) {
			t.Fatalf("List answered %+v, want the alarm", got)
		}
	})
}

func TestIdleAlarmClearsWhenAnAgentTakesAStory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &idleNotes{}
		r := &idleReads{
			sources: []board.ProgramSources{{Actor: "prog", Sources: []board.Source{freeSource("claude", "a1")}}},
			waiting: true,
		}
		i := NewIdle(r.sourcesFn(), r.heartbeatsFn(), r.waitingFn(), n.raise, n.clear, IdleAfter)
		i.Start()
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		wantIdleCounts(t, n, 1, 0)

		// The agent takes a story: its heartbeat names it, and the kept
		// batch tells the tracker.
		r.setHeartbeats(board.Heartbeat{Actor: "prog", AgentID: "a1", Workspace: "demo", Story: "S-1"})
		i.Lines()
		wantIdleCounts(t, n, 1, 1)
		if al := n.cleared[0]; al.Kind != AlarmKindIdle || !al.Cleared || al.Source != "claude" {
			t.Fatalf("cleared %+v, want the idle alarm cleared", al)
		}
		if got := i.List(); len(got) != 0 {
			t.Fatalf("List answered %+v, want none", got)
		}
	})
}

func TestTheTimerStopsWhenAnAgentTakesAStoryBeforeTheFiveMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &idleNotes{}
		r := &idleReads{
			sources: []board.ProgramSources{{Actor: "prog", Sources: []board.Source{freeSource("claude", "a1")}}},
			waiting: true,
		}
		i := NewIdle(r.sourcesFn(), r.heartbeatsFn(), r.waitingFn(), n.raise, n.clear, IdleAfter)
		i.Start()
		time.Sleep(4 * time.Minute)
		r.setHeartbeats(board.Heartbeat{Actor: "prog", AgentID: "a1", Workspace: "demo", Story: "S-1"})
		i.Lines()

		time.Sleep(10 * time.Minute)
		synctest.Wait()
		wantIdleCounts(t, n, 0, 0)
	})
}

func TestAClosedSourceIsIgnored(t *testing.T) {
	tests := []struct {
		name   string
		source board.Source
	}{
		{"closed", board.Source{Name: "claude", State: "closed", Free: true, Agents: []string{"a1"}}},
		{"standby", board.Source{Name: "claude", State: "standby", Free: true, Agents: []string{"a1"}}},
		{"open but not free", board.Source{Name: "claude", State: "open", Free: false, Agents: []string{"a1"}}},
		{"paused", board.Source{Name: "claude", State: "open", Free: true, Paused: true, Agents: []string{"a1"}}},
	}
	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n := &idleNotes{}
				r := &idleReads{
					sources: []board.ProgramSources{{Actor: "prog", Sources: []board.Source{c.source}}},
					waiting: true,
				}
				i := NewIdle(r.sourcesFn(), r.heartbeatsFn(), r.waitingFn(), n.raise, n.clear, IdleAfter)
				i.Start()
				time.Sleep(10 * time.Minute)
				synctest.Wait()
				wantIdleCounts(t, n, 0, 0)
				if got := i.List(); len(got) != 0 {
					t.Fatalf("List answered %+v, want none", got)
				}
			})
		})
	}
}

func TestNoWaitingWorkMeansNoAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &idleNotes{}
		r := &idleReads{
			sources: []board.ProgramSources{{Actor: "prog", Sources: []board.Source{freeSource("claude", "a1")}}},
		}
		i := NewIdle(r.sourcesFn(), r.heartbeatsFn(), r.waitingFn(), n.raise, n.clear, IdleAfter)
		i.Start()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		wantIdleCounts(t, n, 0, 0)

		// A story becomes waiting: its change re-evaluates and arms the
		// timer, which raises after the five minutes.
		r.setWaiting(true)
		i.Changed(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"})
		time.Sleep(5*time.Minute - time.Nanosecond)
		synctest.Wait()
		wantIdleCounts(t, n, 0, 0)
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		wantIdleCounts(t, n, 1, 0)
	})
}

func TestTwoIdleSourcesOfOneProgramAlarmSeparately(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &idleNotes{}
		r := &idleReads{
			sources: []board.ProgramSources{{Actor: "prog", Sources: []board.Source{
				freeSource("claude", "a1"), freeSource("codex", "a2"),
			}}},
			waiting: true,
		}
		i := NewIdle(r.sourcesFn(), r.heartbeatsFn(), r.waitingFn(), n.raise, n.clear, IdleAfter)
		i.Start()
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		wantIdleCounts(t, n, 2, 0)

		// a2 takes a story: only codex's alarm clears; claude's stands.
		r.setHeartbeats(board.Heartbeat{Actor: "prog", AgentID: "a2", Workspace: "demo", Story: "S-2"})
		i.Lines()
		wantIdleCounts(t, n, 2, 1)
		if n.cleared[0].Source != "codex" {
			t.Fatalf("cleared %+v, want codex's alarm", n.cleared[0])
		}
		got := i.List()
		if len(got) != 1 || got[0].Source != "claude" {
			t.Fatalf("List answered %+v, want claude's alarm alone", got)
		}
	})
}

func TestARemovedSourceClearsItsAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &idleNotes{}
		r := &idleReads{
			sources: []board.ProgramSources{{Actor: "prog", Sources: []board.Source{freeSource("claude", "a1")}}},
			waiting: true,
		}
		i := NewIdle(r.sourcesFn(), r.heartbeatsFn(), r.waitingFn(), n.raise, n.clear, IdleAfter)
		i.Start()
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		wantIdleCounts(t, n, 1, 0)

		// The program's next readings leave the source out.
		r.setSources()
		i.Sources()
		wantIdleCounts(t, n, 1, 1)
		if got := i.List(); len(got) != 0 {
			t.Fatalf("List answered %+v, want none", got)
		}
	})
}
