package board

import (
	"strings"
	"testing"
)

// Everything here is invented but the shapes of the lines, which are those a
// program's engine sends when it says each delivery as steps of its own. The
// host name is made up.

// timedLines is runLines with each line's own time first: "20:30:13|agent|…".
func timedLines(specs ...string) []WorkLine {
	bare := make([]string, len(specs))
	for i, s := range specs {
		_, bare[i], _ = strings.Cut(s, "|")
	}
	out := runLines(bare...)
	for i, s := range specs {
		at, _, _ := strings.Cut(s, "|")
		out[i].At = "2026-12-29T" + at + "Z"
	}
	return out
}

var saidSend = []string{
	"20:30:13|planner|stage|plan:1 Planning the story, try 1",
	"20:30:13|planner|result|Planning the story, try 1 stopped after 0 s: waiting for a paused service",
	"20:30:28|planner|still_running|Still working: Planning the story, try 1",
	"20:30:30|planner|result|Planning the story, try 1 stopped after 2 s: waiting for a paused service",
	"20:30:30|planner|still_running|Still working: Planning the story, try 1",
	"20:30:35|planner|step|claude is running the write_tests job on claude-opus-5-6",
	"20:31:33|planner|result|Wrote the tests in 59 s with claude-opus-5-6",
	"20:31:36|checker|step|antigravity is running the check_tests job on gemini-4-hydrogen-medium",
	"20:32:05|checker|still_running|Still working: Planning the story, try 1",
	"20:32:07|checker|result|Checked the tests in 32 s with gemini-4-hydrogen-medium",
	"20:32:07|planner|step|Sending the task to the build machine",
	"20:32:07|planner|step|The task could not be delivered: ssh: connect to host build-host port 22: Connection refused",
	"20:32:07|planner|step|Sending the task to the build machine",
	"20:32:23|planner|result|The task reached the build machine",
	"20:32:23|checker|result|Planning the story, try 1 finished",
	"20:32:23|builder|stage|build:1 Building the change, try 1",
}

var saidSendRows = []string{
	"planner: planning the story #1  stopped",
	"planner: planning the story #1  stopped",
	"planner: writing the tests #1 claude-opus-5-6 done",
	"checker: checking the tests #1 gemini-4-hydrogen-medium done",
}

// A send said as steps, failed once and said again, is one row from its first
// line to its end; goes that only stopped number none after them.
func TestASendSaidAgainAfterAFailedDeliveryIsOneRow(t *testing.T) {
	wantRows(t, WalkRun(timedLines(saidSend...), true), append(append([]string{}, saidSendRows...),
		"planner: sending the task to the builder #1  done",
		"builder: building the change #1  open")...)
	a := WalkRun(timedLines(saidSend...), true).Attempts[4]
	if a.Start != "2026-12-29T20:32:07Z" || a.End != "2026-12-29T20:32:23Z" {
		t.Fatalf("the send: %+v", a)
	}
}

// While it is being sent the one row is open and its note is the latest line.
func TestAnOpenSendsNoteIsItsLatestLine(t *testing.T) {
	for n := 11; n <= 13; n++ {
		h := WalkRun(timedLines(saidSend[:n]...), true)
		wantRows(t, h, append(append([]string{}, saidSendRows...), "planner: sending the task to the builder #1  open")...)
		_, want, _ := strings.Cut(saidSend[n-1], "|step|")
		if got := h.Attempts[4].Note; got != want {
			t.Errorf("%d lines: note %q, want %q", n, got, want)
		}
	}
}

// A send that fails for good is the same one row, failed by the stage's end,
// in the engine's words today and in the older ones, said or not said first.
func TestASendThatFailsForGoodIsOneFailedRow(t *testing.T) {
	for _, why := range []string{
		"the task could not be delivered to the build machine after 3 tries; the checked folder is kept for the next try",
		"send-task could not deliver or prove the task after 3 tries; the checked folder is kept for the next try",
	} {
		failed := "20:32:40|checker|failure|Planning the story, try 1 failed: " + why
		said := append([]string{}, saidSend[:13]...)
		said = append(said, saidSend[11], saidSend[10], saidSend[11], failed)
		unsaid := append(append([]string{}, saidSend[:10]...), failed)
		for _, lines := range [][]string{said, unsaid} {
			h := WalkRun(timedLines(lines...), true)
			wantRows(t, h, append(append([]string{}, saidSendRows...), "planner: sending the task to the builder #1  failed")...)
			if r := h.Attempts[4].Reason; !strings.HasSuffix(r, why) {
				t.Errorf("reason %q", r)
			}
		}
	}
}

// A go that only stopped used no try, so it numbers none after it; failed
// goes are numbered as before, a stopped one between them or not.
func TestAStoppedGoNumbersNoneAfterIt(t *testing.T) {
	stage := "planner|stage|plan:1 Planning the story, try 1"
	stopped := "planner|result|Planning the story, try 1 stopped after 2 s: waiting for a paused service"
	failed := "planner|failure|Planning the story, try 1 failed: no quota"
	wantRows(t, WalkRun(runLines(stage, stopped, stage, failed, stage, stopped, stage), true),
		"planner: planning the story #1  stopped",
		"planner: planning the story #1  failed",
		"planner: planning the story #2  stopped",
		"planner: planning the story #2  open")
}

// The desks after a send said as steps: the sender sent it and the checker
// checked. (A stage's beat on the checker's desk is S-185.)
func TestTheDesksAfterASendSaidAsSteps(t *testing.T) {
	b := &Board{heartbeats: map[heartbeatKey]Heartbeat{}}
	for i, l := range timedLines(saidSend[:15]...) {
		if i != 8 { // the beat on the checker's desk
			b.recordHeartbeats("lantern", "S-1", "prog", []WorkLine{l}, l.At)
		}
	}
	want := map[string]string{"planner": "sending the task to the builder", "checker": "checking the tests"}
	for _, h := range b.Heartbeats() {
		if h.Job != want[h.AgentID] || !h.Ended || h.Failed {
			t.Errorf("%s: %+v", h.AgentID, h)
		}
	}
}

// A send another desk said, failing for good under the checker, leaves the
// checker's desk saying it checked the tests, which passed.
func TestAFailedSendSaidByAnotherLeavesTheCheckersDesk(t *testing.T) {
	b := &Board{heartbeats: map[heartbeatKey]Heartbeat{}}
	lines := append(append([]string{}, saidSend[:13]...),
		"20:32:40|checker|failure|Planning the story, try 1 failed: the task could not be delivered to the build machine after 3 tries")
	for i, l := range timedLines(lines...) {
		if i != 8 { // the beat on the checker's desk
			b.recordHeartbeats("lantern", "S-1", "prog", []WorkLine{l}, l.At)
		}
	}
	for _, h := range b.Heartbeats() {
		if h.AgentID == "checker" && (h.Job != "checking the tests" || !h.Ended || h.Failed || h.JobEnd != "2026-12-29T20:32:07Z") {
			t.Errorf("checker: %+v", h)
		}
	}
}
