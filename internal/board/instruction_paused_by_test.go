package board_test

import (
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// wantPausedBy checks who the story's view says asked for the pause.
func wantPausedBy(t *testing.T, b *board.Board, id, want string) {
	t.Helper()
	v := must[board.InstructionView](t)(b.InstructionView("demo", id))
	if v.PausedBy != want || v.Paused != (want != "") {
		t.Fatalf("paused by %q (paused %v), want %q; view %+v", v.PausedBy, v.Paused, want, v)
	}
}

// The story keeps who asked for a pause, not the program that took it, and
// forgets them once a resume is asked.
func TestAPausedStoryKeepsWhoAsked(t *testing.T) {
	b := newWorkspace(t)
	id := heldStory(t, b, "prog").ID
	wantPausedBy(t, b, id, "")
	instruct(t, b, id, board.NewInstruction{Kind: board.Pause})
	wantPausedBy(t, b, id, actor)
	answer(t, b, id, board.Nudge, true)
	wantPausedBy(t, b, id, actor)
	// The pause is still open: the program takes it now.
	v := must[board.InstructionView](t)(b.InstructionView("demo", id))
	if err := b.AckInstruction("demo", "prog", id, board.Ack{ID: v.Open[0].ID, Done: true}); err != nil {
		t.Fatal(err)
	}
	wantPausedBy(t, b, id, actor)
	// Another person's refused resume changes nobody.
	i := must[*board.Instruction](t)(b.Instruct("demo", "sam", id, board.NewInstruction{Kind: board.Resume}))
	wantPausedBy(t, b, id, "")
	if err := b.AckInstruction("demo", "prog", id, board.Ack{ID: i.ID, Reason: "not now"}); err != nil {
		t.Fatal(err)
	}
	wantPausedBy(t, b, id, actor)
}

// A resume asked only of a paused story changes nothing otherwise, and says
// why in words for the person who pressed it.
func TestAResumeOfAStoryNotPausedChangesNothing(t *testing.T) {
	resume := board.NewInstruction{Kind: board.Resume, OnlyIfPaused: true}
	refused := func(t *testing.T, b *board.Board, id, why string) {
		t.Helper()
		log := len(must[[]board.LogEntry](t)(b.Log("demo", id)))
		open := len(must[board.InstructionView](t)(b.InstructionView("demo", id)).Open)
		_, err := b.Instruct("demo", actor, id, resume)
		if err == nil || !strings.HasPrefix(err.Error(), "Nothing was resumed: ") || !strings.Contains(err.Error(), why) {
			t.Fatalf("got %v, want a refusal saying %q", err, why)
		}
		if n := len(must[[]board.LogEntry](t)(b.Log("demo", id))); n != log {
			t.Fatalf("the refusal wrote to the log: %d entries, were %d", n, log)
		}
		if n := len(must[board.InstructionView](t)(b.InstructionView("demo", id)).Open); n != open {
			t.Fatalf("the refusal left %d open instructions, were %d", n, open)
		}
	}
	b := newWorkspace(t)
	id := heldStory(t, b, "prog").ID
	refused(t, b, id, "is not paused")
	// Asked and not yet taken: once, and the second press changes nothing.
	instruct(t, b, id, board.NewInstruction{Kind: board.Pause})
	instruct(t, b, id, resume)
	refused(t, b, id, "is not paused")
	// Taken, then resumed: the same.
	answer(t, b, id, board.Pause, true)
	instruct(t, b, id, resume)
	refused(t, b, id, "is not paused")
	// A resume the program refused leaves it paused, so it can be asked again.
	answer(t, b, id, board.Pause, true)
	answer(t, b, id, board.Resume, false)
	instruct(t, b, id, resume)
	// Left the engine.
	must[board.Story](t)(b.SetStatus("demo", actor, id, board.StatusChange{To: board.Backlog}))
	refused(t, b, id, "no longer in progress")
}
