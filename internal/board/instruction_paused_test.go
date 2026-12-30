package board_test

import (
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

func must[T any](t *testing.T) func(v T, err error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// wantStoryPaused checks whether the story's view says a pause was last asked.
func wantStoryPaused(t *testing.T, b *board.Board, id string, want bool) {
	t.Helper()
	v, err := b.InstructionView("demo", id)
	if err != nil {
		t.Fatal(err)
	}
	if v.Paused != want {
		t.Fatalf("paused = %v, want %v; view %+v", v.Paused, want, v)
	}
}

// answer posts an instruction and has the holder answer it.
func answer(t *testing.T, b *board.Board, id, kind string, done bool) {
	t.Helper()
	i := must[*board.Instruction](t)(b.Instruct("demo", actor, id, board.NewInstruction{Kind: kind, Text: "wrap up"}))
	a := board.Ack{ID: i.ID, Done: done}
	if !done {
		a.Reason = "not now"
	}
	if err := b.AckInstruction("demo", "prog", id, a); err != nil {
		t.Fatal(err)
	}
}

// A story is paused from the moment a pause is asked until a resume is, and
// stays so once the program takes it, whatever else it is told meanwhile.
func TestAStoryKeepsWhetherAPauseWasLastAsked(t *testing.T) {
	b := newWorkspace(t)
	id := heldStory(t, b, "prog").ID
	wantStoryPaused(t, b, id, false)
	instruct(t, b, id, board.NewInstruction{Kind: board.Pause})
	wantStoryPaused(t, b, id, true)
	answer(t, b, id, board.Pause, true)
	wantStoryPaused(t, b, id, true)
	answer(t, b, id, board.Nudge, true)
	wantStoryPaused(t, b, id, true)
	instruct(t, b, id, board.NewInstruction{Kind: board.Resume})
	wantStoryPaused(t, b, id, false)
	answer(t, b, id, board.Resume, true)
	answer(t, b, id, board.Nudge, true)
	wantStoryPaused(t, b, id, false)
}

// A refusal leaves the story as it was before the asking.
func TestARefusedPauseOrResumeIsPutBack(t *testing.T) {
	b := newWorkspace(t)
	id := heldStory(t, b, "prog").ID
	answer(t, b, id, board.Pause, false)
	wantStoryPaused(t, b, id, false)
	answer(t, b, id, board.Pause, true)
	answer(t, b, id, board.Resume, false)
	wantStoryPaused(t, b, id, true)
	// A pause replaced by a resume the program then refuses was never taken.
	answer(t, b, id, board.Resume, true)
	instruct(t, b, id, board.NewInstruction{Kind: board.Pause})
	answer(t, b, id, board.Resume, false)
	wantStoryPaused(t, b, id, false)
}

// Leaving in progress forgets the pause: the story runs afresh when it is
// taken again, whether it went by a move, a question or a give-back.
func TestLeavingInProgressForgetsThePause(t *testing.T) {
	for _, tc := range []struct {
		name  string
		leave func(t *testing.T, b *board.Board, id string)
	}{
		{"taken back", func(t *testing.T, b *board.Board, id string) {
			must[board.Story](t)(b.SetStatus("demo", actor, id, board.StatusChange{To: board.Backlog}))
		}},
		{"a question", func(t *testing.T, b *board.Board, id string) {
			must[board.Story](t)(b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Which one?", Options: []string{"a", "b"}}))
			must[board.Story](t)(b.AnswerQuestion("demo", actor, id, board.Answer{Text: "a", Via: "on the page"}))
		}},
		{"given back", func(t *testing.T, b *board.Board, id string) {
			if _, err := b.GiveBack("demo", "prog"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newWorkspace(t)
			id := heldStory(t, b, "prog").ID
			answer(t, b, id, board.Pause, true)
			tc.leave(t, b, id)
			mark := true
			must[board.Story](t)(b.UpdateStory("demo", actor, id, board.StoryPatch{AutoBuild: &mark}))
			if _, err := take(b, "prog", id); err != nil {
				t.Fatal(err)
			}
			wantStoryPaused(t, b, id, false)
		})
	}
}
