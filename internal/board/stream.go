package board

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
)

// MaxStreamBatch is the most bytes one batch of work lines may hold.
const MaxStreamBatch = 256 << 10

// WorkLine is one line of a program's work on a story, as Backpack keeps it:
// what the program's agent did, and the program and the time that kept it.
// Stage and Try are set on a stage line only. The pieces are given on a stage
// line and the tries on a stage or failure line, and both may be left out: a
// nil number was not sent, which a nought is not.
type WorkLine struct {
	AgentID       string `json:"agent_id"`
	Kind          string `json:"kind"`
	Text          string `json:"text"`
	Stage         string `json:"stage,omitempty"`
	Try           int    `json:"try,omitempty"`
	Actor         string `json:"actor"`
	At            string `json:"at"`
	Pieces        *int   `json:"pieces,omitempty"`
	PiecesDone    *int   `json:"pieces_done,omitempty"`
	PiecesWorking *int   `json:"pieces_working,omitempty"`
	TriesAllowed  *int   `json:"tries_allowed,omitempty"`
	TriesLeft     *int   `json:"tries_left,omitempty"`
	// Checks is given on a result or failure line only.
	Checks []Check `json:"checks,omitempty"`
}

// streamLine is one line as the program sends it. The program and the time
// are Backpack's to add, so the sender has no way to set them.
type streamLine struct {
	AgentID       string `json:"agent_id"`
	Kind          string `json:"kind"`
	Text          string `json:"text"`
	Stage         string `json:"stage"`
	Try           int    `json:"try"`
	Pieces        *int   `json:"pieces"`
	PiecesDone    *int   `json:"pieces_done"`
	PiecesWorking *int   `json:"pieces_working"`
	TriesAllowed  *int   `json:"tries_allowed"`
	TriesLeft     *int   `json:"tries_left"`
	// Checks is read by parseChecks, which names the field it refuses.
	Checks json.RawMessage `json:"checks"`
}

var (
	streamKinds  = []string{"step", "command", "output", "result", "failure", "stage", "still_running", "reasoning"}
	streamStages = []string{"plan", "tests", "build", "check", "review", "pr"}
	streamFields = []string{"agent_id", "kind", "text", "stage", "try",
		"pieces", "pieces_done", "pieces_working", "tries_allowed", "tries_left", "checks"}
)

// MaxStreamLineText is the most characters one kept line's text holds. The
// text is cut to it after the known secret shapes are cut, so the cut never
// leaves half a secret behind.
const MaxStreamLineText = 2000

var (
	// streamBearer matches a Bearer scheme (in any case) and the credential
	// that follows it. Group 1 is the credential, the part that is cut; the
	// scheme and the text around it are kept.
	streamBearer = regexp.MustCompile(`(?i)\bbearer[ \t]+(\S+)`)
	// streamKey matches a key-shaped string: a known prefix at a word
	// boundary followed by at least 16 letters, digits, underscores or dashes.
	// The whole match is cut. The boundary keeps an embedded prefix — the
	// "sk-" inside "risk-assessment", or "mysk-" — from being mistaken for a
	// key.
	streamKey = regexp.MustCompile(`\b(?:bp_|sk-|ghp_|github_pat_)[A-Za-z0-9_-]{16,}`)
)

// SetTelegramToken sets the configured Telegram bot token, which is cut from
// every work line wherever it appears. It is a secret: it is never logged or
// shown. Empty (the token is not configured) means that shape never matches.
func (b *Board) SetTelegramToken(token string) { b.telegramToken = strings.TrimSpace(token) }

// streamSpan is a run of characters to cut from a line, as byte offsets into
// the original text.
type streamSpan struct{ start, end int }

// cutStreamSecrets cuts the known secret shapes from one line's text and then
// cuts the result to MaxStreamLineText characters. The secrets are cut first,
// so the length cut can never leave half a secret behind; the length cut lands
// on a character boundary.
func cutStreamSecrets(text, telegramToken string) string {
	return cutStreamLength(cutSecretShapes(text, telegramToken))
}

