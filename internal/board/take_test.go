package board_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// marked adds a story a program may take.
func marked(t *testing.T, b *board.Board, title string) board.Story {
	t.Helper()
	s := addStory(t, b, board.NewStory{Title: title})
	if _, err := b.UpdateStory("demo", actor, s.ID, board.StoryPatch{AutoBuild: yes(true)}); err != nil {
		t.Fatal(err)
	}
	return s
}

func take(b *board.Board, who, id string) (board.Story, error) {
	return b.SetStatus("demo", who, id, board.StatusChange{To: board.InProgress, Take: true})
}

func statusEntries(t *testing.T, b *board.Board, id string) int {
	t.Helper()
	n := 0
	for _, e := range readLog(t, b, id) {
		if e.Kind == "status" {
			n++
		}
	}
	return n
}

func holder(t *testing.T, b *board.Board, id string) string {
	t.Helper()
	s, err := b.Story("demo", id)
	if err != nil {
		t.Fatal(err)
	}
	return s.TakenBy
}

func TestTenProgramsRaceForAStoryAndOneTakesIt(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "Race")
	var wg sync.WaitGroup
	errs := make([]error, 10)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = take(b, fmt.Sprintf("prog-%d", i), s.ID)
		}()
	}
	wg.Wait()
	winner := ""
	for i, err := range errs {
		if err == nil {
			if winner != "" {
				t.Fatalf("two won: %s and prog-%d", winner, i)
			}
			winner = fmt.Sprintf("prog-%d", i)
			continue
		}
		wantKind(t, err, board.Conflict)
	}
	if winner == "" {
		t.Fatal("nobody won")
	}
	if got := holder(t, b, s.ID); got != winner {
		t.Fatalf("held by %q, want %q", got, winner)
	}
	if n := statusEntries(t, b, s.ID); n != 1 {
		t.Fatalf("%d status entries, want 1", n)
	}
}

func TestAStoryIsTakenOnlyWhenItIsMarkedAndWaitingInTheBacklog(t *testing.T) {
	b := newWorkspace(t)
	plain := addStory(t, b, board.NewStory{Title: "Plain"})
	_, err := take(b, "prog", plain.ID)
	wantKind(t, err, board.Conflict)

	blocker := addStory(t, b, board.NewStory{Title: "Blocker"})
	blocked := marked(t, b, "Blocked")
	if _, err := b.AddDependency("demo", actor, blocked.ID, blocker.ID); err != nil {
		t.Fatal(err)
	}
	_, err = take(b, "prog", blocked.ID)
	wantKind(t, err, board.Conflict)

	proposed, err := b.AddStory("demo", actor, board.NewStory{Title: "Proposed", Proposed: true, Reasoning: "why"})
	if err != nil {
		t.Fatal(err)
	}
	b.UpdateStory("demo", actor, proposed.ID, board.StoryPatch{AutoBuild: yes(true)})
	_, err = take(b, "prog", proposed.ID)
	wantKind(t, err, board.Conflict)

	held := marked(t, b, "Held")
	setStatus(t, b, held.ID, board.StatusChange{To: board.OnHold, Reason: "later"})
	_, err = take(b, "prog", held.ID)
	wantKind(t, err, board.Conflict)

	ok := marked(t, b, "Free")
	got, err := take(b, "prog", ok.ID)
	if err != nil || got.Status != board.InProgress || got.TakenBy != "prog" {
		t.Fatalf("take: %+v, %v", got, err)
	}
	_, err = take(b, "other", ok.ID)
	wantKind(t, err, board.Conflict)
	if holder(t, b, ok.ID) != "prog" {
		t.Fatal("the holder changed")
	}
}

func TestTakingIsOnlyAskedWhenStartingAndNeverWithAWorkaround(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "Work")
	for _, c := range []board.StatusChange{
		{To: board.OnHold, Reason: "x", Take: true},
		{To: board.InProgress, Take: true, Workaround: "go on"},
	} {
		_, err := b.SetStatus("demo", "prog", s.ID, c)
		wantKind(t, err, board.Invalid)
	}
}

