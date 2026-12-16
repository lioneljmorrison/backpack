package httpapi

import (
	"net/http"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Fixtures are invented.

// held adds a marked story to the demo workspace and has who take it, so it
// is in progress and held. The setup goes through the board: the API always
// speaks as "tester".
func held(t *testing.T, b *board.Board, who string) string {
	t.Helper()
	s, err := b.AddStory("demo", "tester", board.NewStory{Title: "Held"})
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err := b.UpdateStory("demo", "tester", s.ID, board.StoryPatch{AutoBuild: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", who, s.ID, board.StatusChange{To: board.InProgress, Take: true}); err != nil {
		t.Fatal(err)
	}
	return s.ID
}

// openID reads the story's first open instruction, the way the feed and the
// panel carry it.
func openID(t *testing.T, b *board.Board, id string) string {
	t.Helper()
	v, err := b.InstructionView("demo", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Open) == 0 {
		t.Fatal("the story has no open instruction")
	}
	return v.Open[0].ID
}

func TestPostingAndAcknowledgingAnInstructionOverHTTP(t *testing.T) {
	h, b := newAPIWithBoard(t)
	want(t, call(t, h, "POST", "/v1/workspaces", `{"slug": "demo", "name": "Demo"}`), http.StatusCreated)
	id := held(t, b, "tester")

	s := want(t, call(t, h, "POST", "/v1/workspaces/demo/stories/"+id+"/instruction",
		`{"kind": "nudge", "text": "wrap up"}`), http.StatusOK)
	if s["kind"] != "nudge" || s["text"] != "wrap up" || s["by"] != "tester" || s["story"] != id || s["id"] == "" {
		t.Fatalf("instruction %v", s)
	}

	ack := want(t, call(t, h, "POST", "/v1/workspaces/demo/stories/"+id+"/instruction/ack",
		`{"id": "`+s["id"].(string)+`", "done": true}`), http.StatusNoContent)
	if ack != nil {
		t.Fatalf("ack answered %v", ack)
	}
	log := want(t, call(t, h, "GET", "/v1/workspaces/demo/stories/"+id+"/log", ""), http.StatusOK)["entries"].([]any)
	e := log[len(log)-1].(map[string]any)
	if e["kind"] != "note" || e["actor"] != "tester" || e["text"] != "Instruction nudge done" {
		t.Fatalf("log %v", e)
	}
}

func TestTheInstructionRoutesRefuseBadInput(t *testing.T) {
	h, b := newAPIWithBoard(t)
	want(t, call(t, h, "POST", "/v1/workspaces", `{"slug": "demo", "name": "Demo"}`), http.StatusCreated)
	id := held(t, b, "tester")
	path := "/v1/workspaces/demo/stories/" + id
	for _, c := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", path + "/instruction", `{"kind": "poke"}`, 400},
		{"POST", path + "/instruction", `{"kind": "nudge"}`, 400},
		{"POST", path + "/instruction", `{"kind": "nudge", "text": "x", "colour": 1}`, 400},
		{"POST", path + "/instruction", `{"kind": "reassign"}`, 400},
		{"POST", "/v1/workspaces/demo/stories/S-9/instruction", `{"kind": "pause"}`, 404},
		{"POST", "/v1/workspaces/demo/stories/S-9/instruction/ack", `{"id": "x", "done": true}`, 404},
	} {
		if w := call(t, h, c.method, c.path, c.body); w.Code != c.code {
			t.Errorf("%s %s: %d %s, want %d", c.path, c.body, w.Code, w.Body, c.code)
		}
	}
	// An instruction on the backlog is refused, and so is an ack of an id the
	// story does not carry.
	want(t, call(t, h, "POST", "/v1/workspaces/demo/stories", `{"title": "Waiting"}`), http.StatusCreated)
	if w := call(t, h, "POST", "/v1/workspaces/demo/stories/S-2/instruction", `{"kind": "pause"}`); w.Code != http.StatusConflict {
		t.Errorf("backlog pause: %d %s", w.Code, w.Body)
	}
	if w := call(t, h, "POST", path+"/instruction", `{"kind": "pause"}`); w.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", w.Code, w.Body)
	}
	open := openID(t, b, id)
	for _, body := range []string{`{}`, `{"id": "` + open + `"}`, `{"id": "deadbeef", "done": true}`} {
		if w := call(t, h, "POST", path+"/instruction/ack", body); w.Code != http.StatusConflict && w.Code != http.StatusBadRequest {
			t.Errorf("ack %s: %d %s", body, w.Code, w.Body)
		}
	}
	// A refusal without a reason is a bad request; with one, it answers.
	if w := call(t, h, "POST", path+"/instruction/ack", `{"id": "`+open+`"}`); w.Code != http.StatusBadRequest {
		t.Errorf("reasonless refusal: %d %s", w.Code, w.Body)
	}
	if w := call(t, h, "POST", path+"/instruction/ack",
		`{"id": "`+open+`", "reason": "building tests"}`); w.Code != http.StatusNoContent {
		t.Errorf("refusal: %d %s", w.Code, w.Body)
	}
}

func TestReassignOverHTTPNamesAnAgentOfTheHolder(t *testing.T) {
	h, b := newAPIWithBoard(t)
	want(t, call(t, h, "POST", "/v1/workspaces", `{"slug": "demo", "name": "Demo"}`), http.StatusCreated)
	id := held(t, b, "tester")
	if err := b.SetStaff("tester", []board.Agent{{ID: "a2"}}); err != nil {
		t.Fatal(err)
	}
	path := "/v1/workspaces/demo/stories/" + id + "/instruction"
	s := want(t, call(t, h, "POST", path, `{"kind": "reassign", "agent": "a2"}`), http.StatusOK)
	if s["kind"] != "reassign" || s["agent"] != "a2" {
		t.Fatalf("instruction %v", s)
	}
	if w := call(t, h, "POST", path, `{"kind": "reassign", "agent": "ghost"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown agent: %d %s", w.Code, w.Body)
	}
	got := want(t, call(t, h, "GET", "/v1/workspaces/demo/stories/"+id, ""), http.StatusOK)
	if got["taken_by"] != "tester" {
		t.Fatalf("story %v", got)
	}
}

// Only the program holding the story may answer its instructions; another
// program may post them.
func TestOnlyTheHolderAcknowledgesOverHTTP(t *testing.T) {
	h, b := newAPIWithBoard(t)
	want(t, call(t, h, "POST", "/v1/workspaces", `{"slug": "demo", "name": "Demo"}`), http.StatusCreated)
	id := held(t, b, "other")
	path := "/v1/workspaces/demo/stories/" + id
	if w := call(t, h, "POST", path+"/instruction", `{"kind": "pause"}`); w.Code != http.StatusOK {
		t.Fatalf("post: %d %s", w.Code, w.Body)
	}
	open := openID(t, b, id)
	if w := call(t, h, "POST", path+"/instruction/ack", `{"id": "`+open+`", "done": true}`); w.Code != http.StatusConflict {
		t.Fatalf("ack: %d %s", w.Code, w.Body)
	}
}
