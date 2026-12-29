package board_test

import (
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Everything here is invented: the programs, agents, stories and lines.

// jobLine is one line of an agent's, as a program sends it.
func jobLine(agent, kind, text string) string {
	return `{"agent_id":"` + agent + `","kind":"` + kind + `","text":"` + text + `"}`
}

// jobStage is one stage line.
func jobStage(agent, stage string, try string) string {
	return `{"agent_id":"` + agent + `","kind":"stage","text":"On a stage","stage":"` + stage + `","try":` + try + `}`
}

func post(t *testing.T, b *board.Board, id string, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if err := b.PostWorkLines("demo", "prog", id, []byte(l+"\n")); err != nil {
			t.Fatal(err)
		}
	}
}

// An agent's job ends with a result or a failure line; any later line of
// another kind starts it working again. Another agent's line ends nobody's
// job.
func TestAResultOrAFailureEndsAnAgentsJobAndALaterLineStartsAnother(t *testing.T) {
	b, _, id := streamBoard(t)
	post(t, b, id, jobStage("a1", "build", "1"), jobLine("a2", "step", "Building too"))
	st := stateOfAgent(t, b, "prog", "a1")
	if st.Ended || st.Job != "building the change" || st.JobStart == "" {
		t.Fatalf("a job under way reads %+v", st)
	}

	post(t, b, id, jobLine("a1", "result", "Building the change, try 1 finished"))
	st = stateOfAgent(t, b, "prog", "a1")
	if !st.Ended || st.Failed || st.JobEnd == "" || st.JobStart == "" || st.Job != "building the change" || st.Story != id {
		t.Fatalf("a finished job reads %+v", st)
	}
	if other := stateOfAgent(t, b, "prog", "a2"); other.Ended {
		t.Fatalf("one agent's result ended another's job: %+v", other)
	}

	post(t, b, id, jobLine("a1", "step", "On to the next task"))
	if st = stateOfAgent(t, b, "prog", "a1"); st.Ended || st.JobEnd != "" || st.JobStart == "" {
		t.Fatalf("a later line did not start a new job: %+v", st)
	}

	post(t, b, id, jobLine("a1", "failure", "It broke"))
	if st = stateOfAgent(t, b, "prog", "a1"); !st.Ended || !st.Failed {
		t.Fatalf("a failure did not end the job as failed: %+v", st)
	}
}

// A second end, as the planner sends, leaves the agent at rest with the first
// end's record; a second end that is a failure marks the job failed.
func TestASecondEndKeepsTheFirstEndsRecord(t *testing.T) {
	b, _, id := streamBoard(t)
	post(t, b, id, jobStage("a1", "plan", "1"), jobLine("a1", "result", "Claude finished the job"))
	first := stateOfAgent(t, b, "prog", "a1")
	post(t, b, id, jobLine("a1", "result", "Planning the story, try 1 finished"))
	st := stateOfAgent(t, b, "prog", "a1")
	if !st.Ended || st.JobEnd != first.JobEnd || st.JobStart != first.JobStart || st.Job != "planning the story" {
		t.Fatalf("a second end changed the record: first %+v, then %+v", first, st)
	}
	post(t, b, id, jobLine("a1", "failure", "The job was interrupted"))
	if st = stateOfAgent(t, b, "prog", "a1"); !st.Ended || !st.Failed {
		t.Fatalf("a later failure is lost: %+v", st)
	}
}

// The job is what the agent is doing: the model job its own lines name, over
// the stage it was last told.
func TestTheJobIsReadFromTheStageTheStepAndTheStillWorkingLine(t *testing.T) {
	b, _, id := streamBoard(t)
	// The checker worked on the check stage before; now, after a replan, it
	// is given the tests job with no stage line of its own.
	post(t, b, id, jobStage("a1", "check", "2"), jobLine("a1", "result", "Running the checks, try 2 finished"),
		jobLine("a1", "step", "claude is running the check_tests job on some-model"))
	st := stateOfAgent(t, b, "prog", "a1")
	if st.Ended || st.Job != "checking the tests" || st.JobStart == "" {
		t.Fatalf("the tests job reads %+v", st)
	}
	post(t, b, id, jobLine("a1", "output", "Still looking"))
	if st = stateOfAgent(t, b, "prog", "a1"); st.Job != "checking the tests" {
		t.Fatalf("a later line lost the job: %+v", st)
	}
	post(t, b, id, jobLine("a1", "still_running", "Still working: Looking for defects, about 12,000 tokens so far"))
	if st = stateOfAgent(t, b, "prog", "a1"); st.Job != "looking for defects" {
		t.Fatalf("the still-working line's job reads %+v", st)
	}
	post(t, b, id, jobLine("a1", "still_running", "Waiting for your answer: which way?"),
		jobLine("a1", "step", "claude is running the unheard_of job on some-model"))
	if st = stateOfAgent(t, b, "prog", "a1"); st.Job != "looking for defects" {
		t.Fatalf("an unknown line changed the job: %+v", st)
	}
}

