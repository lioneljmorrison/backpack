package board_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

func TestExistingReviewUsesTheActorOfTheLatestMoveIntoReview(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	s := addStory(t, b, board.NewStory{Title: "Already in review"})
	walk(t, b, s.ID, board.InProgress, board.InReview, board.InProgress)
	if _, err := b.SetStatus("demo", "prog", s.ID, board.StatusChange{To: board.InReview}); err != nil {
		t.Fatal(err)
	}
	g := db.SelectGraph(prefix + "ws:demo")
	// The previous version only recorded rank moves in moved_by.
	exec(t, g, "MATCH (s:Story) SET s.moved_by = 'rank-editor'")
	exec(t, g, "MATCH (s:SchemaVersion) SET s.v = 11")
	b, err = board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	got, err := b.Jobs("demo", "prog")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	// The feed gained its instructions list with S-114 and its chat list with
	// S-156: both are always there, empty when nothing is waiting.
	if string(data) != `{"build":[],"taken":[],"review":[{"story":"S-1"}],"instructions":[],"chat":[],"refresh_models":[],"source_limits":[],"add_sources":[],"models_off":[],"models_on":[],"models_off_jobs":[]}` {
		t.Fatalf("jobs after upgrade: %s", data)
	}
}

func TestReviewMigrationKeepsMoveMetadataWithoutAReviewStatusLog(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	g := db.SelectGraph(prefix + "ws:demo")
	exec(t, g, `CREATE
		(:Story {id: 'S-1', status: 'in_review', moved_by: 'rank-editor', moved_at: '2026-01-02T00:00:00Z'})
			-[:LOGGED]->(:LogEntry {id: 'L-1', kind: 'status', to: 'in_progress'}),
		(:Story {id: 'S-2', status: 'in_review', moved_by: 'rank-editor', moved_at: '2026-01-02T00:00:00Z'})
			-[:LOGGED]->(:LogEntry {id: 'L-2', kind: 'status', to: 'in_review', actor: 'prog', at: '2026-01-01T00:00:00Z'})`)
	exec(t, g, "MATCH (s:SchemaVersion) SET s.v = 11")
	b, err = board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		id, movedBy, movedAt string
	}{
		{"S-1", "rank-editor", "2026-01-02T00:00:00Z"},
		{"S-2", "prog", "2026-01-01T00:00:00Z"},
	} {
		got, err := b.Story("demo", want.id)
		if err != nil {
			t.Fatal(err)
		}
		if got.MovedBy != want.movedBy || got.MovedAt != want.movedAt {
			t.Errorf("%s after upgrade: moved_by=%q, moved_at=%q, want %q and %q", want.id, got.MovedBy, got.MovedAt, want.movedBy, want.movedAt)
		}
	}
}

// wantJobs checks the build jobs waiting for program, in order, and the
// stories it holds.
func wantJobs(t *testing.T, b *board.Board, program string, build, taken []string) {
	t.Helper()
	got, err := b.Jobs("demo", program)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, j := range got.Build {
		ids = append(ids, j.Story)
	}
	if !slices.Equal(ids, build) || !slices.Equal(got.Taken, taken) {
		t.Fatalf("jobs build %v taken %v, want build %v taken %v", ids, got.Taken, build, taken)
	}
}

func mark(t *testing.T, b *board.Board, id string) {
	t.Helper()
	if _, err := b.UpdateStory("demo", actor, id, board.StoryPatch{AutoBuild: yes(true)}); err != nil {
		t.Fatal(err)
	}
}

func TestAnEmptyBoardHasNoJobs(t *testing.T) {
	b := newWorkspace(t)
	got, err := b.Jobs("demo", "prog")
	if err != nil || got.Build == nil || got.Taken == nil || len(got.Build)+len(got.Taken) != 0 {
		t.Fatalf("jobs %+v, %v", got, err)
	}
	_, err = b.Jobs("nowhere", "prog")
	wantKind(t, err, board.NotFound)
}

