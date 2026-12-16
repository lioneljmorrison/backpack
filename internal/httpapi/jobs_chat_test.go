package httpapi

import (
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// chatJob is one waiting question as the stream carries it.
type chatJob struct {
	Seq          int `json:"seq"`
	Conversation []struct {
		Seq int `json:"seq"`
	} `json:"conversation"`
}

func chatStaff(t *testing.T, r *jobsRig, program string) {
	t.Helper()
	err := r.b.SetStaff(program, []board.Agent{{
		ID: "a1", Name: "a1", Role: "answerer", Model: "model",
		Colour: "#abcdef", AnswersChat: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
}

// A new question in the company conversation reaches the jobs stream of a
// program that answers chat, even though no story changed.
func TestJobsStreamHearsChatMessage(t *testing.T) {
	r := newJobsRig(t)
	chatStaff(t, r, "prog-a")
	s := r.open(t, "bp_a")
	if l := s.mustList(t); len(l.Chat) != 0 {
		t.Fatalf("empty conversation: %+v", l.Chat)
	}
	if _, err := r.b.ChatPost("tester", "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	l := s.mustList(t)
	if len(l.Chat) != 1 || l.Chat[0].Seq != 1 || len(l.Chat[0].Conversation) != 1 {
		t.Fatalf("after a question: %+v", l.Chat)
	}
}

// A claim leaves the question on the claimant's list too, and the stream
// hears the claim through the conversation group, not a story change.
func TestJobsStreamHearsClaim(t *testing.T) {
	r := newJobsRig(t)
	chatStaff(t, r, "prog-a")
	if _, err := r.b.ChatPost("tester", "Where is the deploy?"); err != nil {
		t.Fatal(err)
	}
	s := r.open(t, "bp_a")
	if l := s.mustList(t); len(l.Chat) != 1 || l.Chat[0].Seq != 1 {
		t.Fatalf("waiting question: %+v", l.Chat)
	}
	body := []byte("{\"agent_id\":\"a1\",\"text\":\"Building it now.\"}\n")
	if _, err := r.b.PostChatLines("prog-a", 1, body); err != nil {
		t.Fatal(err)
	}
	l := s.mustList(t)
	if len(l.Chat) != 0 {
		t.Fatalf("claimed question still offered: %+v", l.Chat)
	}
}
