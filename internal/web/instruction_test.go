package web

// Fixtures are invented.

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A desk holding a story carries the instruction controls on its panel: a
// nudge field, pause and resume buttons, and a reassign field for another
// agent of the program.
func TestTheShoulderPanelCarriesInstructionControls(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	// A kept line is what puts the story in the agent's heartbeat.
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	sec := shoulderOf(t, get(h, "/", "bp_good").Body.String(), "a1")
	for _, want := range []string{
		`action="/w/demo/stories/` + id + `/instruction"`,
		`name="text" maxlength="1000"`,
		`name="kind" value="nudge"`,
		`name="kind" value="pause"`,
		`name="kind" value="resume"`,
		`name="agent"`,
		`name="kind" value="reassign"`,
	} {
		if !strings.Contains(sec, want) {
			t.Fatalf("the panel of a taken story lacks %q; panel %s", want, sec)
		}
	}
}

// A desk holding no story opens a panel too (S-166), but it carries no
// instruction controls: the nudge, pause, resume and reassign forms are
// server-rendered only for a story the agent holds.
func TestTheFloorPanelCarriesNoControlsForAnEmptyDesk(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	page := get(h, "/", "bp_good").Body.String()
	// a1 holds the story; a2 is story-less.
	sec := shoulderOf(t, page, "a2")
	for _, want := range []string{
		`action="/w/demo/stories/` + id + `/instruction"`,
		`name="kind" value="nudge"`,
		`name="kind" value="pause"`,
		`name="kind" value="resume"`,
		`name="kind" value="reassign"`,
	} {
		if strings.Contains(sec, want) {
			t.Fatalf("a desk holding no story carries the control %q; panel %s", want, sec)
		}
	}
}

// The panel posts an instruction as the signed-in tester and shows what is
// open: the nudge with its words, a pause, and a reassign naming the agent.
func TestTheFloorPanelPostsInstructionsAndShowsThem(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	path := "/w/demo/stories/" + id + "/instruction"

	page := act(t, h, path, url.Values{"kind": {"nudge"}, "text": {"wrap up"}}, "/")
	sec := shoulderOf(t, page, "a1")
	for _, want := range []string{"instr-nudge", "wrap up"} {
		if !strings.Contains(sec, want) {
			t.Fatalf("the panel does not show the open nudge %q; panel %s", want, sec)
		}
	}

	page = act(t, h, path, url.Values{"kind": {"pause"}}, "/")
	sec = shoulderOf(t, page, "a1")
	if !strings.Contains(sec, "instr-pause") {
		t.Fatalf("the panel does not show the open pause; panel %s", sec)
	}
	if !strings.Contains(sec, "wrap up") {
		t.Fatalf("a pause dropped the open nudge; panel %s", sec)
	}

	page = act(t, h, path, url.Values{"kind": {"resume"}}, "/")
	sec = shoulderOf(t, page, "a1")
	if strings.Contains(sec, "instr-pause") {
		t.Fatalf("a resume left the pause open; panel %s", sec)
	}
	if !strings.Contains(sec, "wrap up") {
		t.Fatalf("a resume dropped the open nudge; panel %s", sec)
	}

	page = act(t, h, path, url.Values{"kind": {"reassign"}, "agent": {"a2"}}, "/")
	sec = shoulderOf(t, page, "a1")
	if !strings.Contains(sec, "instr-reassign") || !strings.Contains(sec, "a2") {
		t.Fatalf("the panel does not show the reassign to a2; panel %s", sec)
	}
}

// The panel answers an instruction the program has acknowledged: the open
// one leaves the panel and its outcome rides there in its place.
func TestTheFloorPanelShowsAnAnsweredInstruction(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Instruct("demo", "tester", id, board.NewInstruction{Kind: board.Pause}); err != nil {
		t.Fatal(err)
	}
	sec := shoulderOf(t, get(h, "/", "bp_good").Body.String(), "a1")
	if !strings.Contains(sec, "instr-pause") {
		t.Fatalf("the panel does not show the open pause; panel %s", sec)
	}
	open := must[board.InstructionView](t)(b.InstructionView("demo", id)).Open
	if len(open) != 1 {
		t.Fatalf("the pause is not open: %+v", open)
	}
	if err := b.AckInstruction("demo", "prog", id, board.Ack{ID: open[0].ID, Done: true}); err != nil {
		t.Fatal(err)
	}
	sec = shoulderOf(t, get(h, "/", "bp_good").Body.String(), "a1")
	if strings.Contains(sec, "instr-pause") {
		t.Fatalf("an answered pause is still open on the panel; panel %s", sec)
	}
	if !strings.Contains(sec, "pause done") || !strings.Contains(sec, "instr-outcome") {
		t.Fatalf("the panel does not carry the outcome; panel %s", sec)
	}
}

// A bad instruction is refused with its reason in the flash, and posts
// nothing.
func TestTheFloorPanelRefusesABadInstruction(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	path := "/w/demo/stories/" + id + "/instruction"

	page := act(t, h, path, url.Values{"kind": {"poke"}}, "/")
	if !strings.Contains(page, "kind is nudge, pause, resume or reassign") {
		t.Fatalf("the refusal is not carried on the page; body %s", page)
	}
	v := must[board.InstructionView](t)(b.InstructionView("demo", id))
	if len(v.Open) != 0 || v.Last != nil {
		t.Fatalf("a refused instruction posted anyway: %+v", v)
	}

	// A reassign names an agent of the holding program's roster only.
	page = act(t, h, path, url.Values{"kind": {"reassign"}, "agent": {"ghost"}}, "/")
	if !strings.Contains(page, "ghost is not an agent of prog") {
		t.Fatalf("the refusal is not carried on the page; body %s", page)
	}
	if w := post(h, host, path, "bp_good", url.Values{"kind": {"reassign"}, "agent": {"ghost"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("a refused reassign answered %d, want a redirect", w.Code)
	}
}
