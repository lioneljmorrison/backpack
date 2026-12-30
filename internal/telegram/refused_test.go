package telegram

import (
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Everything here is invented.

// refusedRig is a rig that also hears of refusals.
func refusedRig(t *testing.T) *rig {
	r := newRig(t)
	r.b.OnRefusal(r.s.RefusalChanged)
	return r
}

func report(t *testing.T, r *rig, s board.Source) {
	t.Helper()
	if err := r.b.SetSources("prog-a", []board.Source{s}); err != nil {
		t.Fatal(err)
	}
}

func turnedAway(reason string) board.Source {
	return board.Source{Name: "codex", State: "closed", Reason: reason, Refused: true}
}

const refusedWords = "prog-a/codex: this service refused the engine and needs you. Check its sign-in, key or usage policy."

func TestARefusedSourceIsOneMessageHoweverOftenItIsSent(t *testing.T) {
	r := refusedRig(t)
	for range 3 {
		report(t, r, turnedAway("Not signed in."))
	}
	eventually(t, "the message", func() bool { return len(r.f.of("sendMessage")) == 1 })
	b := r.f.of("sendMessage")[0].Body
	if b["chat_id"] != float64(testUser) || b["text"] != refusedWords+"\nIt said: Not signed in." {
		t.Fatalf("message %v", b)
	}
	never(t, "sent twice", func() bool { return len(r.f.of("sendMessage")) > 1 })
}

func TestARefusalWithNoReasonSaysNoneAndALongOneKeepsWhatToDo(t *testing.T) {
	r := refusedRig(t)
	report(t, r, turnedAway(""))
	eventually(t, "the message", func() bool { return len(r.f.of("sendMessage")) == 1 })
	if got := r.f.of("sendMessage")[0].Body["text"]; got != refusedWords {
		t.Fatalf("message %q", got)
	}
	report(t, r, board.Source{Name: "codex", State: "open"})
	report(t, r, turnedAway(strings.Repeat("why ", 900)))
	eventually(t, "the second message", func() bool { return len(r.f.of("sendMessage")) == 2 })
	got := r.f.of("sendMessage")[1].Body["text"].(string)
	if !strings.HasPrefix(got, refusedWords+"\nIt said: why ") || len(got) > 4096 {
		t.Fatalf("message %q", got)
	}
}

func TestARefusalAfterTheSourceReopenedIsANewMessage(t *testing.T) {
	r := refusedRig(t)
	report(t, r, turnedAway("No."))
	eventually(t, "the message", func() bool { return len(r.f.of("sendMessage")) == 1 })
	report(t, r, board.Source{Name: "codex", State: "open"})
	eventually(t, "the message to show it cleared", func() bool { return len(r.f.of("editMessageText")) == 1 })
	report(t, r, turnedAway("No again."))
	eventually(t, "the second message", func() bool { return len(r.f.of("sendMessage")) == 2 })
}

func TestARefusalIsSentWhenTelegramComesBackAndTheListIsStillKept(t *testing.T) {
	r := refusedRig(t)
	r.f.failNext("sendMessage", reply{500, "down"})
	report(t, r, turnedAway("No."))
	kept, err := r.b.ProgramSources()
	if err != nil || len(kept) != 1 || !kept[0].Sources[0].Refused {
		t.Fatalf("kept %v, %v", kept, err)
	}
	eventually(t, "the retry", func() bool { return len(r.f.of("sendMessage")) == 2 })
}

func TestWithTelegramOffARefusalSaysNothing(t *testing.T) {
	var s *Service
	s.RefusalChanged("prog-a", turnedAway("No."))
}
