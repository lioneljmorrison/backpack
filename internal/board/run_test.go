package board

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Everything here is invented: the agents, the models and the lines. The
// lines are worded the way a program's engine words them.

// runLines builds lines one minute apart from "agent|kind|text" strings. A
// stage line's text starts "plan:1 " and so on: the stage and the try.
func runLines(specs ...string) []WorkLine {
	at := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	out := make([]WorkLine, len(specs))
	for i, s := range specs {
		p := strings.SplitN(s, "|", 3)
		l := WorkLine{Actor: "prog", AgentID: p[0], Kind: p[1], Text: p[2], At: at.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)}
		if l.Kind == "stage" {
			head, text, _ := strings.Cut(p[2], " ")
			stage, try, _ := strings.Cut(head, ":")
			l.Stage, l.Text = stage, text
			_, _ = fmt.Sscan(try, &l.Try)
		}
		out[i] = l
	}
	return out
}

// rowsOf is a history's attempts, one "agent job nth model outcome" string
// each, oldest first.
func rowsOf(h RunHistory) []string {
	out := []string{}
	for _, a := range h.Attempts {
		out = append(out, strings.TrimSpace(fmt.Sprintf("%s: %s #%d %s %s", a.AgentID, a.Job, a.Nth, a.Model, a.Outcome)))
	}
	return out
}

