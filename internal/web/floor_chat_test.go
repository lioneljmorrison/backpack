package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// chatFloorSite serves the pages over a board with workspace "demo" and
// "prog" holding a roster whose first agent answers the chat, with the
// programs tracker the panel asks about connections.
func chatFloorSite(t *testing.T) (http.Handler, *board.Board, *live.Programs) {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	hub := live.New()
	b.OnChange(hub.Publish)
	b.OnAgents(hub.PublishAgent)
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}))
	if err := b.SetStaff("prog", []board.Agent{
		{ID: "a1", Name: "Alice", Role: "agent", AnswersChat: true},
	}); err != nil {
		t.Fatal(err)
	}
	programs := live.NewPrograms(func(ws, program string) error { return nil }, live.GiveBackAfter)
	t.Cleanup(programs.Close)
	return New(known, b, nil, hub, nil, nil, nil, programs), b, programs
}

// TestFloorShowsConversation: the floor page reads the company-wide
// conversation and shows it in the panel, oldest first.
func TestFloorShowsConversation(t *testing.T) {
	h, b, _ := chatFloorSite(t)
	if _, err := b.ChatPost("tester", "What is next?"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ChatPost("tester", "How are the stories going?"); err != nil {
		t.Fatal(err)
	}
	w := get(h, "/", "bp_good")
	if w.Code != http.StatusOK {
		t.Fatalf("the floor answered %d", w.Code)
	}
	body := w.Body.String()
	first := strings.Index(body, "What is next?")
	second := strings.Index(body, "How are the stories going?")
	if first < 0 || second < 0 {
		t.Fatalf("the page does not show the conversation:\n%s", body)
	}
	if first > second {
		t.Fatal("the conversation shows out of order, oldest last")
	}
}

// TestFloorShowsWaitingNote: a message waits and no program whose staff
// includes a chat-answering agent is connected, so the panel says so.
func TestFloorShowsWaitingNote(t *testing.T) {
	h, b := floorSite(t) // "prog"'s roster answers no chat
	if _, err := b.ChatPost("tester", "Any news?"); err != nil {
		t.Fatal(err)
	}
	w := get(h, "/", "bp_good")
	body := w.Body.String()
	if !strings.Contains(body, chatWaitingNote) {
		t.Fatalf("the page does not show the waiting note:\n%s", body)
	}
}

// TestFloorNoNoteWhenChatProgramConnected: the note is computed when the
// page renders. It shows while the chat-capable program is disconnected
// and is gone once its jobs connection opens.
func TestFloorNoNoteWhenChatProgramConnected(t *testing.T) {
	h, b, programs := chatFloorSite(t)
	if _, err := b.ChatPost("tester", "Any news?"); err != nil {
		t.Fatal(err)
	}
	w := get(h, "/", "bp_good")
	if !strings.Contains(w.Body.String(), chatWaitingNote) {
		t.Fatal("the waiting note was missing while the chat-capable program was disconnected")
	}
	done := programs.Connect("demo", "prog")
	defer done()
	w = get(h, "/", "bp_good")
	if strings.Contains(w.Body.String(), chatWaitingNote) {
		t.Fatal("the waiting note showed while a chat-capable program was connected")
	}
}

// TestTheAskButtonSitsInTheFloorsHeaderRow: the button that opens the chat
// is part of the header row, so it floats over nothing on the floor.
func TestTheAskButtonSitsInTheFloorsHeaderRow(t *testing.T) {
	h, _, _ := chatFloorSite(t)
	_, rest, ok := strings.Cut(get(h, "/", "bp_good").Body.String(), `<div class="floor-head">`)
	head, _, done := strings.Cut(rest, "</div>")
	if !ok || !done {
		t.Fatal("the floor has no header row")
	}
	for _, want := range []string{`data-chat-toggle`, `data-chat-badge`} {
		if !strings.Contains(head, want) {
			t.Errorf("the header row lacks %s:\n%s", want, head)
		}
	}
}
