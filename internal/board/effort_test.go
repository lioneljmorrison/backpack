package board_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

func TestEveryEffortOnTheScaleIsStored(t *testing.T) {
	b := newWorkspace(t)
	for _, n := range []int{1, 2, 3, 5, 8, 13} {
		s := addStory(t, b, board.NewStory{Title: "X", Effort: n})
		got, err := b.Story("demo", s.ID)
		if err != nil || s.Effort != n || got.Effort != n {
			t.Fatalf("effort %d: added %d, read %d, %v", n, s.Effort, got.Effort, err)
		}
	}
}

func TestAnEffortOffTheScaleIsRefusedNamingTheField(t *testing.T) {
	b := newWorkspace(t)
	s := addStory(t, b, board.NewStory{Title: "Kept", Effort: 3})
	for _, n := range []int{-1, 4, 6, 14, 21} {
		_, addErr := b.AddStory("demo", actor, board.NewStory{Title: "X", Effort: n})
		_, updateErr := b.UpdateStory("demo", actor, s.ID, board.StoryPatch{Effort: &n})
		for _, err := range []error{addErr, updateErr} {
			var be *board.Error
			if !errors.As(err, &be) || be.Kind != board.Invalid || !strings.Contains(be.Msg, "effort") {
				t.Fatalf("effort %d: %v", n, err)
			}
		}
	}
	ss, err := b.Stories("demo")
	if err != nil || len(ss) != 1 || ss[0].Effort != 3 {
		t.Fatalf("a refusal wrote something: %+v, %v", ss, err)
	}
}

func TestAStoryEffortCanBeSetChangedAndCleared(t *testing.T) {
	b := newWorkspace(t)
	s := addStory(t, b, board.NewStory{Title: "Export"})
	for _, c := range []struct {
		to      int
		changed []string
	}{
		{0, []string{}},
		{5, []string{"effort"}},
		{5, []string{}},
		{13, []string{"effort"}},
		{0, []string{"effort"}},
	} {
		u, err := b.UpdateStoryDetail("demo", actor, s.ID, board.StoryPatch{Effort: &c.to})
		if err != nil || u.Story.Effort != c.to || !slices.Equal(u.Changed, c.changed) {
			t.Fatalf("to %d: effort %d, changed %v, %v", c.to, u.Story.Effort, u.Changed, err)
		}
	}
}

func TestEffortNeitherMarksDependentsNorFollowsAPlanChange(t *testing.T) {
	b := newWorkspace(t)
	up := addStory(t, b, board.NewStory{Title: "Store"})
	down := addStory(t, b, board.NewStory{Title: "Page"})
	if _, err := b.AddDependency("demo", actor, down.ID, up.ID); err != nil {
		t.Fatal(err)
	}
	eight := 8
	u, err := b.UpdateStoryDetail("demo", actor, up.ID, board.StoryPatch{Effort: &eight})
	if err != nil || len(u.Marked) != 0 {
		t.Fatalf("effort marked %v, %v", u.Marked, err)
	}
	plan := "another way"
	u, err = b.UpdateStoryDetail("demo", actor, up.ID, board.StoryPatch{Plan: &plan})
	if err != nil || u.Story.Effort != 8 || !slices.Equal(u.Marked, []string{down.ID}) {
		t.Fatalf("plan change: effort %d, marked %v, %v", u.Story.Effort, u.Marked, err)
	}
}
