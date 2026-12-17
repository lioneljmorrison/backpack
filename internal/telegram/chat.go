package telegram

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// chatSendMax is the most characters Telegram accepts in one message; an
// answer longer than that is split at line boundaries.
const chatSendMax = 4096

// chatState is one chat message the service is watching for its answer: the
// answer lines received so far, and whether the message has been answered.
// Fields are read and written under the service's mutex.
type chatState struct {
	text     []string
	answered bool
}

// ChatChanged is the board's OnChat for the conversation: answer lines
// gather on the message the person asked about here, and once it is answered
// the finished answer is sent to them, split at Telegram's limit. Events for
// anything else — a message posted elsewhere on the board, a message this
// service did not watch — are passed over. It never blocks the caller. A nil
// *Service does nothing.
func (s *Service) ChatChanged(e board.ChatEntry) {
	if s == nil {
		return
	}
	s.mu.Lock()
	st := s.chats[e.Seq]
	if st == nil {
		s.mu.Unlock()
		return
	}
	if e.Answered {
		st.answered = true
		text := strings.Join(st.text, "\n")
		s.mu.Unlock()
		s.spawn(func() { s.chatAnswer(e.Seq, st, text) })
		return
	}
	for _, l := range e.Lines {
		st.text = append(st.text, l.Text)
	}
	s.mu.Unlock()
}

// chatWatch starts watching the chat message just posted from this chat: the
// bot shows the person it is typing while the answer is being written, until
// the message is answered (ChatChanged) or the service closes. It is called
// from the webhook, after the message is kept, so the board's event for the
// message itself — fired while it was being posted — was passed over.
func (s *Service) chatWatch(seq int) {
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	st := &chatState{}
	s.chats[seq] = st
	s.mu.Unlock()
	s.spawn(func() { s.chatTyping(seq, st) })
}

// chatTyping shows the bot is typing until the message is answered or the
// service closes. The indicator lasts about five seconds, so it is refreshed
// every typingEvery. A failed refresh is logged and passed over: the answer
// is what matters, and the next refresh shows the typing again.
func (s *Service) chatTyping(seq int, st *chatState) {
	for {
		if err := s.call(s.ctx, "sendChatAction", map[string]any{"chat_id": s.cfg.UserID, "action": "typing"}, nil); err != nil && s.ctx.Err() == nil {
			s.logf("showing the bot is typing failed: %v", err)
		}
		s.mu.Lock()
		cur, ok := s.chats[seq]
		done := !ok || cur != st || st.answered
		s.mu.Unlock()
		if done || s.ctx.Err() != nil || !s.sleep(s.typingEvery) {
			return
		}
	}
}

// chatAnswer sends the finished answer of one chat message: the answer lines
// in order, split at Telegram's character limit. Each part is retried with a
// growing wait while Telegram is down; a refusal it would repeat drops the
// answer, logged — the board keeps it, and the person can read it on the page.
func (s *Service) chatAnswer(seq int, st *chatState, text string) {
	parts := splitChat(text, chatSendMax)
	if len(parts) == 0 {
		s.forgetChat(seq, st)
		return
	}
	for i, part := range parts {
		for attempt := 1; ; attempt++ {
			if s.beforeSend != nil {
				s.beforeSend()
			}
			err := s.call(s.ctx, "sendMessage", map[string]any{"chat_id": s.cfg.UserID, "text": part}, nil)
			if err == nil {
				break
			}
			var ae *apiError
			if errors.As(err, &ae) && !ae.transient() {
				s.logf("sending part %d of the answer was refused, not trying again: %v", i+1, err)
				s.forgetChat(seq, st)
				return
			}
			if s.ctx.Err() != nil || !s.sleep(s.retryWait(attempt, err, "sending the answer")) {
				return
			}
		}
	}
	s.forgetChat(seq, st)
}

// forgetChat stops watching one chat message, unless it was replaced.
func (s *Service) forgetChat(seq int, st *chatState) {
	s.mu.Lock()
	if s.chats[seq] == st {
		delete(s.chats, seq)
	}
	s.mu.Unlock()
}

// splitChat is the answer split into parts of at most limit runes, at line
// boundaries where they fit: Telegram refuses a longer message outright. Each
// chat line is at most 2000 runes, so a single line always fits one part.
func splitChat(text string, limit int) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var parts []string
	cur := ""
	for _, line := range strings.Split(text, "\n") {
		if cur != "" && utf8.RuneCountInString(cur)+1+utf8.RuneCountInString(line) > limit {
			parts = append(parts, cur)
			cur = ""
		}
		if cur == "" {
			cur = line
			continue
		}
		cur += "\n" + line
	}
	if cur != "" {
		parts = append(parts, cur)
	}
	return parts
}
