package telegram

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf16"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Programs and problems here are invented.

var (
	noHost   = board.PauseProblem{Text: "the build host is off", Fix: "Turn it on"}
	noSource = board.PauseProblem{Text: "the settings are not valid", Fix: "Correct the file"}
)

func (r *rig) pause(ps ...board.PauseProblem) {
	r.t.Helper()
	if err := r.b.SetPause("prog", ps); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) told() (board.ProgramPause, board.PauseMessage) {
	r.t.Helper()
	p, m, err := r.b.PauseTold("prog")
	if err != nil {
		r.t.Fatal(err)
	}
	return p, m
}

// shows waits for the program's message to be recorded as showing text.
func (r *rig) shows(text string) (board.ProgramPause, board.PauseMessage) {
	r.t.Helper()
	eventually(r.t, "the message to show "+text, func() bool { _, m := r.told(); return strings.Contains(m.Text, text) })
	return r.told()
}

// forgotten waits for the message to be finished with.
func (r *rig) forgotten() {
	r.t.Helper()
	eventually(r.t, "the message to be finished with", func() bool { _, m := r.told(); return m.ID == 0 })
}

func (r *rig) lastEdit() obj {
	r.t.Helper()
	es := r.f.of("editMessageText")
	if len(es) == 0 {
		r.t.Fatal("nothing was edited")
	}
	return es[len(es)-1].Body
}

func buttons(body obj) []any {
	return body["reply_markup"].(obj)["inline_keyboard"].([]any)
}

func toasts(f *fakeTelegram) []string {
	var out []string
	for _, c := range f.of("answerCallbackQuery") {
		out = append(out, c.Body["text"].(string))
	}
	return out
}

func TestAPauseIsOneMessageEditedUntilTheProgramCarriesOn(t *testing.T) {
	r := newRig(t)
	r.pause(noHost)
	p, m := r.shows("prog is paused")
	sent := r.f.of("sendMessage")[0].Body
	if want := "prog is paused\n\n• the build host is off\nFix: Turn it on"; sent["text"] != want || sent["chat_id"] != float64(testUser) {
		t.Fatalf("message %v", sent)
	}
	if _, ok := sent["parse_mode"]; ok {
		t.Fatal("a parse mode is set")
	}
	rows := buttons(sent)
	if len(rows) != 1 || mustJSON(rows[0]) != mustJSON([]obj{{"text": "Try again", "callback_data": "pause:" + p.ID}}) {
		t.Fatalf("keyboard %v", rows)
	}

	r.pause(noHost, noSource)
	r.shows("the settings are not valid")
	if e := r.lastEdit(); e["message_id"] != float64(m.ID) || len(buttons(e)) != 1 ||
		e["text"] != "prog is paused\n\n• the build host is off\nFix: Turn it on\n\n• the settings are not valid\nFix: Correct the file" {
		t.Fatalf("edit %v", e)
	}

	if err := r.b.TryAgain("prog", p.ID); err != nil { // on the Floor
		t.Fatal(err)
	}
	r.shows("prog is checking again")
	if e := r.lastEdit(); len(buttons(e)) != 0 {
		t.Fatalf("a button while it is checking: %v", e)
	}

	r.pause(noSource)
	r.shows("prog is still paused. It checked again at ")
	if e := r.lastEdit(); len(buttons(e)) != 1 || strings.Contains(e["text"].(string), "build host") {
		t.Fatalf("edit %v", e)
	}

	r.pause()
	r.forgotten()
	if e := r.lastEdit(); e["message_id"] != float64(m.ID) || len(buttons(e)) != 0 ||
		e["text"] != "prog is working again. It was paused by:\n\n• the settings are not valid\nFix: Correct the file" {
		t.Fatalf("edit %v", e)
	}
	if n := len(r.f.of("sendMessage")); n != 1 {
		t.Fatalf("%d messages sent, want one", n)
	}

	r.pause(noHost) // a new pause is a new message
	r.shows("prog is paused")
	if n := len(r.f.of("sendMessage")); n != 2 {
		t.Fatalf("%d messages sent, want two", n)
	}
}

func TestTheSamePauseReportedAgainChangesNothing(t *testing.T) {
	r := newRig(t)
	r.pause(noHost)
	r.shows("prog is paused")
	r.pause(noHost)
	r.s.PauseChanged("prog")
	never(t, "sent or edited again", func() bool {
		return len(r.f.of("sendMessage")) != 1 || len(r.f.of("editMessageText")) != 0
	})
}

