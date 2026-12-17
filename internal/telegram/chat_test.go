package telegram

import (
	"net/http"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// chatAgent is an invented program agent that answers chat, for the tests'
// staff roster.
func chatAgent(id string) board.Agent {
	return board.Agent{ID: id, Name: id, Role: "answerer", Model: "model", Colour: "#abcdef", AnswersChat: true}
}

// chatBody is one batch of answer lines as a program sends it: newline-
// delimited JSON, one line each, ending with a newline. The fields are the
// ones the board accepts, and nothing else.
func chatBody(lines ...obj) []byte {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(mustJSON(l))
		b.WriteString("\n")
	}
	return []byte(b.String())
}

// chatEntries waits until the conversation carries at least one entry and
// returns all of them.
func chatEntries(t *testing.T, r *rig) []board.ChatEntry {
	t.Helper()
	var es []board.ChatEntry
	var err error
	eventually(t, "the conversation to be read", func() bool {
		es, err = r.b.Chat()
		return err == nil && len(es) > 0
	})
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func TestAFreeMessageBecomesAChatMessage(t *testing.T) {
	r := newRig(t)
	if w := r.deliver(say(testUser, testUser, "private", "What should I work on next?", 0)); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	es := chatEntries(t, r)
	if len(es) != 1 || es[0].Actor != board.TelegramActor || es[0].Text != "What should I work on next?" {
		t.Fatalf("conversation %+v", es)
	}
	never(t, "a hint was sent", func() bool { return len(r.f.of("sendMessage")) != 0 })
}

func TestTheBotShowsItIsTypingWhileTheAnswerIsWritten(t *testing.T) {
	r := newRig(t)
	if w := r.deliver(say(testUser, testUser, "private", "What should I work on next?", 0)); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	eventually(t, "the typing indicator", func() bool {
		for _, c := range r.f.of("sendChatAction") {
			if c.Body["chat_id"] == float64(testUser) && c.Body["action"] == "typing" {
				return true
			}
		}
		return false
	})
	// The answer is never written here, so the typing keeps going until the
	// service closes.
	r.s.Close()
	n := len(r.f.of("sendChatAction"))
	never(t, "typing after the service closed", func() bool { return len(r.f.of("sendChatAction")) != n })
}

func TestAFreeMessageTheBoardRefusesGetsAHintAndChangesNothing(t *testing.T) {
	r := newRig(t)
	if w := r.deliver(say(testUser, testUser, "private", strings.Repeat("x", 4001), 0)); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	eventually(t, "a hint", func() bool { return len(r.f.of("sendMessage")) == 1 })
	hint := r.f.of("sendMessage")[0].Body["text"].(string)
	if !strings.Contains(hint, "not accepted") || strings.Contains(hint, "\n") {
		t.Fatalf("hint %q", hint)
	}
	if es, err := r.b.Chat(); err != nil || len(es) != 0 {
		t.Fatalf("conversation %v %+v", err, es)
	}
}

func TestTheFinishedAnswerIsSentInTelegram(t *testing.T) {
	r := newRig(t)
	if err := r.b.SetStaff("prog-a", []board.Agent{chatAgent("a1")}); err != nil {
		t.Fatal(err)
	}
	if w := r.deliver(say(testUser, testUser, "private", "What should I work on next?", 0)); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	seq := chatEntries(t, r)[0].Seq
	if _, err := r.b.PostChatLines("prog-a", seq, chatBody(obj{"agent_id": "a1", "text": "Looking at the backlog now."})); err != nil {
		t.Fatal(err)
	}
	if err := r.b.CompleteChat("prog-a", seq); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the answer to be sent", func() bool {
		for _, c := range r.f.of("sendMessage") {
			if c.Body["chat_id"] == float64(testUser) && c.Body["text"] == "Looking at the backlog now." {
				return true
			}
		}
		return false
	})
}

// TestALongAnswerIsSplitAtTheTelegramLimit answers with three 2000-rune
// lines: 6002 runes joined, which Telegram's 4096-char limit splits into a
// 4001-rune part and the last line on its own.
func TestALongAnswerIsSplitAtTheTelegramLimit(t *testing.T) {
	r := newRig(t)
	if err := r.b.SetStaff("prog-a", []board.Agent{chatAgent("a1")}); err != nil {
		t.Fatal(err)
	}
	if w := r.deliver(say(testUser, testUser, "private", "What should I work on next?", 0)); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	seq := chatEntries(t, r)[0].Seq
	lines := []obj{}
	want := []string{}
	for _, c := range []string{"1", "2", "3"} {
		line := strings.Repeat(c, 2000)
		lines = append(lines, obj{"agent_id": "a1", "text": line})
		want = append(want, line)
	}
	if _, err := r.b.PostChatLines("prog-a", seq, chatBody(lines...)); err != nil {
		t.Fatal(err)
	}
	if err := r.b.CompleteChat("prog-a", seq); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the answer to be split", func() bool { return len(r.f.of("sendMessage")) == 2 })
	got := []string{r.f.of("sendMessage")[0].Body["text"].(string), r.f.of("sendMessage")[1].Body["text"].(string)}
	if got[0] != want[0]+"\n"+want[1] || got[1] != want[2] {
		t.Fatalf("answer parts of %d and %d runes are wrong", len(got[0]), len(got[1]))
	}
}
