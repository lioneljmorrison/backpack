package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// seedProposed adds S-1 to phase 1 as a proposed story, as an agent would.
func seedProposed(t *testing.T, b *board.Board) {
	t.Helper()
	if _, err := b.AddStory("demo", "agent", board.NewStory{Title: "Proposed", Phase: 1, Proposed: true, Reasoning: "found it"}); err != nil {
		t.Fatal(err)
	}
}

func TestApprovingAPhaseOverHTTPMovesAndMarksItsStories(t *testing.T) {
	h, b := newAPIWithBoard(t)
	want(t, call(t, h, "POST", "/v1/workspaces", `{"slug": "demo", "name": "Demo"}`), http.StatusCreated)
	want(t, call(t, h, "POST", "/v1/workspaces/demo/phases", `{"title": "One"}`), http.StatusCreated)
	seedProposed(t, b)
	want(t, call(t, h, "POST", "/v1/workspaces/demo/stories", `{"title": "Second", "phase": 1}`), http.StatusCreated)

	p := want(t, call(t, h, "POST", "/v1/workspaces/demo/phases/1/approve",
		`{"stories": ["S-1", "S-2"], "follow_up_limit": 4}`), http.StatusOK)
	a, _ := p["approval"].(map[string]any)
	if a["by"] != "tester" || a["follow_up_limit"] != float64(4) || a["follow_ups"] != float64(0) || a["at"] == "" {
		t.Fatalf("phase %v", p)
	}
	s := want(t, call(t, h, "GET", "/v1/workspaces/demo/stories/S-1", ""), http.StatusOK)
	if s["status"] != "backlog" || s["auto_build"] != true {
		t.Fatalf("story %v", s)
	}
	// The phase reads the same through get and list.
	got := want(t, call(t, h, "GET", "/v1/workspaces/demo/phases/1", ""), http.StatusOK)
	if got["approval"] == nil {
		t.Fatalf("get phase %v", got)
	}
	list := want(t, call(t, h, "GET", "/v1/workspaces/demo/phases", ""), http.StatusOK)
	if first := list["phases"].([]any)[0].(map[string]any); first["approval"] == nil {
		t.Fatalf("list phases %v", list)
	}
}

func TestApprovingAPhaseRefusesTheWholeRequestWith409NamingTheStory(t *testing.T) {
	h, b := newAPIWithBoard(t)
	want(t, call(t, h, "POST", "/v1/workspaces", `{"slug": "demo", "name": "Demo"}`), http.StatusCreated)
	want(t, call(t, h, "POST", "/v1/workspaces/demo/phases", `{"title": "One"}`), http.StatusCreated)
	seedProposed(t, b)
	w := call(t, h, "POST", "/v1/workspaces/demo/phases/1/approve", `{"stories": ["S-1", "S-9"]}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "S-9") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if s := want(t, call(t, h, "GET", "/v1/workspaces/demo/stories/S-1", ""), http.StatusOK); s["status"] != "proposed" {
		t.Fatalf("story moved %v", s)
	}
}

func TestApprovingAPhaseOverHTTPChecksItsInput(t *testing.T) {
	h := withDemo(t)
	want(t, call(t, h, "POST", "/v1/workspaces/demo/phases", `{"title": "One"}`), http.StatusCreated)
	for _, c := range []struct {
		path, body string
		code       int
	}{
		{"/v1/workspaces/demo/phases/one/approve", `{}`, 400},
		{"/v1/workspaces/demo/phases/1/approve", `{"stories": [], "colour": 1}`, 400},
		{"/v1/workspaces/demo/phases/1/approve", `{"follow_up_limit": -1}`, 400},
		{"/v1/workspaces/demo/phases/1/approve", `{"follow_up_limit": 101}`, 400},
		{"/v1/workspaces/demo/phases/7/approve", `{}`, 404},
		{"/v1/workspaces/demo/phases/7/withdraw", ``, 404},
		{"/v1/workspaces/demo/phases/1/withdraw", ``, 409}, // not approved
	} {
		if w := call(t, h, "POST", c.path, c.body); w.Code != c.code {
			t.Errorf("%s %s: %d %s, want %d", c.path, c.body, w.Code, w.Body, c.code)
		}
	}
}

func TestWithdrawingAPhaseOverHTTPClearsTheApproval(t *testing.T) {
	h := withDemo(t)
	want(t, call(t, h, "POST", "/v1/workspaces/demo/phases", `{"title": "One"}`), http.StatusCreated)
	want(t, call(t, h, "POST", "/v1/workspaces/demo/phases/1/approve", `{}`), http.StatusOK)
	p := want(t, call(t, h, "POST", "/v1/workspaces/demo/phases/1/withdraw", ``), http.StatusOK)
	if p["approval"] != nil {
		t.Fatalf("phase %v", p)
	}
}

func TestAFollowUpOverHTTPGoesAheadInAnApprovedPhaseAndIsProposedOtherwise(t *testing.T) {
	h := withDemo(t)
	want(t, call(t, h, "POST", "/v1/workspaces/demo/phases", `{"title": "One"}`), http.StatusCreated)
	want(t, call(t, h, "POST", "/v1/workspaces/demo/stories", `{"title": "Build", "phase": 1}`), http.StatusCreated)
	found := `{"title": "Found", "found_in": "S-1", "follow_up_reason": "a missing check"}`
	if s := want(t, call(t, h, "POST", "/v1/workspaces/demo/stories", found), http.StatusCreated); s["status"] != "proposed" {
		t.Fatalf("before approval %v", s)
	}
	want(t, call(t, h, "POST", "/v1/workspaces/demo/phases/1/approve", `{"follow_up_limit": 1}`), http.StatusOK)
	s := want(t, call(t, h, "POST", "/v1/workspaces/demo/stories", found), http.StatusCreated)
	if s["status"] != "backlog" || s["auto_build"] != true || s["phase"] != float64(1) {
		t.Fatalf("approved %v", s)
	}
	if s := want(t, call(t, h, "POST", "/v1/workspaces/demo/stories", found), http.StatusCreated); s["status"] != "proposed" {
		t.Fatalf("over the limit %v", s)
	}
	if w := call(t, h, "POST", "/v1/workspaces/demo/stories", `{"title": "Found", "follow_up_reason": "why"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("without found_in: %d %s", w.Code, w.Body)
	}
}

func TestAnApprovalCanBeSentThroughAnHTTPBatchAsTheCaller(t *testing.T) {
	h := withDemo(t)
	want(t, call(t, h, "POST", "/v1/workspaces/demo/phases", `{"title": "One"}`), http.StatusCreated)
	rs := batch(t, h, `{"method": "POST", "path": "phases/1/approve", "body": {}}`)
	if status(rs[0]) != http.StatusOK || body(rs[0])["approval"] == nil {
		t.Fatalf("batch %v", rs[0])
	}
}
