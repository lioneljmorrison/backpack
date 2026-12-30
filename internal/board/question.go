package board

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/FalkorDB/falkordb-go/v2"
)

// TelegramActor is the name in the log when a person answers a question from
// Telegram. The one person Telegram is set up for has no Backpack name there,
// so the channel is named instead; it is the second exception, beside
// BackpackActor, to "every change names its actor"
// (docs/ENGINEERING-STANDARD.md).
const TelegramActor = "telegram"

// Limits on a question and its answer, counted in characters.
const (
	questionMax = 1000
	optionMax   = 60
	answerMax   = 1000
	minOptions  = 2
	maxOptions  = 8
)

// What a question can be.
const (
	QuestionOpen      = "open"
	QuestionAnswered  = "answered"
	QuestionWithdrawn = "withdrawn"
)

// How an answer was given, as the log's reason words it ("Answered ...").
const (
	ViaAPI            = "over the API"
	ViaPage           = "on the story page"
	ViaDesk           = "on the desk"
	ViaTelegramButton = "with a button in Telegram"
	ViaTelegramReply  = "with a reply in Telegram"
)

// Question is a decision a story waits on a person for. A story has at most
// one open; asking another later replaces it, and the older one stays in the
// log. It is open while the story is on hold for it, answered once a person
// has answered (the story is back in the backlog), and withdrawn when the
// story was moved out of hold some other way.
type Question struct {
	ID         string   `json:"id"`
	Text       string   `json:"text"`
	Options    []string `json:"options"`
	AskedBy    string   `json:"asked_by"`
	AskedAt    string   `json:"asked_at"`
	State      string   `json:"state"`
	Answer     string   `json:"answer,omitempty"`
	AnsweredBy string   `json:"answered_by,omitempty"`
	AnsweredAt string   `json:"answered_at,omitempty"`

	// MessageID is the Telegram message that carries the question, 0 until
	// it is sent; ShownClosed is set once that message shows the question as
	// answered or no longer needed. Neither is part of the API.
	MessageID   int64 `json:"-"`
	ShownClosed bool  `json:"-"`
}

// NewQuestion is what AskQuestion needs.
type NewQuestion struct {
	Text    string   `json:"text"`
	Options []string `json:"options"`
}

// Answer is one of the question's options (Option, counted from 0) or free
// text, never both. Question, when set, is the id of the question being
// answered: an answer to a question that is no longer the story's open one,
// from a stale page or message, is refused. Via says how it was given.
type Answer struct {
	Question string `json:"question,omitempty"`
	Option   *int   `json:"option,omitempty"`
	Text     string `json:"text,omitempty"`
	Via      string `json:"-"`
}

// looksLikePayload reports whether text is wholly a serialised JSON object or
// array, rather than a question in plain words. Prose that merely contains
// braces mid-text, or starts with a double quote, is not a payload.
func looksLikePayload(text string) bool {
	if !strings.HasPrefix(text, "{") && !strings.HasPrefix(text, "[") {
		return false
	}
	return json.Valid([]byte(text))
}

func (q NewQuestion) check() (NewQuestion, error) {
	q.Text = strings.TrimSpace(q.Text)
	switch {
	case q.Text == "":
		return q, refuse(Invalid, "the question text is required")
	case looksLikePayload(q.Text):
		return q, refuse(Invalid, "ask the question in plain words, not a serialised payload")
	case utf8.RuneCountInString(q.Text) > questionMax:
		return q, refuse(Invalid, "the question is at most %d characters", questionMax)
	case len(q.Options) < minOptions || len(q.Options) > maxOptions:
		return q, refuse(Invalid, "give %d to %d options", minOptions, maxOptions)
	}
	opts := make([]string, len(q.Options))
	for i, o := range q.Options {
		o = strings.TrimSpace(o)
		switch {
		case o == "":
			return q, refuse(Invalid, "an option cannot be empty")
		case utf8.RuneCountInString(o) > optionMax:
			return q, refuse(Invalid, "an option is at most %d characters", optionMax)
		case strings.ContainsAny(o, "\r\n\t"):
			return q, refuse(Invalid, "an option is one line")
		case slices.Contains(opts[:i], o):
			return q, refuse(Invalid, "the options differ: %q is given twice", o)
		}
		opts[i] = o
	}
	q.Options = opts
	return q, plainText(append([]string{q.Text}, opts...)...)
}

