package board

import (
	"strings"
	"testing"
)

// --- S-237: a refused test check says Refused, with the reason ---
//
// Everything here is invented: the agents, the models and the lines. A check
// that turns the tests down ends with a result, not a failure.

var refusedCheck = []string{
	"planner|stage|plan:1 Planning the story, try 1",
	"planner|step|claude is running the write_tests job on m1",
	"planner|result|Wrote the tests in 3 min with m1",
	"checker|step|claude is running the check_tests job on m2",
	"checker|result|Refused the tests in 2 min with m2: no test covers an empty board",
}

func refusedReason(t *testing.T, h RunHistory, row int, want string) {
	t.Helper()
	if got := h.Attempts[row].Reason; got != want {
		t.Fatalf("reason %q, want %q", got, want)
	}
}

func TestARefusedCheckIsNotDoneAndKeepsItsReason(t *testing.T) {
	for name, c := range map[string]struct{ text, row, reason string }{
		"with a reason":  {"Refused the tests in 2 min with m2: no test covers an empty board", "m2", "no test covers an empty board"},
		"with none":      {"Refused the tests in 40 s with m2", "m2", ""},
		"a free model":   {"Refused the tests in 2 min with vendor/m3:free: too thin", "m3", "too thin"},
		"several lines":  {"Refused the tests in 2 min with m2: too thin\nnothing fails first", "m2", "too thin\nnothing fails first"},
		"says stopped":   {"Refused the tests in 2 min with m2: the test stopped after 5 s", "m2", "the test stopped after 5 s"},
		"an empty colon": {"Refused the tests in 2 min with m2: ", "m2", ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := WalkRun(runLines("checker|step|claude is running the check_tests job on m2", "checker|result|"+c.text), true)
			wantRows(t, h, "checker: checking the tests #1 "+c.row+" refused")
			refusedReason(t, h, 0, c.reason)
		})
	}
}

// With the older lines trimmed away, the refusal alone names the job.
func TestALoneRefusalNamesTheCheck(t *testing.T) {
	h := WalkRun(runLines("checker|result|Refused the tests in 2 min with m2: too thin"), false)
	wantRows(t, h, "checker: checking the tests #1 m2 refused")
}

// A later close of the same attempt does not turn a refusal into Done.
func TestAClosingLineLeavesARefusalRefused(t *testing.T) {
	h := WalkRun(runLines(
		"checker|stage|tests:1 Checking the tests, try 1",
		"checker|step|claude is running the check_tests job on m2",
		"checker|result|Refused the tests in 2 min with m2: too thin",
		"checker|result|Checking the tests, try 1 finished",
	), true)
	wantRows(t, h, "checker: checking the tests #1 m2 refused")
	refusedReason(t, h, 0, "too thin")
}

// Tests written again after a refusal, and checked again, are first goes.
func TestTheCheckAfterARefusalIsNotASecondAttempt(t *testing.T) {
	h := WalkRun(runLines(append(refusedCheck,
		"planner|step|claude is running the write_tests job on m1",
		"planner|result|Wrote the tests in 3 min with m1",
		"checker|step|claude is running the check_tests job on m2",
		"checker|result|Checked the tests in 2 min with m2",
	)...), true)
	wantRows(t, h,
		"planner: writing the tests #1 m1 done",
		"checker: checking the tests #1 m2 refused",
		"planner: writing the tests #1 m1 done",
		"checker: checking the tests #1 m2 done",
	)
}

// A stage that fails after a refusal is a row of its own, as after a check
// that ended well.
func TestAStageFailingAfterARefusalIsItsOwnRow(t *testing.T) {
	for name, c := range map[string]struct{ agent, row string }{
		"on the planner's line": {"planner", "planner: planning the story #1  failed"},
		"on the checker's line": {"checker", "planner: planning the story #1  failed"},
	} {
		t.Run(name, func(t *testing.T) {
			h := WalkRun(runLines(append(refusedCheck,
				c.agent+"|failure|Planning the story, try 1 failed: no tests passed the check")...), true)
			wantRows(t, h,
				"planner: writing the tests #1 m1 done",
				"checker: checking the tests #1 m2 refused",
				c.row,
			)
		})
	}
}

func TestTheSummarySaysRefused(t *testing.T) {
	var data strings.Builder
	data.WriteString(`{"at":"2026-12-29T14:00:00Z","actor":"prog","agent_id":"checker","kind":"step","text":"claude is running the check_tests job on m2"}` + "\n")
	data.WriteString(`{"at":"2026-12-29T14:02:00Z","actor":"prog","agent_id":"checker","kind":"result","text":"Refused the tests in 2 min with m2: too thin"}` + "\n")
	got := buildStreamSummary([]byte(data.String()), 2, true)
	if want := "checking the tests with m2 refused in 2m0s"; !strings.Contains(got, want) {
		t.Fatalf("summary %q does not say %q", got, want)
	}
}
