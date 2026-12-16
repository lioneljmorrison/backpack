package board_test

import (
	"testing"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// jobsChatBoard is a board with the demo workspace the jobs feed reads, and
// the system graph for seeding claims.
func jobsChatBoard(t *testing.T) (*board.Board, *falkordb.Graph) {
	t.Helper()
	b, g := chatBoard(t)
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	return b, g
}

func TestJobsChatListAlwaysPresent(t *testing.T) {
	b, _ := jobsChatBoard(t)
	// The chat list is always there: empty when no question waits.
	jl, err := b.Jobs("demo", "prog-a")
	if err != nil {
		t.Fatal(err)
	}
	if jl.Chat == nil || len(jl.Chat) != 0 {
		t.Fatalf("chat list is %+v, want present and empty", jl.Chat)
	}
	// A waiting question no one may see still leaves the list present.
	if _, err := b.ChatPost(actor, "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	jl, err = b.Jobs("demo", "prog-a")
	if err != nil {
		t.Fatal(err)
	}
	if jl.Chat == nil || len(jl.Chat) != 0 {
		t.Fatalf("chat list is %+v, want present and empty", jl.Chat)
	}
}

func TestJobsChatListGatedByRoster(t *testing.T) {
	b, _ := jobsChatBoard(t)
	if _, err := b.ChatPost(actor, "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-a", []board.Agent{chatAgent("a1")}); err != nil {
		t.Fatal(err)
	}
	// A program whose staff answers no chat sees no waiting question.
	jl, err := b.Jobs("demo", "prog-b")
	if err != nil {
		t.Fatal(err)
	}
	if len(jl.Chat) != 0 {
		t.Fatalf("a program with no chat roster sees %+v", jl.Chat)
	}
	// One whose staff does answers chat sees it.
	jl, err = b.Jobs("demo", "prog-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(jl.Chat) != 1 || jl.Chat[0].Seq != 1 {
		t.Fatalf("chat list is %+v, want one job for seq 1", jl.Chat)
	}
}

func TestJobsChatListCarriesConversation(t *testing.T) {
	b, _ := jobsChatBoard(t)
	for _, q := range []string{"Where is the deploy?", "And staging?", "How about prod?"} {
		if _, err := b.ChatPost(actor, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.SetStaff("prog-b", []board.Agent{chatAgent("b1")}); err != nil {
		t.Fatal(err)
	}
	jl, err := b.Jobs("demo", "prog-b")
	if err != nil {
		t.Fatal(err)
	}
	if len(jl.Chat) != 3 {
		t.Fatalf("chat list is %+v, want three waiting questions", jl.Chat)
	}
	// Each job carries the conversation up to and including its message.
	if c := jl.Chat[0].Conversation; len(c) != 1 || c[0].Text != "Where is the deploy?" {
		t.Errorf("seq 1 carries %+v", c)
	}
	if c := jl.Chat[2].Conversation; len(c) != 3 || c[0].Text != "Where is the deploy?" || c[2].Seq != 3 {
		t.Fatalf("seq 3 carries %+v", c)
	}
	// A message done leaves the list but stays in the conversation.
	if err := b.SetStaff("prog-x", []board.Agent{chatAgent("x1")}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.PostChatLines("prog-x", 1, chatBody(t, chatLineIn{"x1", "It is out"})); err != nil {
		t.Fatal(err)
	}
	if err := b.CompleteChat("prog-x", 1); err != nil {
		t.Fatal(err)
	}
	jl, err = b.Jobs("demo", "prog-b")
	if err != nil {
		t.Fatal(err)
	}
	if len(jl.Chat) != 2 || jl.Chat[0].Seq != 2 {
		t.Fatalf("chat list is %+v, want seqs 2 and 3", jl.Chat)
	}
	if c := jl.Chat[1].Conversation; len(c) != 3 || !c[0].Answered || c[2].Seq != 3 {
		t.Fatalf("the answered message left the conversation: %+v", c)
	}
}

func TestJobsChatClaimedLeavesList(t *testing.T) {
	b, _ := jobsChatBoard(t)
	if _, err := b.ChatPost(actor, "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ChatPost(actor, "And staging?"); err != nil {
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
	// A fresh claim by another program takes the message off this one's list.
	jl, err := b.Jobs("demo", "prog-b")
	if err != nil {
		t.Fatal(err)
	}
	if len(jl.Chat) != 1 || jl.Chat[0].Seq != 2 {
		t.Fatalf("chat list is %+v, want only seq 2", jl.Chat)
	}
	// The claimant's own list does not offer its own claim either.
	jl, err = b.Jobs("demo", "prog-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(jl.Chat) != 1 || jl.Chat[0].Seq != 2 {
		t.Fatalf("the claimant's list is %+v, want only seq 2", jl.Chat)
	}
}

func TestJobsChatStaleReoffered(t *testing.T) {
	b, g := jobsChatBoard(t)
	if _, err := b.ChatPost(actor, "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-a", []board.Agent{chatAgent("a1")}); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog-b", []board.Agent{chatAgent("b1")}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.PostChatLines("prog-a", 1, chatBody(t, chatLineIn{"a1", "Started"})); err != nil {
		t.Fatal(err)
	}
	// The program that died mid-answer: after the silence the question is
	// offered again to whoever may answer.
	stale := time.Now().UTC().Add(-20 * time.Minute).Format(time.RFC3339)
	if _, err := g.Query(`MATCH (m:ChatMessage {seq: 1}) SET m.claimed_at = $stale`,
		map[string]any{"stale": stale}, nil); err != nil {
		t.Fatal(err)
	}
	jl, err := b.Jobs("demo", "prog-b")
	if err != nil {
		t.Fatal(err)
	}
	if len(jl.Chat) != 1 || jl.Chat[0].Seq != 1 {
		t.Fatalf("chat list is %+v, want the stale claim re-offered", jl.Chat)
	}
}
