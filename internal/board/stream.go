package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// MaxStreamBatch is the most bytes one batch of work lines may hold.
const MaxStreamBatch = 256 << 10

// WorkLine is one line of a program's work on a story, as Backpack keeps it:
// what the program's agent did, and the program and the time that kept it.
// Stage and Try are set on a stage line only.
type WorkLine struct {
	AgentID string `json:"agent_id"`
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Stage   string `json:"stage,omitempty"`
	Try     int    `json:"try,omitempty"`
	Actor   string `json:"actor"`
	At      string `json:"at"`
}

// streamLine is one line as the program sends it. The program and the time
// are Backpack's to add, so the sender has no way to set them.
type streamLine struct {
	AgentID string `json:"agent_id"`
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Stage   string `json:"stage"`
	Try     int    `json:"try"`
}

var (
	streamKinds  = []string{"step", "command", "output", "result", "failure", "stage", "still_running", "reasoning"}
	streamStages = []string{"plan", "tests", "build", "check", "review", "pr"}
	streamFields = []string{"agent_id", "kind", "text", "stage", "try"}
)

// PostWorkLines keeps a batch of work lines for a story the program holds or
// sent to review. The refusals come in order: an unknown workspace or story
// (404), then a story the program doesn't hold (409), then a bad batch (400,
// naming the line and the field, never the text). One bad line refuses the
// whole batch and keeps nothing. Backpack adds the program and the time to
// every line, and appends the batch to the story's file in one write, so two
// batches at once are each kept whole.
func (b *Board) PostWorkLines(ws, actor, id string, body []byte) error {
	if len(body) > MaxStreamBatch {
		return refuse(TooLarge, "a batch is at most %d KiB", MaxStreamBatch>>10)
	}
	g, err := b.workspace(ws)
	if err != nil {
		return err
	}
	res, err := g.ROQuery(`MATCH (s:Story {id: $id}) RETURN s.taken_by AS holder, s.status AS status, s.moved_by AS moved_by`,
		map[string]any{"id": id}, nil)
	if err != nil {
		return fmt.Errorf("look up story: %w", err)
	}
	if !res.Next() {
		return refuse(NotFound, "no story %q", id)
	}
	r := res.Record()
	// A program posts for a story it holds, or one it sent to review: the
	// holder is cleared on any move out of progress, so in review the move
	// into review (moved_by) is what the program sent it.
	if holder, status, movedBy := str(r, "holder"), str(r, "status"), str(r, "moved_by"); holder != actor &&
		!(status == InReview && movedBy == actor) {
		return refuse(Conflict, "%s is not held by %s", id, actor)
	}
	staff, err := b.staffIDs(actor)
	if err != nil {
		return err
	}
	lines, err := parseStreamBatch(body, staff)
	if err != nil {
		return err
	}
	if b.files == nil {
		return fmt.Errorf("post work lines: no files directory")
	}
	buf, err := encodeStreamLines(lines, actor, now())
	if err != nil {
		return err
	}
	if err := b.files.AppendWorkLines(ws, id, buf); err != nil {
		return err
	}
	return nil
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
	return out, nil
}

// parseStreamBatch reads the batch's lines and checks every one before any is
// kept. The batch ends with a newline; one trailing empty piece is not a line.
func parseStreamBatch(body []byte, staff map[string]bool) ([]WorkLine, error) {
	raw := strings.Split(string(body), "\n")
	if raw[len(raw)-1] == "" {
		raw = raw[:len(raw)-1]
	}
	if len(raw) == 0 {
		return nil, refuse(Invalid, "a batch has at least one line")
	}
	out := make([]WorkLine, 0, len(raw))
	for i, line := range raw {
		l, err := parseStreamLine(line, i+1, staff)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

// parseStreamLine reads and checks one line. A refusal names the line and the
// field, and never carries the line's text.
func parseStreamLine(line string, n int, staff map[string]bool) (WorkLine, error) {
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
	if json.Unmarshal([]byte(line), &in) != nil {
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
	return WorkLine{AgentID: in.AgentID, Kind: in.Kind, Text: in.Text, Stage: in.Stage, Try: in.Try}, nil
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
