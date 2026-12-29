package telegram

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// Everything here is invented: the token is not a real one, and the numbers
// are not a real user's.
const (
	testToken  = "123456:invented-token-for-tests-only"
	testUser   = 4242
	testPublic = "https://backpack.example.test"
)

// call is one request the fake Telegram received.
type call struct {
	Method string
	Body   map[string]any
}

// reply is what the fake answers: an HTTP status and a body ("" for a plain
// success).
type reply struct {
	Status int
	Body   string
}

// fakeTelegram stands in for api.telegram.org. Replies queued for a method
// are used first, one per request; after that every request succeeds.
type fakeTelegram struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	calls  []call
	script map[string][]reply
	nextID int64
}

func newFakeTelegram(t *testing.T) *fakeTelegram {
	f := &fakeTelegram{t: t, script: map[string][]reply{}, nextID: 100}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTelegram) serve(w http.ResponseWriter, r *http.Request) {
	method, ok := strings.CutPrefix(r.URL.Path, "/bot"+testToken+"/")
	if !ok {
		http.Error(w, `{"ok":false,"error_code":404,"description":"Not Found"}`, http.StatusNotFound)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	body := map[string]any{}
	json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.calls = append(f.calls, call{method, body})
	var rep *reply
	if q := f.script[method]; len(q) > 0 {
		rep, f.script[method] = &q[0], q[1:]
	}
	f.nextID++
	id := f.nextID
	f.mu.Unlock()
	if rep != nil && rep.Status != 0 {
		w.WriteHeader(rep.Status)
		io.WriteString(w, rep.Body)
		return
	}
	result := "true"
	if method == "sendMessage" {
		result = `{"message_id": ` + itoa(id) + `}`
	}
	io.WriteString(w, `{"ok": true, "result": `+result+`}`)
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// failNext queues replies for method.
func (f *fakeTelegram) failNext(method string, rs ...reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.script[method] = append(f.script[method], rs...)
}

func (f *fakeTelegram) of(method string) []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []call
	for _, c := range f.calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeTelegram) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// eventually waits for cond, which the service meets from its own goroutines.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// quietly makes sure nothing more happens: cond stays false for a while.
func never(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(150 * time.Millisecond); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if cond() {
			t.Fatalf("unexpectedly %s", what)
		}
	}
}

// rig is a real board with one workspace, "demo", a service wired to it and
// the fake Telegram it talks to.
type rig struct {
	t   *testing.T
	b   *board.Board
	f   *fakeTelegram
	s   *Service
	h   http.Handler
	log *syncBuffer
}

// syncBuffer collects what the service logs.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newBoard(t *testing.T) *board.Board {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	return b
}

// capture sends the standard logger to a buffer for the test.
func capture(t *testing.T) *syncBuffer {
	buf := &syncBuffer{}
	log.SetOutput(buf)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	return buf
}

func testConfig() Config { return Config{Token: testToken, UserID: testUser, PublicURL: testPublic} }

// newService builds a service for b against f, with waits short enough for a
// test. It is not started.
func newService(t *testing.T, b Board, f *fakeTelegram) *Service {
	s := New(testConfig(), b)
	s.base = f.srv.URL
	s.firstWait, s.maxWait, s.unit = 5*time.Millisecond, 40*time.Millisecond, time.Millisecond
	s.typingEvery = 5 * time.Millisecond
	t.Cleanup(s.Close)
	return s
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, log: capture(t), b: newBoard(t), f: newFakeTelegram(t)}
	r.s = newService(t, r.b, r.f)
	r.b.OnChange(r.s.Changed)
	r.b.OnChat(r.s.ChatChanged)
	r.b.OnPause(r.s.PauseChanged)
	r.h = r.s.Handler()
	r.s.Start()
	return r
}

// story adds a story, marked for automatic building, and asks a question on it.
func (r *rig) asked(title string) board.Story {
	r.t.Helper()
	s, err := r.b.AddStory("demo", "tester", board.NewStory{Title: title})
	if err != nil {
		r.t.Fatal(err)
	}
	s, err = r.b.AskQuestion("demo", "prog-a", s.ID, board.NewQuestion{Text: "Queue or cron?", Options: []string{"Queue", "Cron job"}})
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

func (r *rig) story(id string) board.Story {
	r.t.Helper()
	s, err := r.b.Story("demo", id)
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

// sent waits for the question's message to go out and be recorded, and
// returns its number.
func (r *rig) sent(id string) int64 {
	r.t.Helper()
	eventually(r.t, "the question to be sent and recorded", func() bool { return r.story(id).Question.MessageID != 0 })
	return r.story(id).Question.MessageID
}

// deliver posts an update to the webhook with the right secret.
func (r *rig) deliver(update any) *httptest.ResponseRecorder {
	return r.deliverWith(r.s.secret, update)
}

func (r *rig) deliverWith(secret string, update any) *httptest.ResponseRecorder {
	r.t.Helper()
	raw, err := json.Marshal(update)
	if err != nil {
		r.t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/v1/telegram", bytes.NewReader(raw))
	if secret != "" {
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

type obj = map[string]any

// press is the update Telegram sends when a button is pressed.
func press(from, chatID int64, chatType string, message int64, data string) obj {
	return obj{"update_id": 1, "callback_query": obj{
		"id": "cb-1", "from": obj{"id": from}, "data": data,
		"message": obj{"message_id": message, "chat": obj{"id": chatID, "type": chatType}},
	}}
}

// say is the update Telegram sends for a message, a reply when replyTo is not 0.
func say(from, chatID int64, chatType, text string, replyTo int64) obj {
	m := obj{"message_id": 9, "from": obj{"id": from}, "chat": obj{"id": chatID, "type": chatType}, "text": text}
	if replyTo != 0 {
		m["reply_to_message"] = obj{"message_id": replyTo}
	}
	return obj{"update_id": 2, "message": m}
}

func data(q board.Question, option int) string { return q.ID + ":" + itoa(int64(option)) }

func mustJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}
