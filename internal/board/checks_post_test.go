package board_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// --- S-238: the checks a result or failure line may carry ---
//
// Everything here is invented.

// postChecks posts one result line with these checks, given as JSON.
func postChecks(b *board.Board, id, checks string) error {
	return b.PostWorkLines("demo", "prog", id,
		[]byte(streamGood+"\n"+`{"agent_id":"a1","kind":"result","text":"ok","checks":`+checks+"}\n"))
}

// manyChecks is n checks, each with runs runs.
func manyChecks(n, runs int) string {
	out := []string{}
	for i := range n {
		out = append(out, fmt.Sprintf(`{"name":"check %d","runs":[%s]}`, i, strings.TrimSuffix(strings.Repeat(`"passed",`, runs), ",")))
	}
	return "[" + strings.Join(out, ",") + "]"
}

func TestTheChecksAreKeptWithTheLine(t *testing.T) {
	b, _, id := streamBoard(t)
	long := strings.Repeat("é", 80)
	why := strings.Repeat("é", 300)
	if err := postChecks(b, id, `[{"name":"`+long+`","runs":["failed","passed","skipped","not_reached"],"why":"`+why+`"}]`); err != nil {
		t.Fatal(err)
	}
	want := []board.Check{{Name: long, Runs: []string{"failed", "passed", "skipped", "not_reached"}, Why: why}}
	if got := streamLines(t, b, id)[1].Checks; !reflect.DeepEqual(got, want) {
		t.Fatalf("kept %+v", got)
	}
	for _, ok := range []string{manyChecks(30, 20), "null"} {
		if err := postChecks(b, id, ok); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBadChecksRefuseTheBatchNamingTheFieldAndNeverTheText(t *testing.T) {
	const mark = "CONFIDENTIAL-9f3"
	good := `{"name":"` + mark + `","runs":["passed"]}`
	one := func(c string) string { return "[" + c + "]" }
	for name, c := range map[string]struct{ checks, want string }{
		"none":               {"[]", "checks"},
		"too many":           {manyChecks(31, 1), "checks"},
		"not a list":         {`"` + mark + `"`, "checks"},
		"not an object":      {`["` + mark + `"]`, "checks[1]"},
		"a null check":       {`[null]`, "checks[1].name"},
		"no name":            {one(`{"runs":["passed"]}`), "checks[1].name"},
		"a blank name":       {one(`{"name":"  ","runs":["passed"]}`), "checks[1].name"},
		"a long name":        {one(`{"name":"` + mark + strings.Repeat("x", 80) + `","runs":["passed"]}`), "checks[1].name"},
		"a name of 2 lines":  {one(`{"name":"` + mark + `\nx","runs":["passed"]}`), "checks[1].name"},
		"a hidden character": {one(`{"name":"` + mark + `\u200b","runs":["passed"]}`), "checks[1].name"},
		"a name not text":    {one(`{"name":7,"runs":["passed"]}`), "checks[1].name"},
		"a repeated name":    {one(good + "," + good), "checks[2].name"},
		"no runs":            {one(`{"name":"gofmt"}`), "checks[1].runs"},
		"empty runs":         {one(`{"name":"gofmt","runs":[]}`), "checks[1].runs"},
		"too many runs":      {manyChecks(1, 21), "checks[1].runs"},
		"an unknown run":     {one(`{"name":"gofmt","runs":["passed","` + mark + `"]}`), "checks[1].runs"},
		"runs not a list":    {one(`{"name":"gofmt","runs":"passed"}`), "checks[1].runs"},
		"a long why":         {one(`{"name":"gofmt","runs":["failed"],"why":"` + mark + strings.Repeat("x", 300) + `"}`), "checks[1].why"},
		"a why of 2 lines":   {one(`{"name":"gofmt","runs":["failed"],"why":"` + mark + `\rx"}`), "checks[1].why"},
		"a hidden why":       {one(`{"name":"gofmt","runs":["failed"],"why":"` + mark + `\u0007"}`), "checks[1].why"},
		"an unknown field":   {one(`{"name":"gofmt","runs":["passed"],"log":"` + mark + `"}`), `"log"`},
		"a field's case":     {one(`{"Name":"gofmt","runs":["passed"]}`), `"Name"`},
	} {
		t.Run(name, func(t *testing.T) {
			b, _, id := streamBoard(t)
			err := postChecks(b, id, c.checks)
			wantKind(t, err, board.Invalid)
			for _, want := range []string{"line 2", c.want} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("refusal %q does not name %q", err, want)
				}
			}
			if strings.Contains(err.Error(), mark) {
				t.Fatalf("refusal %q echoes the text", err)
			}
			if ls := streamLines(t, b, id); len(ls) != 0 {
				t.Fatalf("kept %d lines from a refused batch", len(ls))
			}
		})
	}
}

func TestChecksAreOnlyForResultAndFailureLines(t *testing.T) {
	for _, kind := range []string{"step", "command", "output", "stage", "still_running", "reasoning"} {
		b, _, id := streamBoard(t)
		extra := ""
		if kind == "stage" {
			extra = `,"stage":"build","try":1`
		}
		err := b.PostWorkLines("demo", "prog", id, []byte(`{"agent_id":"a1","kind":"`+kind+`","text":"ok"`+extra+
			`,"checks":[{"name":"gofmt","runs":["passed"]}]}`))
		wantKind(t, err, board.Invalid)
		if !strings.Contains(err.Error(), "checks is given only on a result or failure line") {
			t.Fatalf("%s: %q", kind, err)
		}
	}
}

// Secrets go from a name and a reason as from a line's text; a name that was
// only a secret is called by its place, so two of them stay apart.
func TestSecretsAreCutFromACheck(t *testing.T) {
	b, _, id := streamBoard(t)
	b.SetTelegramToken("123456:invented-telegram-token")
	if err := postChecks(b, id, `[{"name":"go vet `+streamKey+`","runs":["failed"],"why":"call Bearer abc 123456:invented-telegram-token now"},`+
		`{"name":"`+streamSkKey+`","runs":["passed"]},{"name":"`+streamGhpKey+`","runs":["passed"]}]`); err != nil {
		t.Fatal(err)
	}
	want := []board.Check{
		{Name: "go vet ", Runs: []string{"failed"}, Why: "call Bearer   now"},
		{Name: "Check 2", Runs: []string{"passed"}},
		{Name: "Check 3", Runs: []string{"passed"}},
	}
	if got := streamLines(t, b, id)[1].Checks; !reflect.DeepEqual(got, want) {
		t.Fatalf("kept %+v", got)
	}
}