// cutSecretShapes cuts the known secret shapes from text. Every match is
// found in the original text and cut, so overlapping shapes (a Bearer
// credential that is also a key, or a Bearer before the Telegram token) are
// removed once, not piecemeal. The chat keeps messages up to a length it
// refuses rather than truncates, so it cuts the shapes without a length cut.
func cutSecretShapes(text, telegramToken string) string {
	var spans []streamSpan
	for _, m := range streamBearer.FindAllStringSubmatchIndex(text, -1) {
		if m[2] >= 0 {
			spans = append(spans, streamSpan{m[2], m[3]})
		}
	}
	for _, m := range streamKey.FindAllStringIndex(text, -1) {
		spans = append(spans, streamSpan{m[0], m[1]})
	}
	if telegramToken != "" {
		for i := 0; ; {
			j := strings.Index(text[i:], telegramToken)
			if j < 0 {
				break
			}
			spans = append(spans, streamSpan{i + j, i + j + len(telegramToken)})
			i += j + len(telegramToken)
		}
	}
	slices.SortFunc(spans, func(a, b streamSpan) int { return cmp.Compare(a.start, b.start) })
	var kept strings.Builder
	next := 0 // the next character of text not yet written or skipped
	for _, s := range spans {
		if s.start < next {
			// Overlaps what was just cut: extend the cut, do not write again.
			if s.end > next {
				next = s.end
			}
			continue
		}
		kept.WriteString(text[next:s.start])
		next = s.end
	}
	kept.WriteString(text[next:])
	return kept.String()
}

// cutStreamLength cuts s to MaxStreamLineText characters, at a character
// boundary: a multi-byte character is kept whole or dropped whole.
func cutStreamLength(s string) string {
	r := []rune(s)
	if len(r) <= MaxStreamLineText {
		return s
	}
	return string(r[:MaxStreamLineText])
}

// OnWorkLines sets the function told about each accepted batch of work
// lines: the workspace, the story, and the lines the board kept, in the
// batch's order, with their secrets already cut and the program and the
// time added — the very lines written to the story's file. A refused batch
// announces nothing, and posting lines never moves the board. Set it before
// the board is shared; it is not safe to change while writes run. It is
// told once per batch, the batch whole, so a watcher sees the batch in the
// order it was kept and never half of it; it must never call back into the
// board.
func (b *Board) OnWorkLines(f func(ws, id string, lines []WorkLine)) { b.onWorkLines = f }

// PostWorkLines keeps a batch of work lines for a story the program holds or
// sent to review. The refusals come in order: an unknown workspace or story
// (404), then a story the program doesn't hold (409), then a bad batch (400,
// naming the line and the field, never the text). One bad line refuses the
// whole batch and keeps nothing. Backpack adds the program and the time to
// every line, and appends the batch to the story's file in one write, so two
// batches at once are each kept whole. Every kept line is also its agent's
// heartbeat (see Heartbeats), and the kept batch announces each agent it
// touched (see OnAgents) and passes its lines, whole, to the watchers of
// that story's lines (see OnWorkLines); a refused batch keeps nothing,
// touches no heartbeat and announces nothing.
func (b *Board) PostWorkLines(ws, actor, id string, body []byte) error {
	if len(body) > MaxStreamBatch {
		return refuse(TooLarge, "a batch is at most %d KiB", MaxStreamBatch>>10)
	}
	lines, roster, at, err := b.keepWorkLines(ws, actor, id, body)
	if err != nil {
		return err
	}
	// Every kept line is its agent's heartbeat. A refused batch never got
	// here, so it cannot have touched one, and the board itself is not
	// touched: the heartbeat is only what the board knows. The accepted
	// batch then announces each agent it touched to the live feed.
	b.recordHeartbeats(ws, id, actor, lines, at)
	b.announceHeartbeats(ws, id, actor, roster, lines)
	// The kept batch then travels, whole, to the watchers of this story's
	// lines. The board itself is not touched by it.
	if b.onWorkLines != nil {
		b.onWorkLines(ws, id, lines)
	}
	return nil
}

