package telegram

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

func decisions(t *testing.T, b *board.Board, id string) []board.LogEntry {
	t.Helper()
	l, err := b.Log("demo", id)
	if err != nil {
		t.Fatal(err)
	}
	var out []board.LogEntry
	for _, e := range l {
		if e.Kind == "decision" {
			out = append(out, e)
		}
	}
	return out
}

func TestAButtonPressAnswersWithThatOptionAsTelegram(t *testing.T) {
	r := newRig(t)
	s := r.asked("Pick a scheduler")
	msg := r.sent(s.ID)

	w := r.deliver(press(testUser, testUser, "private", msg, data(*s.Question, 1)))
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	got := r.story(s.ID)
	if got.Status != board.Backlog || got.Question.Answer != "Cron job" || got.Question.AnsweredBy != "telegram" {
		t.Fatalf("story %+v", got)
	}
	d := decisions(t, r.b, s.ID)
	if len(d) != 1 || d[0].Actor != "telegram" || d[0].Text != "Queue or cron? → Cron job" || d[0].Reason != "Answered with a button in Telegram" {
		t.Fatalf("decisions %+v", d)
	}
	if cb := r.f.of("answerCallbackQuery"); len(cb) != 1 || cb[0].Body["callback_query_id"] != "cb-1" {
		t.Fatalf("callback answers %v", cb)
	}
	eventually(t, "the message to show the answer", func() bool { return len(r.f.of("editMessageText")) == 1 })
}

