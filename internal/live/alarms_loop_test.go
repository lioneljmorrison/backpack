package live

import (
	"fmt"
	"slices"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The loop alarm counts, it does not wait: every rule below is proved by
// feeding the tracker lines and reading what it raised and cleared, with no
// clock. Workspaces, agents and stories are invented.

// stageLine is one of agent a1's stage lines at a stage on its given try.
func stageLine(stage string, try int, at string) board.WorkLine {
	return board.WorkLine{AgentID: "a1", Actor: "prog", Kind: "stage",
		Text: fmt.Sprintf("On %s, try %d", stage, try), Stage: stage, Try: try, At: at}
}

// failureLine is one of agent a1's failure lines with the given text.
func failureLine(text, at string) board.WorkLine {
	return board.WorkLine{AgentID: "a1", Actor: "prog", Kind: "failure", Text: text, At: at}
}

// loopSite is a tracker over invented stories S-1 and S-2, both in progress
// and in flight, recording what it raises and clears.
func loopSite(t *testing.T) (*Alarms, *alarmNotes) {
	t.Helper()
	n := &alarmNotes{progress: map[string]bool{"S-1": true, "S-2": true},
		flight: map[string]bool{"S-1": true, "S-2": true}}
	return NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, SilentAfter, summaries()), n
}

// wantCounts fails unless the tracker has raised and cleared the numbers of
// alarms recorded.
func wantCounts(t *testing.T, n *alarmNotes, raised, cleared int) {
	t.Helper()
	gotR, gotC := n.counts()
	if gotR != raised || gotC != cleared {
		t.Fatalf("raised %d and cleared %d, want %d and %d", gotR, gotC, raised, cleared)
	}
}

// A third try at one stage raises the loop alarm, and a fourth try does not
// raise a second one.
func TestAThirdTryAtOneStageRaisesALoopAlarm(t *testing.T) {
	a, n := loopSite(t)

	a.Lines("demo", "S-1", []board.WorkLine{
		stageLine("build", 1, "2026-12-15T10:00:00Z"),
		stageLine("build", 2, "2026-12-15T10:00:01Z"),
	})
	wantCounts(t, n, 0, 0)

	a.Lines("demo", "S-1", []board.WorkLine{
		stageLine("build", 3, "2026-12-15T10:00:02Z"),
	})
	wantCounts(t, n, 1, 0)
	want := Alarm{Kind: AlarmKindLoop, Actor: "prog", AgentID: "a1",
		Workspace: "demo", Story: "S-1",
		Since: "2026-12-15T10:00:02Z", Text: "try 3 at build"}
	if got := n.raised[0]; got != want {
		t.Fatalf("raised %+v, want %+v", got, want)
	}
	if got := a.List(); !slices.Equal(got, []Alarm{want}) {
		t.Fatalf("List answered %+v, want the alarm", got)
	}

	a.Lines("demo", "S-1", []board.WorkLine{
		stageLine("build", 4, "2026-12-15T10:00:03Z"),
	})
	wantCounts(t, n, 1, 0)
	if got := a.List(); len(got) != 1 {
		t.Fatalf("the agent raised twice for one loop alarm: %+v", got)
	}
}

// The same failure text three times in a row raises the loop alarm.
func TestTheSameFailureThreeTimesInARowRaisesALoopAlarm(t *testing.T) {
	a, n := loopSite(t)

	a.Lines("demo", "S-1", []board.WorkLine{
		failureLine("the build failed", "2026-12-15T10:00:00Z"),
		failureLine("the build failed", "2026-12-15T10:00:01Z"),
	})
	wantCounts(t, n, 0, 0)

	a.Lines("demo", "S-1", []board.WorkLine{
		failureLine("the build failed", "2026-12-15T10:00:02Z"),
	})
	wantCounts(t, n, 1, 0)
	want := Alarm{Kind: AlarmKindLoop, Actor: "prog", AgentID: "a1",
		Workspace: "demo", Story: "S-1",
		Since: "2026-12-15T10:00:02Z", Text: "same failure 3 times in a row"}
	if got := n.raised[0]; got != want {
		t.Fatalf("raised %+v, want %+v", got, want)
	}
}

// A different failure text starts the run again: two, then another, then two
// more is not three in a row.
func TestADifferentFailureTextStartsTheFailureRunAgain(t *testing.T) {
	a, n := loopSite(t)

	a.Lines("demo", "S-1", []board.WorkLine{
		failureLine("the build failed", "2026-12-15T10:00:00Z"),
		failureLine("the build failed", "2026-12-15T10:00:01Z"),
		failureLine("the tests failed", "2026-12-15T10:00:02Z"),
		failureLine("the build failed", "2026-12-15T10:00:03Z"),
		failureLine("the build failed", "2026-12-15T10:00:04Z"),
	})
	wantCounts(t, n, 0, 0)

	// The third in a row of the fresh run raises.
	a.Lines("demo", "S-1", []board.WorkLine{
		failureLine("the build failed", "2026-12-15T10:00:05Z"),
	})
	wantCounts(t, n, 1, 0)
}

