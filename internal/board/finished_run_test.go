package board_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// --- S-223: a finished story keeps its list of tries ---

const triesBody = `{"agent_id":"a1","kind":"stage","text":"Checking the tests, try 1","stage":"tests","try":1}
{"agent_id":"a1","kind":"step","text":"opencode is running the check_tests job on vendor/m1"}
{"agent_id":"a1","kind":"failure","text":"Checked the tests in 17 min with m1: it said \"no\\n\" and 'stop'"}
{"agent_id":"a1","kind":"step","text":"Trying another model: m2, second attempt"}
{"agent_id":"a1","kind":"result","text":"Checked the tests in 2 min with m2"}
`

func finishedRun(t *testing.T, b *board.Board, id string) board.RunHistory {
	t.Helper()
	h, err := b.FinishedRun("demo", id)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestAFinishedStoryKeepsItsTriesAsTheyWere(t *testing.T) {
	for name, finish := range map[string]func(*testing.T, *board.Board, string){
		"merged": mergeStory,
		"closed": func(t *testing.T, b *board.Board, id string) {
			if _, err := b.SetStatus("demo", "tester", id, board.StatusChange{To: board.Closed, Reason: "Not needed"}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b, _, id := streamBoard(t)
			if err := b.PostWorkLines("demo", "prog", id, []byte(triesBody)); err != nil {
				t.Fatal(err)
			}
			before, err := b.Run("demo", id)
			if err != nil {
				t.Fatal(err)
			}
			finish(t, b, id)
			after := finishedRun(t, b, id)
			if len(after.Attempts) != 2 || len(before.Attempts) != 2 || after.Incomplete || after.Step != before.Step {
				t.Fatalf("kept %+v, want the tries of %+v", after, before)
			}
			for i, a := range after.Attempts {
				w := before.Attempts[i]
				got := []any{a.Actor, a.AgentID, a.Job, a.Model, a.Start, a.End, a.Outcome, a.Reason, a.Nth, a.Pieces, a.Retried}
				want := []any{w.Actor, w.AgentID, w.Job, w.Model, w.Start, w.End, w.Outcome, w.Reason, w.Nth, w.Pieces, w.Retried}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("try %d kept as %v, want %v", i, got, want)
				}
			}
		})
	}
}

func TestALaterMergeKeepsTheTries(t *testing.T) {
	b, dir, id := streamBoard(t)
	if _, err := b.AddBranch("demo", "tester", board.Branch{Name: "dev", Into: "main"}); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", id, []byte(triesBody)); err != nil {
		t.Fatal(err)
	}
	mergeStory(t, b, id)
	want := finishedRun(t, b, id)
	// A delete that failed leaves a file behind; the later merge reads it.
	left := `{"at":"2026-01-01T00:00:00Z","actor":"prog","agent_id":"a1","kind":"step","text":"Left behind"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "stream-demo-"+id), []byte(left), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.Merged, Into: "main", Commit: "c2"}); err != nil {
		t.Fatal(err)
	}
	if got := finishedRun(t, b, id); len(got.Attempts) != 2 || !reflect.DeepEqual(got, want) {
		t.Fatalf("a later merge changed the tries to %+v, want %+v", got, want)
	}
}

func TestARefusedMoveKeepsNoTries(t *testing.T) {
	b, _, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(triesBody)); err != nil {
		t.Fatal(err)
	}
	// In progress goes to review first.
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.Merged}); err == nil {
		t.Fatal("a story in progress merged")
	}
	if got := finishedRun(t, b, id); len(got.Attempts) != 0 {
		t.Fatalf("a refused move kept %+v", got)
	}
}

func TestAStoryFinishedWithNoLinesHasNoTries(t *testing.T) {
	b, _, id := streamBoard(t)
	mergeStory(t, b, id)
	if got := finishedRun(t, b, id); len(got.Attempts) != 0 || got.Step != -1 {
		t.Fatalf("a story with no lines kept %+v", got)
	}
}

func TestAVeryLongRunKeepsItsNewestTriesAndSaysSo(t *testing.T) {
	b, _, id := streamBoard(t)
	var body strings.Builder
	for i := range 201 {
		fmt.Fprintf(&body, `{"agent_id":"a1","kind":"step","text":"opencode is running the build job on m%d"}`+"\n", i)
		fmt.Fprintf(&body, `{"agent_id":"a1","kind":"failure","text":"Building the change failed after 2 min with m%d: no"}`+"\n", i)
	}
	if err := b.PostWorkLines("demo", "prog", id, []byte(body.String())); err != nil {
		t.Fatal(err)
	}
	mergeStory(t, b, id)
	got := finishedRun(t, b, id)
	if n := len(got.Attempts); n != 200 || !got.Incomplete {
		t.Fatalf("kept %d tries, incomplete %v; want 200, true", n, got.Incomplete)
	}
	if first, last := got.Attempts[0].Model, got.Attempts[199].Model; first != "m1" || last != "m200" {
		t.Fatalf("kept %s to %s, want the newest, m1 to m200", first, last)
	}
}

// A batch that arrives as the story finishes is kept in the list or refused,
// never accepted and lost.
func TestLinesArrivingAsAStoryFinishesAreKeptOrRefused(t *testing.T) {
	b, _, _ := streamBoard(t)
	for round := range 15 {
		s := marked(t, b, fmt.Sprintf("Round %d", round))
		if _, err := take(b, "prog", s.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := b.SetStatus("demo", "prog", s.ID, board.StatusChange{To: board.InReview}); err != nil {
			t.Fatal(err)
		}
		const posters = 4
		type result struct {
			accepted int
			err      error
		}
		done := make(chan result, posters)
		started := make(chan struct{}, posters)
		for p := range posters {
			go func() {
				n := 0
				for i := 0; ; i++ {
					line := fmt.Sprintf(`{"agent_id":"a1","kind":"output","text":"line %d of %d"}`, i, p)
					err := b.PostWorkLines("demo", "prog", s.ID, []byte(line))
					if i == 0 {
						started <- struct{}{}
					}
					if err != nil {
						done <- result{n, err}
						return
					}
					n++
				}
			}()
		}
		for range posters {
			<-started
		}
		if _, err := b.SetStatus("demo", "prog", s.ID, board.StatusChange{To: board.Merged, Commit: "c1"}); err != nil {
			t.Fatal(err)
		}
		accepted := 0
		for range posters {
			r := <-done
			var be *board.Error
			if !errors.As(r.err, &be) || be.Kind != board.Conflict {
				t.Fatalf("a late batch was refused with %v, want a conflict", r.err)
			}
			accepted += r.accepted
		}
		texts := summaryTexts(t, b, s.ID)
		if want := fmt.Sprintf("Work summary: %d lines kept of %d posted", accepted, accepted); len(texts) != 1 || !strings.HasPrefix(texts[0], want) {
			t.Fatalf("round %d: %d lines were accepted, but the log says %q", round, accepted, texts)
		}
	}
}
