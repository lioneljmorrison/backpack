package live

import (
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// alarmNotes records what the tracker raises and clears, and answers which
// invented stories are in progress. Workspaces, agents and stories are
// invented.
type alarmNotes struct {
	mu       sync.Mutex
	raised   []Alarm
	cleared  []Alarm
	progress map[string]bool
	flight   map[string]bool
}

func (n *alarmNotes) inProgress(ws, id string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.progress[id]
}

func (n *alarmNotes) inFlight(ws, id string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.flight[id]
}

func (n *alarmNotes) raise(a Alarm) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.raised = append(n.raised, a)
}

func (n *alarmNotes) clear(a Alarm) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.cleared = append(n.cleared, a)
}

func (n *alarmNotes) setProgress(id string, ok bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.progress[id] = ok
}

func (n *alarmNotes) counts() (raised, cleared int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.raised), len(n.cleared)
}

// wantAlarms fails unless the tracker has raised and cleared the numbers of
// alarms recorded, after the bubble's goroutines have had their turn.
func wantAlarms(t *testing.T, n *alarmNotes, raised, cleared int) {
	t.Helper()
	synctest.Wait()
	gotR, gotC := n.counts()
	if gotR != raised || gotC != cleared {
		t.Fatalf("raised %d and cleared %d, want %d and %d", gotR, gotC, raised, cleared)
	}
}

// workLine is one kept line of agent a1's at a time, as the board hands the
// trackers: the program and the time already added.
func workLine(agent, at string) board.WorkLine {
	return board.WorkLine{AgentID: agent, Actor: "prog", Kind: "step", Text: "Working", At: at}
}

func TestAnAgentSilentOnAnInProgressStoryAlarmsAfterTwoMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, SilentAfter, summaries())
		a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:00:00Z")})

		time.Sleep(SilentAfter - time.Nanosecond)
		wantAlarms(t, n, 0, 0)
		time.Sleep(time.Nanosecond)
		wantAlarms(t, n, 1, 0)

		want := Alarm{
			Kind: AlarmKindSilent, Actor: "prog", AgentID: "a1",
			Workspace: "demo", Story: "S-1",
			Since: "2026-12-15T10:00:00Z",
			Text:  "The a1 has gone quiet while working on S-1: nothing for over 2 minutes. Nothing for you to do unless it lasts.",
		}
		if got := n.raised[0]; got != want {
			t.Fatalf("raised %+v, want %+v", got, want)
		}
		if got := a.List(); !slices.Equal(got, []Alarm{want}) {
			t.Fatalf("List answered %+v, want the alarm", got)
		}
		// Once raised, the alarm stays until a line or the story moves.
		time.Sleep(time.Hour)
		wantAlarms(t, n, 1, 0)
	})
}

func TestAFreshLineResetsTheSilence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, SilentAfter, summaries())
		a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:00:00Z")})
		time.Sleep(119 * time.Second)
		a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:01:59Z")}) // reset
		time.Sleep(119 * time.Second)
		wantAlarms(t, n, 0, 0)
		time.Sleep(time.Second) // the fresh two minutes, from the fresh line
		wantAlarms(t, n, 1, 0)
		if n.raised[0].Since != "2026-12-15T10:01:59Z" {
			t.Fatalf("the alarm's since is %q, want the last line's time", n.raised[0].Since)
		}
	})
}

func TestALineClearsARaisedAlarmAndRearsTheTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, SilentAfter, summaries())
		a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:00:00Z")})
		time.Sleep(SilentAfter)
		wantAlarms(t, n, 1, 0)
		if len(a.List()) != 1 {
			t.Fatal("the raised alarm is not listed")
		}

		a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:02:00Z")})
		wantAlarms(t, n, 1, 1)
		cleared := n.cleared[0]
		if cleared.AgentID != "a1" || !cleared.Cleared {
			t.Fatalf("the clear says %+v", cleared)
		}
		if len(a.List()) != 0 {
			t.Fatal("the cleared alarm is still listed")
		}

		// The fresh timer speaks again after its own two minutes.
		time.Sleep(SilentAfter)
		wantAlarms(t, n, 2, 1)
	})
}

func TestAMovedStoryClearsTheAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, SilentAfter, summaries())
		a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:00:00Z")})
		time.Sleep(SilentAfter)
		wantAlarms(t, n, 1, 0)

		// A change to another story, or of another kind, leaves it be.
		a.Changed(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-2"})
		a.Changed(board.Change{Workspace: "demo", Kind: board.KindIdea, ID: "I-1"})
		a.Changed(board.Change{Workspace: "other", Kind: board.KindStory, ID: "S-1"})
		wantAlarms(t, n, 1, 0)

		// The story leaves in progress: the alarm clears itself.
		n.setProgress("S-1", false)
		a.Changed(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"})
		wantAlarms(t, n, 1, 1)
		if len(a.List()) != 0 {
			t.Fatal("the cleared alarm is still listed")
		}
	})
}

func TestAnAgentWithNoStoryNeverAlarms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": false}}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, SilentAfter, summaries())

		// An agent that has never sent a line: no timer, no alarm.
		time.Sleep(time.Hour)
		wantAlarms(t, n, 0, 0)

		// A line whose story is not in progress: the timer fires and finds
		// nothing to alarm about.
		a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:00:00Z")})
		time.Sleep(SilentAfter)
		wantAlarms(t, n, 0, 0)
		if len(a.List()) != 0 {
			t.Fatal("an alarm is listed for a story not in progress")
		}
	})
}

func TestOneAgentNeverHasTwoAlarmsAndTwoAgentsHaveTheirOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true, "S-2": true}}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, SilentAfter, summaries())

		// One batch, two agents: each has its own timer and its own alarm.
		a.Lines("demo", "S-1", []board.WorkLine{
			workLine("a1", "2026-12-15T10:00:00Z"),
			workLine("a2", "2026-12-15T10:00:00Z"),
			workLine("a1", "2026-12-15T10:00:00Z"), // the batch names a1 twice
		})
		time.Sleep(SilentAfter)
		wantAlarms(t, n, 2, 0)
		if got := a.List(); len(got) != 2 || got[0].AgentID != "a1" || got[1].AgentID != "a2" {
			t.Fatalf("List answered %+v", got)
		}

		// A line of another story for a1 clears its alarm and rears a fresh
		// one on the new story; a2's alarm is untouched.
		a.Lines("demo", "S-2", []board.WorkLine{workLine("a1", "2026-12-15T10:02:00Z")})
		wantAlarms(t, n, 2, 1)
		if got := a.List(); len(got) != 1 || got[0].AgentID != "a2" {
			t.Fatalf("List answered %+v after a1 moved on", got)
		}
		time.Sleep(SilentAfter)
		wantAlarms(t, n, 3, 1)
		if got := a.List(); len(got) != 2 {
			t.Fatalf("an agent raised twice for one alarm: %+v", got)
		}
	})
}

func TestATimerThatIsNoLongerCurrentNeverAlarms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, SilentAfter, summaries())
		k := alarmKey{"prog", "a1"}
		a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:00:00Z")})
		old := a.timers[k]

		// A fresh line rears a new timer as the old one fires: the late
		// callback finds the timer gone, and the fresh one is not current
		// until its own two minutes are up.
		a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:00:01Z")})
		a.fire(k, old)
		wantAlarms(t, n, 0, 0)

		// The current one alarms.
		a.fire(k, a.timers[k])
		wantAlarms(t, n, 1, 0)
	})
}

func TestNothingAlarmsOnceTheServerIsShuttingDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, SilentAfter, summaries())
		a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:00:00Z")})
		a.Close()
		time.Sleep(time.Hour)
		wantAlarms(t, n, 0, 0)
		a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T11:00:00Z")})
		time.Sleep(time.Hour)
		wantAlarms(t, n, 0, 0)
	})
}
