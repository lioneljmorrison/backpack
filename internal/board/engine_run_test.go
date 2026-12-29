package board

import "testing"

// Everything here is invented: the agents and the models. The lines have the
// shapes a program's engine sends: a build or a pull request is only its stage
// line, its still-working lines and "<the stage>, try N finished".

var enginePlan = []string{
	"planner|stage|plan:1 Planning the story, try 1",
	"planner|step|claude is running the write_tests job on claude-opus-5-5",
	"planner|result|Wrote the tests in 3 min with claude-opus-5-5",
	"checker|step|opencode is running the check_tests job on vendor/nemotron-3.5",
	"checker|result|Checked the tests in 1 min with nemotron-3.5",
	"planner|result|Planning the story, try 1 finished",
}

func engine(more ...string) []WorkLine {
	return runLines(append(append([]string{}, enginePlan...), more...)...)
}

var planRows = []string{
	"planner: writing the tests #1 claude-opus-5-5 done",
	"checker: checking the tests #1 nemotron-3.5 done",
}

// A finished build stays in the list once the review starts.
func TestFinishedBuildsStayInTheList(t *testing.T) {
	h := WalkRun(engine(
		"builder|stage|build:1 Building the change, try 1",
		"builder|still_running|Still working: Building the change, try 1",
		"builder|result|Building the change, try 1 finished",
		"builder|stage|build:2 Building the change, try 2",
		"builder|result|Building the change, try 2 finished",
		"builder|stage|build:3 Building the change, try 3",
		"builder|still_running|Still working: Building the change, try 3",
		"builder|result|Building the change, try 3 finished",
		"reviewer|stage|review:1 Reviewing the build, try 1",
		"reviewer|step|claude is running the find_defects job on claude-opus-5-5",
	), true)
	wantRows(t, h, append(append([]string{}, planRows...),
		"builder: building the change #1  done",
		"builder: building the change #1  done",
		"builder: building the change #1  done",
		"reviewer: looking for defects #1 claude-opus-5-5 open")...)
	if a := h.Attempts[2]; a.Start == "" || a.End == "" || a.Start == a.End {
		t.Fatalf("the build has no start and end: %+v", a)
	}
}

// Interrupted and failed builds are listed, the next go is numbered after
// them, and the go after a success starts again.
func TestFailedAndInterruptedBuildsAreNumbered(t *testing.T) {
	h := WalkRun(engine(
		"builder|stage|build:1 Building the change, try 1",
		"builder|failure|The job was interrupted",
		"builder|stage|build:2 Building the change, try 2",
		"builder|failure|the build did not pass",
		"builder|stage|build:3 Building the change, try 3",
		"builder|result|Building the change, try 3 finished",
		"builder|stage|build:4 Building the change, try 4",
		"builder|result|Building the change, try 4 finished",
		"publisher|stage|pr:1 Publishing the pull request, try 1",
		"publisher|result|Publishing the pull request, try 1 finished",
		"reviewer|stage|review:1 Reviewing the build, try 1",
	), true)
	wantRows(t, h, append(append([]string{}, planRows...),
		"builder: building the change #1  failed",
		"builder: building the change #2  failed",
		"builder: building the change #3  done",
		"builder: building the change #1  done",
		"publisher: publishing the pull request #1  done",
		"reviewer: reviewing the build #1  open")...)
}

// During a long, quiet test check the engine sends its still-working line
// under the planner, whose stage it is. It starts no planning attempt, takes
// nothing over from the checker and does not move the step back.
func TestThePlannersQuietBeatDoesNotTakeOverFromTheChecker(t *testing.T) {
	quiet := []string{
		"planner|stage|plan:1 Planning the story, try 1",
		"planner|step|claude is running the write_tests job on claude-opus-5-5",
		"planner|result|Wrote the tests in 3 min with claude-opus-5-5",
		"checker|step|opencode is running the check_tests job on vendor/nemotron-3.5",
		"checker|failure|the answer could not be used",
		"checker|step|opencode is running the check_tests job on vendor/nemotron-3.5",
		"planner|still_running|Still working: Planning the story, try 1",
	}
	ls := runLines(quiet...)
	ls[4] = tries(ls[4], 3, 2)
	h := WalkRun(ls, true)
	wantStep(t, h, nil, &StepTries{Allowed: 3, Left: 2})
	if h.Step != 1 {
		t.Fatalf("step %d during the check, want 1", h.Step)
	}
	wantRows(t, h, "planner: writing the tests #1 claude-opus-5-5 done",
		"checker: checking the tests #1 nemotron-3.5 failed",
		"checker: checking the tests #2 nemotron-3.5 open")

	h = WalkRun(runLines(append(quiet,
		"checker|result|Checked the tests in 9 min with nemotron-3.5",
		"planner|result|Planning the story, try 1 finished",
		"builder|stage|build:1 Building the change, try 1")...), true)
	wantRows(t, h, "planner: writing the tests #1 claude-opus-5-5 done",
		"checker: checking the tests #1 nemotron-3.5 failed",
		"checker: checking the tests #2 nemotron-3.5 done",
		"builder: building the change #1  open")
}

// An agent that started again and has sent only still-working lines, with
// nobody else at work, is still listed.
func TestAStillWorkingLineAloneStillStartsAnAttempt(t *testing.T) {
	h := WalkRun(runLines(
		"builder|stage|build:1 Building the change, try 1",
		"builder|failure|The job was interrupted",
		"builder|still_running|Still working: Building the change, try 1",
	), true)
	wantRows(t, h, "builder: building the change #1  failed",
		"builder: building the change #2  open")
}
