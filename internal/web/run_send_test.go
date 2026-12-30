package web

import (
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Everything here is invented. A try that only delivers a checked task is
// named for that, open and over.
func TestASendIsNamedForWhatItIs(t *testing.T) {
	const job = "sending the task to the builder"
	now := time.Date(2026, 12, 29, 14, 10, 0, 0, time.UTC)
	at := now.Add(-time.Minute).Format(time.RFC3339)
	v, _ := buildRun(runInput{
		story: board.Story{ID: "S-1", Status: board.InProgress, TakenBy: "prog"},
		history: board.RunHistory{Step: 1, Last: at, Attempts: []board.Attempt{
			{Actor: "prog", AgentID: "planner", Job: job, Start: at, End: at, Outcome: board.AttemptFailed, Reason: "no host", Nth: 1},
			{Actor: "prog", AgentID: "planner", Job: job, Start: at, Outcome: board.AttemptOpen, Nth: 2},
		}},
		connected: true, actor: "prog", now: now,
	})
	if v.Now != "Sending the task to the builder, second attempt" {
		t.Errorf("headline %q", v.Now)
	}
	if got := v.Rows[0].What; got != "Sending the task to the builder, second attempt" {
		t.Errorf("open row %q", got)
	}
	if got := v.Rows[1].What; got != "Sent the task to the builder, first attempt" {
		t.Errorf("finished row %q", got)
	}
	st := board.AgentState{}
	st.Ended, st.Story, st.Job, st.JobEnd = true, "S-1", job, at
	if got := lastJobText(st, false); got != "Last: sent the task to the builder for S-1, at 14:09" {
		t.Errorf("resting desk %q", got)
	}
}
