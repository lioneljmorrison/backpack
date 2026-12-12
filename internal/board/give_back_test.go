package board_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/FalkorDB/falkordb-go/v2"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Fixtures are invented: programs prog-a and prog-b, a person called tester.

func rankOf(t *testing.T, g *falkordb.Graph, id string) string {
	t.Helper()
	res, err := g.ROQuery("MATCH (s:Story {id: $id}) RETURN s.rank AS r", map[string]any{"id": id}, nil)
	if err != nil || !res.Next() {
		t.Fatalf("rank of %s: %v", id, err)
	}
	r, _ := res.Record().Get("r")
	return r.(string)
}

func TestGiveBackReturnsOnlyThisProgramsStoriesToTheBacklogStillMarked(t *testing.T) {
	b, g := newWorkspaceGraph(t)
	mine := marked(t, b, "Mine")
	mine2 := marked(t, b, "Mine too")
	theirs := marked(t, b, "Theirs")
	hand := marked(t, b, "By hand")
	review := marked(t, b, "In review")
	for _, s := range []board.Story{mine, mine2} {
		if _, err := take(b, "prog-a", s.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := take(b, "prog-b", theirs.ID); err != nil {
		t.Fatal(err)
	}
	setStatus(t, b, hand.ID, board.StatusChange{To: board.InProgress})
	if _, err := take(b, "prog-a", review.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog-a", review.ID, board.StatusChange{To: board.InReview}); err != nil {
		t.Fatal(err)
	}
	branch, activity, waiting := "feature/x", "waiting", "a review"
	if _, err := b.UpdateStory("demo", "prog-a", mine.ID, board.StoryPatch{Branch: &branch, Activity: &activity, WaitingOn: &waiting}); err != nil {
		t.Fatal(err)
	}
	rank := rankOf(t, g, mine.ID)
	theirLog := len(readLog(t, b, theirs.ID))
	var got []board.Change
	b.OnChange(func(c board.Change) { got = append(got, c) })

	ids, err := b.GiveBack("demo", "prog-a")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{mine.ID, mine2.ID}) {
		t.Fatalf("gave back %v", ids)
	}
	s := wantStatus(t, b, mine.ID, board.Backlog)
	if s.TakenBy != "" || !s.AutoBuild || s.Branch != branch || s.Activity != "" || s.WaitingOn != "" {
		t.Fatalf("story after: %+v", s)
	}
	if rankOf(t, g, mine.ID) != rank {
		t.Fatal("the rank changed")
	}
	wantStatus(t, b, mine2.ID, board.Backlog)
	if holder(t, b, theirs.ID) != "prog-b" || wantStatus(t, b, theirs.ID, board.InProgress).Status != board.InProgress {
		t.Fatal("another program's story was touched")
	}
	if s := wantStatus(t, b, hand.ID, board.InProgress); s.TakenBy != "" {
		t.Fatal("a hand-started story was touched")
	}
	wantStatus(t, b, review.ID, board.InReview)

	if n := len(readLog(t, b, theirs.ID)); n != theirLog {
		t.Fatalf("another program's story gained log entries: %d", n)
	}
	var changed []string
	for _, c := range got {
		if c.Workspace != "demo" || c.Kind != board.KindStory {
			t.Fatalf("change %+v", c)
		}
		changed = append(changed, c.ID)
	}
	slices.Sort(changed)
	if !slices.Equal(changed, []string{mine.ID, mine2.ID}) {
		t.Fatalf("announced %v", changed)
	}
}

func TestGiveBackWritesOneNamedReasonedStatusEntryEachWithConsecutiveIds(t *testing.T) {
	b := newWorkspace(t)
	a, c := marked(t, b, "A"), marked(t, b, "C")
	for _, s := range []board.Story{a, c} {
		if _, err := take(b, "prog-a", s.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.GiveBack("demo", "prog-a"); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range []board.Story{a, c} {
		l := readLog(t, b, s.ID)
		e := l[len(l)-1]
		if e.Kind != "status" || e.Actor != board.BackpackActor || e.From != board.InProgress || e.To != board.Backlog ||
			!strings.Contains(e.Reason, "prog-a has been gone for 15 minutes") {
			t.Fatalf("entry %+v", e)
		}
		ids = append(ids, e.ID)
	}
	if ids[0] == ids[1] {
		t.Fatalf("same id %v", ids)
	}
	// The counter moved past the block: the next entry is unique.
	n, err := b.AddLogEntry("demo", actor, a.ID, board.NewLogEntry{Kind: "note", Text: "after"})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, s := range []board.Story{a, c} {
		for _, e := range readLog(t, b, s.ID) {
			if seen[e.ID] {
				t.Fatalf("duplicate log id %s", e.ID)
			}
			seen[e.ID] = true
		}
	}
	if !seen[n.ID] || len(ids) != 2 {
		t.Fatal("the new entry is missing")
	}
	// Ids are consecutive.
	var x, y int
	if _, err := fmt.Sscanf(ids[0], "L-%d", &x); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Sscanf(ids[1], "L-%d", &y); err != nil {
		t.Fatal(err)
	}
	if d := x - y; d != 1 && d != -1 {
		t.Fatalf("ids %v are not consecutive", ids)
	}
}

func TestGiveBackWithNothingHeldWritesNothingAndIsNoError(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "Free")
	before := len(readLog(t, b, s.ID))
	var got []board.Change
	b.OnChange(func(c board.Change) { got = append(got, c) })
	ids, err := b.GiveBack("demo", "prog-a")
	if err != nil || len(ids) != 0 || len(got) != 0 {
		t.Fatalf("%v, %v, %v", ids, err, got)
	}
	if len(readLog(t, b, s.ID)) != before {
		t.Fatal("the log changed")
	}
	_, err = b.GiveBack("nowhere", "prog-a")
	wantKind(t, err, board.NotFound)
}

func TestAGivenBackStoryCanBeTakenAgainAndALateHolderCannotReviewIt(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "Work")
	if _, err := take(b, "prog-a", s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.GiveBack("demo", "prog-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := take(b, "prog-b", s.ID); err != nil {
		t.Fatal(err)
	}
	_, err := b.SetStatus("demo", "prog-a", s.ID, board.StatusChange{To: board.InReview})
	wantKind(t, err, board.Conflict)
	// The same program can take it again once it is free.
	if _, err := b.GiveBack("demo", "prog-b"); err != nil {
		t.Fatal(err)
	}
	if _, err := take(b, "prog-b", s.ID); err != nil {
		t.Fatal(err)
	}
	// A program that never left keeps its story.
	ids, err := b.GiveBack("demo", "prog-a")
	if err != nil || len(ids) != 0 || holder(t, b, s.ID) != "prog-b" {
		t.Fatalf("%v, %v", ids, err)
	}
}

func TestAGivenBackBlockedStoryGoesBackToo(t *testing.T) {
	b := newWorkspace(t)
	blocker := addStory(t, b, board.NewStory{Title: "Blocker"})
	s := marked(t, b, "Work")
	if _, err := take(b, "prog-a", s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AddDependency("demo", actor, s.ID, blocker.ID); err != nil {
		t.Fatal(err)
	}
	if ids, err := b.GiveBack("demo", "prog-a"); err != nil || len(ids) != 1 {
		t.Fatalf("%v, %v", ids, err)
	}
	wantStatus(t, b, s.ID, board.Backlog)
}

func TestHoldersListsEveryProgramHoldingAStoryAcrossWorkspaces(t *testing.T) {
	b := newWorkspace(t)
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "other", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	s := marked(t, b, "One")
	s2 := marked(t, b, "Two")
	if _, err := take(b, "prog-a", s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := take(b, "prog-a", s2.ID); err != nil {
		t.Fatal(err)
	}
	o, err := b.AddStory("other", actor, board.NewStory{Title: "O"})
	if err != nil {
		t.Fatal(err)
	}
	yesV := true
	b.UpdateStory("other", actor, o.ID, board.StoryPatch{AutoBuild: &yesV})
	if _, err := b.SetStatus("other", "prog-b", o.ID, board.StatusChange{To: board.InProgress, Take: true}); err != nil {
		t.Fatal(err)
	}
	hs, err := b.Holders()
	if err != nil {
		t.Fatal(err)
	}
	want := []board.Holder{{Workspace: "demo", Program: "prog-a"}, {Workspace: "other", Program: "prog-b"}}
	slices.SortFunc(hs, func(x, y board.Holder) int { return strings.Compare(x.Workspace, y.Workspace) })
	if !slices.Equal(hs, want) {
		t.Fatalf("holders %v, want %v", hs, want)
	}
}

func TestHoldersSkipsAWorkspaceThatIsJoinedOrBeingJoined(t *testing.T) {
	b, mark := joinedBoard(t)
	for _, ws := range []string{"demo", "demo-api", "demo-web"} {
		s, err := b.AddStory(ws, actor, board.NewStory{Title: "S"})
		if err != nil {
			t.Fatal(err)
		}
		yesV := true
		b.UpdateStory(ws, actor, s.ID, board.StoryPatch{AutoBuild: &yesV})
		if _, err := b.SetStatus(ws, "prog-"+ws, s.ID, board.StatusChange{To: board.InProgress, Take: true}); err != nil {
			t.Fatal(err)
		}
	}
	mark("demo-api", map[string]any{"joined_into": "demo-web"})
	mark("demo", map[string]any{"joining": "demo-web"})
	hs, err := b.Holders()
	if err != nil {
		t.Fatal(err)
	}
	if want := []board.Holder{{Workspace: "demo-web", Program: "prog-demo-web"}}; !slices.Equal(hs, want) {
		t.Fatalf("holders %v, want %v", hs, want)
	}
}
