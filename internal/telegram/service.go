package telegram

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Board is what the service needs of the board.
type Board interface {
	Story(ws, id string) (board.Story, error)
	AnswerQuestion(ws, actor, id string, a board.Answer) (board.Story, error)
	FindQuestion(question string, message int64) (board.Change, error)
	PendingQuestions() ([]board.Change, error)
	SetQuestionMessage(ws, id, question string, message int64) error
	SetQuestionShownClosed(ws, id, question string) error
	ChatPost(actor, text string) (*board.ChatEntry, error)
	Pauses() ([]board.ProgramPause, error)
	TryAgain(actor, id string) error
	PauseTold(actor string) (board.ProgramPause, board.PauseMessage, error)
	PausesToTell() ([]string, error)
	SetPauseMessage(actor string, m board.PauseMessage) error
}

// Service sends questions to one person's Telegram chat and takes their
// answers, and carries the alarms raised on the board to the same person
// (AlarmRaised, AlarmCleared). A message from that person that is not an
// answer becomes a message in the board's conversation (ChatPost), and the
// conversation's answer to it comes back to them in Telegram (ChatChanged).
// A program that says it cannot work is one message too (PauseChanged).
// A nil *Service is Telegram switched off: every method does nothing and the
// route is 404.
//
// What there is to do is read from the board each time, never remembered: a
// question that is open and has no message yet is sent; one that is closed,
// has a message and does not yet show it is edited. So a restart, a retry and
// a change made anywhere (a page, the API) all lead to the same place. A
// program's pause is worked out the same way, in the same queue. A story is
// looked at by one goroutine at a time, and a change meanwhile makes
// it look again.
type Service struct {
	cfg    Config
	board  Board
	client *http.Client
	// secret is what Telegram sends back on every update, derived from the
	// token so nobody has to keep one.
	secret string

	// What tests change; New sets what a running service uses.
	base        string        // Telegram's address
	timeout     time.Duration // for one request
	firstWait   time.Duration // the first retry's wait, doubling to maxWait
	maxWait     time.Duration
	unit        time.Duration // what Telegram's retry_after is counted in
	editTries   int           // attempts at one edit before it is dropped
	typingEvery time.Duration // how often the bot is shown typing while an answer is written
	beforeSend  func()

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu     sync.Mutex
	busy   map[board.Change]bool
	again  map[board.Change]bool
	tries  map[board.Change]int
	timers map[board.Change]*time.Timer // at most one retry wait pending per story

	alarms map[alarmKey]*alarmState // alarms on their way to Telegram, and their messages
	chats  map[int]*chatState       // chat messages the service is watching for their answers
}

