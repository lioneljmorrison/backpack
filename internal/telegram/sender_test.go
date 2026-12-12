package telegram

import (
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

func TestAskingASendsTheQuestionWithAButtonPerOptionAndNothingElse(t *testing.T) {
	r := newRig(t)
	s := r.asked("Pick a scheduler")
	id := r.sent(s.ID)

	sent := r.f.of("sendMessage")
	if len(sent) != 1 {
		t.Fatalf("%d messages sent", len(sent))
	}
	b := sent[0].Body
	if b["chat_id"] != float64(testUser) || b["text"] != "Pick a scheduler\n\nQueue or cron?" {
		t.Fatalf("message %v", b)
	}
	if _, ok := b["parse_mode"]; ok {
		t.Fatal("a parse mode is set")
	}
	rows := b["reply_markup"].(obj)["inline_keyboard"].([]any)
	if len(rows) != 2 {
		t.Fatalf("keyboard %v", rows)
	}
	for i, want := range []string{"Queue", "Cron job"} {
		btn := rows[i].([]any)[0].(obj)
		cb := btn["callback_data"].(string)
		if btn["text"] != want || cb != s.Question.ID+":"+itoa(int64(i)) || len(cb) > 64 || len(rows[i].([]any)) != 1 {
			t.Fatalf("button %v", btn)
		}
	}
	for k := range b {
		if k != "chat_id" && k != "text" && k != "reply_markup" {
			t.Fatalf("message has %q", k)
		}
	}
	if id <= 100 { // the fake numbers its messages from 101
		t.Fatalf("message id %d", id)
	}
	never(t, "sent twice", func() bool { return len(r.f.of("sendMessage")) > 1 })
}

func TestALongTitleStillFitsTelegramsLimit(t *testing.T) {
	r := newRig(t)
	s, err := r.b.AddStory("demo", "tester", board.NewStory{Title: strings.Repeat("title ", 300)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.b.AskQuestion("demo", "p", s.ID, board.NewQuestion{Text: strings.Repeat("q", 1000), Options: []string{"A", "B"}}); err != nil {
		t.Fatal(err)
	}
	r.sent(s.ID)
	if text := r.f.of("sendMessage")[0].Body["text"].(string); len([]rune(text)) > 2040 || !strings.Contains(text, "qqqq") {
		t.Fatalf("%d characters", len([]rune(text)))
	}
}

func TestAFailedSendIsRetriedWithAGrowingWaitUntilItWorks(t *testing.T) {
	r := newRig(t)
	r.f.failNext("sendMessage", reply{500, "down"}, reply{502, "down"}, reply{500, "down"})
	s := r.asked("A")
	r.sent(s.ID)
	if n := len(r.f.of("sendMessage")); n != 4 {
		t.Fatalf("%d attempts, want 3 failures and a success", n)
	}
	if got := r.story(s.ID); got.Status != board.OnHold || got.Question.State != board.QuestionOpen {
		t.Fatalf("the hold did not stand: %+v", got)
	}
	never(t, "sent again", func() bool { return len(r.f.of("sendMessage")) > 4 })
}

func TestTheWaitBetweenRetriesDoublesFromOneSecondToAFewMinutes(t *testing.T) {
	s := New(testConfig(), nil)
	var got []time.Duration
	for attempt := 1; attempt <= 12; attempt++ {
		got = append(got, s.backoff(attempt))
	}
	want := []time.Duration{1, 2, 4, 8, 16, 32, 64, 128, 256, 300, 300, 300}
	for i := range want {
		if got[i] != want[i]*time.Second {
			t.Fatalf("waits %v", got)
		}
	}
}

func TestTooManyRequestsWaitsAsLongAsTelegramAsks(t *testing.T) {
	r := newRig(t)
	r.s.firstWait = time.Millisecond
	r.f.failNext("sendMessage", reply{429, `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":60}}`})
	start := time.Now()
	s := r.asked("A")
	r.sent(s.ID)
	if waited := time.Since(start); waited < 55*time.Millisecond { // retry_after is 60, counted in unit (a millisecond here)
		t.Fatalf("retried after %v", waited)
	}
}

func TestARefusedSendIsNotRetriedForever(t *testing.T) {
	r := newRig(t)
	r.f.failNext("sendMessage", reply{403, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`})
	s := r.asked("A")
	eventually(t, "the attempt", func() bool { return len(r.f.of("sendMessage")) == 1 })
	never(t, "retried", func() bool { return len(r.f.of("sendMessage")) > 1 })
	if r.story(s.ID).Question.MessageID != 0 {
		t.Fatal("a message was recorded")
	}
	if !strings.Contains(r.log.String(), "403") {
		t.Fatalf("log %q", r.log.String())
	}
}

func TestAQuestionNotYetSentIsSentWhenBackpackStartsAgain(t *testing.T) {
	b := newBoard(t)
	f := newFakeTelegram(t)
	f.failNext("sendMessage", reply{500, "down"})
	first := newService(t, b, f)
	b.OnChange(first.Changed)
	first.Start()
	s, _ := b.AddStory("demo", "tester", board.NewStory{Title: "A"})
	if _, err := b.AskQuestion("demo", "p", s.ID, board.NewQuestion{Text: "Q?", Options: []string{"A", "B"}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the failed attempt", func() bool { return len(f.of("sendMessage")) == 1 })
	first.Close() // Backpack stops before the retry

	second := newService(t, b, f)
	second.Start()
	eventually(t, "the question to be sent after the restart", func() bool {
		got, _ := b.Story("demo", s.ID)
		return got.Question.MessageID != 0
	})
}

func TestAQuestionAnsweredBeforeItWasSentIsNeverSent(t *testing.T) {
	b := newBoard(t)
	f := newFakeTelegram(t)
	s, _ := b.AddStory("demo", "tester", board.NewStory{Title: "A"})
	b.AskQuestion("demo", "p", s.ID, board.NewQuestion{Text: "Q?", Options: []string{"A", "B"}})
	zero := 0
	if _, err := b.AnswerQuestion("demo", "tester", s.ID, board.Answer{Option: &zero}); err != nil {
		t.Fatal(err)
	}
	svc := newService(t, b, f)
	b.OnChange(svc.Changed)
	svc.Start()
	never(t, "something was sent", func() bool { return f.count() > 1 }) // only the webhook registration
	if len(f.of("sendMessage")) != 0 {
		t.Fatal("an answered question was sent")
	}
}

func TestAnAnswerGivenOnThePageEditsTheMessageAndRemovesTheButtons(t *testing.T) {
	r := newRig(t)
	s := r.asked("Pick a scheduler")
	id := r.sent(s.ID)
	one := 1
	if _, err := r.b.AnswerQuestion("demo", "tester", s.ID, board.Answer{Option: &one, Via: board.ViaPage}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the message to be edited", func() bool { return len(r.f.of("editMessageText")) == 1 })
	e := r.f.of("editMessageText")[0].Body
	if e["message_id"] != float64(id) || e["chat_id"] != float64(testUser) ||
		e["text"] != "Pick a scheduler\n\nQueue or cron?\n\nAnswered: Cron job" {
		t.Fatalf("edit %v", e)
	}
	if kb := e["reply_markup"].(obj)["inline_keyboard"].([]any); len(kb) != 0 {
		t.Fatalf("buttons left: %v", kb)
	}
	eventually(t, "the edit to be recorded", func() bool { return r.story(s.ID).Question.ShownClosed })
	never(t, "edited twice", func() bool { return len(r.f.of("editMessageText")) > 1 })
}

func TestAQuestionNoLongerNeededIsShownThatWay(t *testing.T) {
	r := newRig(t)
	s := r.asked("Pick a scheduler")
	r.sent(s.ID)
	if _, err := r.b.SetStatus("demo", "tester", s.ID, board.StatusChange{To: board.Backlog}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the message to be edited", func() bool { return len(r.f.of("editMessageText")) == 1 })
	if text := r.f.of("editMessageText")[0].Body["text"]; text != "Pick a scheduler\n\nQueue or cron?\n\nNo longer needed." {
		t.Fatalf("text %q", text)
	}
}

func TestAnAnswerDuringTheSendStillEditsTheMessage(t *testing.T) {
	r := newRig(t)
	gate, release := make(chan struct{}), make(chan struct{})
	r.s.beforeSend = func() { close(gate); <-release }
	s := r.asked("A")
	<-gate // the send is under way
	zero := 0
	if _, err := r.b.AnswerQuestion("demo", "tester", s.ID, board.Answer{Option: &zero}); err != nil {
		t.Fatal(err)
	}
	close(release)
	eventually(t, "the late edit", func() bool { return len(r.f.of("editMessageText")) == 1 })
}

func TestAFailedEditIsRetriedAFewTimesThenDropped(t *testing.T) {
	r := newRig(t)
	s := r.asked("A")
	r.sent(s.ID)
	bad := reply{500, "down"}
	r.f.failNext("editMessageText", bad, bad, bad, bad, bad, bad, bad, bad)
	zero := 0
	r.b.AnswerQuestion("demo", "tester", s.ID, board.Answer{Option: &zero})
	eventually(t, "the edit to be given up", func() bool { return r.story(s.ID).Question.ShownClosed })
	if n := len(r.f.of("editMessageText")); n != r.s.editTries {
		t.Fatalf("%d attempts, want %d", n, r.s.editTries)
	}
	never(t, "tried again", func() bool { return len(r.f.of("editMessageText")) > r.s.editTries })
	if !strings.Contains(r.log.String(), "gave up") {
		t.Fatalf("log %q", r.log.String())
	}
}

func TestAnEditTelegramCallsUnchangedCountsAsDone(t *testing.T) {
	r := newRig(t)
	s := r.asked("A")
	r.sent(s.ID)
	r.f.failNext("editMessageText", reply{400, `{"ok":false,"error_code":400,"description":"Bad Request: message is not modified"}`})
	zero := 0
	r.b.AnswerQuestion("demo", "tester", s.ID, board.Answer{Option: &zero})
	eventually(t, "the edit to be recorded", func() bool { return r.story(s.ID).Question.ShownClosed })
	if n := len(r.f.of("editMessageText")); n != 1 {
		t.Fatalf("%d attempts", n)
	}
}

func TestTheWebhookIsRegisteredWithRetriesAndBackpackServesMeanwhile(t *testing.T) {
	b := newBoard(t)
	f := newFakeTelegram(t)
	down := reply{502, "bad gateway"}
	f.failNext("setWebhook", down, down)
	svc := newService(t, b, f)
	started := time.Now()
	svc.Start()
	if time.Since(started) > time.Second {
		t.Fatal("Start waited for Telegram")
	}
	eventually(t, "the third attempt", func() bool { return len(f.of("setWebhook")) == 3 })
	body := f.of("setWebhook")[2].Body
	if body["url"] != testPublic+"/v1/telegram" || body["secret_token"] != svc.secret {
		t.Fatalf("setWebhook %v", body)
	}
	if got := body["allowed_updates"].([]any); len(got) != 2 || got[0] != "message" || got[1] != "callback_query" {
		t.Fatalf("allowed_updates %v", got)
	}
	never(t, "registered again", func() bool { return len(f.of("setWebhook")) > 3 })
}

func TestAChangeToAWorkspaceSendsWhatItsJoinBroughtOver(t *testing.T) {
	b := newBoard(t)
	f := newFakeTelegram(t)
	s, _ := b.AddStory("demo", "tester", board.NewStory{Title: "A"})
	if _, err := b.AskQuestion("demo", "p", s.ID, board.NewQuestion{Text: "Q?", Options: []string{"A", "B"}}); err != nil {
		t.Fatal(err)
	}
	svc := newService(t, b, f) // not started: nothing has looked for the question yet
	svc.Changed(board.Change{Workspace: "demo", Kind: board.KindWorkspace})
	eventually(t, "the question to be sent", func() bool {
		got, _ := b.Story("demo", s.ID)
		return got.Question.MessageID != 0
	})
}

func TestAWorkspaceChangeAfterCloseDoesNothing(t *testing.T) {
	b := newBoard(t)
	f := newFakeTelegram(t)
	s, _ := b.AddStory("demo", "tester", board.NewStory{Title: "A"})
	b.AskQuestion("demo", "p", s.ID, board.NewQuestion{Text: "Q?", Options: []string{"A", "B"}})
	svc := newService(t, b, f)
	svc.Close()
	svc.Changed(board.Change{Workspace: "demo", Kind: board.KindWorkspace})
	never(t, "something was sent", func() bool { return len(f.of("sendMessage")) > 0 })
}

func TestAChangeWhileWaitingToRetryDoesNotCutTheWaitShort(t *testing.T) {
	r := newRig(t)
	r.f.failNext("sendMessage", reply{429, `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":300}}`})
	s := r.asked("A")
	eventually(t, "the first attempt", func() bool { return len(r.f.of("sendMessage")) == 1 })
	time.Sleep(20 * time.Millisecond) // the retry timer is set
	for range 5 {
		r.s.Changed(board.Change{Workspace: "demo", Kind: board.KindStory, ID: s.ID})
	}
	never(t, "retried before Telegram's wait was over", func() bool { return len(r.f.of("sendMessage")) > 1 })
	r.sent(s.ID)
	if n := len(r.f.of("sendMessage")); n != 2 {
		t.Fatalf("%d attempts, want one retry", n)
	}
}