func TestAWrongSecretIsRefusedBeforeAnythingIsRead(t *testing.T) {
	r := newRig(t)
	s := r.asked("A")
	msg := r.sent(s.ID)
	upd := press(testUser, testUser, "private", msg, data(*s.Question, 0))
	for name, secret := range map[string]string{"none": "", "wrong": "nope", "a prefix of the right one": r.s.secret[:20], "the right one with more": r.s.secret + "x"} {
		t.Run(name, func(t *testing.T) {
			if w := r.deliverWith(secret, upd); w.Code != http.StatusUnauthorized {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
	// Not even JSON: the secret is checked first.
	req := httptest.NewRequest("POST", "/v1/telegram", strings.NewReader("{not json"))
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized || r.story(s.ID).Status != board.OnHold || len(r.f.of("answerCallbackQuery")) != 0 {
		t.Fatalf("%d; story %+v", w.Code, r.story(s.ID))
	}
}

func TestAnOversizedBodyIsRefused(t *testing.T) {
	r := newRig(t)
	req := httptest.NewRequest("POST", "/v1/telegram", strings.NewReader(strings.Repeat("x", 300<<10)))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", r.s.secret)
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("%d", w.Code)
	}
}

func TestAnythingNotFromTheConfiguredUserInTheirPrivateChatChangesNothing(t *testing.T) {
	r := newRig(t)
	s := r.asked("A")
	msg := r.sent(s.ID)
	d := data(*s.Question, 0)
	for name, upd := range map[string]obj{
		"a stranger's press":                 press(999, 999, "private", msg, d),
		"a stranger pressing in the chat":    press(999, testUser, "private", msg, d),
		"the user in a group":                press(testUser, -100500, "group", msg, d),
		"the user in a supergroup":           press(testUser, -100500, "supergroup", msg, d),
		"the user in someone's chat":         press(testUser, 999, "private", msg, d),
		"the user's id as a group":           press(testUser, testUser, "group", msg, d),
		"a press with no message":            obj{"callback_query": obj{"id": "x", "from": obj{"id": testUser}, "data": d}},
		"a stranger's reply":                 say(999, 999, "private", "Cron job", msg),
		"the user's reply in a group":        say(testUser, -100500, "group", "Cron job", msg),
		"a stranger's free message":          say(999, 999, "private", "hello", 0),
		"the user's free message in a group": say(testUser, -100500, "group", "hello", 0),
		"the user's free message elsewhere":  say(testUser, 999, "private", "hello", 0),
		"a message with no sender":           obj{"message": obj{"message_id": 1, "chat": obj{"id": testUser, "type": "private"}, "text": "x", "reply_to_message": obj{"message_id": msg}}},
		"an update of another kind":          obj{"update_id": 3, "edited_message": obj{}},
		"an empty update":                    obj{},
	} {
		t.Run(name, func(t *testing.T) {
			before := r.f.count()
			if w := r.deliver(upd); w.Code/100 != 2 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if got := r.story(s.ID); got.Status != board.OnHold || got.Question.State != board.QuestionOpen {
				t.Fatalf("story %+v", got)
			}
			never(t, "something was sent to Telegram", func() bool { return r.f.count() != before })
		})
	}
	if es, err := r.b.Chat(); err != nil || len(es) != 0 {
		t.Fatalf("conversation %v %+v", err, es)
	}
}

func TestAPressRepeatedOrRacingAnswersOnce(t *testing.T) {
	r := newRig(t)
	s := r.asked("A")
	msg := r.sent(s.ID)
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Each press is a different button, so which wins is not decided.
			codes[i] = r.deliver(press(testUser, testUser, "private", msg, data(*s.Question, i%2))).Code
		}()
	}
	wg.Wait()
	for _, c := range codes {
		if c != http.StatusOK {
			t.Fatalf("codes %v", codes)
		}
	}
	if d := decisions(t, r.b, s.ID); len(d) != 1 {
		t.Fatalf("decisions %+v", d)
	}
	// Telegram redelivers the same update: nothing changes, and it is still answered.
	before := len(r.f.of("answerCallbackQuery"))
	if w := r.deliver(press(testUser, testUser, "private", msg, data(*s.Question, 0))); w.Code != http.StatusOK {
		t.Fatalf("%d", w.Code)
	}
	if d := decisions(t, r.b, s.ID); len(d) != 1 {
		t.Fatalf("decisions %+v", d)
	}
	eventually(t, "the late press to be answered", func() bool { return len(r.f.of("answerCallbackQuery")) == before+1 })
	if len(r.f.of("answerCallbackQuery")) != 7 {
		t.Fatalf("%d callback answers, want one per press", len(r.f.of("answerCallbackQuery")))
	}
}

func TestAPressOnAnOlderQuestionDoesNotAnswerANewerOne(t *testing.T) {
	r := newRig(t)
	s := r.asked("A")
	msg := r.sent(s.ID)
	old := *s.Question
	r.deliver(press(testUser, testUser, "private", msg, data(old, 0)))
	newer, err := r.b.AskQuestion("demo", "prog-a", s.ID, board.NewQuestion{Text: "Again?", Options: []string{"Yes", "No"}})
	if err != nil {
		t.Fatal(err)
	}
	if w := r.deliver(press(testUser, testUser, "private", msg, data(old, 1))); w.Code != http.StatusOK {
		t.Fatalf("%d", w.Code)
	}
	if got := r.story(s.ID); got.Question.ID != newer.Question.ID || got.Question.State != board.QuestionOpen {
		t.Fatalf("the newer question was answered: %+v", got.Question)
	}
}

func TestAPressWithDataThatIsNotOursIsAnsweredAndIgnored(t *testing.T) {
	r := newRig(t)
	s := r.asked("A")
	msg := r.sent(s.ID)
	for _, d := range []string{"", "x", "nope:1", s.Question.ID + ":x", s.Question.ID + ":-1", s.Question.ID + ":9", s.Question.ID + ":0:0"} {
		if w := r.deliver(press(testUser, testUser, "private", msg, d)); w.Code != http.StatusOK {
			t.Fatalf("%q: %d", d, w.Code)
		}
	}
	if got := r.story(s.ID); got.Status != board.OnHold {
		t.Fatalf("story %+v", got)
	}
	eventually(t, "every press answered", func() bool { return len(r.f.of("answerCallbackQuery")) == 7 })
}

func TestAReplyToTheQuestionIsAFreeTextAnswer(t *testing.T) {
	r := newRig(t)
	s := r.asked("A")
	msg := r.sent(s.ID)
	if w := r.deliver(say(testUser, testUser, "private", "  Neither: use the platform's scheduler  ", msg)); w.Code != http.StatusOK {
		t.Fatalf("%d", w.Code)
	}
	got := r.story(s.ID)
	if got.Status != board.Backlog || got.Question.Answer != "Neither: use the platform's scheduler" || got.Question.AnsweredBy != "telegram" {
		t.Fatalf("story %+v", got)
	}
	if d := decisions(t, r.b, s.ID); len(d) != 1 || d[0].Reason != "Answered with a reply in Telegram" {
		t.Fatalf("decisions %+v", d)
	}
	eventually(t, "the message to show the answer", func() bool { return len(r.f.of("editMessageText")) == 1 })
	never(t, "a hint was sent", func() bool { return len(r.f.of("sendMessage")) > 1 })
}

func TestAReplyThatCannotBeAnAnswerGetsAHintAndChangesNothing(t *testing.T) {
	r := newRig(t)
	s := r.asked("A")
	msg := r.sent(s.ID)
	for name, c := range map[string]struct {
		text  string
		reply int64
		hint  string
	}{
		// A message that is not a reply is a chat message now (S-116), so the
		// hint cases here are only about replies that cannot be answers.
		"a reply that is too long":       {strings.Repeat("x", 1001), msg, "not accepted"},
		"a reply with hidden characters": {"a‍b", msg, "not accepted"},
		"a reply with no text":           {"", msg, "Reply to a question"},
	} {
		t.Run(name, func(t *testing.T) {
			before := len(r.f.of("sendMessage"))
			if w := r.deliver(say(testUser, testUser, "private", c.text, c.reply)); w.Code != http.StatusOK {
				t.Fatalf("%d", w.Code)
			}
			eventually(t, "a hint", func() bool { return len(r.f.of("sendMessage")) == before+1 })
			hint := r.f.of("sendMessage")[before].Body["text"].(string)
			if !strings.Contains(hint, c.hint) || strings.Contains(hint, "\n") || r.story(s.ID).Status != board.OnHold {
				t.Fatalf("hint %q; story %+v", hint, r.story(s.ID))
			}
			if _, ok := r.f.of("sendMessage")[before].Body["reply_markup"]; ok {
				t.Fatal("a hint has buttons")
			}
		})
	}
}

func TestAReplyToAnAnsweredQuestionIsToldItIsNoLongerOpen(t *testing.T) {
	r := newRig(t)
	s := r.asked("A")
	msg := r.sent(s.ID)
	zero := 0
	r.b.AnswerQuestion("demo", "tester", s.ID, board.Answer{Option: &zero, Via: board.ViaPage})
	r.deliver(say(testUser, testUser, "private", "Cron job", msg))
	eventually(t, "a hint", func() bool { return len(r.f.of("sendMessage")) == 2 })
	if hint := r.f.of("sendMessage")[1].Body["text"].(string); !strings.Contains(hint, "no longer open") {
		t.Fatalf("hint %q", hint)
	}
	if got := r.story(s.ID); got.Question.Answer != "Queue" {
		t.Fatalf("answer %q", got.Question.Answer)
	}
}

// failing is a board whose database is down.
type failing struct{ Board }

func (failing) FindQuestion(string, int64) (board.Change, error) {
	return board.Change{}, errors.New("database down")
}
func (failing) AnswerQuestion(string, string, string, board.Answer) (board.Story, error) {
	return board.Story{}, errors.New("database down")
}

func TestADatabaseFailureIsA5xxSoTelegramRedelivers(t *testing.T) {
	f := newFakeTelegram(t)
	s := newService(t, failing{}, f)
	h := s.Handler()
	for name, upd := range map[string]obj{
		"a press": press(testUser, testUser, "private", 5, "abc:0"),
		"a reply": say(testUser, testUser, "private", "yes", 5),
	} {
		t.Run(name, func(t *testing.T) {
			raw := strings.NewReader(mustJSON(upd))
			req := httptest.NewRequest("POST", "/v1/telegram", raw)
			req.Header.Set("X-Telegram-Bot-Api-Secret-Token", s.secret)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("%d", w.Code)
			}
			if strings.Contains(w.Body.String(), "database") || strings.Contains(w.Body.String(), testToken) {
				t.Fatalf("body %q", w.Body)
			}
		})
	}
	if f.count() != 0 {
		t.Fatal("Telegram was written to")
	}
}

