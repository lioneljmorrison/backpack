package board

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// --- S-238: a run shows a checklist of what passed and where it struggles ---
//
// Everything here is invented: the agents, the models, the checks and the lines.

// withChecks puts checks on line i, each "name value,value why".
func withChecks(lines []WorkLine, i int, specs ...string) []WorkLine {
	for _, s := range specs {
		p := strings.SplitN(s, "|", 3)
		c := Check{Name: p[0], Runs: strings.Split(p[1], ",")}
		if len(p) == 3 {
			c.Why = p[2]
		}
		lines[i].Checks = append(lines[i].Checks, c)
	}
	return lines
}

// wantChecks compares the history's checks, one "name: state tries/failures/in
// a row why" string each.
func wantChecks(t *testing.T, h RunHistory, want ...string) {
	t.Helper()
	got := []string{}
	for _, c := range h.Checks {
		got = append(got, strings.TrimSpace(fmt.Sprintf("%s: %s %d/%d/%d %s", c.Name, c.State, c.Tries, c.Failures, c.InARow, c.Why)))
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("checks:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// sharedExample is the line in the story's plan; the engine's side uses the
// same one.
const sharedExample = `{"agent_id":"builder","kind":"failure","text":"Building the change failed after 6 min with m: the checks did not pass","checks":[{"name":"gofmt","runs":["passed","passed"]},{"name":"go vet","runs":["failed","passed"],"why":"export.go:12: unreachable code"},{"name":"error check","runs":["not_reached","failed"],"why":"export.go:31: ignored error"},{"name":"go test","runs":["not_reached","not_reached"]}]}`

func TestTheSharedExampleIsFoldedIntoTheRun(t *testing.T) {
	var l WorkLine
	if err := json.Unmarshal([]byte(sharedExample), &l); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, WalkRun([]WorkLine{l}, true),
		"gofmt: passed 2/0/0",
		"go vet: passed 2/1/0 export.go:12: unreachable code",
		"error check: failing 1/1/1 export.go:31: ignored error",
		"go test: not reached 0/0/0",
	)
}

var buildOnce = []string{
	"builder|stage|build:1 Building the change, try 1",
	"builder|result|Building the change, try 1 finished",
}

// built is a build that ended with these checks, then the lines after it.
func built(specs []string, more ...string) []WorkLine {
	return withChecks(runLines(append(append([]string{}, buildOnce...), more...)...), 1, specs...)
}

var someChecks = []string{"gofmt|passed", "go vet|failed|a.go:1: invented", "docs|skipped", "go test|not_reached"}

var asBuilt = []string{
	"gofmt: passed 1/0/0",
	"go vet: failing 1/1/1 a.go:1: invented",
	"docs: skipped 0/0/0",
	"go test: not reached 0/0/0",
}

// A new build, or the tests written again, leaves no pass standing; what
// failed stays.
func TestNewWorkLeavesNoStalePass(t *testing.T) {
	stale := append([]string{"gofmt: not checked yet 1/0/0"}, asBuilt[1:]...)
	for name, more := range map[string][]string{
		"a new build stage":   {"builder|stage|build:2 Building the change, try 2"},
		"another model":       {"builder|step|Trying another model: m3, second attempt"},
		"the tests again":     {"planner|step|claude is running the write_tests job on m1"},
		"the tests stage":     {"planner|stage|tests:1 Writing the tests, try 1"},
		"tests in a new plan": {"planner|stage|plan:1 Planning the story, try 2", "planner|step|claude is running the write_tests job on m1"},
	} {
		t.Run(name, func(t *testing.T) {
			wantChecks(t, WalkRun(built(someChecks, more...), true), stale...)
		})
	}
}

// Nothing else touches what was reported.
func TestOtherWorkKeepsThePasses(t *testing.T) {
	for name, more := range map[string][]string{
		"a review":            {"reviewer|stage|review:1 Reviewing the build, try 1", "reviewer|step|claude is running the find_defects job on m2", "reviewer|result|Reviewing the build, try 1 finished"},
		"publishing":          {"publisher|stage|pr:1 Publishing the pull request, try 1", "publisher|result|Publishing the pull request, try 1 finished"},
		"running the checks":  {"builder|stage|check:1 Running the checks, try 1"},
		"a plan to send":      {"planner|stage|plan:1 Planning the story, try 1", "planner|step|Sending the task to the build machine", "planner|result|Planning the story, try 1 finished"},
		"a later close":       {"builder|result|Building the change, try 1 finished"},
		"a line of no checks": {"builder|failure|The job was interrupted"},
		// Lines that trail a build that ended well start no new one.
		"a late beat":     {"builder|still_running|Still working: Building the change, try 1"},
		"a trailing step": {"builder|step|Committing the change"},
		"trailing output": {"builder|output|ok"},
		"a trailing command, then the review and the pull request": {
			"builder|command|git status", "reviewer|stage|review:1 Reviewing the build, try 1", "publisher|stage|pr:1 Publishing the pull request, try 1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			wantChecks(t, WalkRun(built(someChecks, more...), true), asBuilt...)
		})
	}
}

// After a build that did not end well, the builder heard again is at it again.
func TestWorkAfterAFailedBuildLeavesNoPass(t *testing.T) {
	lines := withChecks(runLines(
		"builder|stage|build:1 Building the change, try 1",
		"builder|failure|Building the change failed after 6 min with m: the checks did not pass",
		"builder|step|Reading the failure",
	), 1, "gofmt|passed")
	wantChecks(t, WalkRun(lines, true), "gofmt: not checked yet 1/0/0")
}

// A build stage that says every piece is done is no new build.
func TestAllPiecesDoneKeepsThePasses(t *testing.T) {
	lines := built(someChecks, "builder|stage|build:1 Building the change, try 1")
	total, done, working := 3, 3, 0
	lines[2].Pieces, lines[2].PiecesDone, lines[2].PiecesWorking = &total, &done, &working
	wantChecks(t, WalkRun(lines, true), asBuilt...)
}

// Checks are read whichever way their line is taken: the only line kept, a
// stage's close with no start, a stage closing after other agents' work, the
// end of a send, and a stage failing after its job ended well.
func TestChecksAreReadFromEveryEndLine(t *testing.T) {
	for name, specs := range map[string][]string{
		"the only line, a build's": {"builder|result|Built the change in 2 min with m"},
		"a close with no start":    {"builder|result|Building the change, try 1 finished"},
		"a stage closing after others": {
			"planner|stage|plan:1 Planning the story, try 1",
			"builder|step|claude is running the write_tests job on m1",
			"builder|result|Wrote the tests in 1 min with m1",
			"planner|result|Planning the story, try 1 finished",
		},
		"the end of a send": {
			"planner|stage|plan:1 Planning the story, try 1",
			"planner|step|Sending the task to the build machine",
			"planner|result|Planning the story, try 1 finished",
		},
		"a stage failing after its job": {
			"builder|stage|build:1 Building the change, try 1",
			"builder|result|Built the change in 2 min with m",
			"builder|failure|Building the change, try 1 failed: invented",
		},
		"a result that reads as a send": {
			"planner|stage|plan:1 Planning the story, try 1",
			"planner|result|Sending the task to the build machine",
		},
	} {
		t.Run(name, func(t *testing.T) {
			lines := withChecks(runLines(specs...), len(specs)-1, "gofmt|passed")
			wantChecks(t, WalkRun(lines, true), "gofmt: passed 1/0/0")
		})
	}
}

// Failures count across goes, past runs that were skipped or not reached,
// until a pass.
func TestFailuresInARowCountAcrossGoesUntilAPass(t *testing.T) {
	lines := runLines(
		"builder|failure|Built the change failed after 1 min with m: invented",
		"builder|failure|Built the change failed after 1 min with m: invented",
		"builder|failure|Built the change failed after 1 min with m: invented",
	)
	withChecks(lines, 0, "go vet|failed|first")
	withChecks(lines, 1, "go vet|skipped,not_reached")
	h := WalkRun(lines[:2], true)
	// Not reached this go, the check still has its reason for later.
	wantChecks(t, h, "go vet: not reached 1/1/1 first")
	withChecks(lines, 2, "go vet|failed,not_reached|second")
	h = WalkRun(lines, true)
	wantChecks(t, h, "go vet: not reached 2/2/2 second")
	if !h.Checks[0].Struggling() {
		t.Fatal("two failures in a row are not struggling")
	}
	lines = append(lines, runLines("builder|result|Built the change in 1 min with m")...)
	withChecks(lines, 3, "go vet|failed,passed")
	h = WalkRun(lines, true)
	wantChecks(t, h, "go vet: passed 4/3/0")
	if h.Checks[0].Struggling() {
		t.Fatal("a pass did not end the struggle")
	}
}

// The reason is the last failure's: a later failure that gives none has none.
func TestTheReasonIsTheLastFailures(t *testing.T) {
	lines := runLines("builder|result|one", "builder|result|two")
	withChecks(lines, 0, "go vet|failed|old reason")
	withChecks(lines, 1, "go vet|failed")
	wantChecks(t, WalkRun(lines, true), "go vet: failing 2/2/2")
}

// A newer go sets the order, and what it did not run is not checked, never a
// stale pass.
func TestACheckTheNewestGoLeftOutIsNotCheckedYet(t *testing.T) {
	lines := runLines("builder|result|one", "builder|result|two")
	withChecks(lines, 0, "gofmt|passed", "go vet|failed|why", "go test|passed")
	withChecks(lines, 1, "go test|passed", "lint|passed")
	wantChecks(t, WalkRun(lines, true),
		"go test: passed 2/0/0",
		"lint: passed 1/0/0",
		"gofmt: not checked yet 1/0/0",
		"go vet: not checked yet 1/1/1 why",
	)
}

func TestARunWithNoChecksHasNone(t *testing.T) {
	if h := WalkRun(runLines(buildOnce...), false); len(h.Checks) != 0 {
		t.Fatalf("checks from nowhere: %+v", h.Checks)
	}
}

// A line as the engine sent it, with its names for the rows.
const engineLine = `{"agent_id":"builder","kind":"result","text":"Built the change in 1 min with m","checks":[{"name":"Allowed changes","runs":["passed","passed"]},{"name":"gofmt","runs":["passed","passed"]},{"name":"go vet","runs":["passed","passed"]},{"name":"go test","runs":["failed","passed"],"why":"sub_test.go:7: Sub(5, 3) is wrong"},{"name":"This task's tests","runs":["not_reached","passed"]},{"name":"Everything builds together","runs":["not_reached","passed"]}]}`

func TestTheEnginesLineIsFoldedIntoTheRun(t *testing.T) {
	var l WorkLine
	if err := json.Unmarshal([]byte(engineLine), &l); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, WalkRun([]WorkLine{l}, true),
		"Allowed changes: passed 2/0/0",
		"gofmt: passed 2/0/0",
		"go vet: passed 2/0/0",
		"go test: passed 2/1/0 sub_test.go:7: Sub(5, 3) is wrong",
		"This task's tests: passed 1/0/0",
		"Everything builds together: passed 1/0/0",
	)
}

