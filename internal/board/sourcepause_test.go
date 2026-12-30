package board_test

import (
	"slices"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// A person pauses a service and starts it again (S-207). Everything here is
// invented.

func pausedList(t *testing.T, b *board.Board, actor string) []string {
	t.Helper()
	b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}) // refused the second time
	l, err := b.Jobs("demo", actor)
	if err != nil {
		t.Fatal(err)
	}
	return l.PausedSources
}

func wantPaused(t *testing.T, b *board.Board, want ...string) {
	t.Helper()
	if got := pausedList(t, b, "prog"); !slices.Equal(got, want) {
		t.Fatalf("paused %q, want %q", got, want)
	}
}

func openSource(name string) board.Source { return board.Source{Name: name, State: "open"} }

func pause(t *testing.T, b *board.Board, by, source string) {
	t.Helper()
	if err := b.PauseSource(by, "prog", source); err != nil {
		t.Fatal(err)
	}
}

func start(t *testing.T, b *board.Board, by, source string) {
	t.Helper()
	if err := b.StartSource(by, "prog", source); err != nil {
		t.Fatal(err)
	}
}

func choice(t *testing.T, b *board.Board, source string) (board.SourceChoice, bool) {
	t.Helper()
	all, err := b.SourceChoices()
	if err != nil {
		t.Fatal(err)
	}
	c, ok := all["prog"][source]
	return c, ok
}

// The job list names every paused service, in order, and only to its program.
func TestAPausedSourceIsOnItsProgramsJobListUntilStarted(t *testing.T) {
	b := newBoard(t)
	told := 0
	b.OnPause(func(string) { told++ })
	send(t, b, openSource("zulu"), openSource("alpha"))
	wantPaused(t, b)
	pause(t, b, "ann", "zulu")
	pause(t, b, "ann", "alpha")
	wantPaused(t, b, "alpha", "zulu")
	if got := pausedList(t, b, "other"); len(got) != 0 {
		t.Fatalf("another program is told %q", got)
	}
	start(t, b, "ann", "zulu")
	wantPaused(t, b, "alpha")
	if told != 3 {
		t.Fatalf("announced %d times, want 3", told)
	}
}

// Repeating a choice changes nothing and keeps the first who and when; the
// last choice stands.
func TestARepeatedPauseKeepsWhoAndWhenAndTheLastChoiceStands(t *testing.T) {
	b := newBoard(t)
	told := 0
	b.OnPause(func(string) { told++ })
	send(t, b, openSource("claude"))
	pause(t, b, "ann", "claude")
	first, ok := choice(t, b, "claude")
	if !ok || !first.Paused || first.By != "ann" || first.At == "" {
		t.Fatalf("choice %+v", first)
	}
	pause(t, b, "bob", "claude")
	if again, _ := choice(t, b, "claude"); again != first || told != 1 {
		t.Fatalf("choice %+v, was %+v; announced %d times", again, first, told)
	}
	start(t, b, "bob", "claude")
	start(t, b, "cy", "claude")
	if c, _ := choice(t, b, "claude"); c.Paused || c.By != "bob" || told != 2 {
		t.Fatalf("choice %+v, announced %d times", c, told)
	}
	wantPaused(t, b)
	pause(t, b, "cy", "claude")
	if c, _ := choice(t, b, "claude"); !c.Paused || c.By != "cy" {
		t.Fatalf("choice %+v", c)
	}
	wantPaused(t, b, "claude")
}

// The engine resends its list about every minute, may leave a source out, and
// Backpack may restart: none of that changes what the person chose.
func TestTheChoiceOutlivesTheEnginesListsAndARestart(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	open := func() *board.Board {
		b, err := board.New(db, prefix+"system", prefix+"ws:")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := open()
	send(t, b, openSource("claude"))
	pause(t, b, "ann", "claude")
	first, _ := choice(t, b, "claude")
	send(t, b, openSource("claude"))
	send(t, b)
	wantPaused(t, b, "claude")
	b = open()
	wantPaused(t, b, "claude")
	if c, _ := choice(t, b, "claude"); c != first {
		t.Fatalf("choice %+v, was %+v", c, first)
	}
	// A page read before the source left the list can still press.
	start(t, b, "ann", "claude")
	wantPaused(t, b)
}

// A program never heard from has nothing to pause, and a name is held to the
// rules a source's is.
func TestAPauseForAnUnknownProgramOrABadNameIsRefused(t *testing.T) {
	b := newBoard(t)
	wantNotTaken(t, b.PauseSource("ann", "prog", "claude"), "has not reported")
	wantNotTaken(t, b.StartSource("ann", "prog", "claude"), "has not reported")
	send(t, b, openSource("claude"))
	for _, bad := range []string{"", "a\nb", "a\x00b", "a-name-of-more-than-forty-characters-in-all"} {
		if err := b.PauseSource("ann", "prog", bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	wantPaused(t, b)
}
