package board_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// Programs, problems and keys here are invented.

var (
	noHost   = board.PauseProblem{Text: "the build host is off", Fix: "Turn it on"}
	noSource = board.PauseProblem{Text: "the settings are not valid", Fix: "Correct the file"}
)

func setPause(t *testing.T, b *board.Board, actor string, ps ...board.PauseProblem) {
	t.Helper()
	if err := b.SetPause(actor, ps); err != nil {
		t.Fatal(err)
	}
}

// onePause is the only pause there is.
func onePause(t *testing.T, b *board.Board) board.ProgramPause {
	t.Helper()
	ps, err := b.Pauses()
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 1 {
		t.Fatalf("%d pauses, want one: %+v", len(ps), ps)
	}
	return ps[0]
}

func noPause(t *testing.T, b *board.Board) {
	t.Helper()
	if ps, err := b.Pauses(); err != nil || len(ps) != 0 {
		t.Fatalf("pauses %+v, %v, want none", ps, err)
	}
}

func tryAgainAsked(t *testing.T, b *board.Board, program string) bool {
	t.Helper()
	l, err := b.Jobs("demo", program)
	if err != nil {
		t.Fatal(err)
	}
	return l.TryAgain
}

func TestAPauseIsOneAlertUntilTheProgramCarriesOn(t *testing.T) {
	b := newWorkspace(t)
	told := 0
	b.OnPause(func(actor string) {
		if actor == "prog" {
			told++
		}
	})
	noPause(t, b)
	setPause(t, b, "prog", noHost)
	first := onePause(t, b)
	if first.Actor != "prog" || first.ID == "" || len(first.Problems) != 1 || first.Problems[0] != noHost || first.TryAsked || first.CheckedAt != "" {
		t.Fatalf("pause %+v", first)
	}
	if _, err := time.Parse(time.RFC3339, first.Since); err != nil {
		t.Errorf("since %q: %v", first.Since, err)
	}

	setPause(t, b, "prog", noHost) // the same again
	if told != 1 {
		t.Errorf("told %d times about one pause, want once", told)
	}
	setPause(t, b, "prog", noHost, noSource)
	changed := onePause(t, b)
	if changed.ID != first.ID || changed.Since != first.Since || len(changed.Problems) != 2 || told != 2 {
		t.Errorf("the changed pause is %+v, told %d times", changed, told)
	}

	setPause(t, b, "prog")
	noPause(t, b)
	setPause(t, b, "prog") // nothing to clear
	if told != 3 {
		t.Errorf("told %d times, want 3", told)
	}
	setPause(t, b, "prog", noHost)
	if again := onePause(t, b); again.ID == first.ID {
		t.Error("a new pause kept the old one's id")
	}
}

func TestEachProgramHasItsOwnPause(t *testing.T) {
	b := newWorkspace(t)
	setPause(t, b, "prog-b", noSource)
	setPause(t, b, "prog-a", noHost)
	ps, err := b.Pauses()
	if err != nil || len(ps) != 2 || ps[0].Actor != "prog-a" || ps[1].Actor != "prog-b" {
		t.Fatalf("pauses %+v, %v, want both in name order", ps, err)
	}
	setPause(t, b, "prog-a")
	if p := onePause(t, b); p.Actor != "prog-b" {
		t.Errorf("left %+v", p)
	}
}

func TestTryAgainStandsUntilTheProgramReports(t *testing.T) {
	b := newWorkspace(t)
	setPause(t, b, "prog", noHost)
	p := onePause(t, b)
	if tryAgainAsked(t, b, "prog") {
		t.Fatal("asked before anyone pressed")
	}
	told := 0
	b.OnPause(func(string) { told++ })
	if err := b.TryAgain("prog", p.ID); err != nil {
		t.Fatal(err)
	}
	if !tryAgainAsked(t, b, "prog") || tryAgainAsked(t, b, "other") || !onePause(t, b).TryAsked || told != 1 {
		t.Fatalf("the press did not reach the program alone; told %d times", told)
	}
	err := b.TryAgain("prog", p.ID)
	wantKind(t, err, board.Conflict)
	if !strings.Contains(err.Error(), "already") {
		t.Errorf("the second press says %q", err)
	}

	setPause(t, b, "prog", noHost) // it checked, and is still paused
	p = onePause(t, b)
	if p.TryAsked || p.CheckedAt == "" || tryAgainAsked(t, b, "prog") || told != 2 {
		t.Errorf("after the check: %+v, told %d times", p, told)
	}
	if err := b.TryAgain("prog", p.ID); err != nil {
		t.Errorf("a press after the check: %v", err)
	}
	setPause(t, b, "prog") // it checked, and carries on
	if tryAgainAsked(t, b, "prog") {
		t.Error("the press outlived the pause")
	}
	err = b.TryAgain("prog", p.ID)
	wantKind(t, err, board.Conflict)
	if !strings.Contains(err.Error(), "carried on") {
		t.Errorf("a press after the pause says %q", err)
	}
	wantKind(t, b.TryAgain("nobody", "x"), board.Conflict)

	setPause(t, b, "prog", noSource) // a newer pause; the page still shows the old one
	wantKind(t, b.TryAgain("prog", p.ID), board.Conflict)
	if tryAgainAsked(t, b, "prog") {
		t.Error("a press on an old page reached the newer pause")
	}
}

