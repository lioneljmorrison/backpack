package httpapi

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// post sends a request as the program holding token and answers the status.
func (r *jobsRig) post(t *testing.T, token, path, body string) int {
	t.Helper()
	req, _ := http.NewRequest("POST", r.srv.URL+"/v1/workspaces/demo/"+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (r *jobsRig) take(t *testing.T, token, id string) {
	t.Helper()
	if code := r.post(t, token, "stories/"+id+"/status", `{"to": "in_progress", "take": true}`); code != http.StatusOK {
		t.Fatalf("take: status %d", code)
	}
}

func (r *jobsRig) wantGiveBack(t *testing.T, program string) {
	t.Helper()
	select {
	case got := <-r.gave:
		if got != program {
			t.Fatalf("gave back %q's stories, want %q's", got, program)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%s's stories were not given back", program)
	}
}

func (r *jobsRig) wantNoGiveBack(t *testing.T) {
	t.Helper()
	select {
	case got := <-r.gave:
		t.Fatalf("%q's stories were given back", got)
	case <-time.After(3 * giveBackWait):
	}
}

func (r *jobsRig) wantStory(t *testing.T, id, status, holder string) {
	t.Helper()
	s, err := r.b.Story("demo", id)
	if err != nil || s.Status != status || s.TakenBy != holder || !s.AutoBuild {
		t.Fatalf("story %+v, %v; want %s held by %q, still marked", s, err, status, holder)
	}
}

func TestADisconnectedProgramsStoryGoesBackAfterTheWaitAndAConnectedOnesStays(t *testing.T) {
	r := newJobsRig(t)
	gone, kept := r.story(t, "gone", true), r.story(t, "kept", true)
	a, b := r.open(t, "bp_a"), r.open(t, "bp_b")
	a.mustList(t)
	b.mustList(t)
	r.take(t, "bp_a", gone)
	r.take(t, "bp_b", kept)

	a.close()
	a.wantEnd(t)
	r.wantGiveBack(t, "prog-a")
	r.wantStory(t, gone, board.Backlog, "")
	r.wantStory(t, kept, board.InProgress, "prog-b")
	r.wantNoGiveBack(t) // prog-b stayed connected
}

func TestReconnectingBeforeTheWaitEndsKeepsTheStory(t *testing.T) {
	r := newJobsRig(t)
	id := r.story(t, "work", true)
	a := r.open(t, "bp_a")
	a.mustList(t)
	r.take(t, "bp_a", id)
	a.close()
	a.wantEnd(t)
	r.open(t, "bp_a").mustList(t)
	r.wantNoGiveBack(t)
	r.wantStory(t, id, board.InProgress, "prog-a")
}

func TestATakeWithoutAConnectionStartsTheWaitAlsoThroughBatch(t *testing.T) {
	r := newJobsRig(t)
	one, two := r.story(t, "one", true), r.story(t, "two", true)
	r.take(t, "bp_a", one)
	r.wantGiveBack(t, "prog-a")
	r.wantStory(t, one, board.Backlog, "")

	body := `{"requests": [{"method": "POST", "path": "stories/` + two + `/status", "body": {"to": "in_progress", "take": true}}]}`
	if code := r.post(t, "bp_b", "batch", body); code != http.StatusOK {
		t.Fatalf("batch: status %d", code)
	}
	r.wantStory(t, two, board.InProgress, "prog-b")
	r.wantGiveBack(t, "prog-b")
	r.wantStory(t, two, board.Backlog, "")
}

func TestARefusedTakeStartsNoWait(t *testing.T) {
	r := newJobsRig(t)
	plain := r.story(t, "not marked", false)
	if code := r.post(t, "bp_a", "stories/"+plain+"/status", `{"to": "in_progress", "take": true}`); code != http.StatusConflict {
		t.Fatalf("status %d, want 409", code)
	}
	r.wantNoGiveBack(t)
}
