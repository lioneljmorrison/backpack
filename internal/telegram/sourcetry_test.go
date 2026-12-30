package telegram

import (
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Everything here is invented.

// After Try again, a second refusal is told once more (S-204).
func TestARefusalAfterTryAgainIsToldOnceMore(t *testing.T) {
	r := refusedRig(t)
	report(t, r, turnedAway("No."))
	eventually(t, "the message", func() bool { return len(r.f.of("sendMessage")) == 1 })
	if err := r.b.TrySource("prog-a", "codex"); err != nil {
		t.Fatal(err)
	}
	report(t, r, turnedAway("No.")) // the minute's resend, not yet checked
	never(t, "told again before a check", func() bool { return len(r.f.of("sendMessage")) > 1 })

	l, err := r.b.ProgramSources()
	if err != nil || len(l[0].Asked) != 1 {
		t.Fatalf("sources %+v, %v", l, err)
	}
	b := turnedAway("Still no.")
	b.Tried = askedID(t, r, "prog-a")
	report(t, r, b)
	report(t, r, b)
	eventually(t, "the second message", func() bool { return len(r.f.of("sendMessage")) == 2 })
	if got := r.f.of("sendMessage")[1].Body["text"]; got != refusedWords+"\nIt said: Still no." {
		t.Fatalf("message %q", got)
	}
	never(t, "told a third time", func() bool { return len(r.f.of("sendMessage")) > 2 })
}

func askedID(t *testing.T, r *rig, program string) string {
	t.Helper()
	if _, err := r.b.CreateWorkspace("tester", board.Workspace{Slug: "tries", Name: "Tries"}); err != nil {
		t.Fatal(err)
	}
	l, err := r.b.Jobs("tries", program)
	if err != nil || len(l.TrySources) != 1 {
		t.Fatalf("requests %+v, %v", l.TrySources, err)
	}
	return l.TrySources[0].ID
}