func TestAPauseThatEndsBeforeItsMessageIsSentIsNeverSent(t *testing.T) {
	r := newRig(t)
	r.f.failNext("sendMessage", reply{429, `{"ok":false,"error_code":429,"parameters":{"retry_after":100}}`})
	r.pause(noHost)
	eventually(t, "the first attempt", func() bool { return len(r.f.of("sendMessage")) == 1 })
	r.pause()
	never(t, "sent", func() bool { return len(r.f.of("sendMessage")) > 1 })
	if _, m := r.told(); m.ID != 0 {
		t.Fatalf("message %+v", m)
	}
}

func TestAPauseThatEndsWhileItsMessageIsBeingSentIsEdited(t *testing.T) {
	r := newRig(t)
	var once sync.Once
	r.s.beforeSend = func() { once.Do(func() { r.pause() }) }
	r.pause(noHost)
	eventually(t, "the message to say it carries on", func() bool { return len(r.f.of("editMessageText")) == 1 })
	r.forgotten()
	if text := r.lastEdit()["text"].(string); !strings.HasPrefix(text, "prog is working again.") {
		t.Fatalf("edit %q", text)
	}
}

// Telegram is down for more attempts than a question's edit gets.
func TestAPauseThatEndsWhileTelegramIsDownIsEditedLater(t *testing.T) {
	r := newRig(t)
	r.pause(noHost)
	r.shows("prog is paused")
	for range 6 {
		r.f.failNext("editMessageText", reply{502, "down"})
	}
	r.pause()
	r.forgotten()
	if n := len(r.f.of("editMessageText")); n != 7 {
		t.Fatalf("%d edits, want 6 failures and a success", n)
	}
	if n := len(r.f.of("sendMessage")); n != 1 {
		t.Fatalf("%d messages sent", n)
	}
}

// restart stops the service and starts another on the same board.
func (r *rig) restart(between func()) {
	r.t.Helper()
	r.s.Close()
	between()
	r.s = newService(r.t, r.b, r.f)
	r.b.OnPause(r.s.PauseChanged)
	r.h = r.s.Handler()
	r.s.Start()
}

func TestARestartSendsNoSecondMessageAndCatchesUp(t *testing.T) {
	r := newRig(t)
	r.pause(noHost)
	_, first := r.shows("prog is paused")

	r.restart(func() {})
	never(t, "sent or edited after a restart", func() bool {
		return len(r.f.of("sendMessage")) != 1 || len(r.f.of("editMessageText")) != 0
	})

	// It carries on and pauses again while Backpack's sender is stopped: the
	// old message says so, and the new pause is a message of its own.
	r.restart(func() { r.pause(); r.pause(noSource) })
	eventually(t, "a second message", func() bool { _, m := r.told(); return m.ID != 0 && m.ID != first.ID })
	e := r.f.of("editMessageText")
	if len(e) != 1 || e[0].Body["message_id"] != float64(first.ID) || !strings.HasPrefix(e[0].Body["text"].(string), "prog is working again.") {
		t.Fatalf("edits %v", e)
	}
	if s := r.f.of("sendMessage"); len(s) != 2 || !strings.Contains(s[1].Body["text"].(string), "settings are not valid") {
		t.Fatalf("messages %v", s)
	}
}

func TestAPauseNotSentBeforeARestartIsSentAfterIt(t *testing.T) {
	r := newRig(t)
	r.restart(func() { r.pause(noHost) })
	r.shows("prog is paused")
}

// failingBoard fails the first writes of a pause's message.
type failingBoard struct {
	*board.Board
	left atomic.Int32
}

func (b *failingBoard) SetPauseMessage(actor string, m board.PauseMessage) error {
	if b.left.Add(-1) >= 0 {
		return errors.New("the board is down")
	}
	return b.Board.SetPauseMessage(actor, m)
}

func TestAMessageSentButNotRecordedIsNotSentAgain(t *testing.T) {
	r := &rig{t: t, log: capture(t), b: newBoard(t), f: newFakeTelegram(t)}
	fb := &failingBoard{Board: r.b}
	fb.left.Store(3)
	r.s = newService(t, fb, r.f)
	r.b.OnPause(r.s.PauseChanged)
	r.pause(noHost)
	r.shows("prog is paused")
	if n := len(r.f.of("sendMessage")); n != 1 {
		t.Fatalf("%d messages sent", n)
	}
}

