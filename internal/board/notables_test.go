package board_test

import (
	"slices"
	"strconv"
	"testing"

	"github.com/FalkorDB/falkordb-go/v2"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// The company feed's notable-events read (S-142): a workspace's — or one
// story's — latest log entries that could be notable, newest first, each with
// its story's id and title, in one query. Fixtures are invented.

// notableBoard is a workspace "demo" with direct access to its graph and to
// the system graph, so a test can set times directly and mark an entry the
// way a join would.
func notableBoard(t *testing.T) (*board.Board, *falkordb.Graph, *falkordb.FalkorDB, string) {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "demo", Name: "Demo", HasReleaseStage: true}); err != nil {
		t.Fatal(err)
	}
	return b, db.SelectGraph(prefix + "ws:demo"), db, prefix
}

// notableIDs answers the notable candidates of one story, or of the whole
// workspace when story is empty, as entry ids.
func notableIDs(t *testing.T, b *board.Board, ws, story string, limit int) []string {
	t.Helper()
	entries, err := b.NotableEntries(ws, story, limit)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, e := range entries {
		ids = append(ids, e.ID)
	}
	return ids
}

// A story's read returns exactly the notable candidates — a move to review, a
// merge, a question asked, a question answered and a program's decision —
// each with its story's id and title. Notes, corrections, commits, pull
// requests, ordinary holds, closures and a new story's placement decision are
// absent. Everything is seeded through the real operations.
func TestNotableEntriesAreTheNotableCandidatesOnly(t *testing.T) {
	b, _, _, _ := notableBoard(t)
	if err := b.SetStaff("prog", []board.Agent{{ID: "a1", Name: "Alice", Role: "agent"}}); err != nil {
		t.Fatal(err)
	}

	// S-1: the statuses and the program's decision.
	watched := addStory(t, b, board.NewStory{Title: "Watched"})
	log := func(id string, e board.NewLogEntry) board.LogEntry {
		t.Helper()
		got, err := b.AddLogEntry("demo", actor, id, e)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	decided := log(watched.ID, board.NewLogEntry{Kind: "decision", Text: "Keep ranks as text", Reason: "the store orders them as Go does"})
	log(watched.ID, board.NewLogEntry{Kind: "note", Text: "a note about it"})
	log(watched.ID, board.NewLogEntry{Kind: "commit", Commit: "feedface"})
	log(watched.ID, board.NewLogEntry{Kind: "pr", PRURL: "https://example.invalid/pr/1"})
	log(watched.ID, board.NewLogEntry{Kind: "correction", Text: "It was ordering, not ranking", Corrects: decided.ID})
	walk(t, b, watched.ID, board.InProgress, board.InReview)
	setStatus(t, b, watched.ID, board.StatusChange{To: board.Merged, Commit: "abc1234567"})

	// S-2: a question asked and answered.
	asked := addStory(t, b, board.NewStory{Title: "Asked"})
	if _, err := b.AskQuestion("demo", "tester", asked.ID,
		board.NewQuestion{Text: "Which database?", Options: []string{"FalkorDB", "Typesense"}}); err != nil {
		t.Fatal(err)
	}
	zero := 0
	if _, err := b.AnswerQuestion("demo", "tester", asked.ID, board.Answer{Option: &zero}); err != nil {
		t.Fatal(err)
	}

	// S-3: an ordinary hold and a closure — nothing notable.
	held := addStory(t, b, board.NewStory{Title: "Held"})
	setStatus(t, b, held.ID, board.StatusChange{To: board.OnHold, Reason: "waiting on the vendor"})
	setStatus(t, b, held.ID, board.StatusChange{To: board.Closed, Reason: "no longer needed"})

	// S-4: a proposal's placement decision — not notable.
	propose(t, b, board.NewStory{Title: "Proposed one", Position: board.Position{After: held.ID}})

	want := map[string]bool{}
	for _, id := range []string{watched.ID, asked.ID} {
		s, err := b.Story("demo", id)
		if err != nil {
			t.Fatal(err)
		}
		entries, err := b.NotableEntries("demo", id, 50)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) == 0 {
			t.Fatalf("%s has no notable candidates", id)
		}
		for _, e := range entries {
			want[e.ID] = true
			if e.StoryID != id || e.StoryTitle != s.Title {
				t.Errorf("entry %s names story %q %q, want %q %q", e.ID, e.StoryID, e.StoryTitle, id, s.Title)
			}
		}
	}
	// The workspace read holds exactly those candidates, and no ordinary entry.
	for _, id := range notableIDs(t, b, "demo", "", 50) {
		if !want[id] {
			t.Errorf("entry %s is not a notable candidate but the workspace read returned it", id)
		}
	}
	if len(want) != 5 { // review, merged, asked, answered, the program's decision
		t.Fatalf("story reads found %v, want 5 candidates", want)
	}
	// The candidates, named: the shapes the tracker classifies.
	entries, err := b.NotableEntries("demo", asked.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch {
		case e.Kind == "status" && e.To == "on_hold":
			if e.Reason != "Which database?" || e.Text == "" {
				t.Errorf("the question's entry is %+v", e)
			}
		case e.Kind == "decision":
			if e.Reason != "Answered over the API" || e.Text != "Which database? → FalkorDB" {
				t.Errorf("the answer's entry is %+v", e)
			}
		default:
			t.Errorf("unexpected candidate %+v", e)
		}
	}
}

