package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

func TestAStoryEffortOverHTTP(t *testing.T) {
	h := withDemo(t)
	const stories = "/v1/workspaces/demo/stories"
	sized := want(t, call(t, h, "POST", stories, `{"title":"Sized","effort":5}`), http.StatusCreated)
	if sized["effort"] != float64(5) {
		t.Fatalf("added %v", sized)
	}
	unsized := want(t, call(t, h, "POST", stories, `{"title":"Unsized"}`), http.StatusCreated)
	if _, ok := unsized["effort"]; ok {
		t.Fatalf("a story with no number shows one: %v", unsized)
	}
	if got := want(t, call(t, h, "PATCH", stories+"/S-1", `{"effort":8}`), http.StatusOK); got["effort"] != float64(8) {
		t.Fatalf("changed %v", got)
	}
	cleared := want(t, call(t, h, "PATCH", stories+"/S-1", `{"effort":0}`), http.StatusOK)
	if _, ok := cleared["effort"]; ok {
		t.Fatalf("cleared, still shows: %v", cleared)
	}
	for _, c := range [][3]string{
		{"POST", stories, `{"title":"X","effort":4}`},
		{"POST", stories, `{"title":"X","effort":2.5}`},
		{"PATCH", stories + "/S-1", `{"effort":4}`},
		{"PATCH", stories + "/S-1", `{"effort":"3"}`},
	} {
		got := want(t, call(t, h, c[0], c[1], c[2]), http.StatusBadRequest)
		if msg, _ := got["error"].(string); !strings.Contains(msg, "effort") {
			t.Fatalf("%s %s: %v", c[0], c[2], got)
		}
	}
}
