package live

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The overrun tests give the silence timer a hundred hours, so only the
// overrun alarm can rise under them: the stage's own clock is the one being
// tested.

// overrunAfter is the silence duration the overrun tests give: long enough
// that no line's silence can rise under them.
const overrunAfter = 100 * time.Hour

// summaries answers the given summaries' stage times, newest first, as the
// board reads them; the window is the board's, not the answer's.
func summaries(ms ...map[string]time.Duration) func(ws string) ([]map[string]time.Duration, error) {
	return func(ws string) ([]map[string]time.Duration, error) { return ms, nil }
}

// unreadableHistory is a history read that fails: a read that fails is no
// history, and no history means no alarm.
func unreadableHistory(ws string) ([]map[string]time.Duration, error) {
	return nil, errors.New("the board is down")
}

func TestAStageRunningPastThreeTimesItsMedianAlarms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		ten := map[string]time.Duration{"build": 10 * time.Minute}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, overrunAfter, summaries(ten, ten, ten, ten, ten))
		a.Lines("demo", "S-1", []board.WorkLine{stageLine("build", 1, "2026-12-15T10:00:00Z")})
		synctest.Wait() // the history read has armed the stage's timer

		time.Sleep(30*time.Minute - time.Nanosecond)
		wantAlarms(t, n, 0, 0)
		time.Sleep(time.Nanosecond)
		wantAlarms(t, n, 1, 0)

		want := Alarm{
			Kind: AlarmKindOverrun, Actor: "prog", AgentID: "a1",
			Workspace: "demo", Story: "S-1",
			Since: "2026-12-15T10:00:00Z", Text: "build running more than 3 times its usual length",
		}
		if got := n.raised[0]; got != want {
			t.Fatalf("raised %+v, want %+v", got, want)
		}
		if got := a.List(); !slices.Equal(got, []Alarm{want}) {
			t.Fatalf("List answered %+v, want the alarm", got)
		}
		// Once raised, the alarm stays until the stage changes or the story moves.
		time.Sleep(time.Hour)
		wantAlarms(t, n, 1, 0)
	})
}

func TestOverrunLimit(t *testing.T) {
	ten := map[string]time.Duration{"build": 10 * time.Minute}
	twenty := map[string]time.Duration{"build": 20 * time.Minute}
	testsOnly := map[string]time.Duration{"tests": time.Minute}
	none := map[string]time.Duration{}
	for _, c := range []struct {
		name      string
		summaries []map[string]time.Duration
		stage     string
		want      time.Duration
		ok        bool
	}{
		{"an odd count takes the middle", []map[string]time.Duration{ten, twenty, ten, twenty, ten}, "build", 30 * time.Minute, true},
		{"an even count takes the mean of the two middles", []map[string]time.Duration{ten, ten, twenty, twenty, testsOnly}, "build", 45 * time.Minute, true},
		{"a summary without stage times is skipped", []map[string]time.Duration{none, ten, ten, ten, ten, ten}, "build", 30 * time.Minute, true},
		{"four summaries are under the floor of five", []map[string]time.Duration{ten, ten, ten, ten}, "build", 0, false},
		{"four summaries with stage times and one without are under the floor", []map[string]time.Duration{ten, ten, ten, ten, none}, "build", 0, false},
		{"a stage with no history of its own has no median", []map[string]time.Duration{testsOnly, testsOnly, testsOnly, testsOnly, testsOnly}, "build", 0, false},
		{"no history at all means no alarm", nil, "build", 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := overrunLimit(c.summaries, c.stage)
			if ok != c.ok || got != c.want {
				t.Fatalf("overrunLimit answered %v, %t; want %v, %t", got, ok, c.want, c.ok)
			}
		})
	}
}

func TestNoHistoryMeansNoOverrunAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, overrunAfter, summaries())
		a.Lines("demo", "S-1", []board.WorkLine{stageLine("build", 1, "2026-12-15T10:00:00Z")})
		synctest.Wait()
		time.Sleep(time.Hour)
		wantAlarms(t, n, 0, 0)
		if len(a.List()) != 0 {
			t.Fatal("an alarm is listed for a stage with no history")
		}
	})
}

func TestAHistoryReadThatFailsAlarmsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, overrunAfter, unreadableHistory)
		a.Lines("demo", "S-1", []board.WorkLine{stageLine("build", 1, "2026-12-15T10:00:00Z")})
		synctest.Wait()
		time.Sleep(time.Hour)
		wantAlarms(t, n, 0, 0)
	})
}

func TestFourSummariesRaiseNoOverrunAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		ten := map[string]time.Duration{"build": 10 * time.Minute}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, overrunAfter, summaries(ten, ten, ten, ten))
		a.Lines("demo", "S-1", []board.WorkLine{stageLine("build", 1, "2026-12-15T10:00:00Z")})
		synctest.Wait()
		// Under the floor of five summaries, the stage runs unarmed however
		// long it runs.
		time.Sleep(2 * time.Hour)
		wantAlarms(t, n, 0, 0)
	})
}

func TestASummaryWithoutStageTimesIsSkipped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		ten := map[string]time.Duration{"build": 10 * time.Minute}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, overrunAfter,
			summaries(map[string]time.Duration{}, ten, ten, ten, ten))
		a.Lines("demo", "S-1", []board.WorkLine{stageLine("build", 1, "2026-12-15T10:00:00Z")})
		synctest.Wait()
		// Five summaries, but one carries no stage times: four count, and the
		// floor of five is not met.
		time.Sleep(2 * time.Hour)
		wantAlarms(t, n, 0, 0)
	})
}

func TestAStageChangeClearsTheOverrunAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		ten := map[string]time.Duration{"build": 10 * time.Minute}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, overrunAfter, summaries(ten, ten, ten, ten, ten))
		a.Lines("demo", "S-1", []board.WorkLine{stageLine("build", 1, "2026-12-15T10:00:00Z")})
		synctest.Wait()
		time.Sleep(30 * time.Minute)
		wantAlarms(t, n, 1, 0)

		// The stage changes: the alarm clears, and the fresh stage — with no
		// history of its own — starts unarmed.
		a.Lines("demo", "S-1", []board.WorkLine{stageLine("tests", 1, "2026-12-15T10:30:00Z")})
		wantAlarms(t, n, 1, 1)
		cleared := n.cleared[0]
		if cleared.Kind != AlarmKindOverrun || cleared.AgentID != "a1" || !cleared.Cleared {
			t.Fatalf("the clear says %+v", cleared)
		}
		if len(a.List()) != 0 {
			t.Fatal("the cleared alarm is still listed")
		}
		time.Sleep(2 * time.Hour)
		wantAlarms(t, n, 1, 1)
	})
}

func TestAStoryMovingOnClearsTheOverrunAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		ten := map[string]time.Duration{"build": 10 * time.Minute}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, overrunAfter, summaries(ten, ten, ten, ten, ten))
		a.Lines("demo", "S-1", []board.WorkLine{stageLine("build", 1, "2026-12-15T10:00:00Z")})
		synctest.Wait()
		time.Sleep(30 * time.Minute)
		wantAlarms(t, n, 1, 0)

		// The story leaves in progress: a story that has moved on is no
		// longer running a stage, and the alarm clears itself.
		n.setProgress("S-1", false)
		a.Changed(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"})
		wantAlarms(t, n, 1, 1)
		if len(a.List()) != 0 {
			t.Fatal("the cleared alarm is still listed")
		}
	})
}

func TestALineWithinTheStageLeavesTheClockRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		ten := map[string]time.Duration{"build": 10 * time.Minute}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, overrunAfter, summaries(ten, ten, ten, ten, ten))
		a.Lines("demo", "S-1", []board.WorkLine{stageLine("build", 1, "2026-12-15T10:00:00Z")})
		synctest.Wait()
		time.Sleep(20 * time.Minute)
		// A retry of the same stage does not restart its clock, and a line
		// within the stage does not reset it.
		a.Lines("demo", "S-1", []board.WorkLine{stageLine("build", 2, "2026-12-15T10:20:00Z")})
		time.Sleep(10*time.Minute - time.Nanosecond)
		wantAlarms(t, n, 0, 0)
		time.Sleep(time.Nanosecond)
		wantAlarms(t, n, 1, 0)
		if n.raised[0].Since != "2026-12-15T10:00:00Z" {
			t.Fatalf("the alarm's since is %q, want the stage's first line's time", n.raised[0].Since)
		}
	})
}

func TestAnOverrunOnAStoryThatMovedOnNeverRaises(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{progress: map[string]bool{"S-1": true}}
		ten := map[string]time.Duration{"build": 10 * time.Minute}
		a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, overrunAfter, summaries(ten, ten, ten, ten, ten))
		a.Lines("demo", "S-1", []board.WorkLine{stageLine("build", 1, "2026-12-15T10:00:00Z")})
		synctest.Wait()
		n.setProgress("S-1", false)
		time.Sleep(30 * time.Minute)
		wantAlarms(t, n, 0, 0)
		if len(a.List()) != 0 {
			t.Fatal("an alarm is listed for a story that has moved on")
		}
	})
}
