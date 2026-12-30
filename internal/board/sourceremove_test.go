package board_test

import (
	"reflect"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A person removes a service and adds it back (S-232). Removing pauses it, and
// starting it clears both. Everything here is invented.

func remove(t *testing.T, b *board.Board, by, source string) {
	t.Helper()
	if err := b.RemoveSource(by, "prog", source); err != nil {
		t.Fatal(err)
	}
}

// The engine sees a paused service, and is told only when that changes.
func TestARemovedSourceIsOnPausedSourcesUntilAddedBack(t *testing.T) {
	b := newBoard(t)
	told := 0
	b.OnPause(func(string) { told++ })
	send(t, b, openSource("claude"))
	remove(t, b, "ann", "claude")
	wantPaused(t, b, "claude")
	first, _ := choice(t, b, "claude")
	if !first.Removed || !first.Paused || first.By != "ann" || first.At == "" || told != 1 {
		t.Fatalf("choice %+v, announced %d times", first, told)
	}
	remove(t, b, "bob", "claude")
	if again, _ := choice(t, b, "claude"); again != first || told != 1 {
		t.Fatalf("choice %+v, was %+v; announced %d times", again, first, told)
	}
	start(t, b, "cy", "claude")
	if c, _ := choice(t, b, "claude"); c.Removed || c.Paused || c.By != "cy" || told != 2 {
		t.Fatalf("choice %+v, announced %d times", c, told)
	}
	wantPaused(t, b)
}

// Removing a paused service records who removed it and tells the engine
// nothing new.
func TestRemovingAPausedSourceRecordsTheRemover(t *testing.T) {
	b := newBoard(t)
	told := 0
	b.OnPause(func(string) { told++ })
	send(t, b, openSource("claude"))
	pause(t, b, "ann", "claude")
	remove(t, b, "bob", "claude")
	if c, _ := choice(t, b, "claude"); !c.Removed || c.By != "bob" || told != 1 {
		t.Fatalf("choice %+v, announced %d times", c, told)
	}
}

// A page read before the removal can still press Pause: it stays removed.
func TestAPauseFromAnOldPageLeavesASourceRemoved(t *testing.T) {
	b := newBoard(t)
	send(t, b, openSource("claude"))
	remove(t, b, "ann", "claude")
	first, _ := choice(t, b, "claude")
	pause(t, b, "bob", "claude")
	if c, _ := choice(t, b, "claude"); c != first {
		t.Fatalf("choice %+v, was %+v", c, first)
	}
}

// Its record is never touched: the stops chosen stay, and a service the engine
// drops stays removed until it is listed again.
func TestRemovingKeepsTheLimitsAndOutlivesTheEnginesLists(t *testing.T) {
	b := newBoard(t)
	send(t, b, openSource("claude"))
	if err := b.LimitSource("ann", "prog", "claude", "weekly", "60"); err != nil {
		t.Fatal(err)
	}
	before, err := b.LimitChoices()
	if err != nil {
		t.Fatal(err)
	}
	remove(t, b, "ann", "claude")
	send(t, b)
	send(t, b, openSource("claude"))
	wantPaused(t, b, "claude")
	if c, _ := choice(t, b, "claude"); !c.Removed {
		t.Fatalf("choice %+v", c)
	}
	start(t, b, "ann", "claude")
	after, err := b.LimitChoices()
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 1 || !reflect.DeepEqual(before, after) {
		t.Fatalf("limits %+v, were %+v", after, before)
	}
}

func TestARemoveForAnUnknownProgramOrABadNameIsRefused(t *testing.T) {
	b := newBoard(t)
	wantNotTaken(t, b.RemoveSource("ann", "prog", "claude"), "has not reported")
	send(t, b, openSource("claude"))
	if err := b.RemoveSource("ann", "prog", "a\nb"); err == nil {
		t.Error("a bad name was taken")
	}
	wantPaused(t, b)
}
