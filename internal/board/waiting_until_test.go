package board_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The waits, programs and times here are invented.

const retryAt = "2027-01-05T14:05:00Z"

func waitFor(t *testing.T, b *board.Board, actor, id, on, until string) board.Story {
	t.Helper()
	p := board.StoryPatch{Activity: ptr("waiting"), WaitingOn: ptr(on)}
	if until != "" {
		p.WaitingUntil = ptr(until)
	}
	s, err := b.UpdateStory("demo", actor, id, p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAWaitCarriesWhenItEnds(t *testing.T) {
	b := newWorkspace(t)
	addStory(t, b, board.NewStory{Title: "A"})
	walk(t, b, "S-1", "in_progress")

	r, err := b.UpdateStoryDetail("demo", actor, "S-1", board.StoryPatch{
		Activity: ptr("waiting"), WaitingOn: ptr("another story"), WaitingUntil: ptr("2027-01-05T16:05:00+02:00")})
	if err != nil {
		t.Fatal(err)
	}
	if r.Story.WaitingUntil != retryAt || !slices.Contains(r.Changed, "waiting_until") {
		t.Fatalf("until %q, changed %v", r.Story.WaitingUntil, r.Changed)
	}
	// The same words again keep the time, and so does an edit of something else.
	s := waitFor(t, b, actor, "S-1", "another story", "")
	if s.WaitingUntil != retryAt {
		t.Fatalf("the same wait lost its time: %+v", s)
	}
	if s, err = b.UpdateStory("demo", actor, "S-1", board.StoryPatch{Title: ptr("B")}); err != nil || s.WaitingUntil != retryAt {
		t.Fatalf("an edit: %v %+v", err, s)
	}
	// A time alone moves the end of the same wait.
	if s, err = b.UpdateStory("demo", actor, "S-1", board.StoryPatch{WaitingUntil: ptr("2027-01-05T15:00:00Z")}); err != nil ||
		s.WaitingUntil != "2027-01-05T15:00:00Z" || s.WaitingOn != "another story" {
		t.Fatalf("a new time: %v %+v", err, s)
	}
	// Another wait with no time has none.
	if s = waitFor(t, b, actor, "S-1", "the next model", ""); s.WaitingUntil != "" {
		t.Fatalf("another wait kept the time: %+v", s)
	}
	waitFor(t, b, actor, "S-1", "the next model", retryAt)
	if s, err = b.UpdateStory("demo", actor, "S-1", board.StoryPatch{Activity: ptr("building")}); err != nil || s.WaitingUntil != "" {
		t.Fatalf("building: %v %+v", err, s)
	}
}

func TestAWaitsTimeIsRefusedWholeWhenItCannotBeRead(t *testing.T) {
	b := newWorkspace(t)
	addStory(t, b, board.NewStory{Title: "A"})
	walk(t, b, "S-1", "in_progress")
	for _, bad := range []string{"", "soon", "2027-01-05 14:05", "14:05"} {
		_, err := b.UpdateStory("demo", actor, "S-1", board.StoryPatch{
			Title: ptr("Changed"), Activity: ptr("waiting"), WaitingOn: ptr("x"), WaitingUntil: ptr(bad)})
		wantKind(t, err, board.Invalid)
		if !strings.Contains(err.Error(), "waiting_until") {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	// And only while the story waits.
	_, err := b.UpdateStory("demo", actor, "S-1", board.StoryPatch{Title: ptr("Changed"), WaitingUntil: ptr(retryAt)})
	wantKind(t, err, board.Invalid)
	s, err := b.Story("demo", "S-1")
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "A" || s.Activity != "planning" || s.WaitingOn != "" || s.WaitingUntil != "" {
		t.Fatalf("something was written: %+v", s)
	}
}

func TestLeavingAWaitForgetsItsTime(t *testing.T) {
	for name, leave := range map[string]func(t *testing.T, b *board.Board, id string){
		"a move": func(t *testing.T, b *board.Board, id string) {
			if _, err := b.SetStatus("demo", "prog-a", id, board.StatusChange{To: board.InReview}); err != nil {
				t.Fatal(err)
			}
		},
		"a question": func(t *testing.T, b *board.Board, id string) { ask(t, b, "prog-a", id, pick) },
		"giving back": func(t *testing.T, b *board.Board, _ string) {
			if _, err := b.GiveBack("demo", "prog-a"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newWorkspace(t)
			s := marked(t, b, "Taken")
			if _, err := take(b, "prog-a", s.ID); err != nil {
				t.Fatal(err)
			}
			waitFor(t, b, "prog-a", s.ID, "a review", retryAt)
			leave(t, b, s.ID)
			got, err := b.Story("demo", s.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.WaitingOn != "" || got.WaitingUntil != "" {
				t.Fatalf("the wait stayed: %+v", got)
			}
		})
	}
}

func TestWhereAreWeSaysWhenAWaitEnds(t *testing.T) {
	b := whereBoard(t)
	waitFor(t, b, actor, "S-2", "the next model", retryAt)
	w, err := b.Where("demo")
	if err != nil {
		t.Fatal(err)
	}
	if text := w.Text(); !strings.Contains(text, "waiting on the next model until "+retryAt) {
		t.Fatalf("it says:\n%s", text)
	}
}
