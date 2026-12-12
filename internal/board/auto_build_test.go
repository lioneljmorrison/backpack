package board_test

import (
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

func yes(b bool) *bool { return &b }

func TestANewStoryAndAStraightInBugAreNotMarkedForAutomaticBuilding(t *testing.T) {
	b := straightBoard(t)
	bug := addStory(t, b, straightBug())
	for _, id := range []string{"S-1", bug.ID} {
		got, err := b.Story("demo", id)
		if err != nil || got.AutoBuild {
			t.Fatalf("%s: marked for automatic building, or %v", id, err)
		}
	}
}

func TestAStoryCanBeMarkedForAutomaticBuildingAndTheMarkCleared(t *testing.T) {
	b := newWorkspace(t)
	s := addStory(t, b, board.NewStory{Title: "Export"})
	got, err := b.UpdateStory("demo", actor, s.ID, board.StoryPatch{AutoBuild: yes(true)})
	if err != nil || !got.AutoBuild {
		t.Fatalf("marked: %+v, %v", got, err)
	}
	// Left out, the mark stays.
	got, err = b.UpdateStory("demo", actor, s.ID, board.StoryPatch{Title: ptr("Export it")})
	if err != nil || !got.AutoBuild {
		t.Fatalf("untouched: %+v, %v", got, err)
	}
	got, err = b.UpdateStory("demo", actor, s.ID, board.StoryPatch{AutoBuild: yes(false)})
	if err != nil || got.AutoBuild {
		t.Fatalf("cleared: %+v, %v", got, err)
	}
}
