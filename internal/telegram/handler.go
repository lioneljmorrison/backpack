package telegram

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// bodyLimit is the most of an update that is read. An update is a few
// kilobytes (a reply carries the message it replies to); anyone can send one
// before its secret is checked, so it is kept small.
const bodyLimit = 256 << 10

// What the person is told, in one line.
const (
	hintReply   = "Reply to a question to answer it in your own words, or press one of its buttons."
	hintClosed  = "That question is no longer open."
	hintInvalid = "That answer was not accepted: it is too long or has characters Backpack does not store."
	hintChat    = "That message was not accepted: it is too long or has characters Backpack does not store."
)

type update struct {
	Message       *message  `json:"message"`
	CallbackQuery *callback `json:"callback_query"`
}

type message struct {
	MessageID int64 `json:"message_id"`
	From      *struct {
		ID int64 `json:"id"`
	} `json:"from"`
	Chat struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	} `json:"chat"`
	Text    string `json:"text"`
	ReplyTo *struct {
		MessageID int64 `json:"message_id"`
	} `json:"reply_to_message"`
}

type callback struct {
	ID   string `json:"id"`
	From struct {
		ID int64 `json:"id"`
	} `json:"from"`
	Message *message `json:"message"`
	Data    string   `json:"data"`
}

// Handler is the webhook, POST /v1/telegram. It sits outside the bearer token:
// an update is trusted only when X-Telegram-Bot-Api-Secret-Token is the secret
// this service registered, compared in constant time before the body is read,
// and then only when it comes from the configured user in their private chat
// with the bot (a button pressed in a group, or by anyone else, is a 2xx that
// changes nothing). With Telegram off it is a 404.
//
// A press or a reply answers through the board as TelegramActor, and any
// other message from the person becomes a message in the board's
// conversation, whose answer comes back in Telegram when it is written. What
// can never succeed (a question already answered, a button that is not ours)
// is answered 2xx and the person told in a line; only a failing board is a
// 5xx, so Telegram sends the update again. Updates repeated or racing answer
// once, because the board lets only one answer through.
func (s *Service) Handler() http.Handler {
	if s == nil {
		return http.NotFoundHandler()
	}
	return http.HandlerFunc(s.serve)
}

func (s *Service) serve(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Telegram-Bot-Api-Secret-Token")), []byte(s.secret)) != 1 {
		http.Error(w, "bad secret", http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimit))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "cannot read body", http.StatusBadRequest)
		return
	}
	var u update
	if json.Unmarshal(body, &u) != nil {
		http.Error(w, "not JSON", http.StatusBadRequest)
		return
	}
	ok := true // an update of a kind we did not ask for changes nothing
	switch {
	case u.CallbackQuery != nil:
		ok = s.press(r.Context(), u.CallbackQuery)
	case u.Message != nil:
		ok = s.said(r.Context(), u.Message)
	}
	if !ok {
		http.Error(w, "the board could not record this", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// theChat is true for the configured user's private chat.
func (s *Service) theChat(m *message) bool {
	return m != nil && m.Chat.Type == "private" && m.Chat.ID == s.cfg.UserID
}

// press answers a button: a question's choice, or a pause's Try again. It says false when the board failed.
func (s *Service) press(ctx context.Context, cb *callback) bool {
	if cb.From.ID != s.cfg.UserID || !s.theChat(cb.Message) {
		return true
	}
	toast := func(text string) bool {
		if err := s.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": cb.ID, "text": text}, nil); err != nil {
			s.logf("answering a button press failed: %v", err)
		}
		return true
	}
	if id, ok := strings.CutPrefix(cb.Data, pausePrefix); ok {
		text, err := s.pressTryAgain(id)
		if err != nil {
			s.logf("asking a program to try again failed: %v", err)
			return false
		}
		return toast(text)
	}
	question, index, found := strings.Cut(cb.Data, ":")
	n, err := strconv.Atoi(index)
	if !found || question == "" || err != nil || n < 0 {
		return toast("That button is not one of Backpack's.")
	}
	got, err := s.board.FindQuestion(question, 0)
	if err != nil {
		if isKind(err, board.NotFound) {
			return toast("That question is no longer here.")
		}
		s.logf("looking up a question failed: %v", err)
		return false
	}
	_, err = s.board.AnswerQuestion(got.Workspace, board.TelegramActor, got.ID,
		board.Answer{Question: question, Option: &n, Via: board.ViaTelegramButton})
	switch {
	case err == nil:
		return toast("Answered.")
	case isKind(err, board.Conflict), isKind(err, board.NotFound):
		return toast("That question is no longer open.")
	case isKind(err, board.Invalid):
		return toast("That choice is not available.")
	}
	s.logf("answering a question failed: %v", err)
	return false
}

// said takes a message: a reply to a question's message is its answer, a
// message with nothing in it gets a hint, and any other becomes a message in
// the board's conversation, whose answer comes back when it is written
// (chatWatch). It says false when the board failed.
func (s *Service) said(ctx context.Context, m *message) bool {
	if m.From == nil || m.From.ID != s.cfg.UserID || !s.theChat(m) {
		return true
	}
	text := strings.TrimSpace(m.Text)
	if m.ReplyTo != nil && text != "" {
		got, err := s.board.FindQuestion("", m.ReplyTo.MessageID)
		switch {
		case err == nil:
			err = s.reply(got, m)
			switch {
			case err == nil:
				return true // the message itself is edited to show the answer
			case isKind(err, board.Conflict), isKind(err, board.NotFound):
				return s.hint(ctx, hintClosed)
			case isKind(err, board.Invalid):
				return s.hint(ctx, hintInvalid)
			default:
				s.logf("answering a question failed: %v", err)
				return false
			}
		case !isKind(err, board.NotFound):
			s.logf("looking up a question failed: %v", err)
			return false
		}
		// The message is not a reply to a question: it is a chat message.
	}
	if text == "" {
		return s.hint(ctx, hintReply)
	}
	e, err := s.board.ChatPost(board.TelegramActor, m.Text)
	if err != nil {
		if isKind(err, board.Invalid) {
			return s.hint(ctx, hintChat)
		}
		s.logf("keeping the message failed: %v", err)
		return false
	}
	s.chatWatch(e.Seq)
	return true
}

// hint tells the person one line. A failed send is logged and passed over:
// the update is answered 2xx either way, because Telegram has nothing to
// retry a hint with.
func (s *Service) hint(ctx context.Context, text string) bool {
	if err := s.call(ctx, "sendMessage", map[string]any{"chat_id": s.cfg.UserID, "text": text}, nil); err != nil {
		s.logf("sending a hint failed: %v", err)
	}
	return true
}

// reply answers the question m replies to, named by its id, so that a question
// asked on the story meanwhile is not answered with words meant for this one.
func (s *Service) reply(c board.Change, m *message) error {
	st, err := s.board.Story(c.Workspace, c.ID)
	if err != nil {
		return err
	}
	if st.Question == nil || st.Question.MessageID != m.ReplyTo.MessageID {
		return &board.Error{Kind: board.Conflict, Msg: "the question was replaced"}
	}
	_, err = s.board.AnswerQuestion(c.Workspace, board.TelegramActor, c.ID,
		board.Answer{Question: st.Question.ID, Text: m.Text, Via: board.ViaTelegramReply})
	return err
}

func isKind(err error, k board.Kind) bool {
	var be *board.Error
	return errors.As(err, &be) && be.Kind == k
}