func TestTheRouteIsAbsentWhenTelegramIsOff(t *testing.T) {
	var s *Service
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/v1/telegram", strings.NewReader("{}")))
	if w.Code != http.StatusNotFound {
		t.Fatalf("%d", w.Code)
	}
	s.Changed(board.Change{})        // all of it is harmless
	s.ChatChanged(board.ChatEntry{}) // including a chat event
	s.Start()
	s.Close()
}

func TestTheServiceIsStoppedByClose(t *testing.T) {
	f := newFakeTelegram(t)
	f.failNext("setWebhook", reply{500, "x"}, reply{500, "x"}, reply{500, "x"}, reply{500, "x"}, reply{500, "x"}, reply{500, "x"})
	s := newService(t, newBoard(t), f)
	s.Start()
	eventually(t, "the first attempt", func() bool { return len(f.of("setWebhook")) >= 1 })
	s.Close()
	n := len(f.of("setWebhook"))
	never(t, "retried after Close", func() bool { return len(f.of("setWebhook")) > n+1 })
}

// replacingBoard has the question answered on the page, and another asked,
// just before an answer reaches the board.
type replacingBoard struct {
	*board.Board
	replace func()
}

func (b replacingBoard) AnswerQuestion(ws, actor, id string, a board.Answer) (board.Story, error) {
	b.replace()
	return b.Board.AnswerQuestion(ws, actor, id, a)
}

func TestAReplyNeverAnswersTheQuestionThatReplacedItsOwn(t *testing.T) {
	r := newRig(t)
	s := r.asked("A")
	msg := r.sent(s.ID)
	svc := newService(t, replacingBoard{r.b, func() {
		zero := 0
		if _, err := r.b.AnswerQuestion("demo", "tester", s.ID, board.Answer{Option: &zero, Via: board.ViaPage}); err != nil {
			t.Error(err)
		}
		if _, err := r.b.AskQuestion("demo", "prog-a", s.ID, board.NewQuestion{Text: "Delete the old jobs?", Options: []string{"Yes", "No"}}); err != nil {
			t.Error(err)
		}
	}}, r.f)
	r.h = svc.Handler()
	r.deliver(say(testUser, testUser, "private", "Yes, the queue", msg))
	if got := r.story(s.ID); got.Status != board.OnHold || got.Question.State != board.QuestionOpen {
		t.Fatalf("the reply answered a question it was not sent to: %+v", got.Question)
	}
}
