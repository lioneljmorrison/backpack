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
