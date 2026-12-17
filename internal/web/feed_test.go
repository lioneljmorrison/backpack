package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
	filestore "github.com/lioneljmorrison/backpack/internal/files"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// feedSite serves the pages over a board with workspace "demo", holding the
// hub too, so a test can publish to it directly.
func feedSite(t *testing.T) (http.Handler, *board.Board, *live.Hub) {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	hub := live.New()
	b.OnChange(hub.Publish)
	b.OnAgents(hub.PublishAgent)
	b.OnWorkLines(hub.PublishLines)
	b.OnChat(hub.PublishChat)
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}))
	return New(known, b, nil, hub, nil, nil, nil, nil), b, hub
}

// workLine is one kept line of a1's, as a program posts it.
const workLine = `{"agent_id":"a1","kind":"step","text":"Read the plan"}`

// nextEvent waits for the next event on the stream and answers its name and
// data. Pings and other comment lines are skipped.
func nextEvent(t *testing.T, lines <-chan string) (string, string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	event := ""
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("the stream ended")
			}
			if name, ok := strings.CutPrefix(l, "event: "); ok {
				event = name
				continue
			}
			if d, ok := strings.CutPrefix(l, "data: "); ok {
				return event, d
			}
		case <-deadline:
			t.Fatal("no event arrived")
		}
	}
}

// openAgents consumes the connection's opening: every agent's state, and the
// conversation message that follows it (S-115), so what a test reads next is
// an event that came after the opening.
func openAgents(t *testing.T, lines <-chan string) {
	t.Helper()
	if ev, _ := nextEvent(t, lines); ev != "agents" {
		t.Fatalf("the feed opened with %q, want agents", ev)
	}
	if ev, _ := nextEvent(t, lines); ev != "chat" {
		t.Fatalf("the feed opened agents with %q, want chat", ev)
	}
}

// feedStaff gives the board a files directory and "prog" a roster of two
// agents.
func feedStaff(t *testing.T, b *board.Board) {
	t.Helper()
	s, err := filestore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b.SetFiles(s)
	if err := b.SetStaff("prog", []board.Agent{
		{ID: "a1", Name: "Alice", Role: "agent"},
		{ID: "a2", Name: "Bob", Role: "agent"},
	}); err != nil {
		t.Fatal(err)
	}
}

