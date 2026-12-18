package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

// Fixtures are invented.

func TestAskingAndAnsweringAQuestionOverHTTP(t *testing.T) {
	h := withDemo(t)
	want(t, call(t, h, "POST", "/v1/workspaces/demo/stories", `{"title": "Pick a scheduler"}`), http.StatusCreated)

	s := want(t, call(t, h, "POST", "/v1/workspaces/demo/stories/S-1/question",
		`{"text": "Queue or cron?", "options": ["Queue", "Cron"]}`), http.StatusOK)
	q, _ := s["question"].(map[string]any)
	if s["status"] != "on_hold" || q["state"] != "open" || q["text"] != "Queue or cron?" || q["asked_by"] != "tester" || q["id"] == "" {
		t.Fatalf("story %v", s)
	}
	if _, leaked := q["message_id"]; leaked {
		t.Fatalf("question %v shows Telegram bookkeeping", q)
	}
	// It reads the same from get, and a stale question id is refused.
	got := want(t, call(t, h, "GET", "/v1/workspaces/demo/stories/S-1", ""), http.StatusOK)
	if got["question"].(map[string]any)["id"] != q["id"] {
		t.Fatalf("story %v", got)
	}
	if w := call(t, h, "POST", "/v1/workspaces/demo/stories/S-1/answer", `{"question": "stale", "option": 0}`); w.Code != http.StatusConflict {
		t.Fatalf("%d %s", w.Code, w.Body)
	}

	s = want(t, call(t, h, "POST", "/v1/workspaces/demo/stories/S-1/answer", `{"question": "`+q["id"].(string)+`", "option": 1}`), http.StatusOK)
	q = s["question"].(map[string]any)
	if s["status"] != "backlog" || q["state"] != "answered" || q["answer"] != "Cron" || q["answered_by"] != "tester" {
		t.Fatalf("story %v", s)
	}
	log := want(t, call(t, h, "GET", "/v1/workspaces/demo/stories/S-1/log", ""), http.StatusOK)["entries"].([]any)
	var decision map[string]any
	for _, e := range log {
		if m := e.(map[string]any); m["kind"] == "decision" {
			decision = m
		}
	}
	if decision["text"] != "Queue or cron? → Cron" || decision["reason"] != "Answered over the API" {
		t.Fatalf("decision %v", decision)
	}
}

func TestAnsweringInFreeTextAndTheRefusalsOverHTTP(t *testing.T) {
	h := withDemo(t)
	want(t, call(t, h, "POST", "/v1/workspaces/demo/stories", `{"title": "A"}`), http.StatusCreated)
	for _, c := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "/v1/workspaces/demo/stories/S-1/answer", `{"text": "x"}`, 409}, // nothing asked
		{"POST", "/v1/workspaces/demo/stories/S-1/question", `{"text": "Q?", "options": ["A"]}`, 400},
		{"POST", "/v1/workspaces/demo/stories/S-1/question", `{"text": "Q?", "options": ["A", "B"], "colour": 1}`, 400},
		{"POST", "/v1/workspaces/demo/stories/S-1/question", `{"text": "{\"text\":\"Q?\"}", "options": ["A", "B"]}`, 400}, // a serialised payload
		{"POST", "/v1/workspaces/demo/stories/S-9/question", `{"text": "Q?", "options": ["A", "B"]}`, 404},
		{"POST", "/v1/workspaces/demo/stories/S-9/answer", `{"text": "x"}`, 404},
		{"POST", "/v1/workspaces/demo/stories/S-1/question", `{"text": "Q?", "options": ["A", "B"]}`, 200},
		{"POST", "/v1/workspaces/demo/stories/S-1/question", `{"text": "Q?", "options": ["A", "B"]}`, 409}, // on hold
		{"POST", "/v1/workspaces/demo/stories/S-1/answer", `{}`, 400},
		{"POST", "/v1/workspaces/demo/stories/S-1/answer", `{"option": 5}`, 400},
		{"POST", "/v1/workspaces/demo/stories/S-1/answer", `{"option": 0, "text": "x"}`, 400},
		{"POST", "/v1/workspaces/demo/stories/S-1/answer", `{"text": "Neither, ask again next week"}`, 200},
		{"POST", "/v1/workspaces/demo/stories/S-1/answer", `{"text": "again"}`, 409},
	} {
		if w := call(t, h, c.method, c.path, c.body); w.Code != c.code {
			t.Errorf("%s %s: %d %s, want %d", c.path, c.body, w.Code, w.Body, c.code)
		}
	}
	got := want(t, call(t, h, "GET", "/v1/workspaces/demo/stories/S-1", ""), http.StatusOK)
	if got["question"].(map[string]any)["answer"] != "Neither, ask again next week" {
		t.Fatalf("story %v", got)
	}
}

func TestWhereAreWeOverHTTPListsOpenQuestions(t *testing.T) {
	h := withDemo(t)
	want(t, call(t, h, "POST", "/v1/workspaces/demo/stories", `{"title": "A"}`), http.StatusCreated)
	want(t, call(t, h, "POST", "/v1/workspaces/demo/stories/S-1/question", `{"text": "Q?", "options": ["A", "B"]}`), http.StatusOK)
	w := call(t, h, "GET", "/v1/workspaces/demo/status", "")
	if !strings.Contains(w.Body.String(), `"questions":[{`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
