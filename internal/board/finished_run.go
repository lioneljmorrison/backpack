package board

import (
	"encoding/json"
	"fmt"
)

// maxKeptTries is how many tries, the newest, stay with a finished story.
const maxKeptTries = 200

// keptRun is what stays with a finished story of its run once its lines are
// removed. It is stored on the story as JSON under these names and Attempt's,
// so renaming a field of either loses it from the runs already kept.
type keptRun struct {
	Attempts   []Attempt
	Incomplete bool
	Step       int
}

// encodeKeptRun is a story's run as it is stored when the story finishes.
// appended and recordOK are as buildStreamSummary has them.
func encodeKeptRun(data []byte, appended int, recordOK bool) (string, error) {
	lines := parseWorkLines(data)
	h := WalkRun(lines, !recordOK || appended <= len(lines))
	k := keptRun{Attempts: h.Attempts, Incomplete: h.Incomplete, Step: h.Step}
	if over := len(k.Attempts) - maxKeptTries; over > 0 {
		k.Attempts, k.Incomplete = k.Attempts[over:], true
	}
	for i := range k.Attempts {
		k.Attempts[i].Note = "" // said only of a try still running
	}
	out, err := json.Marshal(k)
	return string(out), err
}

// FinishedRun reads the run kept with a merged, released or closed story. One
// with no lines, or finished before runs were kept, has no attempts.
func (b *Board) FinishedRun(ws, id string) (RunHistory, error) {
	none := RunHistory{Step: -1}
	g, err := b.workspace(ws)
	if err != nil {
		return none, err
	}
	res, err := g.ROQuery(`MATCH (s:Story {id: $id}) RETURN s.run AS run`, map[string]any{"id": id}, nil)
	if err != nil {
		return none, fmt.Errorf("read the finished run: %w", err)
	}
	if !res.Next() {
		return none, refuse(NotFound, "no story %q", id)
	}
	text := str(res.Record(), "run")
	if text == "" {
		return none, nil
	}
	var k keptRun
	if err := json.Unmarshal([]byte(text), &k); err != nil {
		return none, fmt.Errorf("read the finished run: %w", err)
	}
	return RunHistory{Attempts: k.Attempts, Incomplete: k.Incomplete, Step: k.Step}, nil
}
