package telegram

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// kindPause marks a program's pause in the service's queue, beside the
// stories: its key is the program's name, in no workspace.
const kindPause = "pause"

// pausePrefix begins the data of a Try again button; the pause's id follows.
const pausePrefix = "pause:"

// pauseBodyMax leaves room for the line above the problems in a message of
// 2040 characters, which Telegram accepts even when it counts each as two.
const pauseBodyMax = 1700

// PauseChanged is the board's OnPause: a paused program is one message, sent
// once and edited until the program carries on. What is due is the difference
// between the pause and what the message is recorded to show. It never blocks
// the caller. A nil *Service does nothing.
func (s *Service) PauseChanged(actor string) {
	if s == nil {
		return
	}
	s.enqueue(board.Change{Kind: kindPause, ID: actor})
}

// pauseStep does what is due for one program, and answers how long to wait
// before looking again (0 for never).
func (s *Service) pauseStep(k board.Change) time.Duration {
	p, m, err := s.board.PauseTold(k.ID)
	if err != nil {
		s.logf("reading the pause of %q failed: %v", k.ID, err)
		return s.backoff(s.attempts(k, false))
	}
	switch {
	case m.ID != 0 && m.Pause != p.ID:
		// That pause is over, whether or not a newer one has begun. Its
		// problems are gone from the board, so they are kept from the message.
		_, problems, _ := strings.Cut(m.Text, "\n\n")
		text := clip(k.ID, 200) + " is working again. It was paused by:\n\n" + problems
		if wait := s.pauseEdit(k, m.ID, text, "", board.PauseMessage{}); wait != 0 || s.ctx.Err() != nil {
			return wait
		}
		return s.pauseStep(k)
	case p.ID == "":
	case m.ID == 0:
		return s.pauseSend(k, p)
	case m.Text != pauseRender(p):
		text := pauseRender(p)
		return s.pauseEdit(k, m.ID, text, tryButton(p), board.PauseMessage{Pause: p.ID, ID: m.ID, Text: text})
	}
	s.attempts(k, true)
	return 0
}

func (s *Service) pauseSend(k board.Change, p board.ProgramPause) time.Duration {
	if s.beforeSend != nil {
		s.beforeSend()
	}
	text := pauseRender(p)
	var sent struct {
		MessageID int64 `json:"message_id"`
	}
	err := s.call(s.ctx, "sendMessage", map[string]any{
		"chat_id": s.cfg.UserID, "text": text, "reply_markup": pauseKeyboard(tryButton(p)),
	}, &sent)
	if err != nil {
		return s.failed(k, "sending the pause", err)
	}
	// The message is out, so only recording it is tried again, never sending.
	for attempt := 1; ; attempt++ {
		err := s.board.SetPauseMessage(k.ID, board.PauseMessage{Pause: p.ID, ID: sent.MessageID, Text: text})
		if err == nil {
			s.attempts(k, true)
			return 0
		}
		wait := s.backoff(attempt)
		s.logf("the pause of %q was sent but not recorded, trying again in %v: %v", k.ID, wait, err)
		if !s.sleep(wait) {
			return 0
		}
	}
}

// pauseEdit makes message id read text, and records after once it does. An
// edit Telegram would refuse again (the message was deleted) counts as done;
// any other failure is tried until it works, however long Telegram is down.
func (s *Service) pauseEdit(k board.Change, id int64, text, button string, after board.PauseMessage) time.Duration {
	err := s.call(s.ctx, "editMessageText", map[string]any{
		"chat_id": s.cfg.UserID, "message_id": id, "text": text, "reply_markup": pauseKeyboard(button),
	}, nil)
	var ae *apiError
	if errors.As(err, &ae) && ae.Code == http.StatusBadRequest && containsFold(ae.Desc, "message is not modified") {
		err = nil
	}
	if err != nil {
		if wait := s.failed(k, "editing the pause's message", err); wait != 0 || s.ctx.Err() != nil {
			return wait
		}
	}
	if err := s.board.SetPauseMessage(k.ID, after); err != nil {
		s.logf("the pause's message of %q was edited but not recorded: %v", k.ID, err)
		return s.backoff(s.attempts(k, false))
	}
	s.attempts(k, true)
	return 0
}

// tryButton is the data of the pause's button, or "" while the program is
// already checking.
func tryButton(p board.ProgramPause) string {
	if p.TryAsked {
		return ""
	}
	return pausePrefix + p.ID
}

func pauseKeyboard(button string) map[string]any {
	rows := [][]map[string]string{}
	if button != "" {
		rows = append(rows, []map[string]string{{"text": "Try again", "callback_data": button}})
	}
	return map[string]any{"inline_keyboard": rows}
}

// pauseRender is the pause as the person sees it: how things stand on the
// first line, then each problem and its fix. Problems that do not fit are
// counted, not cut.
func pauseRender(p board.ProgramPause) string {
	text := clip(p.Actor, 200)
	switch at, err := time.Parse(time.RFC3339Nano, p.CheckedAt); {
	case p.TryAsked:
		text += " is checking again"
	case err == nil:
		text += " is still paused. It checked again at " + at.UTC().Format("15:04") + " UTC."
	default:
		text += " is paused"
	}
	body := ""
	for i, pr := range p.Problems {
		next := "\n\n• " + pr.Text + "\nFix: " + pr.Fix
		if utf8.RuneCountInString(body+next) > pauseBodyMax {
			body += fmt.Sprintf("\n\nand %d more, on the Floor", len(p.Problems)-i)
			break
		}
		body += next
	}
	return text + body
}

// pressTryAgain asks the program whose pause has the given id to check again,
// and answers what to tell the person. An error is the board failing.
func (s *Service) pressTryAgain(id string) (string, error) {
	pauses, err := s.board.Pauses()
	if err != nil {
		return "", err
	}
	for _, p := range pauses {
		if p.ID != id {
			continue
		}
		err := s.board.TryAgain(p.Actor, id)
		var be *board.Error
		switch {
		case err == nil:
			return clip("Asked "+p.Actor+" to check again.", 200), nil
		case errors.As(err, &be) && be.Kind == board.Conflict:
			return clip(be.Msg, 200), nil
		}
		return "", err
	}
	return "That pause is over.", nil
}
