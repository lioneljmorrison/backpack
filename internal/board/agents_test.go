package board_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// agentWatcher collects the agent states a board announces.
type agentWatcher struct {
	states []board.AgentState
}

func (w *agentWatcher) see(s board.AgentState) { w.states = append(w.states, s) }

// announceStates tells the board to announce agent states to the collector.
func announceStates(t *testing.T, b *board.Board) *agentWatcher {
	t.Helper()
	w := &agentWatcher{}
	b.OnAgents(w.see)
	return w
}

// The state on connecting is every agent of every roster, with its staff
// details and, when it has sent a line, its heartbeat — ordered by program
// and agent.
func TestAgentStatesAnswersEveryAgentsState(t *testing.T) {
	b, _, id := streamBoard(t)
	if err := b.SetStaff("other", []board.Agent{
		{ID: "c1", Name: "Cara", Role: "reviewer", Model: "m1", Colour: "#123456", AnswersChat: true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	states, err := b.AgentStates()
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 3 {
		t.Fatalf("answered %d states, want 3", len(states))
	}
	if c1 := states[0]; c1.Actor != "other" || c1.AgentID != "c1" || c1.Name != "Cara" ||
		c1.Role != "reviewer" || c1.Model != "m1" || !c1.AnswersChat ||
		c1.Workspace != "" || c1.Story != "" || c1.Text != "" || c1.Lines != 0 {
		t.Fatalf("c1's state is %+v", c1)
	}
	if a1 := states[1]; a1.Actor != "prog" || a1.AgentID != "a1" || a1.Name != "Alice" ||
		a1.Workspace != "demo" || a1.Story != id || a1.Text != "Read the plan" || a1.Lines != 0 {
		t.Fatalf("a1's state is %+v", a1)
	} else if _, err := time.Parse(time.RFC3339, a1.At); err != nil {
		t.Fatalf("a1's at %q: %v", a1.At, err)
	}
	if a2 := states[2]; a2.Actor != "prog" || a2.AgentID != "a2" || a2.Name != "Bob" ||
		a2.Story != "" || a2.Text != "" {
		t.Fatalf("a2's state is %+v", a2)
	}
}

// An accepted batch announces one state per agent it touched, in the order
// the agents first appear in it: the whole state, with the agent's latest
// line and the number of the batch's lines that were its.
func TestAnAcceptedBatchAnnouncesOneStatePerAgentWithItsLines(t *testing.T) {
	b, _, id := streamBoard(t)
	w := announceStates(t, b)
	body := streamGood + "\n" +
		`{"agent_id":"a1","kind":"step","text":"Wrote the tests"}` + "\n" +
		`{"agent_id":"a2","kind":"stage","text":"Running the tests","stage":"tests","try":2}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	if len(w.states) != 2 {
		t.Fatalf("announced %d states, want 2", len(w.states))
	}
	a1, a2 := w.states[0], w.states[1]
	if a1.Actor != "prog" || a1.AgentID != "a1" || a1.Name != "Alice" || a1.Role != "agent" ||
		a1.Workspace != "demo" || a1.Story != id || a1.Text != "Wrote the tests" || a1.Lines != 2 {
		t.Fatalf("a1's announcement is %+v", a1)
	}
	if _, err := time.Parse(time.RFC3339, a1.At); err != nil {
		t.Fatalf("a1's at %q: %v", a1.At, err)
	}
	if a2.Actor != "prog" || a2.AgentID != "a2" || a2.Name != "Bob" || a2.Story != id ||
		a2.Text != "Running the tests" || a2.Stage != "tests" || a2.Try != 2 || a2.Lines != 1 {
		t.Fatalf("a2's announcement is %+v", a2)
	}
}

// A refused batch keeps nothing, so it announces no state.
func TestARefusedBatchAnnouncesNoAgentState(t *testing.T) {
	b, _, id := streamBoard(t)
	w := announceStates(t, b)
	if err := b.PostWorkLines("demo", "prog", id, []byte("{oops\n")); err == nil {
		t.Fatal("a bad batch was kept")
	}
	if len(w.states) != 0 {
		t.Fatalf("a refused batch announced %+v", w.states)
	}
}

// A staff change announces one state per agent of the new roster, in the
// roster's order: the staff details, and the agent's heartbeat if it has
// one. An agent the roster dropped is not announced.
func TestAStaffChangeAnnouncesEveryAgentOfTheNewRoster(t *testing.T) {
	b, _, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	w := announceStates(t, b)
	if err := b.SetStaff("prog", []board.Agent{
		{ID: "a1", Name: "Alice", Role: "lead"},
		{ID: "a3", Name: "Cara", Role: "agent"},
	}); err != nil {
		t.Fatal(err)
	}
	if len(w.states) != 2 {
		t.Fatalf("announced %d states, want 2", len(w.states))
	}
	a1, a3 := w.states[0], w.states[1]
	if a1.AgentID != "a1" || a1.Name != "Alice" || a1.Role != "lead" ||
		a1.Workspace != "demo" || a1.Story != id || a1.Text != "Read the plan" || a1.Lines != 0 {
		t.Fatalf("a1's announcement is %+v", a1)
	}
	if a3.AgentID != "a3" || a3.Name != "Cara" || a3.Story != "" || a3.Text != "" || a3.At != "" {
		t.Fatalf("a3's announcement is %+v", a3)
	}
}

// A watcher reading states while batches are kept sees every agent's whole
// state, never half: the story and the latest line always come from one
// kept batch.
func TestAgentStatesAreNeverHalf(t *testing.T) {
	b, _, _ := streamBoard(t)
	ids := make([]string, 0, 4)
	for i := range 4 {
		s := marked(t, b, fmt.Sprintf("Story %d", i))
		if _, err := take(b, "prog", s.ID); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, s.ID)
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(done)
		for k, sid := range ids {
			body := fmt.Sprintf(`{"agent_id":"a1","kind":"step","text":"work %d"}`+"\n", k)
			if err := b.PostWorkLines("demo", "prog", sid, []byte(body)); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	whole := func(states []board.AgentState) {
		t.Helper()
		for _, st := range states {
			if st.AgentID != "a1" || st.Story == "" {
				continue
			}
			found := false
			for k, sid := range ids {
				if st.Story == sid && st.Text == fmt.Sprintf("work %d", k) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("half state: %+v", st)
			}
		}
	}
	for {
		select {
		case <-done:
			wg.Wait()
			states, err := b.AgentStates()
			if err != nil {
				t.Fatal(err)
			}
			whole(states)
			return
		default:
			states, err := b.AgentStates()
			if err != nil {
				t.Fatal(err)
			}
			whole(states)
			time.Sleep(time.Millisecond)
		}
	}
}

// stateOfAgent finds one agent's state in the board's answer.
func stateOfAgent(t *testing.T, b *board.Board, actor, agent string) board.AgentState {
	t.Helper()
	states, err := b.AgentStates()
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range states {
		if st.Actor == actor && st.AgentID == agent {
			return st
		}
	}
	t.Fatalf("no state for %s/%s", actor, agent)
	return board.AgentState{}
}

// The state answers join the story the agent holds: its status, whether an
// open question waits on it, and the reason it is on hold. A working agent's
// story in progress carries no question; an on-hold story with an open
// question carries the question as its reason; an on-hold story without one
// carries the plain reason.
func TestAgentStatesJoinTheHeldStoriesState(t *testing.T) {
	b, _, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	if a1 := stateOfAgent(t, b, "prog", "a1"); a1.StoryStatus != board.InProgress || a1.QuestionOpen || a1.HoldReason != "" {
		t.Fatalf("an in-progress story's state is %+v", a1)
	}

	if _, err := b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Which way?", Options: []string{"Left", "Right"}}); err != nil {
		t.Fatal(err)
	}
	if a1 := stateOfAgent(t, b, "prog", "a1"); a1.StoryStatus != board.OnHold || !a1.QuestionOpen || a1.HoldReason != "Which way?" {
		t.Fatalf("a waiting story's state is %+v", a1)
	}

	zero := 0
	if _, err := b.AnswerQuestion("demo", "tester", id, board.Answer{Option: &zero, Via: board.ViaPage}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "tester", id, board.StatusChange{To: board.OnHold, Reason: "waiting on infra"}); err != nil {
		t.Fatal(err)
	}
	if a1 := stateOfAgent(t, b, "prog", "a1"); a1.StoryStatus != board.OnHold || a1.QuestionOpen || a1.HoldReason != "waiting on infra" {
		t.Fatalf("a paused story's state is %+v", a1)
	}
}

// Two agents on one story share the story's waiting state, and each keeps
// its own heartbeat: their own latest lines and times, the same status,
// question and reason.
func TestAgentsOnOneStoryShareTheWaitingState(t *testing.T) {
	b, _, id := streamBoard(t)
	for _, body := range []string{streamGood + "\n", `{"agent_id":"a2","kind":"step","text":"Reviewed the plan"}` + "\n"} {
		if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Which way?", Options: []string{"Left", "Right"}}); err != nil {
		t.Fatal(err)
	}
	a1, a2 := stateOfAgent(t, b, "prog", "a1"), stateOfAgent(t, b, "prog", "a2")
	if a1.Text != "Read the plan" || a2.Text != "Reviewed the plan" {
		t.Fatalf("the agents lost their own heartbeats: a1 %+v, a2 %+v", a1, a2)
	}
	for _, a := range []board.AgentState{a1, a2} {
		if a.StoryStatus != board.OnHold || !a.QuestionOpen || a.HoldReason != "Which way?" {
			t.Fatalf("the story's waiting state is not shared: %+v", a)
		}
	}
}

// Asking a question announces the whole state of every agent whose
// heartbeat holds the story: the staff details, the story's new facts — on
// hold, the question open, the reason the question's text — the heartbeat
// kept unchanged, and no lines counted. An agent without a heartbeat holds
// no story and is not announced. The board's answer to a state read shows
// the same facts, so a page that reconnects sees them too.
func TestAQuestionAnnouncesEveryAgentHoldingTheStory(t *testing.T) {
	b, _, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	w := announceStates(t, b)
	if _, err := b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Which way?", Options: []string{"Left", "Right"}}); err != nil {
		t.Fatal(err)
	}
	if len(w.states) != 1 {
		t.Fatalf("announced %d states, want 1: %+v", len(w.states), w.states)
	}
	st := w.states[0]
	if st.Actor != "prog" || st.AgentID != "a1" || st.Name != "Alice" || st.Role != "agent" ||
		st.Workspace != "demo" || st.Story != id || st.StoryStatus != board.OnHold ||
		!st.QuestionOpen || st.HoldReason != "Which way?" ||
		st.Text != "Read the plan" || st.Lines != 0 {
		t.Fatalf("the ask announced %+v", st)
	}
	if _, err := time.Parse(time.RFC3339, st.At); err != nil {
		t.Fatalf("the ask announced at %q: %v", st.At, err)
	}
	if got := stateOfAgent(t, b, "prog", "a1"); got != st {
		t.Fatalf("the state answer is %+v, want the announcement %+v", got, st)
	}
}

// Answering the open question announces the whole state of every agent that
// held the story: the story back in the backlog, no question open, no
// reason, the heartbeat kept unchanged, and no lines counted.
func TestAnAnswerAnnouncesEveryAgentThatHeldTheStory(t *testing.T) {
	b, _, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Which way?", Options: []string{"Left", "Right"}}); err != nil {
		t.Fatal(err)
	}
	w := announceStates(t, b)
	zero := 0
	if _, err := b.AnswerQuestion("demo", "tester", id, board.Answer{Option: &zero, Via: board.ViaPage}); err != nil {
		t.Fatal(err)
	}
	if len(w.states) != 1 {
		t.Fatalf("announced %d states, want 1: %+v", len(w.states), w.states)
	}
	st := w.states[0]
	if st.Actor != "prog" || st.AgentID != "a1" || st.Name != "Alice" ||
		st.Workspace != "demo" || st.Story != id || st.StoryStatus != board.Backlog ||
		st.QuestionOpen || st.HoldReason != "" ||
		st.Text != "Read the plan" || st.Lines != 0 {
		t.Fatalf("the answer announced %+v", st)
	}
	if _, err := time.Parse(time.RFC3339, st.At); err != nil {
		t.Fatalf("the answer announced at %q: %v", st.At, err)
	}
}

// A refused question announces no state: a second ask on an open question,
// an answer to a story with no question, and a second answer after the first
// (the race loser). The accepted answer in between still announces.
func TestARefusedQuestionAnnouncesNoAgentState(t *testing.T) {
	b, _, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Which way?", Options: []string{"Left", "Right"}}); err != nil {
		t.Fatal(err)
	}
	w := announceStates(t, b)
	if _, err := b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Another?", Options: []string{"Yes", "No"}}); err == nil {
		t.Fatal("a second ask on an open question was kept")
	}
	if len(w.states) != 0 {
		t.Fatalf("a refused ask announced %+v", w.states)
	}
	other := marked(t, b, "No question here")
	if _, err := b.AnswerQuestion("demo", "tester", other.ID, board.Answer{Text: "Left", Via: board.ViaPage}); err == nil {
		t.Fatal("an answer to a story with no question was kept")
	}
	if len(w.states) != 0 {
		t.Fatalf("a refused answer announced %+v", w.states)
	}
	zero := 0
	if _, err := b.AnswerQuestion("demo", "tester", id, board.Answer{Option: &zero, Via: board.ViaPage}); err != nil {
		t.Fatal(err)
	}
	if len(w.states) != 1 {
		t.Fatalf("the accepted answer announced %+v", w.states)
	}
	w.states = nil
	if _, err := b.AnswerQuestion("demo", "tester", id, board.Answer{Option: &zero, Via: board.ViaPage}); err == nil {
		t.Fatal("a second answer was kept")
	}
	if len(w.states) != 0 {
		t.Fatalf("a refused second answer announced %+v", w.states)
	}
}

// A question on a story no agent's heartbeat holds announces nothing.
func TestAQuestionOnAStoryNoAgentHoldsAnnouncesNothing(t *testing.T) {
	b, _, _ := streamBoard(t)
	w := announceStates(t, b)
	s := marked(t, b, "Nobody holds me")
	if _, err := b.AskQuestion("demo", "tester", s.ID, board.NewQuestion{Text: "Which?", Options: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	if len(w.states) != 0 {
		t.Fatalf("an ask on a story no agent holds announced %+v", w.states)
	}
}

// An agent the roster dropped but whose heartbeat still holds the story is
// skipped, and the ask stands: the question is asked and the story waits.
func TestAHoldingAgentDroppedFromTheRosterIsSkipped(t *testing.T) {
	b, _, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog", []board.Agent{{ID: "a2", Name: "Bob", Role: "agent"}}); err != nil {
		t.Fatal(err)
	}
	w := announceStates(t, b)
	asked, err := b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Which way?", Options: []string{"Left", "Right"}})
	if err != nil {
		t.Fatal(err)
	}
	if asked.Status != board.OnHold || asked.Question == nil || asked.Question.State != board.QuestionOpen {
		t.Fatalf("the ask left the story at %+v", asked)
	}
	if len(w.states) != 0 {
		t.Fatalf("the ask announced the dropped holder %+v", w.states)
	}
}

// The live push carries the joined story state too: an accepted batch
// announces the story's status with each agent's state, and a staff change
// after a question announces that the story waits on it. An agent without a
// heartbeat carries no story state.
func TestThePushCarriesTheHeldStoriesState(t *testing.T) {
	b, _, id := streamBoard(t)
	w := announceStates(t, b)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	if len(w.states) != 1 || w.states[0].StoryStatus != board.InProgress || w.states[0].QuestionOpen {
		t.Fatalf("the batch announced %+v", w.states)
	}
	if _, err := b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Which way?", Options: []string{"Left", "Right"}}); err != nil {
		t.Fatal(err)
	}
	w.states = nil
	if err := b.SetStaff("prog", []board.Agent{
		{ID: "a1", Name: "Alice", Role: "agent"},
		{ID: "a2", Name: "Bob", Role: "reviewer"},
	}); err != nil {
		t.Fatal(err)
	}
	if len(w.states) != 2 {
		t.Fatalf("announced %d states, want 2", len(w.states))
	}
	if a1 := w.states[0]; a1.StoryStatus != board.OnHold || !a1.QuestionOpen || a1.HoldReason != "Which way?" {
		t.Fatalf("the staff change announced a waiting story as %+v", a1)
	}
	if a2 := w.states[1]; a2.StoryStatus != "" || a2.QuestionOpen || a2.HoldReason != "" {
		t.Fatalf("an agent without a heartbeat carries story state: %+v", a2)
	}
}