// Lines that are not failures do not break the run: a retry interleaved with
// a step and a command is still the same failure repeated.
func TestANonFailureLineDoesNotBreakTheFailureRun(t *testing.T) {
	a, n := loopSite(t)

	step := board.WorkLine{AgentID: "a1", Actor: "prog", Kind: "step", Text: "Retrying", At: "2026-12-15T10:00:01Z"}
	command := board.WorkLine{AgentID: "a1", Actor: "prog", Kind: "command", Text: "$ make test", At: "2026-12-15T10:00:03Z"}
	a.Lines("demo", "S-1", []board.WorkLine{
		failureLine("the build failed", "2026-12-15T10:00:00Z"),
		step,
		failureLine("the build failed", "2026-12-15T10:00:02Z"),
		command,
		failureLine("the build failed", "2026-12-15T10:00:04Z"),
	})
	wantCounts(t, n, 1, 0)
}

// A stage change clears the raised loop alarm: the agent has moved on.
func TestAStageChangeClearsTheLoopAlarm(t *testing.T) {
	a, n := loopSite(t)

	a.Lines("demo", "S-1", []board.WorkLine{
		stageLine("build", 1, "2026-12-15T10:00:00Z"),
		stageLine("build", 2, "2026-12-15T10:00:01Z"),
		stageLine("build", 3, "2026-12-15T10:00:02Z"),
	})
	wantCounts(t, n, 1, 0)

	// A line at the same stage does not clear it.
	a.Lines("demo", "S-1", []board.WorkLine{
		stageLine("build", 4, "2026-12-15T10:00:03Z"),
	})
	wantCounts(t, n, 1, 0)

	// A stage line at another stage clears the alarm.
	a.Lines("demo", "S-1", []board.WorkLine{
		stageLine("review", 1, "2026-12-15T10:00:04Z"),
	})
	wantCounts(t, n, 1, 1)
	cleared := n.cleared[0]
	if cleared.Kind != AlarmKindLoop || cleared.AgentID != "a1" || !cleared.Cleared {
		t.Fatalf("the clear says %+v", cleared)
	}
	if len(a.List()) != 0 {
		t.Fatal("the cleared alarm is still listed")
	}
}

// A new stage starts its count again: the tries of the fresh stage count
// from one, and a third try there raises once more.
func TestANewStageStartsItsCountAgain(t *testing.T) {
	a, n := loopSite(t)

	a.Lines("demo", "S-1", []board.WorkLine{
		stageLine("build", 1, "2026-12-15T10:00:00Z"),
		stageLine("build", 2, "2026-12-15T10:00:01Z"),
		stageLine("build", 3, "2026-12-15T10:00:02Z"),
		stageLine("review", 1, "2026-12-15T10:00:03Z"),
		stageLine("review", 2, "2026-12-15T10:00:04Z"),
	})
	wantCounts(t, n, 1, 1) // the build alarm raised and the stage change cleared it

	a.Lines("demo", "S-1", []board.WorkLine{
		stageLine("review", 3, "2026-12-15T10:00:05Z"),
	})
	wantCounts(t, n, 2, 1)
	if got := n.raised[1]; got.Text != "try 3 at review" || got.Since != "2026-12-15T10:00:05Z" {
		t.Fatalf("the fresh alarm says %+v", got)
	}
}

// Two agents on one story are counted apart: one's tries and failures never
// add to the other's, even on the same stage with the same failure text.
func TestTwoAgentsOnOneStoryAreCountedApart(t *testing.T) {
	a, n := loopSite(t)

	post := func(agent string, lines ...board.WorkLine) {
		for i := range lines {
			lines[i].AgentID = agent
		}
		a.Lines("demo", "S-1", lines)
	}
	other := func(kind, text, stage string, try int, at string) board.WorkLine {
		return board.WorkLine{AgentID: "a2", Actor: "prog", Kind: kind, Text: text, Stage: stage, Try: try, At: at}
	}

	// Two tries each: nothing raises.
	post("a1", stageLine("build", 1, "2026-12-15T10:00:00Z"))
	post("a2", other("stage", "On build, try 1", "build", 1, "2026-12-15T10:00:00Z"))
	post("a1", stageLine("build", 2, "2026-12-15T10:00:01Z"))
	wantCounts(t, n, 0, 0)

	// a1's third try raises its own; a2's failures alone reach the run.
	post("a1", stageLine("build", 3, "2026-12-15T10:00:02Z"))
	wantCounts(t, n, 1, 0)
	post("a2", other("failure", "the build failed", "", 0, "2026-12-15T10:00:03Z"))
	post("a1", failureLine("the build failed", "2026-12-15T10:00:04Z"))
	post("a2", other("failure", "the build failed", "", 0, "2026-12-15T10:00:05Z"))
	post("a1", failureLine("the build failed", "2026-12-15T10:00:06Z"))
	wantCounts(t, n, 1, 0) // a1 has two failures, a2 has two: neither is three
	post("a2", other("failure", "the build failed", "", 0, "2026-12-15T10:00:07Z"))
	wantCounts(t, n, 2, 0)

	got := a.List()
	if len(got) != 2 || got[0].AgentID != "a1" || got[1].AgentID != "a2" {
		t.Fatalf("List answered %+v", got)
	}
}

