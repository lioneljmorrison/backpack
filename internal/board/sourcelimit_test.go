package board_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// A person sets how much of each allowance a service may use (S-208).
// Everything here is invented.

// jobsLimits is the source_limits part of a program's job list, as sent.
func jobsLimits(t *testing.T, b *board.Board, actor string) string {
	t.Helper()
	b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}) // refused the second time
	l, err := b.Jobs("demo", actor)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Limits json.RawMessage `json:"source_limits"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	return string(got.Limits)
}

func wantLimits(t *testing.T, b *board.Board, want string) {
	t.Helper()
	if got := jobsLimits(t, b, "prog"); got != want {
		t.Fatalf("source_limits %s, want %s", got, want)
	}
}

func limit(t *testing.T, b *board.Board, by, source, window, stop string) {
	t.Helper()
	if err := b.LimitSource(by, "prog", source, window, stop); err != nil {
		t.Fatal(err)
	}
}

func keptLimit(t *testing.T, b *board.Board, source, window string) board.LimitChoice {
	t.Helper()
	all, err := b.LimitChoices()
	if err != nil {
		t.Fatal(err)
	}
	return all["prog"][source][window]
}

// The list is always there, complete, sorted by source then window, and only
// its own program's.
func TestLimitsAreOnTheirProgramsJobListSortedAndAlwaysPresent(t *testing.T) {
	b := newBoard(t)
	told := 0
	b.OnPause(func(string) { told++ })
	wantLimits(t, b, `[]`)
	send(t, b, openSource("claude"))
	wantLimits(t, b, `[]`)
	limit(t, b, "ann", "zulu", "week", "85")
	limit(t, b, "ann", "claude", "week", "100")
	limit(t, b, "ann", "claude", "5h", "1")
	wantLimits(t, b, `[{"source":"claude","window":"5h","stop":1},{"source":"claude","window":"week","stop":100},{"source":"zulu","window":"week","stop":85}]`)
	if got := jobsLimits(t, b, "other"); got != `[]` {
		t.Fatalf("another program is told %s", got)
	}
	if told != 3 {
		t.Fatalf("announced %d times, want 3", told)
	}
}

// The last choice stands; repeating a value keeps the first who and when.
func TestARepeatedLimitKeepsWhoAndWhenAndTheLastChoiceStands(t *testing.T) {
	b := newBoard(t)
	told := 0
	b.OnPause(func(string) { told++ })
	send(t, b, openSource("claude"))
	limit(t, b, "ann", "claude", "week", "85")
	first := keptLimit(t, b, "claude", "week")
	if first.Stop != 85 || first.By != "ann" || first.At == "" || told != 1 {
		t.Fatalf("kept %+v, announced %d times", first, told)
	}
	limit(t, b, "bob", "claude", "week", "85")
	if again := keptLimit(t, b, "claude", "week"); again != first || told != 1 {
		t.Fatalf("kept %+v, was %+v; announced %d times", again, first, told)
	}
	limit(t, b, "bob", "claude", "week", "70")
	if c := keptLimit(t, b, "claude", "week"); c.Stop != 70 || c.By != "bob" || told != 2 {
		t.Fatalf("kept %+v, announced %d times", c, told)
	}
}

// A value or a name that can't be taken leaves the earlier limit.
func TestABadLimitIsRefusedAndTheEarlierOneStays(t *testing.T) {
	b := newBoard(t)
	wantNotTaken(t, b.LimitSource("ann", "prog", "claude", "week", "85"), "has not reported")
	send(t, b, openSource("claude"))
	limit(t, b, "ann", "claude", "week", "85")
	for _, bad := range []string{"0", "101", "150", "-5", "ninety", "", "8.5"} {
		err := b.LimitSource("ann", "prog", "claude", "week", bad)
		if err == nil || !strings.Contains(err.Error(), "a whole number from 1 to 100") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	for _, bad := range []string{"", "a\nb", "a-name-of-more-than-forty-characters-in-all"} {
		if err := b.LimitSource("ann", "prog", bad, "week", "50"); err == nil {
			t.Errorf("source %q was taken", bad)
		}
		if err := b.LimitSource("ann", "prog", "claude", bad, "50"); err == nil {
			t.Errorf("window %q was taken", bad)
		}
	}
	wantLimits(t, b, `[{"source":"claude","window":"week","stop":85}]`)
}

// The engine's lists and a restart change nothing a person chose.
func TestALimitOutlivesTheEnginesListsAndARestart(t *testing.T) {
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
	limit(t, b, "ann", "claude", "week", "85")
	first := keptLimit(t, b, "claude", "week")
	send(t, b)
	b = open()
	wantLimits(t, b, `[{"source":"claude","window":"week","stop":85}]`)
	if c := keptLimit(t, b, "claude", "week"); c != first {
		t.Fatalf("kept %+v, was %+v", c, first)
	}
	// A limit is not a pause choice.
	if all, err := b.SourceChoices(); err != nil || len(all) != 0 {
		t.Fatalf("choices %+v, %v", all, err)
	}
}
