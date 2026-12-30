package board

import "testing"

// Everything here is invented: the agents, the models and the lines. They have
// the shapes a program's engine sends when a model reads a builder's claim
// that the tests cannot be passed: no stage line, under the reviewer.

var claimed = []string{
	"builder|stage|build:1 Building the change, try 1",
	"builder|failure|Building the change, try 1 failed: local/M: blocked after 1 tries: the tests cannot be passed",
}

var claimRead = []string{
	"reviewer|step|claude is running the check_claim job on m9",
	"reviewer|still_running|Still working: Checking the builder's claim, about 900 tokens so far",
	"reviewer|result|Checked the builder's claim in 22 s with m9",
}

const failedBuild = "builder: building the change #1  failed"

// The claim's reading is one row of its own under the reviewer, the run stays
// at Build, and the build before it keeps its ending, whatever comes next.
func TestCheckingTheBuildersClaimIsARowAtBuild(t *testing.T) {
	read := joined(claimed, claimRead)
	h := WalkRun(runLines(read...), true)
	wantRows(t, h, failedBuild, "reviewer: checking the builder's claim #1 m9 done")
	if h.Step != BuildStep {
		t.Errorf("step %d, want %d", h.Step, BuildStep)
	}
	if r := h.Attempts[0].Reason; r != "Building the change, try 1 failed: local/M: blocked after 1 tries: the tests cannot be passed" {
		t.Errorf("reason %q", r)
	}
	for next, want := range map[string]struct {
		row  string
		step int
	}{
		"planner|stage|plan:1 Planning the story, try 1":   {"planner: planning the story #1  open", 0},
		"builder|stage|build:1 Building the change, try 1": {"builder: building the change #2  open", BuildStep},
	} {
		h := WalkRun(runLines(joined(read, []string{next})...), true)
		wantRows(t, h, failedBuild, "reviewer: checking the builder's claim #1 m9 done", want.row)
		if h.Step != want.step {
			t.Errorf("%s: step %d, want %d", next, h.Step, want.step)
		}
	}
}

// Each way the reading ends is its row's ending, and with the older lines
// trimmed away the end line alone still names the job. The beat alone says the
// step as well.
func TestACheckedClaimsEndings(t *testing.T) {
	for text, c := range map[string]struct{ kind, outcome string }{
		"Checked the builder's claim in 22 s with m9":                  {"result", AttemptDone},
		"Checking the builder's claim failed after 30 s with m9: busy": {"failure", AttemptFailed},
		"Checking the builder's claim stopped after 5 s with m9":       {"result", AttemptStopped},
	} {
		h := WalkRun(runLines("reviewer|"+c.kind+"|"+text), false)
		wantRows(t, h, "reviewer: checking the builder's claim #1 m9 "+c.outcome)
	}
	// The beat alone, the job's first line gone, says it too.
	h := WalkRun(runLines(claimRead[1]), false)
	wantRows(t, h, "reviewer: checking the builder's claim #1  open")
	if h.Step != BuildStep {
		t.Errorf("a beat alone: step %d", h.Step)
	}
}

// The reading is no piece of the build: it is not named for one.
func TestCheckingAClaimIsNoPieceOfTheBuild(t *testing.T) {
	if IsBuildJob("checking the builder's claim") {
		t.Fatal("the claim's reading is named as a piece")
	}
	if got := JobDone("checking the builder's claim"); got != "checked the builder's claim on" {
		t.Fatalf("done %q", got)
	}
}
