package web

// Fixtures are invented.

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// wantButton checks which of Pause and Resume the panel shows: the other's
// form is there, hidden.
func wantButton(t *testing.T, sec, shown string) {
	t.Helper()
	for _, kind := range []string{"pause", "resume"} {
		open := `<form class="shoulder-form" data-act="` + kind + `"`
		_, rest, ok := strings.Cut(sec, open)
		tag, _, closed := strings.Cut(rest, ">")
		if !ok || !closed {
			t.Fatalf("the panel has no %s form; panel %s", kind, sec)
		}
		if hidden := strings.HasSuffix(tag, " hidden"); hidden == (kind == shown) {
			t.Fatalf("the %s form hidden = %v, want %s shown; panel %s", kind, hidden, shown, sec)
		}
	}
}

// A running story offers Pause; once a pause is asked it offers Resume and
// says the pause is asked, and once the pause is taken it still offers
// Resume; a resume turns it back.
func TestTheDeskOffersPauseOrResume(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	path := "/w/demo/stories/" + id + "/instruction"
	wantButton(t, shoulderOf(t, get(h, "/", "bp_good").Body.String(), "a1"), "pause")

	sec := shoulderOf(t, act(t, h, path, url.Values{"kind": {"pause"}}, "/"), "a1")
	wantButton(t, sec, "resume")
	if !strings.Contains(sec, "<strong>pause</strong> asked") {
		t.Fatalf("an untaken pause does not say asked; panel %s", sec)
	}

	open := must[board.InstructionView](t)(b.InstructionView("demo", id)).Open
	if err := b.AckInstruction("demo", "prog", id, board.Ack{ID: open[0].ID, Done: true}); err != nil {
		t.Fatal(err)
	}
	wantButton(t, shoulderOf(t, get(h, "/", "bp_good").Body.String(), "a1"), "resume")

	sec = shoulderOf(t, act(t, h, path, url.Values{"kind": {"resume"}}, "/"), "a1")
	wantButton(t, sec, "pause")
	if !strings.Contains(sec, "<strong>resume</strong> asked") {
		t.Fatalf("an untaken resume does not say asked; panel %s", sec)
	}
}

// A lines stream opened on a story that has been told something starts with
// the view as it stands, so a panel rendered before it was told agrees.
func TestTheLinesStreamOpensWithTheStandingView(t *testing.T) {
	h, b, _ := feedSite(t)
	feedStaff(t, b)
	id := heldStoryIn(t, b, "demo", "Watched")
	if _, err := b.Instruct("demo", "tester", id, board.NewInstruction{Kind: board.Pause}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/w/demo/stories/"+id+"/lines", "bp_good")
	ev, data := nextEvent(t, lines)
	var v board.InstructionView
	if ev != "instruction" || json.Unmarshal([]byte(data), &v) != nil || !v.Paused {
		t.Fatalf("the stream opened with %q %s, want the paused view", ev, data)
	}
}
