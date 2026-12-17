package web

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// openChat consumes events until the opening's chat event arrives, so a test
// looks past the agents (and anything else) the opening carries first.
func openChat(t *testing.T, lines <-chan string) string {
	t.Helper()
	for {
		ev, data := nextEvent(t, lines)
		if ev == "chat" {
			return data
		}
	}
}

// The opening carries the whole conversation, so a reconnect rebuilds the
// panel from it: every kept message, in order, with its content.
func TestFeedChatOpeningCarriesConversation(t *testing.T) {
	h, b, _ := feedSite(t)
	for _, text := range []string{"What is next?", "Where are we?"} {
		if _, err := b.ChatPost("tester", text); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	lines := watch(t, srv, "/events", "bp_good")

	data := openChat(t, lines)
	var got []board.ChatEntry
	if err := json.Unmarshal([]byte(data), &got); err != nil {
		t.Fatalf("the opening does not carry the conversation: %v (%s)", err, data)
	}
	if len(got) != 2 {
		t.Fatalf("opening carried %d messages, want 2: %s", len(got), data)
	}
	for i, want := range []struct {
		seq  int
		text string
	}{
		{1, "What is next?"},
		{2, "Where are we?"},
	} {
		if got[i].Seq != want.seq || got[i].Text != want.text || got[i].Actor != "tester" || got[i].Answered {
			t.Errorf("message %d: %+v, want seq %d %q by tester, unanswered", i, got[i], want.seq, want.text)
		}
	}
}

// staffChat puts a chat-answering agent on "prog"'s staff, so the program
// may answer the conversation.
func staffChat(t *testing.T, b *board.Board) {
	t.Helper()
	if err := b.SetStaff("prog", []board.Agent{
		{ID: "a1", Name: "Alice", Role: "agent", AnswersChat: true},
	}); err != nil {
		t.Fatal(err)
	}
}

// The opening conversation carries the kept answer lines with their message:
// a reconnect rebuilds the panel with the answers already given.
func TestFeedChatOpeningCarriesLines(t *testing.T) {
	h, b, _ := feedSite(t)
	staffChat(t, b)
	sent, err := b.ChatPost("tester", "What is next?")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.PostChatLines("prog", sent.Seq,
		[]byte(`{"agent_id":"a1","text":"Building it now."}`+"\n")); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	lines := watch(t, srv, "/events", "bp_good")

	data := openChat(t, lines)
	var got []board.ChatEntry
	if err := json.Unmarshal([]byte(data), &got); err != nil {
		t.Fatalf("the opening does not carry the conversation: %v (%s)", err, data)
	}
	if len(got) != 1 || len(got[0].Lines) != 1 {
		t.Fatalf("opening carried %s, want one message with one line", data)
	}
	l := got[0].Lines[0]
	if l.Seq != 1 || l.AgentID != "a1" || l.Text != "Building it now." || l.At == "" {
		t.Errorf("line %+v, want seq 1 by a1 %q with a time", l, "Building it now.")
	}
}

// After the opening, one event per accepted batch of answer lines, as
// chat-line, carrying the lines and the message they answer.
func TestFeedChatLineEvent(t *testing.T) {
	h, b, _ := feedSite(t)
	staffChat(t, b)
	sent, err := b.ChatPost("tester", "What is next?")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	lines := watch(t, srv, "/events", "bp_good")
	openChat(t, lines)

	kept, err := b.PostChatLines("prog", sent.Seq,
		[]byte(`{"agent_id":"a1","text":"Building it now."}`+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	ev, data := nextEvent(t, lines)
	if ev != "chat-line" {
		t.Fatalf("event %q, want chat-line", ev)
	}
	var got board.ChatEntry
	if err := json.Unmarshal([]byte(data), &got); err != nil {
		t.Fatalf("the event does not carry the lines: %v (%s)", err, data)
	}
	if got.Seq != sent.Seq || len(got.Lines) != 1 {
		t.Fatalf("event carried %+v, want seq %d with one line", got, sent.Seq)
	}
	if got.Lines[0] != kept[0] {
		t.Errorf("line %+v, want %+v", got.Lines[0], kept[0])
	}
}

// After the opening, one event per new message, carrying its content.
func TestFeedChatMessageEvent(t *testing.T) {
	h, b, _ := feedSite(t)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	lines := watch(t, srv, "/events", "bp_good")
	openChat(t, lines)

	sent, err := b.ChatPost("tester", "What is next?")
	if err != nil {
		t.Fatal(err)
	}
	ev, data := nextEvent(t, lines)
	if ev != "chat-message" {
		t.Fatalf("event %q, want chat-message", ev)
	}
	var got board.ChatEntry
	if err := json.Unmarshal([]byte(data), &got); err != nil {
		t.Fatalf("the event does not carry the message: %v (%s)", err, data)
	}
	if got.Seq != sent.Seq || got.Actor != "tester" || got.Text != "What is next?" || got.Answered {
		t.Errorf("event carried %+v, want %+v", got, *sent)
	}
}
