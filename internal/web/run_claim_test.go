package web

import (
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Everything here is invented. The reading of a builder's claim is said by its
// name, open and over, with who read it and on what model.
func TestCheckingAClaimIsSaidByName(t *testing.T) {
	const job = "checking the builder's claim"
	now := time.Date(2026, 12, 29, 14, 10, 0, 0, time.UTC)
	at := now.Add(-time.Minute).Format(time.RFC3339)
	v, _ := buildRun(runInput{
		story: board.Story{ID: "S-1", Status: board.InProgress, TakenBy: "prog"},
		history: board.RunHistory{Step: board.BuildStep, Last: at, Attempts: []board.Attempt{
			{Actor: "prog", AgentID: "reviewer", Job: job, Model: "m9", Start: at, End: at, Outcome: board.AttemptDone, Nth: 1},
			{Actor: "prog", AgentID: "reviewer", Job: job, Model: "m9", Start: at, Outcome: board.AttemptOpen, Nth: 1},
		}},
		connected: true, actor: "prog", now: now,
	})
	if v.Now != "Checking the builder's claim" {
		t.Errorf("headline %q", v.Now)
	}
	if r := v.Rows[0]; r.What != "Checking the builder's claim" || r.Who != "reviewer, m9" {
		t.Errorf("open row %+v", r)
	}
	if got := v.Rows[1].What; got != "Checked the builder's claim" {
		t.Errorf("finished row %q", got)
	}
}