// keepWorkLines checks a batch and appends it to the story's file, answering
// the lines kept, the program's roster and the time they carry. The story
// cannot finish between the check and the append (see Board.finishing).
func (b *Board) keepWorkLines(ws, actor, id string, body []byte) ([]WorkLine, []Agent, string, error) {
	b.finishing.RLock()
	defer b.finishing.RUnlock()
	g, err := b.workspace(ws)
	if err != nil {
		return nil, nil, "", err
	}
	res, err := g.ROQuery(`MATCH (s:Story {id: $id}) RETURN s.taken_by AS holder, s.status AS status, s.moved_by AS moved_by`,
		map[string]any{"id": id}, nil)
	if err != nil {
		return nil, nil, "", fmt.Errorf("look up story: %w", err)
	}
	if !res.Next() {
		return nil, nil, "", refuse(NotFound, "no story %q", id)
	}
	r := res.Record()
	// A program posts for a story it holds, or one it sent to review: the
	// holder is cleared on any move out of progress, so in review the move
	// into review (moved_by) is what the program sent it.
	if holder, status, movedBy := str(r, "holder"), str(r, "status"), str(r, "moved_by"); holder != actor &&
		!(status == InReview && movedBy == actor) {
		return nil, nil, "", refuse(Conflict, "%s is not held by %s", id, actor)
	}
	roster, err := b.roster(actor)
	if err != nil {
		return nil, nil, "", err
	}
	staff := make(map[string]bool, len(roster))
	for _, a := range roster {
		staff[a.ID] = true
	}
	lines, err := parseStreamBatch(body, staff, b.telegramToken)
	if err != nil {
		return nil, nil, "", err
	}
	if b.files == nil {
		return nil, nil, "", fmt.Errorf("post work lines: no files directory")
	}
	at := now()
	buf, err := encodeStreamLines(lines, actor, at)
	if err != nil {
		return nil, nil, "", err
	}
	if err := b.files.AppendWorkLines(ws, id, buf); err != nil {
		return nil, nil, "", err
	}
	return lines, roster, at, nil
}

// ReadWorkLines answers a story's kept work lines, oldest first. A line that
// was not written whole — a write that failed part-way — is skipped, and a
// story with no file has no lines.
func (b *Board) ReadWorkLines(ws, id string) ([]WorkLine, error) {
	if b.files == nil {
		return nil, fmt.Errorf("read work lines: no files directory")
	}
	data, err := b.files.ReadWorkLines(ws, id)
	if err != nil {
		return nil, err
	}
	return parseWorkLines(data), nil
}

// ReadWorkLinesPage answers one page of a story's kept work lines, newest
// first: the lines after the first offset, at most limit of them. A completed
// story has nothing to read back and answers empty; a story with no file has
// no lines; a line that was not written whole is skipped. The refusals: an
// unknown workspace or story (404). offset and limit are checked by the
// caller.
func (b *Board) ReadWorkLinesPage(ws, id string, offset, limit int) ([]WorkLine, error) {
	if b.files == nil {
		return nil, fmt.Errorf("read work lines: no files directory")
	}
	g, err := b.workspace(ws)
	if err != nil {
		return nil, err
	}
	res, err := g.ROQuery(`MATCH (s:Story {id: $id}) RETURN s.status AS status`,
		map[string]any{"id": id}, nil)
	if err != nil {
		return nil, fmt.Errorf("look up story: %w", err)
	}
	if !res.Next() {
		return nil, refuse(NotFound, "no story %q", id)
	}
	if slices.Contains(complete, str(res.Record(), "status")) {
		return []WorkLine{}, nil
	}
	data, err := b.files.ReadWorkLines(ws, id)
	if err != nil {
		return nil, err
	}
	lines := parseWorkLines(data)
	slices.Reverse(lines) // the file keeps lines oldest first; the answer is newest first
	if offset >= len(lines) {
		return []WorkLine{}, nil
	}
	end := len(lines)
	if limit < end-offset {
		end = offset + limit
	}
	return lines[offset:end], nil
}

