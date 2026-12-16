package board_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// heldStory adds a story and has who take it, so it is in progress and held.
func heldStory(t *testing.T, b *board.Board, who string) board.Story {
	t.Helper()
	st, err := take(b, who, marked(t, b, "Held").ID)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func instruct(t *testing.T, b *board.Board, id string, n board.NewInstruction) {
	t.Helper()
	if _, err := b.Instruct("demo", actor, id, n); err != nil {
		t.Fatal(err)
	}
}

func lastLog(t *testing.T, b *board.Board, id string) board.LogEntry {
	t.Helper()
	l := readLog(t, b, id)
	if len(l) == 0 {
		t.Fatal("the story has no log")
	}
	return l[len(l)-1]
}

func wantOpen(t *testing.T, b *board.Board, id string, kinds ...string) {
	t.Helper()
	v, err := b.InstructionView("demo", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Open) != len(kinds) {
		t.Fatalf("open = %+v, want %v", v.Open, kinds)
	}
	for i, want := range kinds {
		if v.Open[i].Kind != want {
			t.Fatalf("open = %+v, want %v", v.Open, kinds)
		}
	}
}

func TestANudgeIsLoggedInItsActorsName(t *testing.T) {
	b := newWorkspace(t)
	s := heldStory(t, b, "prog")
	instruct(t, b, s.ID, board.NewInstruction{Kind: "nudge", Text: "wrap up"})
	e := lastLog(t, b, s.ID)
	if e.Kind != "note" || e.Actor != actor || e.Text != "Nudged: wrap up" {
		t.Fatalf("log = %+v", e)
	}
	wantOpen(t, b, s.ID, "nudge")
}

// A newer pause or resume replaces the open one the same way, in both
// directions: only the latest stands.
func TestAPauseAndResumeReplaceEachOther(t *testing.T) {
	b := newWorkspace(t)
	s := heldStory(t, b, "prog")
	instruct(t, b, s.ID, board.NewInstruction{Kind: "pause"})
	instruct(t, b, s.ID, board.NewInstruction{Kind: "resume"})
	wantOpen(t, b, s.ID, "resume")
	instruct(t, b, s.ID, board.NewInstruction{Kind: "pause"})
	wantOpen(t, b, s.ID, "pause")
	// The story's log still shows what was posted.
	texts := []string{}
	for _, e := range readLog(t, b, s.ID) {
		texts = append(texts, e.Text)
	}
	joined := strings.Join(texts, "|")
	if !strings.Contains(joined, "Paused") || !strings.Contains(joined, "Resumed") {
		t.Fatalf("log = %q", joined)
	}
}

func TestNudgesStackInPostOrder(t *testing.T) {
	b := newWorkspace(t)
	s := heldStory(t, b, "prog")
	instruct(t, b, s.ID, board.NewInstruction{Kind: "nudge", Text: "first"})
	instruct(t, b, s.ID, board.NewInstruction{Kind: "nudge", Text: "second"})
	v, err := b.InstructionView("demo", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Open) != 2 || v.Open[0].Text != "first" || v.Open[1].Text != "second" {
		t.Fatalf("open = %+v", v.Open)
	}
}

// A nudge or a reassign stacks on top of an open pause or resume: only a
// newer pause or resume replaces the open one, so posting a nudge while a
// pause stands leaves both open, in post order.
func TestANudgeAndReassignLeaveAnOpenPauseAlone(t *testing.T) {
	b := newWorkspace(t)
	if err := b.SetStaff("prog", []board.Agent{{ID: "a2", Name: "Two", Role: "agent"}}); err != nil {
		t.Fatal(err)
	}
	s := heldStory(t, b, "prog")
	instruct(t, b, s.ID, board.NewInstruction{Kind: "pause"})
	instruct(t, b, s.ID, board.NewInstruction{Kind: "nudge", Text: "wrap up"})
	wantOpen(t, b, s.ID, "pause", "nudge")
	instruct(t, b, s.ID, board.NewInstruction{Kind: "reassign", Agent: "a2"})
	wantOpen(t, b, s.ID, "pause", "nudge", "reassign")
	// The replacement rules still hold alongside: a newer resume replaces the
	// open pause and leaves the stacked nudge and reassign standing, then a
	// newer pause replaces the resume in turn.
	instruct(t, b, s.ID, board.NewInstruction{Kind: "resume"})
	wantOpen(t, b, s.ID, "nudge", "reassign", "resume")
	instruct(t, b, s.ID, board.NewInstruction{Kind: "pause"})
	wantOpen(t, b, s.ID, "nudge", "reassign", "pause")
}

func TestReassignNamesAnAgentOfTheHolder(t *testing.T) {
	b := newWorkspace(t)
	if err := b.SetStaff("prog", []board.Agent{{ID: "a2", Name: "Two", Role: "agent"}}); err != nil {
		t.Fatal(err)
	}
	s := heldStory(t, b, "prog")
	instruct(t, b, s.ID, board.NewInstruction{Kind: "reassign", Agent: "a2"})
	if e := lastLog(t, b, s.ID); e.Text != "Reassigned to a2" {
		t.Fatalf("log = %+v", e)
	}
	// The holder itself is not changed by a reassign.
	if got := holder(t, b, s.ID); got != "prog" {
		t.Fatalf("holder = %q, want prog", got)
	}
	// An agent the program does not have is refused by name.
	_, err := b.Instruct("demo", actor, s.ID, board.NewInstruction{Kind: "reassign", Agent: "ghost"})
	wantKind(t, err, board.Invalid)
	var be *board.Error
	if !errors.As(err, &be) || !strings.Contains(be.Msg, "ghost") {
		t.Fatalf("refusal = %v, want it to name ghost", err)
	}
}

func TestABadInstructionIsRefused(t *testing.T) {
	b := newWorkspace(t)
	s := heldStory(t, b, "prog")
	cases := []struct {
		name string
		n    board.NewInstruction
	}{
		{"an unknown kind", board.NewInstruction{Kind: "poke"}},
		{"an empty nudge", board.NewInstruction{Kind: "nudge"}},
		{"an over-long nudge", board.NewInstruction{Kind: "nudge", Text: strings.Repeat("x", 1001)}},
		{"a nudge with control characters", board.NewInstruction{Kind: "nudge", Text: "ok\x00no"}},
		{"a reassign without an agent", board.NewInstruction{Kind: "reassign"}},
	}
	for _, c := range cases {
		_, err := b.Instruct("demo", actor, s.ID, c.n)
		wantKind(t, err, board.Invalid)
	}
	wantOpen(t, b, s.ID)
}

// An instruction is posted only on a story a program holds: a story in the
// backlog, or in progress held by nobody, is refused.
func TestAnInstructionNeedsAStoryInProgressAndHeld(t *testing.T) {
	b := newWorkspace(t)
	// In the backlog.
	backlog := marked(t, b, "Backlog")
	_, err := b.Instruct("demo", actor, backlog.ID, board.NewInstruction{Kind: "pause"})
	wantKind(t, err, board.Conflict)
	// In progress, held by nobody.
	moving := marked(t, b, "Moving")
	setStatus(t, b, moving.ID, board.StatusChange{To: board.InProgress})
	_, err = b.Instruct("demo", actor, moving.ID, board.NewInstruction{Kind: "pause"})
	wantKind(t, err, board.Conflict)
	wantOpen(t, b, backlog.ID)
	wantOpen(t, b, moving.ID)
}

// The open instruction's id comes from the view, the way the feed and the
// panel carry it.
func openID(t *testing.T, b *board.Board, id string) string {
	t.Helper()
	v, err := b.InstructionView("demo", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Open) == 0 {
		t.Fatal("the story has no open instruction")
	}
	return v.Open[0].ID
}

func TestTheHolderAcknowledgesAnInstruction(t *testing.T) {
	b := newWorkspace(t)
	s := heldStory(t, b, "prog")
	instruct(t, b, s.ID, board.NewInstruction{Kind: "nudge", Text: "wrap up"})
	id := openID(t, b, s.ID)
	if err := b.AckInstruction("demo", "prog", s.ID, board.Ack{ID: id, Done: true}); err != nil {
		t.Fatal(err)
	}
	wantOpen(t, b, s.ID)
	e := lastLog(t, b, s.ID)
	if e.Kind != "note" || e.Actor != "prog" || e.Text != "Instruction nudge done" {
		t.Fatalf("log = %+v", e)
	}
	v, err := b.InstructionView("demo", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v.Last == nil || v.Last.Kind != "nudge" || !v.Last.Done || v.Last.By != "prog" {
		t.Fatalf("last = %+v", v.Last)
	}
}

func TestARefusalKeepsItsReason(t *testing.T) {
	b := newWorkspace(t)
	s := heldStory(t, b, "prog")
	instruct(t, b, s.ID, board.NewInstruction{Kind: "pause"})
	id := openID(t, b, s.ID)
	if err := b.AckInstruction("demo", "prog", s.ID, board.Ack{ID: id, Reason: "building tests"}); err != nil {
		t.Fatal(err)
	}
	wantOpen(t, b, s.ID)
	e := lastLog(t, b, s.ID)
	if e.Actor != "prog" || e.Text != "Instruction pause refused: building tests" {
		t.Fatalf("log = %+v", e)
	}
	v, _ := b.InstructionView("demo", s.ID)
	if v.Last == nil || v.Last.Done || v.Last.Reason != "building tests" {
		t.Fatalf("last = %+v", v.Last)
	}
}

// An id that is not the story's open one — unknown, or replaced by a newer
// pause or resume — is refused by name.
func TestAnAckNamesTheOpenInstruction(t *testing.T) {
	b := newWorkspace(t)
	s := heldStory(t, b, "prog")
	instruct(t, b, s.ID, board.NewInstruction{Kind: "pause"})
	old := openID(t, b, s.ID)
	instruct(t, b, s.ID, board.NewInstruction{Kind: "resume"}) // replaces the pause
	err := b.AckInstruction("demo", "prog", s.ID, board.Ack{ID: old, Done: true})
	wantKind(t, err, board.Conflict)
	var be *board.Error
	if !errors.As(err, &be) || !strings.Contains(be.Msg, old) {
		t.Fatalf("refusal = %v, want it to name %q", err, old)
	}
	err = b.AckInstruction("demo", "prog", s.ID, board.Ack{ID: "deadbeef", Done: true})
	wantKind(t, err, board.Conflict)
	if !strings.Contains(err.Error(), "deadbeef") {
		t.Fatalf("refusal = %v, want it to name deadbeef", err)
	}
	wantOpen(t, b, s.ID, "resume")
}

func TestARefusalWithoutAReasonIsRefused(t *testing.T) {
	b := newWorkspace(t)
	s := heldStory(t, b, "prog")
	instruct(t, b, s.ID, board.NewInstruction{Kind: "pause"})
	id := openID(t, b, s.ID)
	err := b.AckInstruction("demo", "prog", s.ID, board.Ack{ID: id})
	wantKind(t, err, board.Invalid)
	wantOpen(t, b, s.ID, "pause")
}

// Only the program holding the story may answer its instructions, and an
// instruction is not dropped when the story leaves in progress.
func TestOnlyTheHolderAcknowledges(t *testing.T) {
	b := newWorkspace(t)
	s := heldStory(t, b, "prog")
	instruct(t, b, s.ID, board.NewInstruction{Kind: "pause"})
	id := openID(t, b, s.ID)
	err := b.AckInstruction("demo", "other", s.ID, board.Ack{ID: id, Done: true})
	wantKind(t, err, board.Conflict)
	// The story goes back to the backlog: the instruction stands.
	if _, err := b.SetStatus("demo", "prog", s.ID, board.StatusChange{To: board.Backlog}); err != nil {
		t.Fatal(err)
	}
	wantOpen(t, b, s.ID, "pause")
	// And no one may answer it now, the holder or not.
	err = b.AckInstruction("demo", "prog", s.ID, board.Ack{ID: id, Done: true})
	wantKind(t, err, board.Conflict)
	wantOpen(t, b, s.ID, "pause")
}