// New returns the service for cfg and board b. Start begins its work.
func New(cfg Config, b Board) *Service {
	m := hmac.New(sha256.New, []byte(cfg.Token))
	m.Write([]byte("backpack telegram webhook"))
	s := &Service{
		cfg: cfg, board: b, secret: hex.EncodeToString(m.Sum(nil)),
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		base:   "https://api.telegram.org", timeout: 15 * time.Second,
		firstWait: time.Second, maxWait: 5 * time.Minute, unit: time.Second, editTries: 4,
		// The typing indicator lasts about five seconds, so it is refreshed
		// before that.
		typingEvery: 4 * time.Second,
		busy:        map[board.Change]bool{}, again: map[board.Change]bool{}, tries: map[board.Change]int{},
		timers: map[board.Change]*time.Timer{},
		alarms: map[alarmKey]*alarmState{},
		chats:  map[int]*chatState{},
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	return s
}

// backoff is the wait before attempt number attempt (1, 2, ...) is made again:
// one second, doubling, up to five minutes.
func (s *Service) backoff(attempt int) time.Duration {
	wait := s.firstWait
	for range attempt - 1 {
		if wait *= 2; wait >= s.maxWait {
			return s.maxWait
		}
	}
	return min(wait, s.maxWait)
}

// Start registers the webhook with Telegram and sends whatever a previous run
// left unsent, in the background: Backpack serves normally while Telegram is
// down, and both are retried with a growing wait.
func (s *Service) Start() {
	if s == nil {
		return
	}
	s.spawn(s.register)
	s.spawn(s.sweep)
}

func (s *Service) spawn(f func()) {
	s.wg.Add(1)
	go func() { defer s.wg.Done(); f() }()
}

// Close stops the service's work and waits for it to end.
func (s *Service) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.cancel()
	for _, t := range s.timers {
		t.Stop()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// sleep waits d, and says false when the service is closed first.
func (s *Service) sleep(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-s.ctx.Done():
		return false
	}
}

func (s *Service) register() {
	for attempt := 1; ; attempt++ {
		err := s.call(s.ctx, "setWebhook", map[string]any{
			"url": s.cfg.WebhookURL(), "secret_token": s.secret,
			"allowed_updates": []string{"message", "callback_query"},
		}, nil)
		if err == nil {
			s.logf("webhook registered")
			return
		}
		wait := s.backoff(attempt)
		s.logf("registering the webhook failed, trying again in %v: %v", wait, err)
		if !s.sleep(wait) {
			return
		}
	}
}

// sweep queues every question and pause the board says Telegram still has to
// be told about.
func (s *Service) sweep() {
	for attempt := 1; ; attempt++ {
		pending, err := s.board.PendingQuestions()
		paused, perr := s.board.PausesToTell()
		for _, c := range pending {
			s.enqueue(c)
		}
		for _, actor := range paused {
			s.PauseChanged(actor)
		}
		if err = errors.Join(err, perr); err == nil {
			return
		}
		wait := s.backoff(attempt)
		s.logf("listing what to send failed, trying again in %v: %v", wait, err)
		if !s.sleep(wait) {
			return
		}
	}
}

// Changed is the board's OnChange: a story that changed may have a question
// to send or to close. It never blocks the change.
func (s *Service) Changed(c board.Change) {
	if s == nil || c.Kind != board.KindStory {
		return
	}
	s.enqueue(c)
}

// enqueue has the story looked at: now, or once the look already under way
// ends. A story waiting out a retry is left to its timer, which looks at the
// board anyway, so a change meanwhile cannot cut Telegram's wait short.
func (s *Service) enqueue(k board.Change) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil || s.timers[k] != nil {
		return
	}
	if s.busy[k] {
		s.again[k] = true
		return
	}
	s.busy[k] = true
	s.spawn(func() { s.drain(k) })
}

func (s *Service) drain(k board.Change) {
	for {
		wait := s.step(k)
		s.mu.Lock()
		again := s.again[k]
		delete(s.again, k)
		if again && wait == 0 { // a wait is kept: the look after it sees the change too
			s.mu.Unlock()
			continue
		}
		delete(s.busy, k)
		if wait > 0 && s.ctx.Err() == nil {
			s.timers[k] = time.AfterFunc(wait, func() {
				s.mu.Lock()
				delete(s.timers, k)
				s.mu.Unlock()
				s.enqueue(k)
			})
		}
		s.mu.Unlock()
		return
	}
}

func (s *Service) attempts(k board.Change, reset bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if reset {
		delete(s.tries, k)
		return 0
	}
	s.tries[k]++
	return s.tries[k]
}

// step does what the board says is due for one story or paused program, and answers how long to
// wait before looking again (0 for never).
func (s *Service) step(k board.Change) time.Duration {
	if k.Kind == kindPause {
		return s.pauseStep(k)
	}
	st, err := s.board.Story(k.Workspace, k.ID)
	if err != nil {
		var be *board.Error
		if errors.As(err, &be) && be.Kind == board.NotFound {
			return 0
		}
		s.logf("reading story %q in %q failed: %v", k.ID, k.Workspace, err)
		return s.backoff(s.attempts(k, false))
	}
	q := st.Question
	switch {
	case q == nil:
	case q.State == board.QuestionOpen && q.MessageID == 0:
		return s.send(k, st)
	case q.State != board.QuestionOpen && q.MessageID != 0 && !q.ShownClosed:
		return s.edit(k, st)
	}
	s.attempts(k, true)
	return 0
}