func (a Answer) check() (Answer, error) {
	a.Text = strings.TrimSpace(a.Text)
	switch {
	case a.Option != nil && a.Text != "":
		return a, refuse(Invalid, "answer with an option or with text, not both")
	case a.Option == nil && a.Text == "":
		return a, refuse(Invalid, "an answer is an option or text")
	case a.Option != nil && *a.Option < 0:
		return a, refuse(Invalid, "option counts from 0")
	case utf8.RuneCountInString(a.Text) > answerMax:
		return a, refuse(Invalid, "an answer is at most %d characters", answerMax)
	}
	if a.Via == "" {
		a.Via = ViaAPI
	}
	return a, plainText(a.Text, a.Via)
}

func newQuestionID() string {
	var raw [8]byte
	rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

// AskQuestion asks a question on a story in the backlog or in progress, by
// actor: the story goes on hold with the question as the reason, the holder
// is cleared, and its branch and automatic-build mark are kept. A story a
// program holds can be asked on only by that program. One query.
func (b *Board) AskQuestion(ws, actor, id string, q NewQuestion) (_ Story, err error) {
	defer func() { b.changed(err, Change{ws, KindStory, id}) }()
	q, err = q.check()
	if err != nil {
		return Story{}, err
	}
	g, err := b.workspace(ws)
	if err != nil {
		return Story{}, err
	}
	res, err := g.Query(`
		MATCH (w:Workspace), (s:Story {id: $id})
		WITH w, s, s.status AS from, coalesce(w.next_log, 1) AS n, CASE
			WHEN coalesce(s.q_state, '') = 'open' THEN 'open'
			WHEN NOT s.status IN ['backlog', 'in_progress'] THEN 'status'
			WHEN s.taken_by IS NOT NULL AND s.taken_by <> $actor THEN 'taken'
		END AS violation
		FOREACH (_ IN CASE WHEN violation IS NULL THEN [1] ELSE [] END |
			SET w.next_log = n + 1,
				s.status = 'on_hold', s.held_from = from, s.hold_reason = $text,
				s.activity = null, s.waiting_on = null, s.waiting_until = null, s.taken_by = null, s.instr_paused = null, s.instr_paused_by = null,
				s.q_id = $qid, s.q_text = $text, s.q_options = $options, s.q_by = $actor, s.q_at = $now,
				s.q_state = 'open', s.q_answer = null, s.q_answered_by = null, s.q_answered_at = null,
				s.q_msg = null, s.q_shown = null
			CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n), at: $now, actor: $actor, kind: 'status',
				from: from, to: 'on_hold', reason: $text, text: $offered}))
		RETURN violation, from, s.taken_by AS holder`,
		map[string]any{"id": id, "actor": actor, "now": now(), "text": q.Text, "options": q.Options,
			"qid": newQuestionID(), "offered": "Options: " + strings.Join(q.Options, " / ")}, nil)
	if err != nil {
		return Story{}, fmt.Errorf("ask question: %w", err)
	}
	if !res.Next() {
		return Story{}, refuse(NotFound, "no story %q", id)
	}
	r := res.Record()
	switch str(r, "violation") {
	case "":
		// The question is committed whatever the read-back and the
		// announcement make of it: they are best-effort, after the fact.
		s, rerr := story(g, id)
		if rerr == nil {
			b.announceQuestion(ws, s)
		}
		return s, rerr
	case "open":
		return Story{}, refuse(Conflict, "%s already has an open question", id)
	case "taken":
		return Story{}, refuse(Conflict, "%s is taken by %s; only %s asks a question on it", id, str(r, "holder"), str(r, "holder"))
	}
	return Story{}, refuse(Conflict, "%s is %s; a question is asked only on a story in the backlog or in progress", id, label(str(r, "from")))
}

// AnswerQuestion answers the open question on a story, by actor, with one of
// its options or free text: the answer is logged as a decision ("question →
// answer", the reason saying how it was given), the question is closed and
// the story returns to the backlog with its automatic-build mark and branch.
// An answer to a question that is not open, or not the one named, is a
// conflict. One query, so two answers at once cannot both go through.
func (b *Board) AnswerQuestion(ws, actor, id string, a Answer) (_ Story, err error) {
	defer func() { b.changed(err, Change{ws, KindStory, id}) }()
	a, err = a.check()
	if err != nil {
		return Story{}, err
	}
	g, err := b.workspace(ws)
	if err != nil {
		return Story{}, err
	}
	option := -1
	if a.Option != nil {
		option = *a.Option
	}
	res, err := g.Query(`
		MATCH (w:Workspace), (s:Story {id: $id})
		WITH w, s, coalesce(w.next_log, 1) AS n, s.q_options AS opts, s.q_state AS state
		WITH w, s, n, state, size(opts) AS count,
			CASE WHEN $option >= 0 THEN opts[$option] ELSE $text END AS answer, CASE
			WHEN s.q_id IS NULL THEN 'none'
			WHEN coalesce(s.q_state, '') <> 'open' OR s.status <> 'on_hold' THEN 'closed'
			WHEN $expect <> '' AND s.q_id <> $expect THEN 'stale'
			WHEN $option >= size(opts) THEN 'option'
		END AS violation
		FOREACH (_ IN CASE WHEN violation IS NULL THEN [1] ELSE [] END |
			SET w.next_log = n + 2,
				s.status = 'backlog', s.held_from = null, s.hold_reason = null, s.activity = null,
				s.waiting_on = null, s.waiting_until = null, s.workaround = null, s.taken_by = null,
				s.q_state = 'answered', s.q_answer = answer, s.q_answered_by = $actor, s.q_answered_at = $now
			CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n), at: $now, actor: $actor, kind: 'decision',
				text: s.q_text + ' → ' + answer, reason: $reason})
			CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n + 1), at: $now, actor: $actor, kind: 'status',
				from: 'on_hold', to: 'backlog'}))
		RETURN violation, state, count`,
		map[string]any{"id": id, "actor": actor, "now": now(), "option": option, "text": a.Text,
			"expect": a.Question, "reason": "Answered " + a.Via}, nil)
	if err != nil {
		return Story{}, fmt.Errorf("answer question: %w", err)
	}
	if !res.Next() {
		return Story{}, refuse(NotFound, "no story %q", id)
	}
	r := res.Record()
	switch str(r, "violation") {
	case "":
		// The answer is committed whatever the read-back and the
		// announcement make of it: they are best-effort, after the fact.
		s, rerr := story(g, id)
		if rerr == nil {
			b.announceQuestion(ws, s)
		}
		return s, rerr
	case "none":
		return Story{}, refuse(Conflict, "%s has no question", id)
	case "stale":
		return Story{}, refuse(Conflict, "that is not the question %s waits on now", id)
	case "option":
		return Story{}, refuse(Invalid, "option is from 0 to %d", num(r, "count")-1)
	}
	if str(r, "state") == QuestionWithdrawn {
		return Story{}, refuse(Conflict, "the question on %s is no longer open: the story was moved out of hold", id)
	}
	return Story{}, refuse(Conflict, "the question on %s is already answered", id)
}

// SetQuestionMessage records the Telegram message that carries a question.
// It is bookkeeping, not a board change: nothing is logged or announced. A
// question that is no longer the story's (a stale id) is left alone.
func (b *Board) SetQuestionMessage(ws, id, question string, message int64) error {
	return b.questionMark(ws, id, question, "s.q_msg = $v", message)
}

// SetQuestionShownClosed records that the question's Telegram message now
// shows it answered or no longer needed. Bookkeeping, as SetQuestionMessage.
func (b *Board) SetQuestionShownClosed(ws, id, question string) error {
	return b.questionMark(ws, id, question, "s.q_shown = $v", true)
}

func (b *Board) questionMark(ws, id, question, set string, v any) error {
	g, err := b.workspace(ws)
	if err != nil {
		return err
	}
	if _, err := g.Query(`MATCH (s:Story {id: $id}) WHERE s.q_id = $qid SET `+set,
		map[string]any{"id": id, "qid": question, "v": v}, nil); err != nil {
		return fmt.Errorf("record question: %w", err)
	}
	return nil
}

// eachWorkspace runs f on every workspace graph, skipping a workspace that
// was joined into another, or is being joined.
func (b *Board) eachWorkspace(f func(slug string, g *falkordb.Graph) error) error {
	all, err := b.entries()
	if err != nil {
		return err
	}
	for _, e := range all {
		g, err := b.workspace(e.Slug)
		var be *Error
		if errors.As(err, &be) && (be.Kind == NotFound || be.Kind == Conflict) {
			continue
		}
		if err != nil {
			return err
		}
		if err := f(e.Slug, g); err != nil {
			return err
		}
	}
	return nil
}

// PendingQuestions lists the stories whose question Telegram has still to be
// told about: an open one not yet sent, and a closed one whose message was
// sent and does not yet show it closed. A restarted Backpack starts from
// these.
func (b *Board) PendingQuestions() ([]Change, error) {
	var out []Change
	err := b.eachWorkspace(func(slug string, g *falkordb.Graph) error {
		res, err := g.ROQuery(`MATCH (s:Story) WHERE s.q_id IS NOT NULL AND (
				(s.q_state = 'open' AND s.q_msg IS NULL) OR
				(s.q_state <> 'open' AND s.q_msg IS NOT NULL AND s.q_shown IS NULL))
			RETURN s.id AS id ORDER BY s.id`, nil, nil)
		if err != nil {
			return fmt.Errorf("list pending questions: %w", err)
		}
		for res.Next() {
			out = append(out, Change{slug, KindStory, str(res.Record(), "id")})
		}
		return nil
	})
	return out, err
}

// FindQuestion finds the story whose question has the given id, or whose
// Telegram message has the given number (give one, leave the other zero).
// It looks in every workspace. No such question is NotFound.
func (b *Board) FindQuestion(question string, message int64) (Change, error) {
	if question == "" && message == 0 {
		return Change{}, refuse(NotFound, "no such question")
	}
	var found *Change
	err := b.eachWorkspace(func(slug string, g *falkordb.Graph) error {
		if found != nil {
			return nil
		}
		res, err := g.ROQuery(`MATCH (s:Story) WHERE ($qid <> '' AND s.q_id = $qid) OR ($msg <> 0 AND s.q_msg = $msg)
			RETURN s.id AS id LIMIT 1`, map[string]any{"qid": question, "msg": message}, nil)
		if err != nil {
			return fmt.Errorf("find question: %w", err)
		}
		if res.Next() {
			found = &Change{slug, KindStory, str(res.Record(), "id")}
		}
		return nil
	})
	if err != nil {
		return Change{}, err
	}
	if found == nil {
		return Change{}, refuse(NotFound, "no such question")
	}
	return *found, nil
}

// questionOf builds the question a story record holds, nil when it has none.
func questionOf(r *falkordb.Record) *Question {
	id := str(r, "q_id")
	if id == "" {
		return nil
	}
	return &Question{
		ID: id, Text: str(r, "q_text"), Options: strs(r, "q_options"), AskedBy: str(r, "q_by"), AskedAt: str(r, "q_at"),
		State: str(r, "q_state"), Answer: str(r, "q_answer"), AnsweredBy: str(r, "q_answered_by"), AnsweredAt: str(r, "q_answered_at"),
		MessageID: int64(num(r, "q_msg")), ShownClosed: flag(r, "q_shown"),
	}
}
