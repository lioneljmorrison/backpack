package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// --- S-125: a story's work lines can be read back over HTTP ---

func getStream(t *testing.T, h http.Handler, ws, id, query string) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, h, "GET", "/v1/workspaces/"+ws+"/stories/"+id+"/stream"+query, "")
}

// lineTexts answers the texts of a "lines" answer, in order.
func lineTexts(t *testing.T, v any) []string {
	t.Helper()
	ls, ok := v.([]any)
	if !ok {
		t.Fatalf("lines %v", v)
	}
	out := []string{}
	for _, l := range ls {
		m, _ := l.(map[string]any)
		s, _ := m["text"].(string)
		out = append(out, s)
	}
	return out
}

func TestWorkLinesAreReadBackNewestFirstOverHTTP(t *testing.T) {
	h, _, _ := withStreamDemo(t)
	want(t, postStream(t, h, "demo", "S-1", streamLine+"\n"), http.StatusNoContent)
	stage := `{"agent_id": "a1", "kind": "stage", "text": "Running the tests", "stage": "tests", "try": 2}`
	want(t, postStream(t, h, "demo", "S-1", stage+"\n"), http.StatusNoContent)
	body := want(t, getStream(t, h, "demo", "S-1", ""), http.StatusOK)
	ls, ok := body["lines"].([]any)
	if !ok || len(ls) != 2 {
		t.Fatalf("body %v", body)
	}
	newest, _ := ls[0].(map[string]any)
	if newest["agent_id"] != "a1" || newest["kind"] != "stage" || newest["text"] != "Running the tests" ||
		newest["stage"] != "tests" || newest["try"] != float64(2) || newest["actor"] != "tester" {
		t.Fatalf("the newest line is %v", newest)
	}
	if at, _ := newest["at"].(string); at == "" {
		t.Fatalf("the newest line has no at: %v", newest)
	}
	second, _ := ls[1].(map[string]any)
	if second["text"] != "Read the plan" {
		t.Fatalf("the second line is %v", second)
	}
	if _, ok := second["stage"]; ok {
		t.Fatalf("a non-stage line carries stage: %v", second)
	}
	if _, ok := second["try"]; ok {
		t.Fatalf("a non-stage line carries try: %v", second)
	}
}

func TestWorkLinesArePagedOverHTTP(t *testing.T) {
	h, _, _ := withStreamDemo(t)
	var sb strings.Builder
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&sb, `{"agent_id": "a1", "kind": "output", "text": "line-%d"}`+"\n", i)
	}
	want(t, postStream(t, h, "demo", "S-1", sb.String()), http.StatusNoContent)
	for _, c := range []struct {
		query string
		want  []string
	}{
		{"", []string{"line-5", "line-4", "line-3", "line-2", "line-1"}},
		{"?limit=2", []string{"line-5", "line-4"}},
		{"?offset=2&limit=2", []string{"line-3", "line-2"}},
		{"?offset=99", nil},
	} {
		t.Run(c.query, func(t *testing.T) {
			body := want(t, getStream(t, h, "demo", "S-1", c.query), http.StatusOK)
			got := lineTexts(t, body["lines"])
			if len(got) != len(c.want) {
				t.Fatalf("read %v, want %v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("read %v, want %v", got, c.want)
				}
			}
		})
	}
}

func TestBadPagingIsA400(t *testing.T) {
	h, _, _ := withStreamDemo(t)
	for _, q := range []string{
		"?offset=x", "?offset=-1", "?offset=1.5", "?offset=0&offset=1",
		"?limit=0", "?limit=1001", "?limit=x", "?limit=1&limit=2",
	} {
		w := getStream(t, h, "demo", "S-1", q)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s answered %d, want 400; body %s", q, w.Code, w.Body)
		}
	}
}

func TestTheEmptyReadsOverHTTP(t *testing.T) {
	h, b, _ := withStreamDemo(t)
	// A story with no lines.
	body := want(t, getStream(t, h, "demo", "S-2", ""), http.StatusOK)
	if ls, _ := body["lines"].([]any); len(ls) != 0 {
		t.Fatalf("a story with no lines read %v", body["lines"])
	}
	// A page past the end.
	want(t, postStream(t, h, "demo", "S-1", streamLine+"\n"), http.StatusNoContent)
	body = want(t, getStream(t, h, "demo", "S-1", "?offset=5"), http.StatusOK)
	if ls, _ := body["lines"].([]any); len(ls) != 0 {
		t.Fatalf("a page past the end read %v", body["lines"])
	}
	// A completed story reads empty.
	if _, err := b.SetStatus("demo", "tester", "S-1", board.StatusChange{To: board.InReview}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "tester", "S-1", board.StatusChange{To: board.Merged}); err != nil {
		t.Fatal(err)
	}
	body = want(t, getStream(t, h, "demo", "S-1", ""), http.StatusOK)
	if ls, _ := body["lines"].([]any); len(ls) != 0 {
		t.Fatalf("a completed story read %v", body["lines"])
	}
}

func TestAnUnknownWorkspaceOrStoryIsA404OverHTTP(t *testing.T) {
	h, _, _ := withStreamDemo(t)
	want(t, getStream(t, h, "nope", "S-1", ""), http.StatusNotFound)
	want(t, getStream(t, h, "demo", "S-99", ""), http.StatusNotFound)
}

func TestAReadSkipsATornLastLine(t *testing.T) {
	h, _, dir := withStreamDemo(t)
	want(t, postStream(t, h, "demo", "S-1", streamLine+"\n"), http.StatusNoContent)
	f, err := os.OpenFile(filepath.Join(dir, "stream-demo-S-1"), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"agent_id": "a1", "kin`); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	body := want(t, getStream(t, h, "demo", "S-1", ""), http.StatusOK)
	if got := lineTexts(t, body["lines"]); len(got) != 1 || got[0] != "Read the plan" {
		t.Fatalf("read %v, want the one whole line", got)
	}
}