func TestARefusedPauseMessageIsLoggedAndLeft(t *testing.T) {
	// Not started: the sweep of a start looks at every pause once more.
	r := &rig{t: t, log: capture(t), b: newBoard(t), f: newFakeTelegram(t)}
	r.s = newService(t, r.b, r.f)
	r.b.OnPause(r.s.PauseChanged)
	r.f.failNext("sendMessage", reply{403, `{"ok":false,"error_code":403,"description":"bot was blocked"}`})
	r.pause(noHost)
	eventually(t, "the refusal to be logged", func() bool { return strings.Contains(r.log.String(), "bot was blocked") })
	never(t, "sent again", func() bool { return len(r.f.of("sendMessage")) > 1 })
}

func TestAMessageThatCannotBeEditedIsNotTriedForEver(t *testing.T) {
	gone := reply{400, `{"ok":false,"error_code":400,"description":"message to edit not found"}`}
	r := newRig(t)
	r.pause(noHost)
	r.shows("prog is paused")
	r.f.failNext("editMessageText", gone, gone)
	r.pause(noSource)
	r.shows("the settings are not valid")
	r.pause()
	r.forgotten()
	if n := len(r.f.of("editMessageText")); n != 2 {
		t.Fatalf("%d edits", n)
	}
	never(t, "tried again", func() bool { return len(r.f.of("editMessageText")) > 2 || len(r.f.of("sendMessage")) > 1 })
}

func TestTheButtonAsksTheProgramToTryAgainOnce(t *testing.T) {
	r := newRig(t)
	r.pause(noHost)
	p, m := r.shows("prog is paused")
	push := func() {
		t.Helper()
		if w := r.deliver(press(testUser, testUser, "private", m.ID, "pause:"+p.ID)); w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	push()
	if got, _ := r.told(); !got.TryAsked {
		t.Fatalf("not asked: %+v", got)
	}
	push()
	r.pause()
	push()
	r.pause(noHost)
	push() // the button of the pause that is over never reaches the newer one
	if got, _ := r.told(); got.TryAsked {
		t.Fatalf("an old button asked: %+v", got)
	}
	want := []string{"Asked prog to check again.", "prog is already checking again", "That pause is over.", "That pause is over."}
	if got := toasts(r.f); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("the person was told %q", got)
	}
}

func TestPressesAtOnceAskOnce(t *testing.T) {
	r := newRig(t)
	r.pause(noHost)
	p, m := r.shows("prog is paused")
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.deliver(press(testUser, testUser, "private", m.ID, "pause:"+p.ID))
		}()
	}
	wg.Wait()
	asked := 0
	for _, text := range toasts(r.f) {
		if strings.HasPrefix(text, "Asked") {
			asked++
		}
	}
	if asked != 1 || len(toasts(r.f)) != 5 {
		t.Fatalf("the person was told %q", toasts(r.f))
	}
}

func TestNobodyElseCanPressTryAgain(t *testing.T) {
	r := newRig(t)
	r.pause(noHost)
	p, m := r.shows("prog is paused")
	r.deliver(press(1, testUser, "private", m.ID, "pause:"+p.ID))
	r.deliver(press(testUser, -5, "group", m.ID, "pause:"+p.ID))
	if w := r.deliverWith("nope", press(testUser, testUser, "private", m.ID, "pause:"+p.ID)); w.Code != http.StatusUnauthorized {
		t.Fatalf("a wrong secret answered %d", w.Code)
	}
	if got, _ := r.told(); got.TryAsked {
		t.Fatal("asked")
	}
	r.deliver(press(testUser, testUser, "private", m.ID, "pause:"))
	r.deliver(press(testUser, testUser, "private", m.ID, "pause:nope"))
	if got, _ := r.told(); got.TryAsked {
		t.Fatal("a button that names no pause asked")
	}
}

func TestALongPauseFitsTelegramsLimitAndCountsWhatIsLeftOut(t *testing.T) {
	r := newRig(t)
	long := make([]board.PauseProblem, 16)
	for i := range long { // characters that Telegram counts twice
		long[i] = board.PauseProblem{Text: strings.Repeat("😀", 500), Fix: strings.Repeat("🔧", 500)}
	}
	r.pause(long...)
	_, m := r.shows("prog is paused")
	if !strings.Contains(m.Text, "🔧") || !strings.HasSuffix(m.Text, "\n\nand 15 more, on the Floor") {
		t.Fatalf("message ends %q", m.Text[len(m.Text)-60:])
	}
	r.pause()
	r.forgotten()
	for _, text := range []string{m.Text, r.lastEdit()["text"].(string)} {
		if n := len(utf16.Encode([]rune(text))); n > 4096 {
			t.Fatalf("%d of Telegram's characters", n)
		}
	}
}

func TestWithTelegramOffAPauseTellsNobody(t *testing.T) {
	var s *Service
	s.PauseChanged("prog")
}