// RecentLinesByAgent answers the newest at most limit work lines an agent has
// kept on the open stories of ws — or of every workspace, when ws is empty,
// because a resting desk does not know which workspace its agent kept lines
// in (the heartbeat that carries it lives in memory only) — newest first.
// The read keeps the agent's own lines: only the ones actor's program wrote
// under the given agent id — a desk's identity is the {actor, agentID} pair,
// and the same agent id can belong to two programs.
// A story that has completed (merged, released or closed) has nothing to
// read; a story with no file has no lines; a line that was not written whole
// is skipped. A named workspace that is unknown is refused (404).
func (b *Board) RecentLinesByAgent(ws, actor, agentID string, limit int) ([]WorkLine, error) {
	if b.files == nil {
		return nil, fmt.Errorf("read work lines: no files directory")
	}
	if limit <= 0 {
		return []WorkLine{}, nil
	}
	slugs := []string{ws}
	if ws == "" {
		all, err := b.entries()
		if err != nil {
			return nil, err
		}
		slugs = make([]string, 0, len(all))
		for _, w := range all {
			slugs = append(slugs, w.Slug)
		}
	} else if _, err := b.workspace(ws); err != nil {
		return nil, err
	}
	var lines []WorkLine
	for _, slug := range slugs {
		g := b.graph(slug)
		res, err := g.ROQuery(`MATCH (s:Story) WHERE NOT s.status IN ['merged', 'released', 'closed'] RETURN s.id AS id`, nil, nil)
		if err != nil {
			return nil, fmt.Errorf("look up open stories: %w", err)
		}
		for res.Next() {
			data, err := b.files.ReadWorkLines(slug, str(res.Record(), "id"))
			if err != nil {
				return nil, err
			}
			for _, l := range parseWorkLines(data) {
				if l.AgentID == agentID && l.Actor == actor {
					lines = append(lines, l)
				}
			}
		}
	}
	// The files keep their lines oldest first; the answer is newest first.
	// The sort is stable, so lines written in the same second keep their
	// order within a file before the reverse puts the newest first.
	slices.SortStableFunc(lines, func(a, b WorkLine) int { return cmp.Compare(a.At, b.At) })
	slices.Reverse(lines)
	if limit < len(lines) {
		lines = lines[:limit]
	}
	return lines, nil
}

// CleanCompletedStreamFiles removes the work-lines files — and the records
// beside them — of every story that has completed: a delete that failed when
// the story completed is removed here, at the next start. A workspace that
// cannot be listed or files that cannot be removed are logged, never fatal:
// the story reads empty regardless.
func (b *Board) CleanCompletedStreamFiles() {
	if b.files == nil {
		return
	}
	ws, err := b.entries()
	if err != nil {
		log.Printf("board: clean completed stories' work lines: %v", err)
		return
	}
	for _, w := range ws {
		res, err := b.graph(w.Slug).ROQuery(
			`MATCH (s:Story) WHERE s.status IN ['merged', 'released', 'closed'] RETURN s.id AS id`, nil, nil)
		if err != nil {
			log.Printf("board: clean work lines in %s: %v", w.Slug, err)
			continue
		}
		for res.Next() {
			id := str(res.Record(), "id")
			if err := b.files.DeleteWorkLines(w.Slug, id); err != nil {
				log.Printf("board: clean work lines: %s's in %s: %v", id, w.Slug, err)
			}
		}
	}
}

// parseWorkLines splits kept file data into its lines, skipping a line that
// was not written whole or is corrupt.
func parseWorkLines(data []byte) []WorkLine {
	out := []WorkLine{}
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var l WorkLine
		if json.Unmarshal(line, &l) != nil {
			continue // a half-written or corrupt line is skipped
		}
		out = append(out, l)
	}
	return out
}

