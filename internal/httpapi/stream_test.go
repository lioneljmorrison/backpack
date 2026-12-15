package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
	"github.com/lioneljmorrison/backpack/internal/files"
	"github.com/lioneljmorrison/backpack/internal/health"
)

// withStreamDemo is a served board with workspace "demo", a story the tester
// program holds ("S-1", marked and taken), a staff roster for the tester and
// a files directory. It answers the handler, the board and the directory.
func withStreamDemo(t *testing.T) (http.Handler, *board.Board, string) {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir() + "/files"
	s, err := files.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	b.SetFiles(s)
	tester := func(string) (string, bool, error) { return "tester", true, nil }
	h := New(map[string]health.Check{}, tester, b, nil, nil, nil)
	want(t, call(t, h, "POST", "/v1/workspaces", `{"slug": "demo", "name": "Demo"}`), http.StatusCreated)
	want(t, call(t, h, "PUT", "/v1/programs/staff", `{"staff": [{"id": "a1", "name": "Alice", "role": "agent", "model": "m", "colour": "#abcdef", "answers_chat": false}]}`), http.StatusNoContent)
	s1 := want(t, call(t, h, "POST", "/v1/workspaces/demo/stories", `{"title": "Stream"}`), http.StatusCreated)
	yes := true
	if _, err := b.UpdateStory("demo", "tester", s1["id"].(string), board.StoryPatch{AutoBuild: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "tester", s1["id"].(string), board.StatusChange{To: board.InProgress, Take: true}); err != nil {
		t.Fatal(err)
	}
	call(t, h, "POST", "/v1/workspaces/demo/stories", `{"title": "Other"}`) // S-2, nobody holds
	return h, b, dir
}

const streamLine = `{"agent_id": "a1", "kind": "step", "text": "Read the plan"}`

func postStream(t *testing.T, h http.Handler, ws, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, h, "POST", "/v1/workspaces/"+ws+"/stories/"+id+"/stream", body)
}

func TestAProgramPostsWorkLinesOverHTTP(t *testing.T) {
	h, b, _ := withStreamDemo(t)
	w := postStream(t, h, "demo", "S-1", streamLine+"\n")
	want(t, w, http.StatusNoContent)
	ls, err := b.ReadWorkLines("demo", "S-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 1 || ls[0].AgentID != "a1" || ls[0].Kind != "step" || ls[0].Text != "Read the plan" || ls[0].Actor != "tester" || ls[0].At == "" {
		t.Fatalf("kept %+v", ls)
	}
}

func TestStreamRefusals(t *testing.T) {
	for _, c := range []struct {
		name     string
		ws, id   string
		body     string
		want     int
		names    string // what the refusal must name
		notNamed string // what it must never carry
	}{
		{"an unknown workspace is a 404 before a bad batch", "nope", "S-1", "{oops", http.StatusNotFound, "", ""},
		{"an unknown story is a 404 before a bad batch", "demo", "S-99", "{oops", http.StatusNotFound, "", ""},
		{"a story the program does not hold is a 409 before a bad batch", "demo", "S-2", "{oops", http.StatusConflict, "", ""},
		{"a bad line is a 400 naming the line", "demo", "S-1", streamLine + "\n{oops", http.StatusBadRequest, "line 2", ""},
		{"an unknown field is named", "demo", "S-1", streamLine + "\n" + `{"kind": "step", "extra": 1}`, http.StatusBadRequest, "extra", ""},
		{"the text is never echoed", "demo", "S-1", streamLine + "\n" + `{"agent_id": "nobody", "kind": "step", "text": "CONFIDENTIAL-MARKER-9f3"}`, http.StatusBadRequest, "agent_id", "CONFIDENTIAL-MARKER-9f3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, _, _ := withStreamDemo(t)
			w := postStream(t, h, c.ws, c.id, c.body)
			if w.Code != c.want {
				t.Fatalf("status %d, want %d; body %s", w.Code, c.want, w.Body)
			}
			if c.names != "" && !strings.Contains(w.Body.String(), c.names) {
				t.Fatalf("body %s does not name %q", w.Body, c.names)
			}
			if c.notNamed != "" && strings.Contains(w.Body.String(), c.notNamed) {
				t.Fatalf("body %s echoes %q", w.Body, c.notNamed)
			}
		})
	}
}

func TestAStreamBodyOverTheLimitIs413(t *testing.T) {
	h, _, _ := withStreamDemo(t)
	w := postStream(t, h, "demo", "S-1", strings.Repeat("a", board.MaxStreamBatch+1))
	want(t, w, http.StatusRequestEntityTooLarge)
}

func TestAStreamWriteFailureIsNotAccepted(t *testing.T) {
	h, _, dir := withStreamDemo(t)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	w := postStream(t, h, "demo", "S-1", streamLine+"\n")
	if w.Code == http.StatusNoContent {
		t.Fatal("a batch that could not be written was answered 204")
	}
	want(t, w, http.StatusInternalServerError)
}
