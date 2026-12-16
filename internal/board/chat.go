package board

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// chatKeep is how many answered messages the conversation holds, forever:
	// a post trims the oldest answered messages past the cap in the same query
	// that keeps the new one. A waiting question is never trimmed.
	chatKeep = 200
	// chatMessageMax is the longest a message may be, counted in characters.
	// A message over the limit is refused, not cut: the sender can send a
	// shorter one.
	chatMessageMax = 4000
)

// ChatEntry is one message of the company-wide conversation: who asked, what
// they said and when, in the order the board kept them. Answered and Answer
// are for the story that streams answers back; nothing answers yet, so both
// are at their zero values.
type ChatEntry struct {
	Seq      int    `json:"seq"`
	Actor    string `json:"actor"`
	Text     string `json:"text"`
	At       string `json:"at"`
	Answered bool   `json:"answered"`
	Answer   string `json:"answer,omitempty"`
}

// ChatPost keeps one message in the company-wide conversation, in the
// poster's name. The sequence number and the message are created in one
// query, so a refused post stores nothing and takes no number. The known
// secret shapes are cut before storing; the message is otherwise kept as
// sent. Empty, over chatMessageMax characters or not plain text is refused.
func (b *Board) ChatPost(actor, text string) (*ChatEntry, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return nil, refuse(Invalid, "a message carries text")
	case utf8.RuneCountInString(text) > chatMessageMax:
		return nil, refuse(Invalid, "a message is at most %d characters", chatMessageMax)
	}
	if err := plainText(text); err != nil {
		return nil, err
	}
	at := now()
	text = cutSecretShapes(text, b.telegramToken)
	res, err := b.system.Query(`
		MERGE (c:ChatCounter {key: 'chat'})
		WITH c, coalesce(c.next_seq, 0) AS last
		OPTIONAL MATCH (m:ChatMessage) WHERE m.answered = true
		WITH c, last, m ORDER BY m.seq
		WITH c, last, collect(m) AS raw
		WITH c, last, [x IN raw WHERE x IS NOT NULL] AS answered
		FOREACH (m IN answered[0..CASE WHEN size(answered) > $keep
			THEN size(answered) - $keep ELSE 0 END] | DELETE m)
		SET c.next_seq = last + 1
		CREATE (:ChatMessage {seq: last + 1, actor: $actor, text: $text, at: $at})
		RETURN last + 1 AS seq`,
		map[string]any{"actor": actor, "text": text, "at": at, "keep": chatKeep}, nil)
	if err != nil {
		return nil, fmt.Errorf("keep chat message: %w", err)
	}
	if !res.Next() {
		return nil, fmt.Errorf("keep chat message: no result")
	}
	e := &ChatEntry{Seq: num(res.Record(), "seq"), Actor: actor, Text: text, At: at}
	if b.onChat != nil {
		b.onChat(*e)
	}
	return e, nil
}

// OnChat sets the function told about each kept message: the very message
// written to the conversation, with its secrets already cut and the poster
// and the time added. A refused post announces nothing. Set it before the
// board is shared; it is not safe to change while writes run. It must never
// call back into the board.
func (b *Board) OnChat(f func(ChatEntry)) { b.onChat = f }

// Chat answers the whole conversation in the order the board kept it: an
// empty conversation reads as no messages, not an error.
func (b *Board) Chat() ([]ChatEntry, error) {
	res, err := b.system.ROQuery(`
		MATCH (m:ChatMessage)
		RETURN m.seq AS seq, m.actor AS actor, m.text AS text, m.at AS at,
			coalesce(m.answered, false) AS answered, coalesce(m.answer, '') AS answer
		ORDER BY m.seq`, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("read chat: %w", err)
	}
	var out []ChatEntry
	for res.Next() {
		r := res.Record()
		out = append(out, ChatEntry{Seq: num(r, "seq"), Actor: str(r, "actor"), Text: str(r, "text"),
			At: str(r, "at"), Answered: flag(r, "answered"), Answer: str(r, "answer")})
	}
	return out, nil
}