// parseStreamBatch reads the batch's lines and checks every one before any is
// kept. The batch ends with a newline; one trailing empty piece is not a line.
func parseStreamBatch(body []byte, staff map[string]bool, telegramToken string) ([]WorkLine, error) {
	raw := strings.Split(string(body), "\n")
	if raw[len(raw)-1] == "" {
		raw = raw[:len(raw)-1]
	}
	if len(raw) == 0 {
		return nil, refuse(Invalid, "a batch has at least one line")
	}
	out := make([]WorkLine, 0, len(raw))
	for i, line := range raw {
		l, err := parseStreamLine(line, i+1, staff, telegramToken)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

// parseStreamLine reads and checks one line. A refusal names the line and the
// field, and never carries the line's text. The text that is kept has the
// known secret shapes cut from it and is cut to MaxStreamLineText characters.
func parseStreamLine(line string, n int, staff map[string]bool, telegramToken string) (WorkLine, error) {
	if line == "" {
		return WorkLine{}, refuse(Invalid, "line %d is empty", n)
	}
	var in streamLine
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(line), &fields) != nil {
		return WorkLine{}, refuse(Invalid, "line %d is not valid JSON", n)
	}
	for name := range fields {
		if !slices.Contains(streamFields, name) {
			return WorkLine{}, refuse(Invalid, "line %d: unknown field %q", n, name)
		}
	}
	if err := json.Unmarshal([]byte(line), &in); err != nil {
		var wrong *json.UnmarshalTypeError
		if errors.As(err, &wrong) && wrong.Field != "" {
			return WorkLine{}, refuse(Invalid, "line %d: %s is not a value it can hold", n, wrong.Field)
		}
		return WorkLine{}, refuse(Invalid, "line %d is not valid JSON", n)
	}
	if in.AgentID == "" {
		return WorkLine{}, refuse(Invalid, "line %d: agent_id must not be empty", n)
	}
	if !staff[in.AgentID] {
		return WorkLine{}, refuse(Invalid, "line %d: agent_id %q is not on the program's staff", n, in.AgentID)
	}
	if !slices.Contains(streamKinds, in.Kind) {
		return WorkLine{}, refuse(Invalid, "line %d: kind must be one of %s", n, strings.Join(streamKinds, ", "))
	}
	if in.Text == "" {
		return WorkLine{}, refuse(Invalid, "line %d: text must not be empty", n)
	}
	if strings.ContainsAny(in.Text, "\r\n") {
		return WorkLine{}, refuse(Invalid, "line %d: text must be a single line", n)
	}
	if plainText(in.Text) != nil {
		return WorkLine{}, refuse(Invalid, "line %d: text cannot contain control or invisible formatting characters", n)
	}
	if in.Kind == "stage" {
		if !slices.Contains(streamStages, in.Stage) {
			return WorkLine{}, refuse(Invalid, "line %d: stage must be one of %s", n, strings.Join(streamStages, ", "))
		}
		if in.Try < 1 {
			return WorkLine{}, refuse(Invalid, "line %d: try must be at least 1", n)
		}
	} else {
		if in.Stage != "" {
			return WorkLine{}, refuse(Invalid, "line %d: stage is given only on a stage line", n)
		}
		if in.Try != 0 {
			return WorkLine{}, refuse(Invalid, "line %d: try is given only on a stage line", n)
		}
	}
	if err := checkPiecesAndTries(in, n); err != nil {
		return WorkLine{}, err
	}
	checks, err := parseChecks(in.Checks, in.Kind, n, telegramToken)
	if err != nil {
		return WorkLine{}, err
	}
	return WorkLine{AgentID: in.AgentID, Kind: in.Kind, Text: cutStreamSecrets(in.Text, telegramToken),
		Stage: in.Stage, Try: in.Try, Pieces: in.Pieces, PiecesDone: in.PiecesDone, PiecesWorking: in.PiecesWorking,
		TriesAllowed: in.TriesAllowed, TriesLeft: in.TriesLeft, Checks: checks}, nil
}

// encodeStreamLines writes the batch as newline-delimited JSON, the program
// and the time added to every line. HTML is not escaped: text is stored
// exactly as supplied and pages escape it when displaying.
func encodeStreamLines(lines []WorkLine, actor, at string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for i := range lines {
		lines[i].Actor, lines[i].At = actor, at
		if err := enc.Encode(lines[i]); err != nil {
			return nil, fmt.Errorf("encode work lines: %w", err)
		}
	}
	return buf.Bytes(), nil
}