func wantRows(t *testing.T, h RunHistory, want ...string) {
	t.Helper()
	got := rowsOf(h)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

var checkRetry = []string{
	"planner|stage|plan:1 Planning the story, try 1",
	"planner|step|claude is running the write_tests job on claude-opus-5-5",
	"planner|result|Wrote the tests in 3 min with claude-opus-5-5",
	"checker|step|opencode is running the check_tests job on vendor/nemotron-3.5:free",
	"checker|failure|Checked the tests in 17 min with nemotron-3.5: the answer could not be used (not JSON)",
	"checker|step|Trying another model: gpt-6.2-sol, second attempt",
	"checker|step|codex is running the check_tests job on gpt-6.2-sol",
	"checker|still_running|Still working: checking the tests, about 4,000 tokens so far",
}

// Every attempt is a row, a retry is numbered, and the failed one keeps its
// reason.
func TestARunListsEveryAttempt(t *testing.T) {
	h := WalkRun(runLines(checkRetry...), true)
	wantRows(t, h,
		"planner: writing the tests #1 claude-opus-5-5 done",
		"checker: checking the tests #1 nemotron-3.5 failed",
		"checker: checking the tests #2 gpt-6.2-sol open",
	)
	if r := h.Attempts[1].Reason; r != "the answer could not be used (not JSON)" {
		t.Fatalf("reason %q", r)
	}
	if h.Attempts[1].Retried != true {
		t.Fatalf("the failed attempt is not marked as followed by another model")
	}
	if a := h.Attempts[2]; a.Start != "2026-12-29T14:05:00Z" || a.End != "" || a.Note != "Still working: checking the tests, about 4,000 tokens so far" {
		t.Fatalf("the open attempt: %+v", a)
	}
}

// The stage's own closing line, sent under another agent than the one that
// just ended, is not an attempt of its own.
func TestAStagesClosingLineIsNotAnAttempt(t *testing.T) {
	lines := append(append([]string{}, checkRetry[:3]...),
		"checker|step|claude is running the check_tests job on m2",
		"checker|result|Checked the tests in 1 min with m2",
		"planner|result|Planning the story, try 1 finished",
	)
	wantRows(t, WalkRun(runLines(lines...), true),
		"planner: writing the tests #1 claude-opus-5-5 done",
		"checker: checking the tests #1 m2 done",
	)
}

// A stage opened by an agent that then does none of the work shows no row of
// its own, while it runs or once it is done.
func TestAStageWhoseWorkAnotherAgentDoesShowsNoRow(t *testing.T) {
	open := []string{
		"builder|stage|check:1 Running the checks, try 1",
		"checker|step|claude is running the check_tests job on m1",
	}
	wantRows(t, WalkRun(runLines(open...), true), "checker: checking the tests #1 m1 open")
	closed := append(open, "checker|result|Checked the tests in 1 min with m1", "builder|result|Running the checks, try 1 finished")
	wantRows(t, WalkRun(runLines(closed...), true), "checker: checking the tests #1 m1 done")
}

// A stage that fails after its work succeeded says so.
func TestAStageThatFailsAfterItsWorkIsShown(t *testing.T) {
	h := WalkRun(runLines(
		"builder|stage|check:1 Running the checks, try 1",
		"checker|step|claude is running the check_tests job on m1",
		"checker|result|Checked the tests in 1 min with m1",
		"builder|failure|the branch could not be pushed",
	), true)
	wantRows(t, h, "checker: checking the tests #1 m1 done", "builder: running the checks #1  failed")
	if r := h.Attempts[1].Reason; r != "the branch could not be pushed" {
		t.Fatalf("reason %q", r)
	}
}

// A second end by the same agent keeps the first end's time and remembers a
// failure; the engine's own words for the attempt win over the tool's.
func TestASecondEndStaysTheSameAttempt(t *testing.T) {
	h := WalkRun(runLines(
		"planner|step|claude is running the write_tests job on m1",
		"planner|result|Claude finished the job",
		"planner|failure|Writing the tests failed after 20 s with m1: no quota",
		"planner|result|Planning the story, try 1 finished",
	), true)
	wantRows(t, h, "planner: writing the tests #1 m1 failed")
	if a := h.Attempts[0]; a.End != "2026-12-29T14:01:00Z" || a.Reason != "no quota" {
		t.Fatalf("attempt %+v", a)
	}
}

// A model stopped because the story was taken back is not a success.
func TestAStoppedAttemptIsNotDone(t *testing.T) {
	wantRows(t, WalkRun(runLines(
		"checker|step|claude is running the check_tests job on m1",
		"checker|result|Checking the tests stopped after 20 s with m1",
	), true), "checker: checking the tests #1 m1 stopped")
}

// Lines from before the end lines existed: an earlier job never ended is not
// running, and nothing claims how it ended.
func TestAnOldJobWithNoEndIsNotRunning(t *testing.T) {
	wantRows(t, WalkRun(runLines(
		"planner|stage|plan:1 Planning the story, try 1",
		"planner|step|Reading the code",
		"builder|stage|build:1 Building the change, try 1",
		"builder|step|Writing it",
	), true), "planner: planning the story #1  unreported", "builder: building the change #1  open")
}

// The engine started again sends the same stage and try: the old go is not
// stretched over the gap.
func TestTheSameStageSentAgainStartsAnotherAttempt(t *testing.T) {
	h := WalkRun(runLines(
		"builder|stage|build:1 Building the change, try 1",
		"builder|step|Writing it",
		"builder|stage|build:1 Building the change, try 1",
	), true)
	wantRows(t, h, "builder: building the change #1  unreported", "builder: building the change #2  open")
	if a := h.Attempts[1]; a.Start != "2026-12-29T14:02:00Z" {
		t.Fatalf("start %q", a.Start)
	}
}

// With lines dropped by the cap the history says so, a start it cannot know
// is left empty, and a bare closing line makes no row.
func TestARunWithDroppedLinesSaysSo(t *testing.T) {
	h := WalkRun(runLines(
		"planner|result|Planning the story, try 1 finished",
		"checker|result|Checked the tests in 17 min with m1",
	), false)
	wantRows(t, h, "checker: checking the tests #1 m1 done")
	if !h.Incomplete || h.Attempts[0].Start != "" || h.First != "" {
		t.Fatalf("history %+v", h)
	}
}

// The progress position follows the newest job that has a step of its own,
// and a job with none leaves it where it was.
func TestARunKnowsWhereItHasGot(t *testing.T) {
	for _, c := range []struct {
		lines []string
		want  int
	}{
		{nil, -1},
		{[]string{"planner|stage|plan:1 x"}, 0},
		{checkRetry, 1},
		{[]string{"builder|stage|build:1 x"}, 2},
		{[]string{"builder|stage|check:1 x"}, 2},
		{[]string{"reviewer|step|claude is running the find_defects job on m"}, 3},
		{[]string{"builder|stage|build:1 x", "reviewer|step|claude is running the decide job on m"}, 2},
		{[]string{"publisher|stage|pr:1 x"}, 4},
	} {
		if got := WalkRun(runLines(c.lines...), true).Step; got != c.want {
			t.Errorf("%v: step %d, want %d", c.lines, got, c.want)
		}
	}
}
