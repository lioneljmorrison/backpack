package board_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// streamBoard is a board with workspace "demo", a files directory, a staff
// roster for "prog" (agents "a1" and "a2") and one story, "S-1", that "prog"
// holds. It answers the board, the files directory and the story's id.
func streamBoard(t *testing.T) (*board.Board, string, string) {
	t.Helper()
	b := newWorkspace(t)
	dir := withFiles(t, b)
	if err := b.SetStaff("prog", []board.Agent{{ID: "a1", Name: "Alice", Role: "agent"}, {ID: "a2", Name: "Bob", Role: "agent"}}); err != nil {
		t.Fatal(err)
	}
	s := marked(t, b, "Stream")
	if _, err := take(b, "prog", s.ID); err != nil {
		t.Fatal(err)
	}
	return b, dir, s.ID
}

const streamGood = `{"agent_id":"a1","kind":"step","text":"Read the plan"}`

// streamLines answers the kept lines of a story, failing the test on error.
func streamLines(t *testing.T, b *board.Board, id string) []board.WorkLine {
	t.Helper()
	ls, err := b.ReadWorkLines("demo", id)
	if err != nil {
		t.Fatal(err)
	}
	return ls
}

func TestAProgramPostsAWholeBatchForAStoryItHolds(t *testing.T) {
	b, _, id := streamBoard(t)
	body := streamGood + "\n" +
		`{"agent_id":"a2","kind":"stage","text":"Running the tests","stage":"tests","try":2}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	ls := streamLines(t, b, id)
	if len(ls) != 2 {
		t.Fatalf("kept %d lines, want 2", len(ls))
	}
	if l := ls[0]; l.AgentID != "a1" || l.Kind != "step" || l.Text != "Read the plan" ||
		l.Stage != "" || l.Try != 0 || l.Actor != "prog" {
		t.Fatalf("first line %+v", l)
	}
	if _, err := time.Parse(time.RFC3339, ls[0].At); err != nil {
		t.Fatalf("first line at %q: %v", ls[0].At, err)
	}
	if l := ls[1]; l.AgentID != "a2" || l.Kind != "stage" || l.Text != "Running the tests" ||
		l.Stage != "tests" || l.Try != 2 || l.Actor != "prog" {
		t.Fatalf("second line %+v", l)
	}
}

func TestAStoryAProgramSentToReviewStillTakesLines(t *testing.T) {
	b, _, id := streamBoard(t)
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.InReview}); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	if ls := streamLines(t, b, id); len(ls) != 1 {
		t.Fatalf("kept %d lines, want 1", len(ls))
	}
}

func TestABatchOverTheLimitIsTooLarge(t *testing.T) {
	b, _, id := streamBoard(t)
	err := b.PostWorkLines("demo", "prog", id, []byte(strings.Repeat("a", board.MaxStreamBatch+1)))
	wantKind(t, err, board.TooLarge)
}

func TestABadLineRefusesTheWholeBatchAndKeepsNothing(t *testing.T) {
	for _, c := range []struct {
		name string
		body string
		want string // what the refusal must name
	}{
		{"a line that is not JSON", streamGood + "\n{oops", "line 2"},
		{"an unknown field", streamGood + "\n" + `{"agent_id":"a1","kind":"step","text":"ok","extra":1}`, "extra"},
		{"a kind that is not one", streamGood + "\n" + `{"agent_id":"a1","kind":"walk","text":"ok"}`, "kind"},
		{"an empty text", streamGood + "\n" + `{"agent_id":"a1","kind":"step","text":""}`, "text"},
		{"a missing text", streamGood + "\n" + `{"agent_id":"a1","kind":"step"}`, "text"},
		{"a text of two lines", streamGood + "\n" + `{"agent_id":"a1","kind":"step","text":"one\ntwo"}`, "text"},
		{"an agent not on the staff", streamGood + "\n" + `{"agent_id":"nobody","kind":"step","text":"ok"}`, "agent_id"},
		{"an empty agent", streamGood + "\n" + `{"agent_id":"","kind":"step","text":"ok"}`, "agent_id"},
		{"a stage line without a stage", streamGood + "\n" + `{"agent_id":"a1","kind":"stage","text":"ok","try":1}`, "stage"},
		{"a stage line with a stage that is not one", streamGood + "\n" + `{"agent_id":"a1","kind":"stage","text":"ok","stage":"napping","try":1}`, "stage"},
		{"a stage line without a try", streamGood + "\n" + `{"agent_id":"a1","kind":"stage","text":"ok","stage":"tests"}`, "try"},
		{"a stage line with a try under one", streamGood + "\n" + `{"agent_id":"a1","kind":"stage","text":"ok","stage":"tests","try":0}`, "try"},
		{"a stage on another line", streamGood + "\n" + `{"agent_id":"a1","kind":"step","text":"ok","stage":"tests"}`, "stage"},
		{"a try on another line", streamGood + "\n" + `{"agent_id":"a1","kind":"step","text":"ok","try":1}`, "try"},
		{"an empty line", streamGood + "\n\n" + streamGood, "line 2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, _, id := streamBoard(t)
			err := b.PostWorkLines("demo", "prog", id, []byte(c.body))
			wantKind(t, err, board.Invalid)
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("refusal %q does not name %q", err, c.want)
			}
			if ls := streamLines(t, b, id); len(ls) != 0 {
				t.Fatalf("kept %d lines from a refused batch, want none", len(ls))
			}
		})
	}
}

func TestAnEmptyBatchIsRefused(t *testing.T) {
	b, _, id := streamBoard(t)
	for _, body := range []string{"", "\n", "\n\n"} {
		err := b.PostWorkLines("demo", "prog", id, []byte(body))
		wantKind(t, err, board.Invalid)
	}
}

func TestARefusalNeverEchoesTheLinesText(t *testing.T) {
	b, _, id := streamBoard(t)
	const marker = "CONFIDENTIAL-MARKER-9f3"
	body := streamGood + "\n" + `{"agent_id":"nobody","kind":"step","text":"` + marker + `"}`
	err := b.PostWorkLines("demo", "prog", id, []byte(body))
	wantKind(t, err, board.Invalid)
	if strings.Contains(err.Error(), marker) {
		t.Fatalf("refusal %q echoes the text", err)
	}
}

func TestTheRefusalsComeInOrder(t *testing.T) {
	b, _, id := streamBoard(t)
	other := addStory(t, b, board.NewStory{Title: "Other"})
	bad := []byte("{oops")
	for _, c := range []struct {
		name      string
		ws, story string
		want      board.Kind
	}{
		{"an unknown workspace comes first", "nope", id, board.NotFound},
		{"an unknown story comes first", "demo", "S-99", board.NotFound},
		{"a story the program does not hold comes before the batch", "demo", other.ID, board.Conflict},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := b.PostWorkLines(c.ws, "prog", c.story, bad)
			wantKind(t, err, c.want)
		})
	}
}

func TestTwoBatchesAtOnceAreBothKeptWhole(t *testing.T) {
	b, _, id := streamBoard(t)
	const workers, each = 8, 5
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var sb strings.Builder
			for j := range each {
				fmt.Fprintf(&sb, `{"agent_id":"a1","kind":"output","text":"worker-%d line-%d"}`+"\n", i, j)
			}
			errs[i] = b.PostWorkLines("demo", "prog", id, []byte(sb.String()))
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	ls := streamLines(t, b, id)
	if len(ls) != workers*each {
		t.Fatalf("kept %d lines, want %d", len(ls), workers*each)
	}
	for i := range workers {
		first, last := -1, -1
		for k, l := range ls {
			if strings.HasPrefix(l.Text, fmt.Sprintf("worker-%d ", i)) {
				if first < 0 {
					first = k
				}
				last = k
			}
		}
		if first < 0 || last-first != each-1 {
			t.Fatalf("worker %d's %d lines are not kept whole at %d..%d", i, each, first, last)
		}
	}
}

// tornEnd appends bytes that a write left half-written, with no newline.
func tornEnd(t *testing.T, dir string, data string) {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 {
		t.Fatalf("%d files in the files directory, want 1", len(es))
	}
	f, err := os.OpenFile(filepath.Join(dir, es[0].Name()), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }() // test-only: the bytes below are what matter
	if _, err := f.WriteString(data); err != nil {
		t.Fatal(err)
	}
}

func TestATornLastLineIsSkippedWhenLinesAreRead(t *testing.T) {
	b, dir, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n"+streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	tornEnd(t, dir, `{"agent_id": "a1", "kin`)
	ls := streamLines(t, b, id)
	if len(ls) != 2 {
		t.Fatalf("read %d lines, want the 2 whole ones", len(ls))
	}
}

func TestABatchAfterATornLineIsKeptWhole(t *testing.T) {
	b, dir, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	tornEnd(t, dir, `{"agent_id": "a1", "kin`)
	after := `{"agent_id":"a1","kind":"result","text":"Done"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(after)); err != nil {
		t.Fatal(err)
	}
	ls := streamLines(t, b, id)
	if len(ls) != 2 {
		t.Fatalf("read %d lines, want 2: the torn one skipped and the new batch whole", len(ls))
	}
	if ls[1].Text != "Done" {
		t.Fatalf("second line %+v", ls[1])
	}
}

func TestAPostFailsWhenTheLinesCannotBeWritten(t *testing.T) {
	b, dir, id := streamBoard(t)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err == nil {
		t.Fatal("a write that failed was answered as kept")
	}
}
