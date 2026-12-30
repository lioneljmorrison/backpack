package live

import "testing"

// The chat panel asks whether a program is connected in any workspace, not
// a particular one: a question waits for whoever can answer, anywhere.
func TestProgramsConnectedAnyWorkspace(t *testing.T) {
	p := NewPrograms(func(ws, program string) error { return nil }, GiveBackAfter)
	defer p.Close()
	if p.Connected("prog") {
		t.Fatal("a tracker with no connections says a program is connected")
	}
	doneDemo := p.Connect("demo", "prog")
	if !p.Connected("prog") {
		t.Fatal("a connected program reads as not connected")
	}
	doneOther := p.Connect("other", "prog")
	doneDemo()
	if !p.Connected("prog") {
		t.Fatal("a program connected in another workspace reads as not connected")
	}
	doneOther()
	if p.Connected("prog") {
		t.Fatal("a program whose last connection ended reads as connected")
	}
	// Connections of another program are not confused with it.
	doneB := p.Connect("demo", "other-prog")
	if !p.Connected("other-prog") {
		t.Fatal("the connected program reads as not connected")
	}
	if p.Connected("prog") {
		t.Fatal("another program's connection counts as this one's")
	}
	doneB()
}

// The floor asks whether any program would take a workspace's queued story:
// one connected to another workspace would not.
func TestProgramsServingAWorkspace(t *testing.T) {
	p := NewPrograms(func(ws, program string) error { return nil }, GiveBackAfter)
	defer p.Close()
	done := p.Connect("other", "prog")
	if p.Serving("demo") {
		t.Fatal("a workspace no program is connected to reads as served")
	}
	if !p.Serving("other") {
		t.Fatal("a workspace a program is connected to reads as not served")
	}
	done()
	if p.Serving("other") {
		t.Fatal("a workspace whose last connection ended reads as served")
	}
}