// heldStoryIn gives "prog" a story in ws that it holds, answering its id.
func heldStoryIn(t *testing.T, b *board.Board, ws, title string) string {
	t.Helper()
	s := must[board.Story](t)(b.AddStory(ws, "tester", board.NewStory{Title: title}))
	mark := true
	if _, err := b.UpdateStory(ws, "tester", s.ID, board.StoryPatch{AutoBuild: &mark}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus(ws, "prog", s.ID, board.StatusChange{To: board.InProgress, Take: true}); err != nil {
		t.Fatal(err)
	}
	return s.ID
}

// The feed opens with every agent's state: the staff details and the
// heartbeat, whole, before any change arrives.
func TestTheCompanyFeedOpensWithEveryAgentsState(t *testing.T) {
	h, b := withDemo(t)
	feedStaff(t, b)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")

	ev, data := nextEvent(t, lines)
	if ev != "agents" {
		t.Fatalf("event %q, want agents", ev)
	}
	var states []board.AgentState
	if err := json.Unmarshal([]byte(data), &states); err != nil {
		t.Fatal(err)
	}
	if len(states) != 2 {
		t.Fatalf("answered %d agents, want 2", len(states))
	}
	if a1 := states[0]; a1.Actor != "prog" || a1.AgentID != "a1" || a1.Name != "Alice" ||
		a1.Workspace != "demo" || a1.Story != id || a1.Text != "Read the plan" || a1.Lines != 0 {
		t.Fatalf("a1's state is %+v", a1)
	}
	if a2 := states[1]; a2.AgentID != "a2" || a2.Name != "Bob" || a2.Story != "" || a2.Text != "" {
		t.Fatalf("a2's state is %+v", a2)
	}
}

// An accepted batch carries one update per agent it touched, with the
// agent's latest line only — never the whole stream — and the number of the
// batch's lines that were its.
func TestAnAcceptedBatchCarriesOneAgentUpdateWithItsLatestLine(t *testing.T) {
	h, b := withDemo(t)
	feedStaff(t, b)
	id := heldStoryIn(t, b, "demo", "Watched")
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")
	openAgents(t, lines)

	body := workLine + "\n" + `{"agent_id":"a1","kind":"step","text":"Wrote the tests"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	ev, data := nextEvent(t, lines)
	if ev != "agent" {
		t.Fatalf("event %q, want agent", ev)
	}
	var st board.AgentState
	if err := json.Unmarshal([]byte(data), &st); err != nil {
		t.Fatal(err)
	}
	if st.Actor != "prog" || st.AgentID != "a1" || st.Name != "Alice" || st.Workspace != "demo" ||
		st.Story != id || st.Text != "Wrote the tests" || st.Lines != 2 {
		t.Fatalf("the update is %+v", st)
	}
	// Only the latest line travels: nothing more arrives for the batch.
	deadline := time.After(300 * time.Millisecond)
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("the stream ended")
			}
			if strings.HasPrefix(l, "data:") {
				t.Fatalf("the batch flooded the feed: %q", l)
			}
		case <-deadline:
			return
		}
	}
}

// An agent event carries the stage bar's steps with their outcomes derived
// from the story's recent lines, and the last line's check or cross, so a
// desk rebuilt from the event shows the same bar the floor page derives.
func TestTheFeedCarriesTheStageBarStepsAndTheirOutcomes(t *testing.T) {
	h, b := withDemo(t)
	feedStaff(t, b)
	id := heldStoryIn(t, b, "demo", "Watched")
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")
	openAgents(t, lines)

	// The first try of Tests fell over.
	body := `{"agent_id":"a1","kind":"stage","stage":"tests","try":1,"text":"Tests are next"}` + "\n" +
		`{"agent_id":"a1","kind":"failure","text":"Tests fell over"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	ev, data := nextEvent(t, lines)
	if ev != "agent" {
		t.Fatalf("event %q, want agent", ev)
	}
	var fa feedAgent
	if err := json.Unmarshal([]byte(data), &fa); err != nil {
		t.Fatal(err)
	}
	if fa.LineKind != "bad" {
		t.Fatalf("line_kind is %q, want bad for a failure line", fa.LineKind)
	}
	if len(fa.Steps) != 7 {
		t.Fatalf("answered %d steps, want 7", len(fa.Steps))
	}
	tests := fa.Steps[1]
	if tests.Label != "Tests" || tests.Outcome != "bad" || tests.Reason != "Tests fell over" ||
		tests.Title != "Tests · Tests fell over" {
		t.Fatalf("the Tests step is %+v, want the failure with its reason", tests)
	}
	if fa.Steps[0].Outcome != "" || fa.Steps[0].Title != "" {
		t.Fatalf("Plan carries %q, want nothing before its stage line", fa.Steps[0].Label)
	}

	// A second try of Tests succeeded: the failure is history.
	body = `{"agent_id":"a1","kind":"stage","stage":"tests","try":2,"text":"Tests again"}` + "\n" +
		`{"agent_id":"a1","kind":"result","text":"All tests pass"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	ev, data = nextEvent(t, lines)
	if ev != "agent" {
		t.Fatalf("event %q, want agent", ev)
	}
	fa = feedAgent{}
	if err := json.Unmarshal([]byte(data), &fa); err != nil {
		t.Fatal(err)
	}
	if fa.LineKind != "ok" {
		t.Fatalf("line_kind is %q, want ok for a result line", fa.LineKind)
	}
	tests = fa.Steps[1]
	if tests.Outcome != "ok" || tests.Reason != "" || tests.Title != "Tests · done in 0s" {
		t.Fatalf("the Tests step is %+v, want the latest try's result", tests)
	}
}

// A staff change carries one update per agent of the new roster, in the
// roster's order, with the staff details.
func TestAStaffChangeCarriesAnUpdatePerAgent(t *testing.T) {
	h, b := withDemo(t)
	feedStaff(t, b)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")
	openAgents(t, lines)

	if err := b.SetStaff("prog", []board.Agent{
		{ID: "a1", Name: "Alice", Role: "lead"},
		{ID: "a3", Name: "Cara", Role: "agent"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ id, name, role string }{
		{"a1", "Alice", "lead"},
		{"a3", "Cara", "agent"},
	} {
		ev, data := nextEvent(t, lines)
		if ev != "agent" {
			t.Fatalf("event %q, want agent", ev)
		}
		var st board.AgentState
		if err := json.Unmarshal([]byte(data), &st); err != nil {
			t.Fatal(err)
		}
		if st.Actor != "prog" || st.AgentID != want.id || st.Name != want.name ||
			st.Role != want.role || st.Lines != 0 {
			t.Fatalf("the update is %+v, want %s's", st, want.id)
		}
	}
}

// An agent whose story is in a workspace the connection does not carry is
// shown without naming the story. (Tokens are not scoped to workspaces
// today, so the closest real case is a workspace the feed never watches:
// one created after the page connected.)
func TestAnAgentsStoryInTheFeedDoesNotCarryIsNotNamed(t *testing.T) {
	h, b := withDemo(t)
	feedStaff(t, b)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")
	openAgents(t, lines)

	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "late", Name: "Late"}))
	id := heldStoryIn(t, b, "late", "Elsewhere")
	if err := b.PostWorkLines("late", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}

	ev, data := nextEvent(t, lines)
	if ev != "agent" {
		t.Fatalf("event %q, want agent", ev)
	}
	var st board.AgentState
	if err := json.Unmarshal([]byte(data), &st); err != nil {
		t.Fatal(err)
	}
	if st.Actor != "prog" || st.AgentID != "a1" || st.Name != "Alice" || st.Text != "Read the plan" {
		t.Fatalf("the agent was not shown: %+v", st)
	}
	if st.Story != "" {
		t.Fatalf("the update named a story of a workspace the feed does not carry: %+v", st)
	}
}

func TestTheCompanyFeedNeedsSigningIn(t *testing.T) {
	h, _ := withDemo(t)
	w := get(h, "/events", "")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/sign-in" {
		t.Fatalf("status %d, location %q", w.Code, w.Header().Get("Location"))
	}
}

// One connection carries the changes of every workspace, each naming the
// workspace it came from.
func TestTheCompanyFeedCarriesAChangeFromEveryWorkspace(t *testing.T) {
	h, b := withDemo(t)
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "other", Name: "Other"}))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")
	openAgents(t, lines) // the feed opens with every agent's state

	must[board.Story](t)(b.AddStory("other", "tester", board.NewStory{Title: "Elsewhere"}))
	if got, want := nextData(t, lines), `{"workspace":"other","kind":"story","id":"S-1"}`; got != want {
		t.Fatalf("data %s, want %s", got, want)
	}
	must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Here"}))
	if got, want := nextData(t, lines), `{"workspace":"demo","kind":"story","id":"S-1"}`; got != want {
		t.Fatalf("data %s, want %s", got, want)
	}
}

// The feed watches the workspaces the board lists when the page connects:
// one created while connected sends nothing on this connection, and is
// carried after reconnecting.
func TestTheCompanyFeedIgnoresAWorkspaceCreatedAfterConnecting(t *testing.T) {
	h, b := withDemo(t)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")
	openAgents(t, lines) // the feed opens with every agent's state

	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "late", Name: "Late"}))
	must[board.Story](t)(b.AddStory("late", "tester", board.NewStory{Title: "Too late"}))
	must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Here"}))
	if got, want := nextData(t, lines), `{"workspace":"demo","kind":"story","id":"S-1"}`; got != want {
		t.Fatalf("the feed carried a workspace it never watched: %s", got)
	}
	// Nothing else arrives on this connection: the new workspace stays quiet.
	deadline := time.After(300 * time.Millisecond)
	for {
		select {
		case l, ok := <-lines:
			if !ok || strings.HasPrefix(l, "data:") {
				t.Fatalf("an event arrived from the workspace created after connecting: %q", l)
			}
		case <-deadline:
			return
		}
	}
}

func TestAWorkspaceCreatedWhileConnectedIsCarriedAfterReconnecting(t *testing.T) {
	h, b := withDemo(t)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)                // after the stream is closed: cleanups run last first
	watch(t, srv, "/events", "bp_good") // the connection made before the workspace
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "late", Name: "Late"}))

	second := watch(t, srv, "/events", "bp_good") // reconnecting
	openAgents(t, second)                         // the feed opens with every agent's state
	must[board.Story](t)(b.AddStory("late", "tester", board.NewStory{Title: "Now seen"}))
	if got, want := nextData(t, second), `{"workspace":"late","kind":"story","id":"S-1"}`; got != want {
		t.Fatalf("data %s, want %s", got, want)
	}
}

// A flood of changes far past the hub's buffer drops the watcher whatever
// the handler is doing, so the stream ends, as a workspace's feed does, and
// the page reconnects.
func TestTheCompanyFeedDropsASlowWatcher(t *testing.T) {
	h, _, hub := feedSite(t)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				for range 10 * live.Buffer {
					hub.Publish(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"})
				}
			}
		}
	}()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case _, ok := <-lines:
			if !ok {
				close(stop)
				<-done
				return // the stream ended: the slow watcher was dropped
			}
		case <-deadline:
			close(stop)
			<-done
			t.Fatal("the slow watcher was not dropped")
		}
	}
}

// deskState is one agent state as the feed sends it, with the names a floor
// desk shows beside it.
type deskState struct {
	board.AgentState
	WorkspaceName string `json:"workspace_name"`
	StoryTitle    string `json:"story_title"`
	Merged        bool   `json:"merged"`
}

// The feed's agent states carry the names a floor desk needs beside the
// state: the workspace by name and the held story by title, and say whether
// that story has merged.
func TestTheFeedCarriesTheNamesAFloorDeskNeeds(t *testing.T) {
	h, b := withDemo(t)
	feedStaff(t, b)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")

	ev, data := nextEvent(t, lines)
	if ev != "agents" {
		t.Fatalf("event %q, want agents", ev)
	}
	var states []deskState
	if err := json.Unmarshal([]byte(data), &states); err != nil {
		t.Fatal(err)
	}
	if len(states) != 2 {
		t.Fatalf("answered %d agents, want 2", len(states))
	}
	a1 := states[0]
	if a1.AgentID != "a1" || a1.WorkspaceName != "Demo" || a1.StoryTitle != "Watched" || a1.Merged {
		t.Fatalf("a1's state lacks the desk's names: %+v", a1)
	}

	// The story merges; the next update says so, with the title still named.
	for _, c := range []board.StatusChange{
		{To: board.InReview, PRURL: "https://example.invalid/pr/1"},
		{To: board.Merged, Commit: "abc123"},
	} {
		if _, err := b.SetStatus("demo", "prog", id, c); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.SetStaff("prog", []board.Agent{
		{ID: "a1", Name: "Alice", Role: "agent"},
		{ID: "a2", Name: "Bob", Role: "reviewer"},
	}); err != nil {
		t.Fatal(err)
	}
	var merged deskState
	for { // the merges' change events ride the same feed; the update is an agent's
		ev, data := nextEvent(t, lines)
		if ev != "agent" {
			continue
		}
		var st deskState
		if err := json.Unmarshal([]byte(data), &st); err != nil {
			t.Fatal(err)
		}
		if st.AgentID == "a1" {
			merged = st
			break
		}
	}
	if !merged.Merged || merged.StoryTitle != "Watched" || merged.WorkspaceName != "Demo" {
		t.Fatalf("the merged story's update lacks its mark or names: %+v", merged)
	}
}
