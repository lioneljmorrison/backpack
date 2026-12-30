package board_test

import (
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// A source that refuses the program is announced when it changes, not every
// time the list is sent (S-203). Everything here is invented.

// refused is a closed source the service turned the program away from.
func refusedSource(name, reason string) board.Source {
	return board.Source{Name: name, State: "closed", Reason: reason, Refused: true}
}

// refusals records what the board announces: the source's name, and whether it is
// refused now.
func refusals(b *board.Board) *[]string {
	got := &[]string{}
	b.OnRefusal(func(actor string, s board.Source) {
		say := actor + "/" + s.Name + " back"
		if s.Refused {
			say = actor + "/" + s.Name + " refused: " + s.Reason
		}
		*got = append(*got, say)
	})
	return got
}

func send(t *testing.T, b *board.Board, sources ...board.Source) {
	t.Helper()
	if err := b.SetSources("prog", sources); err != nil {
		t.Fatal(err)
	}
}

func wantTold(t *testing.T, got *[]string, want ...string) {
	t.Helper()
	if strings.Join(*got, "|") != strings.Join(want, "|") {
		t.Fatalf("told %q, want %q", *got, want)
	}
}

// The same list is sent every minute: it is announced once, and again only
// after the source was sent as not refused.
func TestARefusalIsAnnouncedOnceUntilTheSourceIsBack(t *testing.T) {
	b := newBoard(t)
	got := refusals(b)
	refused := refusedSource("claude", "signed out")
	send(t, b, refused) // the first list this program sends
	send(t, b, refused)
	send(t, b, refusedSource("claude", "still signed out"))
	wantTold(t, got, "prog/claude refused: signed out")

	send(t, b, board.Source{Name: "claude", State: "open"})
	send(t, b, refused)
	wantTold(t, got, "prog/claude refused: signed out", "prog/claude back", "prog/claude refused: signed out")
}

func TestARefusedSourceLeftOutOfTheListIsBack(t *testing.T) {
	b := newBoard(t)
	got := refusals(b)
	send(t, b, refusedSource("claude", "no"))
	send(t, b)
	wantTold(t, got, "prog/claude refused: no", "prog/claude back")
}

func TestARefusalIsNotAnnouncedAgainAfterARestart(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	open := func() *board.Board {
		b, err := board.New(db, prefix+"system", prefix+"ws:")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	send(t, open(), refusedSource("claude", "signed out"))
	b := open()
	got := refusals(b)
	send(t, b, refusedSource("claude", "signed out"))
	wantTold(t, got)
}

// A key in the reason is cut before it is kept or announced; other sources'
// reasons stay as supplied, and the caller's list is not touched.
func TestAKeyInARefusalsReasonIsCut(t *testing.T) {
	const key = "sk-inventedinventedinvented"
	b := newBoard(t)
	got := refusals(b)
	list := []board.Source{
		refusedSource("claude", "key "+key+" was rejected"),
		{Name: "other", State: "closed", Reason: "as supplied " + key},
	}
	send(t, b, list...)
	kept, err := b.ProgramSources()
	if err != nil {
		t.Fatal(err)
	}
	if r := kept[0].Sources[0].Reason; strings.Contains(r, key) || !strings.HasPrefix(r, "key ") {
		t.Fatalf("kept reason %q", r)
	}
	if kept[0].Sources[1].Reason != "as supplied "+key {
		t.Fatalf("another source's reason was changed: %q", kept[0].Sources[1].Reason)
	}
	if len(*got) != 1 || strings.Contains((*got)[0], key) {
		t.Fatalf("told %q", *got)
	}
	if !strings.Contains(list[0].Reason, key) {
		t.Fatal("the caller's list was changed")
	}
}