func TestTwoPressesAtOnceAreOne(t *testing.T) {
	b := newWorkspace(t)
	setPause(t, b, "prog", noHost)
	id := onePause(t, b).ID
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = b.TryAgain("prog", id) }()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		}
	}
	if ok != 1 {
		t.Errorf("%d presses were taken, want one: %v", ok, errs)
	}
}

func TestAPauseSurvivesARestart(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	open := func() *board.Board {
		b, err := board.New(db, prefix+"system", prefix+"ws:")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := open()
	if _, err := b.CreateWorkspace(actor, board.Workspace{Slug: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	setPause(t, b, "prog", noHost)
	before := onePause(t, b)
	if err := b.TryAgain("prog", before.ID); err != nil {
		t.Fatal(err)
	}
	b = open()
	after := onePause(t, b)
	if after.ID != before.ID || after.Since != before.Since || !after.TryAsked || !tryAgainAsked(t, b, "prog") {
		t.Errorf("after a restart %+v, want %+v with its press", after, before)
	}
}

func TestAPauseIsCheckedWhole(t *testing.T) {
	long := strings.Repeat("é", 501)
	many := make([]board.PauseProblem, 17)
	for i := range many {
		many[i] = noHost
	}
	for name, tc := range map[string]struct {
		ps   []board.PauseProblem
		want string
	}{
		"no text":   {[]board.PauseProblem{{Fix: "x"}}, "text"},
		"no fix":    {[]board.PauseProblem{noHost, {Text: "x"}}, "fix"},
		"long text": {[]board.PauseProblem{{Text: long, Fix: "x"}}, "text"},
		"long fix":  {[]board.PauseProblem{{Text: "x", Fix: long}}, "fix"},
		"two lines": {[]board.PauseProblem{{Text: "x\ny", Fix: "x"}}, "text"},
		"control":   {[]board.PauseProblem{{Text: "x\x07", Fix: "x"}}, "text"},
		"too many":  {many, "16"},
	} {
		t.Run(name, func(t *testing.T) {
			err := board.ValidatePause(tc.ps)
			wantKind(t, err, board.Invalid)
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("the refusal %q does not name %q", err, tc.want)
			}
		})
	}
	if err := board.ValidatePause([]board.PauseProblem{{Text: long[:1000], Fix: "x"}}); err != nil {
		t.Errorf("500 characters were refused: %v", err)
	}
}

func TestAPauseKeepsNoSecrets(t *testing.T) {
	b := newWorkspace(t)
	key := "sk-" + strings.Repeat("a1", 12)
	setPause(t, b, "prog", board.PauseProblem{Text: "refused " + key, Fix: "replace " + key})
	p := onePause(t, b).Problems[0]
	if strings.Contains(p.Text+p.Fix, "a1a1") {
		t.Errorf("a key was stored: %+v", p)
	}
}

// told is the pause of actor and the message about it, as Telegram reads them.
func told(t *testing.T, b *board.Board, actor string) (board.ProgramPause, board.PauseMessage) {
	t.Helper()
	p, m, err := b.PauseTold(actor)
	if err != nil {
		t.Fatal(err)
	}
	return p, m
}

func TestAPauseRemembersItsMessageAfterItEndsUntilTheMessageIsForgotten(t *testing.T) {
	b := newWorkspace(t)
	if p, m := told(t, b, "prog"); p.ID != "" || m != (board.PauseMessage{}) {
		t.Fatalf("a program never paused: %+v %+v", p, m)
	}
	setPause(t, b, "prog", noHost)
	first, m := told(t, b, "prog")
	if first.ID != onePause(t, b).ID || len(first.Problems) != 1 || m != (board.PauseMessage{}) {
		t.Fatalf("a pause not told yet: %+v %+v", first, m)
	}
	want := board.PauseMessage{Pause: first.ID, ID: 77, Text: "it is paused"}
	if err := b.SetPauseMessage("prog", want); err != nil {
		t.Fatal(err)
	}
	setPause(t, b, "prog", noHost, noSource)
	if _, m := told(t, b, "prog"); m != want {
		t.Fatalf("after a change: %+v", m)
	}
	setPause(t, b, "prog")
	if p, m := told(t, b, "prog"); p.ID != "" || m != want {
		t.Fatalf("after it ended: %+v %+v", p, m)
	}
	setPause(t, b, "prog", noSource)
	if p, m := told(t, b, "prog"); p.ID == first.ID || m != want {
		t.Fatalf("after a newer pause: %+v %+v", p, m)
	}
	if err := b.SetPauseMessage("prog", board.PauseMessage{}); err != nil {
		t.Fatal(err)
	}
	if _, m := told(t, b, "prog"); m != (board.PauseMessage{}) {
		t.Fatalf("after it was forgotten: %+v", m)
	}
}

func TestProgramsToTellArePausedOrStillHaveAMessage(t *testing.T) {
	b := newWorkspace(t)
	setPause(t, b, "paused", noHost)
	setPause(t, b, "ended-told", noHost)
	if err := b.SetPauseMessage("ended-told", board.PauseMessage{Pause: "x", ID: 5, Text: "t"}); err != nil {
		t.Fatal(err)
	}
	setPause(t, b, "ended-told")
	setPause(t, b, "ended-untold", noHost)
	setPause(t, b, "ended-untold")
	got, err := b.PausesToTell()
	if err != nil || strings.Join(got, " ") != "ended-told paused" {
		t.Fatalf("%q, %v", got, err)
	}
}