// A question's hold entry is told from an ordinary hold: AskQuestion writes a
// hold entry carrying its offered-options text, and a SetStatus hold does not.
func TestAQuestionHoldIsToldFromAnOrdinaryHold(t *testing.T) {
	b, _, _, _ := notableBoard(t)
	asked := addStory(t, b, board.NewStory{Title: "Asked"})
	held := addStory(t, b, board.NewStory{Title: "Held"})
	if _, err := b.AskQuestion("demo", "tester", asked.ID,
		board.NewQuestion{Text: "Which way?", Options: []string{"One", "Two"}}); err != nil {
		t.Fatal(err)
	}
	setStatus(t, b, held.ID, board.StatusChange{To: board.OnHold, Reason: "waiting on the vendor"})
	if got := notableIDs(t, b, "demo", "", 50); !slices.Equal(got, []string{"L-1"}) {
		t.Fatalf("ids %v, want only the question's L-1", got)
	}
}

// The workspace-wide read returns every story's candidates newest first and
// respects the limit, keeping the newest.
func TestNotableEntriesAreNewestFirstAndTheLimitKeepsTheNewest(t *testing.T) {
	b, g, _, _ := notableBoard(t)
	for i := range 4 {
		s := addStory(t, b, board.NewStory{Title: "Story " + string(rune('A'+i))})
		walk(t, b, s.ID, board.InProgress, board.InReview)
		// The story's own entries carry its time, one second apart per story.
		stampStoryEntries(t, g, s.ID, at(i+1))
	}
	// Each story's walk wrote two status entries; its review entry is the
	// candidate, newest first: D's, C's, B's, A's.
	if got, want := notableIDs(t, b, "demo", "", 50), []string{"L-8", "L-6", "L-4", "L-2"}; !slices.Equal(got, want) {
		t.Fatalf("ids %v, want %v", got, want)
	}
	// The limit keeps the newest two.
	if got, want := notableIDs(t, b, "demo", "", 2), []string{"L-8", "L-6"}; !slices.Equal(got, want) {
		t.Fatalf("limited ids %v, want %v", got, want)
	}
}

// Two entries sharing a second order newest-first by their entry number, as
// a number, not as text.
func TestNotableEntriesSharingASecondOrderByEntryNumber(t *testing.T) {
	b, g, _, _ := notableBoard(t)
	s := addStory(t, b, board.NewStory{Title: "Watched"})
	for range 12 {
		if _, err := b.AddLogEntry("demo", actor, s.ID, board.NewLogEntry{Kind: "decision", Text: "a decision", Reason: "a reason"}); err != nil {
			t.Fatal(err)
		}
	}
	walk(t, b, s.ID, board.InProgress, board.InReview) // L-13 in progress, L-14 review
	stampAll(t, g, at(0))
	want := []string{"L-14"} // the review entry; the in-progress entry is no candidate
	for i := 12; i >= 1; i-- {
		want = append(want, "L-"+strconv.Itoa(i))
	}
	if got := notableIDs(t, b, "demo", "", 50); !slices.Equal(got, want) {
		t.Fatalf("ids %v, want %v", got, want)
	}
}

// A being-joined workspace refuses the read with Conflict, and an unknown one
// with NotFound. Fixtures are invented: demo-api is being joined into demo.
func TestNotableEntriesRefuseAForbiddenWorkspace(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"demo", "demo-api"} {
		if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: s, Name: s}); err != nil {
			t.Fatal(err)
		}
	}
	falkortest.MarkEntry(t, db, prefix+"system", "demo-api", map[string]any{"joining": "demo"})
	_, err = b.NotableEntries("demo-api", "", 50)
	wantKind(t, err, board.Conflict)
	_, err = b.NotableEntries("demo-api", "S-1", 50)
	wantKind(t, err, board.Conflict)
	_, err = b.NotableEntries("nowhere", "", 50)
	wantKind(t, err, board.NotFound)
}

// stampStoryEntries gives one story's log entries the time at says, as a
// fixture: the board stamps times to the second, and tests order entries that
// happened together.
func stampStoryEntries(t *testing.T, g *falkordb.Graph, storyID, at string) {
	t.Helper()
	if _, err := g.Query("MATCH (:Story {id: $id})-[:LOGGED]->(e:LogEntry) SET e.at = $at",
		map[string]any{"id": storyID, "at": at}, nil); err != nil {
		t.Fatal(err)
	}
}
