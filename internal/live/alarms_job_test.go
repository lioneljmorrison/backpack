package live

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Everything here is invented: the agents, the stories and the lines.

// endLine is one line that ends agent's job.
func endLine(agent, kind, at string) board.WorkLine {
	l := workLine(agent, at)
	l.Kind = kind
	return l
}

func silentNotes() (*alarmNotes, *Alarms) {
	n := &alarmNotes{progress: map[string]bool{"S-1": true}}
	return n, NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, SilentAfter, summaries())
}

// An agent whose job has ended is free, not silent: no alarm, however long it
// says nothing. A later line that is not an end starts the two minutes again,
// and another agent's end stops nobody else's.
func TestAnEndedJobNeverAlarms(t *testing.T) {
	for _, kind := range []string{"result", "failure"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, a := silentNotes()
				a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:00:00Z"), workLine("a2", "2026-12-15T10:00:00Z")})
				a.Lines("demo", "S-1", []board.WorkLine{endLine("a1", kind, "2026-12-15T10:00:01Z")})
				time.Sleep(time.Hour)
				wantAlarms(t, n, 1, 0)
				if n.raised[0].AgentID != "a2" {
					t.Fatalf("the alarm is %+v, want a2's: it sent no end", n.raised[0])
				}
				a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T11:00:00Z")})
				time.Sleep(SilentAfter)
				wantAlarms(t, n, 2, 0)
			})
		})
	}
}

// The last line of a batch decides: a batch that ends a job and starts the
// next leaves the agent working, and one that ends it leaves it free.
func TestTheLastLineOfABatchDecidesWhetherTheJobHasEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, a := silentNotes()
		a.Lines("demo", "S-1", []board.WorkLine{
			workLine("a1", "2026-12-15T10:00:00Z"), endLine("a1", "result", "2026-12-15T10:00:00Z")})
		time.Sleep(time.Hour)
		wantAlarms(t, n, 0, 0)
		a.Lines("demo", "S-1", []board.WorkLine{
			endLine("a1", "result", "2026-12-15T11:00:00Z"), workLine("a1", "2026-12-15T11:00:00Z")})
		time.Sleep(SilentAfter)
		wantAlarms(t, n, 1, 0)
	})
}

// An alarm already raised clears when the end arrives, and none follows.
func TestAnEndClearsARaisedAlarm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, a := silentNotes()
		a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:00:00Z")})
		time.Sleep(SilentAfter)
		wantAlarms(t, n, 1, 0)
		a.Lines("demo", "S-1", []board.WorkLine{endLine("a1", "result", "2026-12-15T10:02:00Z")})
		time.Sleep(time.Hour)
		wantAlarms(t, n, 1, 1)
		if len(a.List()) != 0 {
			t.Fatalf("an alarm stands on a finished agent: %+v", a.List())
		}
	})
}

// An end that arrives while the timer is reading the board still wins: no
// alarm is raised on an agent that has finished.
func TestAnEndArrivingAsTheTimerFiresRaisesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &alarmNotes{}
		var a *Alarms
		inProgress := func(ws, id string) bool {
			a.Lines("demo", "S-1", []board.WorkLine{endLine("a1", "result", "2026-12-15T10:02:00Z")})
			return true
		}
		a = NewAlarms(inProgress, n.inFlight, n.raise, n.clear, SilentAfter, summaries())
		a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:00:00Z")})
		time.Sleep(time.Hour)
		wantAlarms(t, n, 0, 0)
	})
}

// The stage's clock does not alarm on a finished agent: a raised overrun
// alarm clears at the end, and none is raised while the job has ended.
func TestAnEndedJobNeverOverruns(t *testing.T) {
	ten := map[string]time.Duration{"plan": 10 * time.Minute}
	for _, c := range []struct {
		name            string
		endsAfter       time.Duration
		raised, cleared int
	}{
		{"ends before the limit", time.Minute, 0, 0},
		{"ends after the alarm", time.Hour, 1, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n := &alarmNotes{progress: map[string]bool{"S-1": true}}
				a := NewAlarms(n.inProgress, n.inFlight, n.raise, n.clear, overrunAfter, summaries(ten, ten, ten, ten, ten))
				a.Lines("demo", "S-1", []board.WorkLine{stageLine("plan", 1, "2026-12-15T10:00:00Z")})
				time.Sleep(c.endsAfter)
				a.Lines("demo", "S-1", []board.WorkLine{endLine("a1", "result", "2026-12-15T10:01:00Z")})
				time.Sleep(2 * time.Hour)
				wantAlarms(t, n, c.raised, c.cleared)
			})
		})
	}
}

// The alarm says who has gone quiet, and on what, by the names it is given.
func TestTheSilentAlarmNamesTheAgentAndTheJob(t *testing.T) {
	for _, c := range []struct{ name, job, want string }{
		{"Test Checker", "checking the tests",
			"The Test Checker has gone quiet while checking the tests: nothing for over 2 minutes. Nothing for you to do unless it lasts."},
		{"The Floor", "",
			"The Floor has gone quiet while working on S-1: nothing for over 2 minutes. Nothing for you to do unless it lasts."},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, a := silentNotes()
				a.Describe(func(actor, agent string) (string, string) { return c.name, c.job })
				a.Lines("demo", "S-1", []board.WorkLine{workLine("a1", "2026-12-15T10:00:00Z")})
				time.Sleep(SilentAfter)
				wantAlarms(t, n, 1, 0)
				if got := n.raised[0].Text; got != c.want {
					t.Fatalf("the alarm says %q, want %q", got, c.want)
				}
			})
		})
	}
}
