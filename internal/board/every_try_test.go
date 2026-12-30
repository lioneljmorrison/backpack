package board

import (
	"strings"
	"testing"
)

// Everything here is invented: the agents, the models and the lines. They
// have the shapes a program's engine sends when a checked task cannot be
// delivered and later tries only send it again. The planner opens the stage;
// the stage's closing and failure lines arrive under the checker.

const onlySend = "planner|result|The tests are already written; only the send is left"

var firstTry = []string{
	"planner|stage|plan:1 Planning the story, try 1",
	"planner|step|claude is running the write_tests job on m1",
	"planner|result|Wrote the tests in 2 min with m1",
	"checker|step|claude is running the check_tests job on m2",
	"checker|result|Checked the tests in 2 min with m2",
	"checker|result|Planning the story, try 1 finished",
	"checker|failure|Planning the story, try 1 failed: send-task could not deliver or prove the task after 3 tries; the checked folder is kept for the next try",
}

var sendRetries = []string{
	"planner|stage|plan:2 Planning the story, try 2",
	onlySend,
	"checker|result|Planning the story, try 2 finished",
	"checker|failure|Planning the story, try 2 failed: send-task could not deliver or prove the task after 3 tries; the checked folder is kept for the next try",
	"planner|stage|plan:3 Planning the story, try 3",
	onlySend,
	"checker|result|Planning the story, try 3 finished",
	"checker|failure|Planning the story, try 3 failed: send-task could not deliver or prove the task after 3 tries; the checked folder is kept for the next try",
}

var sendsAtLast = []string{
	"planner|stage|plan:4 Planning the story, try 4",
	onlySend,
	"checker|still_running|Still working: Planning the story, try 4",
	"checker|result|Planning the story, try 4 finished",
}

