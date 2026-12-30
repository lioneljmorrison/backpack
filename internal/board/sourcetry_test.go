package board_test

import (
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// A person asks a program to try a refused source again (S-204). Everything
// here is invented.

func tries(t *testing.T, b *board.Board, actor string) []board.SourceTry {
	t.Helper()
	b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}) // refused the second time
	l, err := b.Jobs("demo", actor)
	if err != nil {
		t.Fatal(err)
	}
	return l.TrySources
}

func oneTry(t *testing.T, b *board.Board) board.SourceTry {
	t.Helper()
	got := tries(t, b, "prog")
	if len(got) != 1 {
		t.Fatalf("requests %+v, want one", got)
	}
	return got[0]
}

func pressFor(t *testing.T, b *board.Board, source string) {
	t.Helper()
	if err := b.TrySource("prog", source); err != nil {
		t.Fatal(err)
	}
}

func refusedAgain(reason, tried string) board.Source {
	s := refusedSource("claude", reason)
	s.Tried = tried
	return s
}

func wantNotTaken(t *testing.T, err error, words string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), words) {
		t.Fatalf("error %v, want one saying %q", err, words)
	}
}

func TestPressedTwiceIsOneRequest(t *testing.T) {
	b := newBoard(t)
	send(t, b, refusedSource("claude", "signed out"), refusedSource("open code", "bad key"))
	pressFor(t, b, "claude")
	first := oneTry(t, b)
	if first.Source != "claude" || first.ID == "" {
		t.Fatalf("request %+v", first)
	}
	wantNotTaken(t, b.TrySource("prog", "claude"), "already asked")
	if again := oneTry(t, b); again != first {
		t.Fatalf("request %+v, was %+v", again, first)
	}
	// Another source has a request of its own.
	pressFor(t, b, "open code")
	if got := tries(t, b, "prog"); len(got) != 2 || got[1].Source != "open code" || got[1].ID == first.ID {
		t.Fatalf("requests %+v", got)
	}
	if got := tries(t, b, "other"); len(got) != 0 {
		t.Fatalf("another program is handed %+v", got)
	}
}

// The engine resends its list about every minute: that settles nothing. Only a
// list that names the request's id says the source was checked.
func TestAnUnchangedResendDoesNotSettleARequestAndASecondRefusalDoes(t *testing.T) {
	b := newBoard(t)
	got := refusals(b)
	send(t, b, refusedSource("claude", "signed out"))
	pressFor(t, b, "claude")
	asked := oneTry(t, b)

	send(t, b, refusedSource("claude", "signed out"))
	send(t, b, refusedSource("claude", "other words"))
	send(t, b, refusedAgain("signed out", "0000000000000000")) // an older request
	if oneTry(t, b) != asked {
		t.Fatal("the request changed")
	}
	wantTold(t, got, "prog/claude refused: signed out")

	send(t, b, refusedAgain("still signed out", asked.ID))
	if left := tries(t, b, "prog"); len(left) != 0 {
		t.Fatalf("still waiting: %+v", left)
	}
	wantTold(t, got, "prog/claude refused: signed out", "prog/claude refused: still signed out")
	send(t, b, refusedAgain("still signed out", asked.ID)) // and the minute after
	wantTold(t, got, "prog/claude refused: signed out", "prog/claude refused: still signed out")

	// The button works again, and the old id does not answer the new request.
	pressFor(t, b, "claude")
	send(t, b, refusedAgain("still signed out", asked.ID))
	if oneTry(t, b).ID == asked.ID {
		t.Fatal("the id was reused")
	}
}

func TestARequestIsSettledWhenTheSourceIsNoLongerRefused(t *testing.T) {
	for name, after := range map[string][]board.Source{
		"open":        {{Name: "claude", State: "open"}},
		"unreachable": {{Name: "claude", State: "closed", Unreachable: true}},
		"left out":    {},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBoard(t)
			send(t, b, refusedSource("claude", "signed out"))
			pressFor(t, b, "claude")
			send(t, b, after...)
			if left := tries(t, b, "prog"); len(left) != 0 {
				t.Fatalf("still waiting: %+v", left)
			}
		})
	}
}

func TestAPressForASourceThatIsNotRefusedDoesNothing(t *testing.T) {
	b := newBoard(t)
	wantNotTaken(t, b.TrySource("prog", "claude"), "not refused") // a program never heard from
	send(t, b, refusedSource("claude", "signed out"), board.Source{Name: "codex", State: "closed"})
	wantNotTaken(t, b.TrySource("prog", "codex"), "not refused")
	wantNotTaken(t, b.TrySource("prog", "nobody"), "not refused")
	wantNotTaken(t, b.TrySource("prog", ""), "not refused")
	send(t, b, board.Source{Name: "claude", State: "open"}) // it reopened before the press
	wantNotTaken(t, b.TrySource("prog", "claude"), "not refused")
	if left := tries(t, b, "prog"); len(left) != 0 {
		t.Fatalf("requests %+v", left)
	}
}

// Backpack restarting keeps the request, and the program that connects after
// that is still handed it.
func TestARequestOutlivesARestartAndWaitsForTheProgram(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	open := func() *board.Board {
		b, err := board.New(db, prefix+"system", prefix+"ws:")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := open()
	send(t, b, refusedSource("claude", "signed out"))
	pressFor(t, b, "claude")
	asked := oneTry(t, b)
	restarted := open()
	if oneTry(t, restarted) != asked {
		t.Fatal("the request was lost")
	}
	kept, err := restarted.ProgramSources()
	if err != nil || len(kept) != 1 || len(kept[0].Asked) != 1 || kept[0].Asked[0] != "claude" {
		t.Fatalf("sources %+v, %v", kept, err)
	}
}
