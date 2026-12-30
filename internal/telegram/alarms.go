package telegram

import (
	"errors"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// alarmKey is one agent's alarm of one kind — the same pair the tracker keys
// its alarms under: an agent looping and silent at once holds two, one per
// kind. The idle alarm has no agent and keys on its source instead, so two
// idle sources of one program are two alarms here too.
type alarmKey struct{ kind, actor, agent, source string }

// alarmState is one alarm on its way to Telegram: the alarm itself, the
// message's number and text once sent, and whether it cleared meanwhile.
// Fields are read and written under the service's mutex, except after the
// goroutine that sends or edits it has been spawned.
type alarmState struct {
	al      live.Alarm
	msgID   int64
	text    string
	cleared bool
}

// AlarmRaised tells the service an alarm was raised: its message — the
// story's title, the agent and what is wrong — is sent once, in the
// background, with the questions' sender rules: a growing wait between
// retries while Telegram is down, and the token never logged. It never
// blocks the caller, so the alarm on the page waits for nothing. A nil
// *Service is Telegram switched off and does nothing.
func (s *Service) AlarmRaised(al live.Alarm) {
	if s == nil {
		return
	}
	k := alarmKey{al.Kind, al.Actor, al.AgentID, al.Source}
	s.mu.Lock()
	st := &alarmState{al: al}
	s.alarms[k] = st
	s.mu.Unlock()
	s.spawn(func() { s.alarmSend(k, st) })
}

// AlarmCleared tells the service an alarm cleared: the message it sent is
// edited to show it cleared. An alarm that has not been sent yet is never
// sent. It never blocks the caller. A nil *Service does nothing.
func (s *Service) AlarmCleared(al live.Alarm) {
	if s == nil {
		return
	}
	k := alarmKey{al.Kind, al.Actor, al.AgentID, al.Source}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.alarms[k]
	if !ok || st.cleared {
		return // never raised here, or already handled
	}
	st.cleared = true
	if st.msgID != 0 {
		s.spawn(func() { s.alarmEdit(k, st) })
	}
}

// refusedText is what the message about a refused source says after its
// program and source: what happened and what to do. The service's own words
// follow it, so a long reason is what a clipped message loses.
const refusedText = "this service refused the engine and needs you. Check its sign-in, key or usage policy."

// RefusalChanged is the board's OnRefusal: a source that has become refused
// is one alarm message, and one that no longer is has its message edited to
// show it cleared. It never blocks the caller. A nil *Service does nothing.
func (s *Service) RefusalChanged(actor string, src board.Source) {
	if s == nil {
		return
	}
	al := live.Alarm{Kind: live.AlarmKindRefused, Actor: actor, Source: src.Name, Text: refusedText}
	if !src.Refused {
		s.AlarmCleared(al)
		return
	}
	if src.Reason != "" {
		al.Text += "\nIt said: " + src.Reason
	}
	s.AlarmRaised(al)
}

// alarmSend makes the alarm's message go out, once: a failure is retried
// with the growing wait, and an alarm that clears before it was sent is
// dropped, never sent. One that clears while it is being sent is edited
// once the send lands.
func (s *Service) alarmSend(k alarmKey, st *alarmState) {
	for attempt := 1; ; attempt++ {
		if s.beforeSend != nil {
			s.beforeSend()
		}
		s.mu.Lock()
		cur, ok := s.alarms[k]
		cleared := ok && cur == st && st.cleared
		s.mu.Unlock()
		if !ok || cur != st {
			return // replaced by a fresh raise, or dropped meanwhile
		}
		if cleared {
			s.dropAlarm(k, st)
			return // cleared before it was sent: it is never sent
		}
		wait := s.alarmStep(k, st, attempt)
		if wait == 0 || s.ctx.Err() != nil || !s.sleep(wait) {
			return // done, or the server stopped
		}
	}
}

// alarmStep makes one attempt at the alarm's message, and answers how long
// to wait before trying again (0 for never). The story's title is read from
// the board here, off the raise's callback: a story that is gone leaves the
// alarm saying what is wrong without a title. An alarm with no story — the
// idle alarm — reads nothing and says what is wrong without one.
func (s *Service) alarmStep(k alarmKey, st *alarmState, attempt int) time.Duration {
	title := ""
	if st.al.Story != "" {
		st0, err := s.board.Story(st.al.Workspace, st.al.Story)
		switch {
		case err == nil:
			title = st0.Title
		default:
			var be *board.Error
			if !(errors.As(err, &be) && be.Kind == board.NotFound) {
				return s.alarmFailed(k, st, "reading the alarm's story", err, attempt)
			}
		}
	}
	text := alarmRender(title, st.al)
	var sent struct {
		MessageID int64 `json:"message_id"`
	}
	if err := s.call(s.ctx, "sendMessage", map[string]any{
		"chat_id": s.cfg.UserID, "text": text,
	}, &sent); err != nil {
		return s.alarmFailed(k, st, "sending the alarm", err, attempt)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.alarms[k] != st {
		return 0 // replaced by a fresh raise meanwhile: its own send speaks
	}
	st.msgID, st.text = sent.MessageID, text
	if st.cleared {
		s.spawn(func() { s.alarmEdit(k, st) }) // cleared while it was being sent
	}
	return 0
}

// alarmEdit makes the alarm's message show it cleared, retrying a failure
// with the growing wait.
func (s *Service) alarmEdit(k alarmKey, st *alarmState) {
	for attempt := 1; ; attempt++ {
		s.mu.Lock()
		cur, ok := s.alarms[k]
		s.mu.Unlock()
		if !ok || cur != st {
			return // dropped or replaced meanwhile
		}
		err := s.call(s.ctx, "editMessageText", map[string]any{
			"chat_id": s.cfg.UserID, "message_id": st.msgID,
			"text": st.text + "\n\nCleared.",
		}, nil)
		if err == nil {
			s.dropAlarm(k, st)
			return
		}
		wait := s.alarmFailed(k, st, "editing the alarm's message", err, attempt)
		if wait == 0 || s.ctx.Err() != nil || !s.sleep(wait) {
			return
		}
	}
}

// alarmFailed decides what a failed alarm call leads to: a refusal Telegram
// would repeat is logged and the alarm dropped; anything else is tried again
// after a growing wait.
func (s *Service) alarmFailed(k alarmKey, st *alarmState, what string, err error, attempt int) time.Duration {
	var ae *apiError
	if errors.As(err, &ae) && !ae.transient() {
		s.logf("%s of the %s alarm of %s was refused, not trying again: %v", what, st.al.Kind, st.al.Actor, err)
		s.dropAlarm(k, st)
		return 0
	}
	if s.ctx.Err() != nil {
		return 0
	}
	return s.retryWait(attempt, err, what)
}

// dropAlarm forgets the alarm, unless a fresh raise has replaced it.
func (s *Service) dropAlarm(k alarmKey, st *alarmState) {
	s.mu.Lock()
	if s.alarms[k] == st {
		delete(s.alarms, k)
	}
	s.mu.Unlock()
}

// alarmRender is the alarm as the person sees it: the story's title, the
// agent — or, for the idle alarm that has none, the program and its source —
// and what is wrong. A silence alarm's words name the agent themselves. Nothing else of the board goes out; the edit that shows
// it cleared appends its own line to what was sent.
func alarmRender(title string, al live.Alarm) string {
	agent := al.Actor
	if al.AgentID != "" {
		agent += "/" + al.AgentID
	}
	if al.Source != "" {
		if agent != "" {
			agent += "/"
		}
		agent += al.Source
	}
	line := agent + ": " + al.Text
	if al.Kind == live.AlarmKindSilent {
		line = al.Text
	}
	if title == "" {
		return clip(line, 2040)
	}
	return clip(clip(title, 200)+"\n\n"+line, 2040)
}