func TestAnOrdinaryStartRecordsNoHolder(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "Work")
	setStatus(t, b, s.ID, board.StatusChange{To: board.InProgress})
	if h := holder(t, b, s.ID); h != "" {
		t.Fatalf("held by %q", h)
	}
}

func TestEveryMoveOutOfInProgressClearsTheHolder(t *testing.T) {
	for _, to := range []board.StatusChange{
		{To: board.InReview},
		{To: board.Backlog},
		{To: board.OnHold, Reason: "wait"},
		{To: board.Closed, Reason: "no"},
	} {
		t.Run(to.To, func(t *testing.T) {
			b := newWorkspace(t)
			s := marked(t, b, "Work")
			if _, err := take(b, "prog", s.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := b.SetStatus("demo", "prog", s.ID, to); err != nil {
				t.Fatal(err)
			}
			if h := holder(t, b, s.ID); h != "" {
				t.Fatalf("held by %q after %s", h, to.To)
			}
		})
	}
}

func TestOnlyTheHolderTakesAStoryBackAndKeepsTheMark(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "Work")
	if _, err := take(b, "prog", s.ID); err != nil {
		t.Fatal(err)
	}
	got, err := b.SetStatus("demo", "prog", s.ID, board.StatusChange{To: board.Backlog})
	if err != nil || !got.AutoBuild || got.TakenBy != "" {
		t.Fatalf("own take-back: %+v, %v", got, err)
	}
	if _, err := take(b, "prog", s.ID); err != nil {
		t.Fatal(err)
	}
	got, err = b.SetStatus("demo", "person", s.ID, board.StatusChange{To: board.Backlog})
	if err != nil || got.AutoBuild || got.TakenBy != "" {
		t.Fatalf("someone else's take-back: %+v, %v", got, err)
	}
	// An ordinary story sent back keeps nothing to clear.
	plain := marked(t, b, "Started by hand")
	setStatus(t, b, plain.ID, board.StatusChange{To: board.InProgress})
	got = setStatus(t, b, plain.ID, board.StatusChange{To: board.Backlog})
	if !got.AutoBuild {
		t.Fatal("a hand-started story lost its mark")
	}
}

func TestOnlyTheHolderSendsATakenStoryToReview(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "Work")
	if _, err := take(b, "prog", s.ID); err != nil {
		t.Fatal(err)
	}
	_, err := b.SetStatus("demo", "other", s.ID, board.StatusChange{To: board.InReview})
	wantKind(t, err, board.Conflict)
	wantStatus(t, b, s.ID, board.InProgress)
	// A story started by hand is reviewed by anyone, as ever.
	h := marked(t, b, "By hand")
	setStatus(t, b, h.ID, board.StatusChange{To: board.InProgress})
	if _, err := b.SetStatus("demo", "other", h.ID, board.StatusChange{To: board.InReview}); err != nil {
		t.Fatal(err)
	}
}

func TestAnyoneCanHoldOrCloseATakenStory(t *testing.T) {
	for _, c := range []board.StatusChange{{To: board.OnHold, Reason: "wait"}, {To: board.Closed, Reason: "no"}} {
		b := newWorkspace(t)
		s := marked(t, b, "Work")
		if _, err := take(b, "prog", s.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := b.SetStatus("demo", "person", s.ID, c); err != nil {
			t.Fatalf("%s: %v", c.To, err)
		}
	}
}

func TestWhereAreWeSaysWhoTookAStoryInProgress(t *testing.T) {
	b := newWorkspace(t)
	s := marked(t, b, "Work")
	if _, err := take(b, "prog", s.ID); err != nil {
		t.Fatal(err)
	}
	w, err := b.Where("demo")
	if err != nil {
		t.Fatal(err)
	}
	const want = "In progress:\n  S-1 Work — planning; taken by prog\n"
	if got := w.Text(); got != want {
		t.Fatalf("text:\n%s\nwant:\n%s", got, want)
	}
}
