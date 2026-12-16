package board

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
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
	// chatClaimAfter is how long a claim holds without a new answer batch:
	// after that much silence the message is offered again. It matches
	// live.GiveBackAfter; the board cannot import live (that would be a cycle),
	// so the two must be kept in step by hand.
	chatClaimAfter = 15 * time.Minute
)

// ChatEntry is one message of the company-wide conversation: who asked, what
// they said and when, in the order the board kept them. Lines are the answer
// lines kept for the message, oldest first; they are absent until an
// answering program posts them. Answered marks a message done.
type ChatEntry struct {
	Seq      int        `json:"seq"`
	Actor    string     `json:"actor"`
	Text     string     `json:"text"`
	At       string     `json:"at"`
	Answered bool       `json:"answered"`
	Answer   string     `json:"answer,omitempty"`
	Lines    []ChatLine `json:"lines,omitempty"`
}

// ChatLine is one answer line an answering program posted for a message: what
// an agent of that program said, and when the board kept it.
type ChatLine struct {
	Seq     int    `json:"seq"`
	AgentID string `json:"agent_id"`
	Text    string `json:"text"`
	At      string `json:"at"`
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
		WITH c, last, answered[0..CASE WHEN size(answered) > $keep
			THEN size(answered) - $keep ELSE 0 END] AS trimmed
		SET c.next_seq = last + 1
		CREATE (:ChatMessage {seq: last + 1, actor: $actor, text: $text, at: $at})
		WITH last, trimmed
		UNWIND CASE WHEN size(trimmed) = 0 THEN [null] ELSE trimmed END AS m
		OPTIONAL MATCH (m)<-[:ANSWERS]-(l:ChatLine)
		WITH last, m, collect(l) AS rawls
		WITH last, m, [x IN rawls WHERE x IS NOT NULL] AS ls
		FOREACH (l IN ls | DETACH DELETE l)
		FOREACH (_ IN CASE WHEN m IS NULL THEN [] ELSE [1] END | DETACH DELETE m)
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

// OnChat sets the function told about each change to the conversation: the
// very message written by a post (with its secrets already cut, the poster and
// the time added), a batch of kept answer lines for its message, or a message
// closed by done. A refused action announces nothing. Set it before the board
// is shared; it is not safe to change while writes run. It must never call
// back into the board.
func (b *Board) OnChat(f func(ChatEntry)) { b.onChat = f }

// CompleteChat closes one message: only the claiming program may do it, and
// only while the message is unanswered. The close is a single query, so a
// refusal changes nothing.
func (b *Board) CompleteChat(actor string, seq int) error {
	res, err := b.system.Query(`
		MATCH (m:ChatMessage {seq: $seq})
		WITH m, coalesce(m.answered, false) AS answered,
			coalesce(m.claimed_by, '') AS holder
		WITH m,
			CASE WHEN answered THEN 'answered'
				WHEN holder <> $actor THEN 'stranger' END AS violation,
			holder AS claimant
		FOREACH (_ IN CASE WHEN violation IS NULL THEN [1] ELSE [] END |
			SET m.answered = true)
		RETURN violation AS violation, claimant AS claimant`,
		map[string]any{"seq": seq, "actor": actor}, nil)
	if err != nil {
		return fmt.Errorf("close chat message: %w", err)
	}
	if !res.Next() {
		return refuse(NotFound, "no message %d", seq)
	}
	r := res.Record()
	switch v := str(r, "violation"); v {
	case "":
	case "answered":
		return refuse(Conflict, "message %d is already answered", seq)
	case "stranger":
		if c := str(r, "claimant"); c != "" {
			return refuse(Conflict, "message %d is claimed by %s", seq, c)
		}
		return refuse(Conflict, "message %d is not claimed", seq)
	}
	if b.onChat != nil {
		b.onChat(ChatEntry{Seq: seq, Answered: true})
	}
	return nil
}

// chatClaim is who holds a message and since when.
type chatClaim struct{ by, at string }

// chatConversation reads the whole conversation in the order the board kept
// it, each message carrying the answer lines kept for it, and each claimed
// message's claim.
func (b *Board) chatConversation() ([]ChatEntry, map[int]chatClaim, error) {
	res, err := b.system.ROQuery(`
		MATCH (m:ChatMessage)
		OPTIONAL MATCH (m)<-[:ANSWERS]-(l:ChatLine)
		RETURN m.seq AS seq, m.actor AS actor, m.text AS text, m.at AS at,
			coalesce(m.answered, false) AS answered, coalesce(m.answer, '') AS answer,
			coalesce(m.claimed_by, '') AS holder, coalesce(m.claimed_at, '') AS held,
			l.seq AS lseq, l.agent_id AS lag, l.text AS lt, l.at AS lat
		ORDER BY seq, lseq`, nil, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("read chat: %w", err)
	}
	var out []ChatEntry
	claims := map[int]chatClaim{}
	var cur *ChatEntry
	for res.Next() {
		r := res.Record()
		s := num(r, "seq")
		if cur == nil || cur.Seq != s {
			out = append(out, ChatEntry{Seq: s, Actor: str(r, "actor"), Text: str(r, "text"),
				At: str(r, "at"), Answered: flag(r, "answered"), Answer: str(r, "answer")})
			cur = &out[len(out)-1]
			if h := str(r, "holder"); h != "" {
				claims[s] = chatClaim{by: h, at: str(r, "held")}
			}
		}
		// Line seqs start at 1, so a null line column reads as no line.
		if ls := num(r, "lseq"); ls != 0 {
			cur.Lines = append(cur.Lines, ChatLine{Seq: ls, AgentID: str(r, "lag"), Text: str(r, "lt"), At: str(r, "lat")})
		}
	}
	return out, claims, nil
}

// Chat answers the whole conversation in the order the board kept it, each
// message carrying the answer lines kept for it: an empty conversation reads
// as no messages, not an error.
func (b *Board) Chat() ([]ChatEntry, error) {
	es, _, err := b.chatConversation()
	return es, err
}

// chatLineIn is one answer line as the program sends it.
type chatLineIn struct {
	AgentID string `json:"agent_id"`
	Text    string `json:"text"`
}

// chatLineFields are the fields an answer line may carry.
var chatLineFields = []string{"agent_id", "text"}

// PostChatLines keeps a batch of answer lines for one message, in the
// answering program's name: the first accepted batch claims the message for
// that program, and every accepted batch refreshes the claim. The message
// must exist, be unanswered, and be unclaimed, stale or claimed by this
// program; anything else is refused with the reason. The batch is parsed and
// every line checked before any is kept, and the claim, the counter and the
// lines are written in one query, so a refused batch stores nothing and
// touches no claim. Lines carry the work-lines rules: a batch is at most
// MaxStreamBatch, each line at most MaxStreamLineText characters, and the
// known secret shapes are cut before storing.
func (b *Board) PostChatLines(actor string, seq int, body []byte) ([]ChatLine, error) {
	if len(body) > MaxStreamBatch {
		return nil, refuse(TooLarge, "a batch is at most %d KiB", MaxStreamBatch>>10)
	}
	// The roster is read before the single write: a program whose staff
	// answers no chat cannot answer, whoever claims the message.
	roster, err := b.roster(actor)
	if err != nil {
		return nil, err
	}
	staff := map[string]bool{}
	for _, a := range roster {
		if a.AnswersChat {
			staff[a.ID] = true
		}
	}
	if len(staff) == 0 {
		return nil, refuse(Conflict, "%s has no agent that answers chat", actor)
	}
	lines, err := parseChatLines(body, staff, b.telegramToken)
	if err != nil {
		return nil, err
	}
	texts := make([]string, len(lines))
	agents := make([]string, len(lines))
	for i, l := range lines {
		texts[i], agents[i] = l.Text, l.AgentID
	}
	at := now()
	// RFC3339 in UTC is fixed-width, so the claim comparison is lexicographic.
	cutoff := time.Now().UTC().Add(-chatClaimAfter).Format(time.RFC3339)
	res, err := b.system.Query(`
		MATCH (m:ChatMessage {seq: $seq})
		WITH m, coalesce(m.answered, false) AS answered,
			coalesce(m.claimed_by, '') AS holder, coalesce(m.claimed_at, '') AS held
		WITH m, holder,
			CASE WHEN answered THEN 'answered'
				WHEN holder <> '' AND holder <> $actor AND held >= $cutoff THEN 'claimed' END AS violation,
			holder AS claimant
		MERGE (c:ChatCounter {key: 'chatline'})
		WITH c, m, violation, claimant, coalesce(c.next_seq, 0) AS first
		FOREACH (_ IN CASE WHEN violation IS NULL THEN [1] ELSE [] END |
			SET m.claimed_by = $actor, m.claimed_at = $at)
		FOREACH (_ IN CASE WHEN violation IS NULL THEN [1] ELSE [] END |
			SET c.next_seq = first + size($texts))
		WITH m, violation, claimant, first, $texts AS texts, $agents AS agents
		UNWIND range(0, size(texts) - 1) AS i
		WITH m, violation, claimant, first, texts, agents, i
		FOREACH (_ IN CASE WHEN violation IS NULL THEN [1] ELSE [] END |
			CREATE (:ChatLine {seq: first + i + 1, agent_id: agents[i], text: texts[i], at: $at})
				-[:ANSWERS]->(m))
		RETURN violation AS violation, claimant AS claimant, first AS first`,
		map[string]any{"seq": seq, "actor": actor, "at": at, "cutoff": cutoff,
			"texts": texts, "agents": agents}, nil)
	if err != nil {
		return nil, fmt.Errorf("keep chat lines: %w", err)
	}
	if !res.Next() {
		return nil, refuse(NotFound, "no message %d", seq)
	}
	r := res.Record()
	switch v := str(r, "violation"); v {
	case "":
	case "answered":
		return nil, refuse(Conflict, "message %d is already answered", seq)
	case "claimed":
		return nil, refuse(Conflict, "message %d is claimed by %s", seq, str(r, "claimant"))
	}
	start := num(r, "first")
	for i := range lines {
		lines[i].Seq, lines[i].At = start+i+1, at
	}
	if b.onChat != nil {
		b.onChat(ChatEntry{Seq: seq, Lines: lines})
	}
	return lines, nil
}

// parseChatLines reads the batch's answer lines and checks every one before
// any is kept. The batch ends with a newline; one trailing empty piece is not
// a line.
func parseChatLines(body []byte, staff map[string]bool, telegramToken string) ([]ChatLine, error) {
	raw := strings.Split(string(body), "\n")
	if raw[len(raw)-1] == "" {
		raw = raw[:len(raw)-1]
	}
	if len(raw) == 0 {
		return nil, refuse(Invalid, "a batch has at least one line")
	}
	out := make([]ChatLine, 0, len(raw))
	for i, line := range raw {
		l, err := parseChatLine(line, i+1, staff, telegramToken)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

// parseChatLine reads and checks one answer line. A refusal names the line
// and the field, and never carries the line's text. The text that is kept has
// the known secret shapes cut from it and is cut to MaxStreamLineText
// characters.
func parseChatLine(line string, n int, staff map[string]bool, telegramToken string) (ChatLine, error) {
	if line == "" {
		return ChatLine{}, refuse(Invalid, "line %d is empty", n)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(line), &fields) != nil {
		return ChatLine{}, refuse(Invalid, "line %d is not valid JSON", n)
	}
	for name := range fields {
		if !slices.Contains(chatLineFields, name) {
			return ChatLine{}, refuse(Invalid, "line %d: unknown field %q", n, name)
		}
	}
	var in chatLineIn
	if json.Unmarshal([]byte(line), &in) != nil {
		return ChatLine{}, refuse(Invalid, "line %d is not valid JSON", n)
	}
	if in.AgentID == "" {
		return ChatLine{}, refuse(Invalid, "line %d: agent_id must not be empty", n)
	}
	if !staff[in.AgentID] {
		return ChatLine{}, refuse(Invalid, "line %d: agent_id %q is not on the program's staff", n, in.AgentID)
	}
	if in.Text == "" {
		return ChatLine{}, refuse(Invalid, "line %d: text must not be empty", n)
	}
	if strings.ContainsAny(in.Text, "\r\n") {
		return ChatLine{}, refuse(Invalid, "line %d: text must be a single line", n)
	}
	if plainText(in.Text) != nil {
		return ChatLine{}, refuse(Invalid, "line %d: text cannot contain control or invisible formatting characters", n)
	}
	return ChatLine{AgentID: in.AgentID, Text: cutStreamSecrets(in.Text, telegramToken)}, nil
}