// After a failed build the engine closes the same attempt with a line that has
// no checks: what the line before it said stands.
func TestTheCloseOfAFailedBuildLeavesItsChecks(t *testing.T) {
	for name, agent := range map[string]string{"on the builder's line": "builder", "on another's": "planner"} {
		t.Run(name, func(t *testing.T) {
			lines := withChecks(runLines(
				"builder|stage|build:1 Building the change, try 1",
				"builder|failure|Building the change failed after 6 min with m: the checks did not pass",
				agent+"|failure|Building the change, try 1 failed: the checks did not pass",
			), 1, "gofmt|passed", "go test|failed|a_test.go:1: invented")
			wantChecks(t, WalkRun(lines, true), "gofmt: passed 1/0/0", "go test: failing 1/1/1 a_test.go:1: invented")
		})
	}
}

// A check of the whole story, or a build carried over, sends its checks on the
// stage's "finished" line.
func TestAFinishedLinesChecksAreRead(t *testing.T) {
	for name, specs := range map[string][]string{
		"a carried build": {
			"builder|stage|build:1 Building the change, try 1",
			"builder|result|Building the change, try 1 finished",
		},
		"after the builder's own end": {
			"builder|stage|build:1 Building the change, try 1",
			"builder|result|Built the change in 1 min with m",
			"builder|result|Building the change, try 1 finished",
		},
		"a whole-story check after other agents' work": {
			"planner|stage|check:1 Running the checks, try 1",
			"builder|step|claude is running the find_defects job on m2",
			"builder|result|Looked for defects in 1 min with m2",
			"planner|result|Running the checks, try 1 finished",
		},
	} {
		t.Run(name, func(t *testing.T) {
			lines := withChecks(runLines(specs...), len(specs)-1, "Project's checks|passed")
			wantChecks(t, WalkRun(lines, true), "Project's checks: passed 1/0/0")
		})
	}
}