func TestAMarkedProposalIsAJobOnceApproved(t *testing.T) {
	b := newWorkspace(t)
	s := propose(t, b, board.NewStory{Title: "P"})
	mark(t, b, s.ID)
	wantJobs(t, b, "prog", nil, nil)
	setStatus(t, b, s.ID, board.StatusChange{To: board.Backlog})
	wantJobs(t, b, "prog", []string{s.ID}, nil)
}

func TestAStoryAddedStraightToTheBacklogIsAJobOnceMarked(t *testing.T) {
	b := straightBoard(t)
	bug := addStory(t, b, straightBug())
	wantJobs(t, b, "prog", nil, nil)
	mark(t, b, bug.ID)
	wantJobs(t, b, "prog", []string{bug.ID}, nil)
}

func TestAnUnmarkedStoryIsNotAJob(t *testing.T) {
	b := newWorkspace(t)
	addStory(t, b, board.NewStory{Title: "plain"})
	wantJobs(t, b, "prog", nil, nil)
}

func TestAStoryIsAJobWhenItsDependencyIsMergedOrReleased(t *testing.T) {
	for _, release := range []bool{false, true} {
		b := newWorkspace(t)
		addStory(t, b, board.NewStory{Title: "A"})
		addStory(t, b, board.NewStory{Title: "B"})
		depend(t, b, "S-2", "S-1")
		mark(t, b, "S-2")
		wantJobs(t, b, "prog", nil, nil)
		walk(t, b, "S-1", board.InProgress, board.InReview, board.Merged)
		wantJobs(t, b, "prog", []string{"S-2"}, nil)
		if release {
			if _, err := b.CutRelease("demo", actor, v1); err != nil {
				t.Fatal(err)
			}
			wantJobs(t, b, "prog", []string{"S-2"}, nil)
		}
	}
}

func TestAStoryIsAJobWhenItsDependencyIsRemoved(t *testing.T) {
	b := newWorkspace(t)
	addStory(t, b, board.NewStory{Title: "A"})
	addStory(t, b, board.NewStory{Title: "B"})
	depend(t, b, "S-2", "S-1")
	mark(t, b, "S-2")
	wantJobs(t, b, "prog", nil, nil)
	if err := b.RemoveDependency("demo", actor, "S-2", "S-1"); err != nil {
		t.Fatal(err)
	}
	wantJobs(t, b, "prog", []string{"S-2"}, nil)
}

func TestAStoryResumedFromHoldIsAJob(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "H")
	setStatus(t, b, s.ID, board.StatusChange{To: board.OnHold, Reason: "wait"})
	wantJobs(t, b, "prog", nil, nil)
	setStatus(t, b, s.ID, board.StatusChange{To: board.Backlog})
	wantJobs(t, b, "prog", []string{s.ID}, nil)
}

func TestAStoryItsHolderSendsBackIsAJobAgain(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "M")
	if _, err := take(b, "prog", s.ID); err != nil {
		t.Fatal(err)
	}
	wantJobs(t, b, "prog", nil, []string{s.ID})
	if _, err := b.SetStatus("demo", "prog", s.ID, board.StatusChange{To: board.Backlog}); err != nil {
		t.Fatal(err)
	}
	wantJobs(t, b, "prog", []string{s.ID}, nil)
}

func TestATakenStoryIsListedOnlyForItsHolder(t *testing.T) {
	b := newWorkspace(t)
	one, two := marked(t, b, "one"), marked(t, b, "two")
	if _, err := take(b, "prog", one.ID); err != nil {
		t.Fatal(err)
	}
	wantJobs(t, b, "prog", []string{two.ID}, []string{one.ID})
	wantJobs(t, b, "other", []string{two.ID}, nil)
	// Sent to review, it is no longer held.
	if _, err := b.SetStatus("demo", "prog", one.ID, board.StatusChange{To: board.InReview}); err != nil {
		t.Fatal(err)
	}
	wantJobs(t, b, "prog", []string{two.ID}, nil)
}

