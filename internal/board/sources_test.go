package board_test

import (
	"slices"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// SetSources announces the new list, the way SetStaff announces the new
// roster: the live trackers start and stop their timers from events only.
// Everything here is invented.
func TestSetSourcesAnnouncesTheNewList(t *testing.T) {
	b := newWorkspace(t)
	if err := b.SetStaff("prog", []board.Agent{
		{ID: "a1", Name: "Alice", Role: "agent", Model: "m1", Colour: "#123456"},
	}); err != nil {
		t.Fatal(err)
	}
	var calls int
	var gotActor string
	var gotList []board.Source
	b.OnSources(func(actor string, sources []board.Source) {
		calls++
		gotActor, gotList = actor, sources
	})
	srcs := []board.Source{
		{Name: "claude", State: "open", Free: true, Agents: []string{"a1"}},
		{Name: "codex", State: "closed", Reason: "paid plan"},
	}
	if err := b.SetSources("prog", srcs); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || gotActor != "prog" || len(gotList) != len(srcs) {
		t.Fatalf("announced %d time(s): %q %v", calls, gotActor, gotList)
	}
	for i := range srcs {
		if gotList[i].Name != srcs[i].Name || gotList[i].State != srcs[i].State ||
			gotList[i].Free != srcs[i].Free || !slices.Equal(gotList[i].Agents, srcs[i].Agents) {
			t.Fatalf("announced source %v, want %v", gotList[i], srcs[i])
		}
	}
	// An empty list is a list too, and is announced as such.
	if err := b.SetSources("prog", nil); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || gotActor != "prog" || len(gotList) != 0 {
		t.Fatalf("announced %d time(s): %q %v", calls, gotActor, gotList)
	}
}

// A board with no hook set writes the list as before: the announcement is
// for watchers that asked for one.
func TestSetSourcesWithoutAHookStillWrites(t *testing.T) {
	b := newWorkspace(t)
	if err := b.SetSources("prog", []board.Source{
		{Name: "claude", State: "open", Free: true},
	}); err != nil {
		t.Fatal(err)
	}
	list, err := b.ProgramSources()
	if err != nil || len(list) != 1 || list[0].Actor != "prog" ||
		len(list[0].Sources) != 1 || list[0].Sources[0].Name != "claude" {
		t.Fatalf("sources %v, err %v", list, err)
	}
}