// Backpack does not know when a job it has heard nothing of before began,
// unless the line is the stage's own first: no time is made up. A job on
// another story starts afresh.
func TestAJobsStartIsNeverMadeUp(t *testing.T) {
	b, _, id := streamBoard(t)
	post(t, b, id, jobLine("a1", "step", "Halfway through something"))
	if st := stateOfAgent(t, b, "prog", "a1"); st.JobStart != "" {
		t.Fatalf("a start was made up: %+v", st)
	}
	post(t, b, id, jobLine("a1", "step", "Still halfway"))
	if st := stateOfAgent(t, b, "prog", "a1"); st.JobStart != "" {
		t.Fatalf("a start was made up by a second line: %+v", st)
	}
	post(t, b, id, jobStage("a2", "review", "1"))
	if st := stateOfAgent(t, b, "prog", "a2"); st.JobStart == "" {
		t.Fatalf("a stage line starts the job: %+v", st)
	}
	s := marked(t, b, "Next")
	if _, err := take(b, "prog", s.ID); err != nil {
		t.Fatal(err)
	}
	post(t, b, s.ID, jobLine("a1", "step", "On the next story"))
	if st := stateOfAgent(t, b, "prog", "a1"); st.JobStart == "" || st.Job != "" || st.Stage != "" {
		t.Fatalf("the next story's job reads %+v", st)
	}
}

// A story waiting on a question is waited on by the agent that spoke last on
// it: its desk still says so although its job has ended.
func TestTheAgentThatSpokeLastOnAStoryIsTheOneThatAsked(t *testing.T) {
	b, _, id := streamBoard(t)
	post(t, b, id, jobLine("a2", "result", "Planned"), jobLine("a1", "result", "Built"))
	if st := stateOfAgent(t, b, "prog", "a1"); st.Asked {
		t.Fatalf("nothing is asked yet: %+v", st)
	}
	w := announceStates(t, b)
	if _, err := b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Which way?", Options: []string{"Left", "Right"}}); err != nil {
		t.Fatal(err)
	}
	asked := map[string]bool{}
	for _, st := range w.states {
		asked[st.AgentID] = st.Asked
	}
	if !asked["a1"] || asked["a2"] {
		t.Fatalf("the announced states name the wrong asker: %v", asked)
	}
	if !stateOfAgent(t, b, "prog", "a1").Asked || stateOfAgent(t, b, "prog", "a2").Asked {
		t.Fatal("the read states name the wrong asker")
	}
}

// The alarm asks for an agent's name and job; what the board cannot tell is
// empty.
func TestAgentJobAnswersTheNameAndTheJob(t *testing.T) {
	b, _, id := streamBoard(t)
	post(t, b, id, jobStage("a1", "build", "1"))
	if name, job := b.AgentJob("prog", "a1"); name != "Alice" || job != "building the change" {
		t.Fatalf("a1 is %q on %q", name, job)
	}
	if name, job := b.AgentJob("prog", "nobody"); name != "" || job != "" {
		t.Fatalf("an unknown agent is %q on %q", name, job)
	}
}

// A program's "is running the job" line goes out as the job begins, so an
// agent first heard through it has a known start. A later attempt's line does
// not restart the time, nor does one give a start to a job first heard
// part-way.
func TestTheRunningTheJobLineStartsAJobNotHeardOfBefore(t *testing.T) {
	b, _, id := streamBoard(t)
	running := jobLine("a1", "step", "codex is running the check_tests job on some-model")
	post(t, b, id, running)
	first := stateOfAgent(t, b, "prog", "a1")
	if first.JobStart == "" || first.Job != "checking the tests" {
		t.Fatalf("the job's start is unknown: %+v", first)
	}
	post(t, b, id, jobLine("a1", "output", "Looking"), running)
	if st := stateOfAgent(t, b, "prog", "a1"); st.JobStart != first.JobStart {
		t.Fatalf("a second attempt restarted the time: %q then %q", first.JobStart, st.JobStart)
	}
	post(t, b, id, jobLine("a2", "command", "go test ./invoices"),
		jobLine("a2", "step", "claude is running the check_tests job on some-model"))
	if st := stateOfAgent(t, b, "prog", "a2"); st.JobStart != "" {
		t.Fatalf("a job first heard part-way was given a start: %+v", st)
	}
}