// The loop alarm stands while the story is in flight — in progress or in
// review — and clears when it leaves both.
func TestALoopAlarmClearsWhenTheStoryLeavesInProgressAndReview(t *testing.T) {
	a, n := loopSite(t)

	a.Lines("demo", "S-1", []board.WorkLine{
		stageLine("build", 1, "2026-12-15T10:00:00Z"),
		stageLine("build", 2, "2026-12-15T10:00:01Z"),
		stageLine("build", 3, "2026-12-15T10:00:02Z"),
	})
	wantCounts(t, n, 1, 0)

	// A change while the story is still in flight leaves the alarm standing.
	a.Changed(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"})
	wantCounts(t, n, 1, 0)

	// The story leaves in progress and in review: the alarm clears itself.
	n.mu.Lock()
	delete(n.flight, "S-1")
	n.mu.Unlock()
	a.Changed(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"})
	wantCounts(t, n, 1, 1)
	if len(a.List()) != 0 {
		t.Fatal("the cleared alarm is still listed")
	}
}

// An agent's lines on another story clear its raised loop alarm and start
// the counts again on the new story.
func TestALineOnAnotherStoryClearsTheLoopAlarm(t *testing.T) {
	a, n := loopSite(t)

	a.Lines("demo", "S-1", []board.WorkLine{
		stageLine("build", 1, "2026-12-15T10:00:00Z"),
		stageLine("build", 2, "2026-12-15T10:00:01Z"),
		stageLine("build", 3, "2026-12-15T10:00:02Z"),
	})
	wantCounts(t, n, 1, 0)

	// The agent moves to another story: the alarm raised on the first does
	// not travel, and the new story's count starts from one.
	a.Lines("demo", "S-2", []board.WorkLine{
		stageLine("build", 1, "2026-12-15T10:00:03Z"),
	})
	wantCounts(t, n, 1, 1)
	if cleared := n.cleared[0]; cleared.Story != "S-1" || !cleared.Cleared {
		t.Fatalf("the clear says %+v", cleared)
	}
	a.Lines("demo", "S-2", []board.WorkLine{
		stageLine("build", 2, "2026-12-15T10:00:04Z"),
	})
	wantCounts(t, n, 1, 1)
	a.Lines("demo", "S-2", []board.WorkLine{
		stageLine("build", 3, "2026-12-15T10:00:05Z"),
	})
	wantCounts(t, n, 2, 1)
	if got := n.raised[1]; got.Story != "S-2" {
		t.Fatalf("the fresh alarm says %+v", got)
	}
}

// One agent never has two loop alarms: a failure run that reaches three
// while the try alarm stands raises nothing more.
func TestOneAgentNeverHasTwoLoopAlarms(t *testing.T) {
	a, n := loopSite(t)

	a.Lines("demo", "S-1", []board.WorkLine{
		stageLine("build", 3, "2026-12-15T10:00:00Z"),
	})
	wantCounts(t, n, 1, 0)

	a.Lines("demo", "S-1", []board.WorkLine{
		failureLine("the build failed", "2026-12-15T10:00:01Z"),
		failureLine("the build failed", "2026-12-15T10:00:02Z"),
		failureLine("the build failed", "2026-12-15T10:00:03Z"),
	})
	wantCounts(t, n, 1, 0)
	if got := a.List(); len(got) != 1 {
		t.Fatalf("the agent raised twice for one loop alarm: %+v", got)
	}
}

// Nothing loops once the server is shutting down: the lines kept after Close
// raise nothing.
func TestNothingLoopsOnceTheServerIsShuttingDown(t *testing.T) {
	a, n := loopSite(t)
	a.Lines("demo", "S-1", []board.WorkLine{
		stageLine("build", 1, "2026-12-15T10:00:00Z"),
		stageLine("build", 2, "2026-12-15T10:00:01Z"),
	})
	a.Close()
	a.Lines("demo", "S-1", []board.WorkLine{
		stageLine("build", 3, "2026-12-15T10:00:02Z"),
		failureLine("the build failed", "2026-12-15T10:00:03Z"),
		failureLine("the build failed", "2026-12-15T10:00:04Z"),
		failureLine("the build failed", "2026-12-15T10:00:05Z"),
	})
	wantCounts(t, n, 0, 0)
}