// The job feed carries the instructions of the stories the program holds,
// in post order, and only of those: another program's feed does not show
// them, and a story sent back stops listing them.
func TestTheFeedCarriesTheInstructionsOfHeldStories(t *testing.T) {
	b := newWorkspace(t)
	one, two := marked(t, b, "one"), marked(t, b, "two")
	if _, err := take(b, "prog", one.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := take(b, "prog", two.ID); err != nil {
		t.Fatal(err)
	}
	instruct(t, b, one.ID, board.NewInstruction{Kind: "nudge", Text: "first"})
	instruct(t, b, one.ID, board.NewInstruction{Kind: "nudge", Text: "second"})
	instruct(t, b, two.ID, board.NewInstruction{Kind: "pause"})

	got, err := b.Jobs("demo", "prog")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Instructions) != 3 ||
		got.Instructions[0].Story != one.ID || got.Instructions[0].Text != "first" ||
		got.Instructions[1].Story != one.ID || got.Instructions[1].Text != "second" ||
		got.Instructions[2].Story != two.ID || got.Instructions[2].Kind != "pause" {
		t.Fatalf("instructions = %+v", got.Instructions)
	}
	other, err := b.Jobs("demo", "other")
	if err != nil {
		t.Fatal(err)
	}
	if len(other.Instructions) != 0 {
		t.Fatalf("other's instructions = %+v, want none", other.Instructions)
	}
	// Sent back to the backlog, the story's instructions leave the feed.
	if _, err := b.SetStatus("demo", "prog", one.ID, board.StatusChange{To: board.Backlog}); err != nil {
		t.Fatal(err)
	}
	got, err = b.Jobs("demo", "prog")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Instructions) != 1 || got.Instructions[0].Story != two.ID {
		t.Fatalf("instructions = %+v, want only %s's", got.Instructions, two.ID)
	}
}

// The instructions list is always there, empty when the program holds a
// story with no instructions.
func TestTheInstructionListIsAlwaysPresent(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "plain")
	if _, err := take(b, "prog", s.ID); err != nil {
		t.Fatal(err)
	}
	got, err := b.Jobs("demo", "prog")
	if err != nil {
		t.Fatal(err)
	}
	if got.Instructions == nil {
		t.Fatal("instructions is missing from the feed")
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"instructions":[]`) {
		t.Fatalf("jobs = %s", data)
	}
}

func TestJobsComeInDeliveryOrderCurrentPhaseFirstAndNameTheirRepo(t *testing.T) {
	b := twoPhases(t)
	for _, n := range []board.NewStory{
		{Title: "outside"},          // S-1
		{Title: "inside", Phase: 1}, // S-2
		{Title: "outside 2"},        // S-3
		{Title: "inside 2", Phase: 1},
	} {
		mark(t, b, addStory(t, b, n).ID)
	}
	wantJobs(t, b, "prog", []string{"S-2", "S-4", "S-1", "S-3"}, nil)
	got, _ := b.Jobs("demo", "prog")
	if got.Build[0].Repo == "" {
		t.Fatalf("no repo on %+v", got.Build[0])
	}
}

// Where lists what is queued to be built, by the rule the job list takes it
// by, then the marked stories still blocked. It is for the floor alone, so
// the API's answer does not carry it.
func TestWhereQueuesTheMarkedStoriesInTheOrderTheyAreTaken(t *testing.T) {
	b := twoPhases(t)
	for _, n := range []board.NewStory{
		{Title: "outside"},          // S-1
		{Title: "inside", Phase: 1}, // S-2
		{Title: "blocked"},          // S-3
		{Title: "unmarked"},         // S-4
		{Title: "taken"},            // S-5
		{Title: "inside 2", Phase: 1},
	} {
		if s := addStory(t, b, n); s.ID != "S-4" {
			mark(t, b, s.ID)
		}
	}
	depend(t, b, "S-3", "S-1")
	if _, err := take(b, "prog", "S-5"); err != nil {
		t.Fatal(err)
	}
	w, err := b.Where("demo")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range w.Queued {
		got = append(got, s.ID)
	}
	if want := []string{"S-2", "S-6", "S-1", "S-3"}; !slices.Equal(got, want) {
		t.Fatalf("queued = %v, want %v", got, want)
	}
	wantJobs(t, b, "prog", []string{"S-2", "S-6", "S-1"}, []string{"S-5"})
	data, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(data)), `"queued"`) {
		t.Fatalf("the answer carries the queue: %s", data)
	}
}
