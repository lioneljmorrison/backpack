package board_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
	"github.com/lioneljmorrison/backpack/internal/files"
)

// --- S-127: a finished story's work is summarised in its log, and its lines
// removed ---

// summaryTexts answers the text of every work summary in a story's log, the
// notes Backpack writes for itself when a story completes.
func summaryTexts(t *testing.T, b *board.Board, id string) []string {
	t.Helper()
	var out []string
	for _, e := range readLog(t, b, id) {
		if e.Kind == "note" && e.Actor == "backpack" {
			out = append(out, e.Text)
		}
	}
	return out
}

// streamNames answers the names in dir of the story's files: its lines
// ("stream-…") and its record ("streamrec-…").
func streamNames(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		if strings.HasPrefix(e.Name(), "stream-") || strings.HasPrefix(e.Name(), "streamrec-") {
			out = append(out, e.Name())
		}
	}
	return out
}

// twoBatch merges the story streamBoard's program holds through review into
// its branch, failing the test on a refusal.
func mergeStory(t *testing.T, b *board.Board, id string) {
	t.Helper()
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.InReview}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.Merged, Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
}

func TestAMergeSummarisesTheWorkAndRemovesTheLines(t *testing.T) {
	b, dir, id := streamBoard(t)
	body := streamGood + "\n" +
		`{"agent_id":"a1","kind":"stage","text":"Writing the build","stage":"build","try":1}` + "\n" +
		`{"agent_id":"a1","kind":"stage","text":"Writing the build again","stage":"build","try":2}` + "\n" +
		`{"agent_id":"a2","kind":"stage","text":"Running the tests","stage":"tests","try":1}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	mergeStory(t, b, id)
	texts := summaryTexts(t, b, id)
	if len(texts) != 1 {
		t.Fatalf("the log holds %d work summaries, want 1", len(texts))
	}
	for _, want := range []string{
		"4 lines kept of 4 posted", "0 dropped by the 1 MiB cap",
		"build 2 tries", "tests 1 try",
		"agents: a1, a2", "models are not recorded on work lines",
	} {
		if !strings.Contains(texts[0], want) {
			t.Fatalf("summary %q does not contain %q", texts[0], want)
		}
	}
	if es := streamNames(t, dir); len(es) != 0 {
		t.Fatalf("files left after the merge: %v", es)
	}
}

func TestACloseSummarisesTheWorkAndRemovesTheLines(t *testing.T) {
	b, dir, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.Closed, Reason: "no longer needed"}); err != nil {
		t.Fatal(err)
	}
	texts := summaryTexts(t, b, id)
	if len(texts) != 1 {
		t.Fatalf("the log holds %d work summaries, want 1", len(texts))
	}
	if !strings.Contains(texts[0], "1 line kept of 1 posted") {
		t.Fatalf("summary %q does not count the line", texts[0])
	}
	if es := streamNames(t, dir); len(es) != 0 {
		t.Fatalf("files left after the close: %v", es)
	}
}

func TestTheLinesAreKeptThroughAHoldAndAReturnToTheBacklog(t *testing.T) {
	b, dir, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.OnHold, Reason: "waiting"}); err != nil {
		t.Fatal(err)
	}
	if ls := streamLines(t, b, id); len(ls) != 1 {
		t.Fatalf("a story on hold kept %d lines, want 1", len(ls))
	}
	if texts := summaryTexts(t, b, id); len(texts) != 0 {
		t.Fatalf("a story on hold was summarised: %q", texts)
	}
	// Back to where it was held from, then to the backlog: the lines stay.
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.InProgress}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.Backlog}); err != nil {
		t.Fatal(err)
	}
	if ls := streamLines(t, b, id); len(ls) != 1 {
		t.Fatalf("a story back in the backlog kept %d lines, want 1", len(ls))
	}
	if texts := summaryTexts(t, b, id); len(texts) != 0 {
		t.Fatalf("a story in the backlog was summarised: %q", texts)
	}
	if es := streamNames(t, dir); len(es) != 2 {
		t.Fatalf("files of the story still being worked on: %v", es)
	}
}

func TestABrokenRecordStillCompletesTheStory(t *testing.T) {
	b, dir, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "streamrec-demo-"+id), []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	mergeStory(t, b, id)
	texts := summaryTexts(t, b, id)
	if len(texts) != 1 {
		t.Fatalf("the log holds %d work summaries, want 1", len(texts))
	}
	if !strings.Contains(texts[0], "could not be counted") {
		t.Fatalf("summary %q does not say what it could not count", texts[0])
	}
	if !strings.Contains(texts[0], "1 line kept") {
		t.Fatalf("summary %q does not count the kept line", texts[0])
	}
	if es := streamNames(t, dir); len(es) != 0 {
		t.Fatalf("files left after the merge: %v", es)
	}
}

func TestARefusedMoveKeepsTheLinesAndTheLogUntouched(t *testing.T) {
	b, dir, id := streamBoard(t)
	if err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	// In progress cannot go straight to merged: the move is refused.
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.Merged, Commit: "c1"}); err == nil {
		t.Fatal("the move was made")
	} else {
		wantKind(t, err, board.Conflict)
	}
	if ls := streamLines(t, b, id); len(ls) != 1 {
		t.Fatalf("a refused move kept %d lines, want 1", len(ls))
	}
	if texts := summaryTexts(t, b, id); len(texts) != 0 {
		t.Fatalf("a refused move was summarised: %q", texts)
	}
	if es := streamNames(t, dir); len(es) != 2 {
		t.Fatalf("files of the story: %v", es)
	}
}

func TestALaterMergeBringsNoSecondSummary(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "files")
	s, err := files.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	b.SetFiles(s)
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "demo", Name: "Demo", HasReleaseStage: true}); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog", []board.Agent{{ID: "a1", Name: "Alice", Role: "agent"}}); err != nil {
		t.Fatal(err)
	}
	st := marked(t, b, "Two merges")
	if _, err := take(b, "prog", st.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", st.ID, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	mergeStory(t, b, st.ID) // merged into dev, the first branch
	if _, err := b.SetStatus("demo", actor, st.ID, board.StatusChange{To: board.Merged, Into: "main", Commit: "c2"}); err != nil {
		t.Fatal(err)
	}
	if texts := summaryTexts(t, b, st.ID); len(texts) != 1 {
		t.Fatalf("the log holds %d work summaries after the second merge, want 1: %q", len(texts), texts)
	}
	if es := streamNames(t, dir); len(es) != 0 {
		t.Fatalf("files left after the merges: %v", es)
	}
}

func TestTheSummaryCountsTheLinesTheCapDropped(t *testing.T) {
	b, _, id := streamBoard(t)
	const batches, per = 12, 120 // 1440 lines of about 950 bytes pass the 1 MiB cap
	for i := range batches {
		var sb strings.Builder
		for j := range per {
			n := i*per + j
			fmt.Fprintf(&sb, `{"agent_id":"a1","kind":"output","text":"line-%04d-%s"}`+"\n", n, strings.Repeat("x", 880))
		}
		if err := b.PostWorkLines("demo", "prog", id, []byte(sb.String())); err != nil {
			t.Fatal(err)
		}
	}
	mergeStory(t, b, id)
	texts := summaryTexts(t, b, id)
	if len(texts) != 1 {
		t.Fatalf("the log holds %d work summaries, want 1", len(texts))
	}
	if !strings.Contains(texts[0], "of 1440 posted") {
		t.Fatalf("summary %q does not count every line ever posted", texts[0])
	}
	if !strings.Contains(texts[0], "dropped by the 1 MiB cap") || strings.Contains(texts[0], "0 dropped") {
		t.Fatalf("summary %q does not count the drops the cap made", texts[0])
	}
}

func TestTheSummaryCountsTheLinesWrittenBeforeARestart(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	dir := filepath.Join(t.TempDir(), "files")
	open := func() *board.Board {
		t.Helper()
		b, err := board.New(db, prefix+"system", prefix+"ws:")
		if err != nil {
			t.Fatal(err)
		}
		s, err := files.New(dir)
		if err != nil {
			t.Fatal(err)
		}
		b.SetFiles(s)
		return b
	}
	b := open()
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog", []board.Agent{{ID: "a1", Name: "Alice", Role: "agent"}}); err != nil {
		t.Fatal(err)
	}
	st := marked(t, b, "Across a restart")
	if _, err := take(b, "prog", st.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", st.ID, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	// A restart: a new board over the same database and files directory. The
	// record beside the lines survives it, so the lines written before it are
	// still counted.
	b = open()
	if err := b.PostWorkLines("demo", "prog", st.ID, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	mergeStory(t, b, st.ID)
	texts := summaryTexts(t, b, st.ID)
	if len(texts) != 1 {
		t.Fatalf("the log holds %d work summaries, want 1", len(texts))
	}
	if !strings.Contains(texts[0], "2 lines kept of 2 posted") {
		t.Fatalf("summary %q does not count the lines written before the restart", texts[0])
	}
}

func TestLeftoversOfCompletedStoriesAreRemovedAtTheNextStart(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	dir := filepath.Join(t.TempDir(), "files")
	open := func() *board.Board {
		t.Helper()
		b, err := board.New(db, prefix+"system", prefix+"ws:")
		if err != nil {
			t.Fatal(err)
		}
		s, err := files.New(dir)
		if err != nil {
			t.Fatal(err)
		}
		b.SetFiles(s)
		return b
	}
	b := open()
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	if err := b.SetStaff("prog", []board.Agent{{ID: "a1", Name: "Alice", Role: "agent"}}); err != nil {
		t.Fatal(err)
	}
	done := marked(t, b, "Done")
	if _, err := take(b, "prog", done.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", done.ID, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	mergeStory(t, b, done.ID)
	// A delete that failed at the move leaves the files behind: put them back
	// as a previous run's failure would have.
	lines := filepath.Join(dir, "stream-demo-"+done.ID)
	record := filepath.Join(dir, "streamrec-demo-"+done.ID)
	if err := os.WriteFile(lines, []byte(streamGood+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record, []byte(`{"appended":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// A story still being worked on keeps its files at the start too.
	working := marked(t, b, "Working")
	if _, err := take(b, "prog", working.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.PostWorkLines("demo", "prog", working.ID, []byte(streamGood+"\n")); err != nil {
		t.Fatal(err)
	}
	open().CleanCompletedStreamFiles()
	if _, err := os.Stat(lines); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the completed story's lines survived the start: %v", err)
	}
	if _, err := os.Stat(record); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the completed story's record survived the start: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "stream-demo-"+working.ID)); err != nil {
		t.Fatalf("the working story's lines were removed: %v", err)
	}
}