// render is the question as the person sees it: the story's title and the
// question, and once it is closed, how. Nothing else of the board goes out.
func render(st board.Story) string {
	q := st.Question
	text := clip(st.Title, 200) + "\n\n" + q.Text
	switch q.State {
	case board.QuestionAnswered:
		text += "\n\nAnswered: " + q.Answer
	case board.QuestionWithdrawn:
		text += "\n\nNo longer needed."
	}
	return clip(text, 2040)
}

func (s *Service) send(k board.Change, st board.Story) time.Duration {
	q := st.Question
	var rows [][]map[string]string
	for i, o := range q.Options {
		rows = append(rows, []map[string]string{{"text": o, "callback_data": q.ID + ":" + strconv.Itoa(i)}})
	}
	if s.beforeSend != nil {
		s.beforeSend()
	}
	var sent struct {
		MessageID int64 `json:"message_id"`
	}
	err := s.call(s.ctx, "sendMessage", map[string]any{
		"chat_id": s.cfg.UserID, "text": render(st),
		"reply_markup": map[string]any{"inline_keyboard": rows},
	}, &sent)
	if err != nil {
		return s.failed(k, "sending the question", err)
	}
	s.attempts(k, true)
	if err := s.board.SetQuestionMessage(k.Workspace, k.ID, q.ID, sent.MessageID); err != nil {
		s.logf("the question on %q was sent but not recorded, so it may be sent again: %v", k.ID, err)
		return s.backoff(s.attempts(k, false))
	}
	// A change while it was being sent has already asked for another look.
	return 0
}

func (s *Service) edit(k board.Change, st board.Story) time.Duration {
	q := st.Question
	err := s.call(s.ctx, "editMessageText", map[string]any{
		"chat_id": s.cfg.UserID, "message_id": q.MessageID, "text": render(st),
		"reply_markup": map[string]any{"inline_keyboard": [][]any{}},
	}, nil)
	var ae *apiError
	if errors.As(err, &ae) && ae.Code == http.StatusBadRequest && containsFold(ae.Desc, "message is not modified") {
		err = nil
	}
	if err == nil {
		s.attempts(k, true)
		if err := s.board.SetQuestionShownClosed(k.Workspace, k.ID, q.ID); err != nil {
			s.logf("the message of %q was edited but not recorded: %v", k.ID, err)
			return s.backoff(s.attempts(k, false))
		}
		return 0
	}
	if s.ctx.Err() != nil {
		return 0
	}
	if n := s.attempts(k, false); !(errors.As(err, &ae) && !ae.transient()) && n < s.editTries {
		return s.retryWait(n, err, "editing the question's message")
	}
	s.logf("gave up editing the message of %q: %v", k.ID, err)
	s.attempts(k, true)
	if err := s.board.SetQuestionShownClosed(k.Workspace, k.ID, q.ID); err != nil {
		s.logf("dropping the edit of %q could not be recorded, so it is tried again at the next start: %v", k.ID, err)
	}
	return 0
}

// failed decides what a failed call leads to: a refusal Telegram would repeat
// is logged and left; anything else is tried again after a growing wait.
func (s *Service) failed(k board.Change, what string, err error) time.Duration {
	var ae *apiError
	if errors.As(err, &ae) && !ae.transient() {
		s.logf("%s for %q was refused, not trying again: %v", what, k.ID, err)
		s.attempts(k, true)
		return 0
	}
	if s.ctx.Err() != nil {
		return 0
	}
	return s.retryWait(s.attempts(k, false), err, what)
}

// retryWait is how long to wait after the nth failure, never less than
// Telegram asked for.
func (s *Service) retryWait(n int, err error, what string) time.Duration {
	wait := s.backoff(n)
	var ae *apiError
	if errors.As(err, &ae) && ae.RetryAfter > 0 {
		wait = max(wait, time.Duration(ae.RetryAfter)*s.unit)
	}
	s.logf("%s failed, trying again in %v: %v", what, wait, err)
	return wait
}
