package board_test

import (
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

func TestChatDoneCloses(t *testing.T) {
	b, g := chatBoard(t)
	if _, err := b.ChatPost(actor, "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-a", []board.Agent{chatAgent("a1")}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.PostChatLines("prog-a", 1, chatBody(t, chatLineIn{"a1", "Deployed"})); err != nil {
		t.Fatal(err)
	}
	got := make(chan board.ChatEntry, 4)
	b.OnChat(func(e board.ChatEntry) { got <- e })

	if err := b.CompleteChat("prog-a", 1); err != nil {
		t.Fatalf("CompleteChat: %v", err)
	}
	// The message reads as answered, in the graph and in the conversation.
	res, err := g.Query(`MATCH (m:ChatMessage {seq: 1}) RETURN m.answered AS answered`, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Next() {
		t.Fatal("message 1 is gone")
	}
	if v, _ := res.Record().Get("answered"); v != true {
		t.Errorf("message 1 answers as %v, want true", v)
	}
	if es := chatEntries(t, b); len(es) != 1 || !es[0].Answered {
		t.Fatalf("the conversation carries %+v", es)
	}
	// The close is published so subscribers see the message done.
	select {
	case e := <-got:
		if e.Seq != 1 || !e.Answered || e.Text != "" || len(e.Lines) != 0 {
			t.Fatalf("the hook saw %+v", e)
		}
	default:
		t.Fatal("the hook heard nothing")
	}
	// Closing an answered message again is refused; a message that never was
	// is not found.
	err = b.CompleteChat("prog-a", 1)
	wantKind(t, err, board.Conflict)
	if !strings.Contains(err.Error(), "already answered") {
		t.Errorf("the refusal does not say why: %v", err)
	}
	err = b.CompleteChat("prog-a", 99)
	wantKind(t, err, board.NotFound)
}

func TestChatDoneStrangerRefused(t *testing.T) {
	b, g := chatBoard(t)
	if _, err := b.ChatPost(actor, "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-a", []board.Agent{chatAgent("a1")}); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-b", []board.Agent{chatAgent("b1")}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.PostChatLines("prog-a", 1, chatBody(t, chatLineIn{"a1", "On it"})); err != nil {
		t.Fatal(err)
	}
	// A message that never was is not found.
	err := b.CompleteChat("prog-b", 99)
	wantKind(t, err, board.NotFound)
	// Another program cannot close the claimant's message, and the refusal
	// names the claimant.
	err = b.CompleteChat("prog-b", 1)
	wantKind(t, err, board.Conflict)
	if !strings.Contains(err.Error(), "prog-a") {
		t.Errorf("the refusal does not name the claimant: %v", err)
	}
	// An unclaimed message is closed by no one, whoever asks.
	if _, err := b.ChatPost(actor, "And the staging one?"); err != nil {
		t.Fatal(err)
	}
	err = b.CompleteChat("prog-b", 2)
	wantKind(t, err, board.Conflict)
	if !strings.Contains(err.Error(), "not claimed") {
		t.Errorf("the refusal does not say why: %v", err)
	}
	// Neither refusal touched the graph.
	res, err := g.Query(`MATCH (m:ChatMessage) WHERE m.answered = true RETURN m.seq AS seq`, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Next() {
		v, _ := res.Record().Get("seq")
		t.Errorf("message %v was closed by a refusal", v)
	}
}