func joined(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

var firstTryRows = []string{
	"planner: writing the tests #1 m1 done",
	"checker: checking the tests #1 m2 done",
	"planner: sending the task to the builder #1  failed",
}

// Every try is one row, with its own ending: a check that passed is done, a
// send that failed is the stage's row, and a try that only sends again is one
// row and not two.
func TestEveryTryIsOneRowWithItsEnding(t *testing.T) {
	h := WalkRun(runLines(joined(firstTry, sendRetries, sendsAtLast)...), true)
	wantRows(t, h, append(append([]string{}, firstTryRows...),
		"planner: sending the task to the builder #2  failed",
		"planner: sending the task to the builder #3  failed",
		"planner: sending the task to the builder #4  done")...)
	for i, try := range []string{"1", "2", "3"} {
		if r := h.Attempts[i+2].Reason; !strings.HasPrefix(r, "Planning the story, try "+try+" failed: ") {
			t.Errorf("try %s: reason %q", try, r)
		}
	}
	// The send that worked took from its stage line to the stage's end.
	if a := h.Attempts[5]; a.Start != "2026-12-29T14:15:00Z" || a.End != "2026-12-29T14:18:00Z" {
		t.Fatalf("the last try: %+v", a)
	}
}

// While a try only sends, its one row is still open, the bar stays on Check
// tests and the tries left are kept; the stage's beat moves nothing.
func TestATryThatOnlySendsStaysOnCheckTests(t *testing.T) {
	for _, more := range [][]string{sendsAtLast[:2], sendsAtLast[:3]} {
		ls := runLines(joined(firstTry, sendRetries, more)...)
		stage := len(firstTry) + len(sendRetries)
		ls[stage] = tries(ls[stage], 5, 2)
		h := WalkRun(ls, true)
		if h.Step != 1 {
			t.Errorf("%d lines: step %d, want 1", len(more), h.Step)
		}
		wantStep(t, h, nil, &StepTries{Allowed: 5, Left: 2})
		if a := h.Attempts[len(h.Attempts)-1]; a.Outcome != AttemptOpen || a.AgentID != "planner" {
			t.Errorf("%d lines: the last try %+v", len(more), a)
		}
		if n := len(h.Attempts); n != 6 {
			t.Errorf("%d lines: %d rows, want 6", len(more), n)
		}
	}
}

// The stage's beat during a first send that is slow moves the bar nowhere.
func TestTheStagesBeatDoesNotMoveTheBarBack(t *testing.T) {
	h := WalkRun(runLines(joined(firstTry[:5], []string{"planner|still_running|Still working: Planning the story, try 1"})...), true)
	if h.Step != 1 {
		t.Fatalf("step %d, want 1", h.Step)
	}
}

// Writing the tests again is going back a step, and so is the bar: after a
// failed build, and when the kept task is refused and written afresh.
func TestARetryThatGoesBackTakesTheBarBack(t *testing.T) {
	rewrite := "planner|step|claude is running the write_tests job on m1"
	h := WalkRun(runLines(joined(firstTry[:6], []string{
		"builder|stage|build:1 Building the change, try 1",
		"builder|failure|Building the change, try 1 failed: the build did not pass",
		"planner|stage|plan:1 Planning the story, try 1",
	})...), true)
	if h.Step != 0 {
		t.Fatalf("after a failed build: step %d, want 0", h.Step)
	}
	h = WalkRun(runLines(joined(firstTry, sendsAtLast[:2], []string{rewrite})...), true)
	if h.Step != 0 {
		t.Fatalf("written afresh: step %d, want 0", h.Step)
	}
	wantRows(t, h, append(append([]string{}, firstTryRows...), "planner: writing the tests #1 m1 open")...)
}

// A program that says the send as a step of its own, with or without the
// older words before it, still has one row for the try.
func TestASendSaidAsAStepIsOneRow(t *testing.T) {
	sending := "planner|step|Sending the task to the build machine"
	failed := "planner|failure|Planning the story, try 2 failed: the send script is missing"
	for _, more := range [][]string{
		{sendRetries[0], sending, failed},
		{sendRetries[0], onlySend, sending, failed},
	} {
		h := WalkRun(runLines(joined(firstTry, more)...), true)
		wantRows(t, h, append(append([]string{}, firstTryRows...), "planner: sending the task to the builder #2  failed")...)
		if h.Step != 1 {
			t.Errorf("%v: step %d, want 1", more, h.Step)
		}
	}
}

// A stage that fails again after an earlier failure is still said, however
// many rows came between.
func TestALaterStageFailureIsNotHiddenByAnEarlierOne(t *testing.T) {
	try := func(n string) []string {
		return []string{
			"planner|stage|plan:" + n + " Planning the story, try " + n,
			"planner|step|claude is running the write_tests job on m1",
			"planner|result|Wrote the tests in 2 min with m1",
			"checker|failure|send-task could not deliver or prove the task after 3 tries; the checked folder is kept for the next try",
		}
	}
	h := WalkRun(runLines(joined(firstTry, try("2"), try("3"))...), true)
	failed := 0
	for _, a := range h.Attempts {
		if a.Outcome == AttemptFailed {
			failed++
		}
	}
	if failed != 3 {
		t.Fatalf("%d failed rows, want 3:\n  %s", failed, strings.Join(rowsOf(h), "\n  "))
	}
}

// Two endings in the same second are both kept.
func TestTwoEndingsInOneSecondAreBothKept(t *testing.T) {
	ls := runLines(firstTry...)
	for i := 4; i < len(ls); i++ {
		ls[i].At = ls[4].At
	}
	wantRows(t, WalkRun(ls, true), firstTryRows...)
}

// Lines with no stage line, as older programs sent, are read as before.
func TestASendLineWithNoStageLineIsStillShown(t *testing.T) {
	wantRows(t, WalkRun(runLines(
		onlySend,
		"checker|step|claude is running the check_tests job on m2",
		"checker|failure|Planning the story, try 2 failed: no host",
	), true), "planner:  #1  done", "checker: checking the tests #1 m2 failed")
}

// A first send that is slow is beaten under the checker, whose job is over:
// the beat is no job of its own, and the stage's end is still said once.
func TestTheStagesBeatUnderTheCheckerIsNoRow(t *testing.T) {
	beat := "checker|still_running|Still working: Planning the story, try 1"
	passed := firstTryRows[:2]
	wantRows(t, WalkRun(runLines(joined(firstTry[:5], []string{beat})...), true), passed...)
	wantRows(t, WalkRun(runLines(joined(firstTry[:5], []string{beat, firstTry[5]})...), true), passed...)
	wantRows(t, WalkRun(runLines(joined(firstTry[:5], []string{beat, firstTry[5], firstTry[6]})...), true), firstTryRows...)
}

// During a quiet check the same beat leaves the check named as it is.
func TestTheStagesBeatDoesNotRenameTheCheck(t *testing.T) {
	h := WalkRun(runLines(joined(firstTry[:4], []string{"checker|still_running|Still working: Planning the story, try 1"})...), true)
	wantRows(t, h, "planner: writing the tests #1 m1 done", "checker: checking the tests #1 m2 open")
	if h.Step != 1 {
		t.Fatalf("step %d, want 1", h.Step)
	}
}

// A send said as a step after the check, on a first try, is one row of its
// own under the stage's opener, whichever agent the lines come under.
func TestAFirstSendSaidAsAStepIsOneRow(t *testing.T) {
	passed := firstTryRows[:2]
	for _, agent := range []string{"planner", "checker"} {
		sending := agent + "|step|Sending the task to the build machine"
		beat := agent + "|still_running|Still working: Planning the story, try 1"
		for _, end := range []struct {
			lines   []string
			outcome string
		}{
			{[]string{agent + "|result|Planning the story, try 1 finished"}, "done"},
			{[]string{firstTry[5], firstTry[6]}, "failed"},
			{nil, "open"},
		} {
			lines := joined(firstTry[:5], []string{sending, beat}, end.lines)
			wantRows(t, WalkRun(runLines(lines...), true),
				append(append([]string{}, passed...), "planner: sending the task to the builder #1  "+end.outcome)...)
		}
	}
}

// A first send that is interrupted leaves the check that passed as done.
func TestAnInterruptedFirstSendLeavesTheCheckDone(t *testing.T) {
	h := WalkRun(runLines(joined(firstTry[:5], []string{"checker|failure|The job was interrupted"})...), true)
	wantRows(t, h, append(append([]string{}, firstTryRows[:2]...), "planner: planning the story #1  failed")...)
}

// A stage that fails for any other reason after a check that passed is not
// called a send.
func TestAnotherPlanningFailureKeepsItsName(t *testing.T) {
	h := WalkRun(runLines(joined(firstTry[:6], []string{
		"checker|failure|Planning the story, try 1 failed: the task folder could not be written",
	})...), true)
	wantRows(t, h, append(append([]string{}, firstTryRows[:2]...), "planner: planning the story #1  failed")...)
}

// An agent's desk says the send too, from the lines that tell of one: the beat
// and the end of a try that only sends, and a send's own failure.
func TestADeskSaysTheSend(t *testing.T) {
	desk := func(specs ...[]string) map[string]Heartbeat {
		b := &Board{heartbeats: map[heartbeatKey]Heartbeat{}}
		for _, l := range runLines(joined(specs...)...) {
			b.recordHeartbeats("lantern", "S-1", "prog", []WorkLine{l}, l.At)
		}
		out := map[string]Heartbeat{}
		for _, h := range b.Heartbeats() {
			out[h.AgentID] = h
		}
		return out
	}
	const send = "sending the task to the builder"
	got := desk(firstTry, sendsAtLast[:3])
	if h := got["checker"]; h.Job != send || h.Ended {
		t.Errorf("the beat of a send: %+v", h)
	}
	if h := got["planner"]; h.Job != "planning the story" {
		t.Errorf("the planner's desk claims a send it did not make: %+v", h)
	}
	if h := desk(firstTry, sendsAtLast)["checker"]; h.Job != send || !h.Ended || h.Failed {
		t.Errorf("a send over: %+v", h)
	}
	// The failure after a check that passed is the send's, not the check's,
	// and the check's times are not the send's.
	h := desk(firstTry)["checker"]
	if h.Job != send || !h.Failed || h.JobStart != "" || h.JobEnd != "2026-12-29T14:06:00Z" {
		t.Errorf("a first send that failed: %+v", h)
	}
	// Writing afresh ends the send: the next beat is planning again.
	got = desk(firstTry, sendsAtLast[:2], []string{
		"planner|step|claude is running the write_tests job on m1",
		"planner|result|Wrote the tests in 1 min with m1",
		"checker|still_running|Still working: Planning the story, try 4",
	})
	if h := got["checker"]; h.Job != "planning the story" {
		t.Errorf("after writing afresh: %+v", h)
	}
}
