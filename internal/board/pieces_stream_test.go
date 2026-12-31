package board_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// stageWith is a stage line with extra fields.
func stageWith(extra string) string {
	return `{"agent_id":"a1","kind":"stage","text":"ok","stage":"build","try":1,` + extra + `}`
}

// The pieces and tries are kept, and a nought is kept as a nought.
func TestPiecesAndTriesAreKept(t *testing.T) {
	b, _, id := streamBoard(t)
	body := stageWith(`"pieces":4,"pieces_done":0,"pieces_working":0,"tries_allowed":5,"tries_left":0`) + "\n" +
		`{"agent_id":"a1","kind":"failure","text":"no","tries_allowed":20,"tries_left":20}` + "\n" +
		stageWith(`"pieces":50,"pieces_done":49`) + "\n" + streamGood + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	ls := streamLines(t, b, id)
	is := func(p *int, want int) bool { return p != nil && *p == want }
	if l := ls[0]; !is(l.Pieces, 4) || !is(l.PiecesDone, 0) || !is(l.PiecesWorking, 0) ||
		!is(l.TriesAllowed, 5) || !is(l.TriesLeft, 0) {
		t.Fatalf("first line %+v", l)
	}
	if l := ls[1]; !is(l.TriesAllowed, 20) || !is(l.TriesLeft, 20) || l.Pieces != nil {
		t.Fatalf("failure line %+v", l)
	}
	if l := ls[2]; l.PiecesWorking != nil || l.TriesAllowed != nil || l.TriesLeft != nil {
		t.Fatalf("fields left out were kept: %+v", l)
	}
	if l := ls[3]; !reflect.DeepEqual(l, board.WorkLine{AgentID: "a1", Kind: "step", Text: "Read the plan", Actor: "prog", At: l.At}) {
		t.Fatalf("a line without the fields changed: %+v", l)
	}
}

// Numbers that make no sense refuse the line, naming the field.
func TestPiecesAndTriesThatMakeNoSenseAreRefused(t *testing.T) {
	step := func(extra string) string { return `{"agent_id":"a1","kind":"step","text":"ok",` + extra + `}` }
	for _, c := range []struct{ name, line, want string }{
		{"negative pieces", stageWith(`"pieces":-1,"pieces_done":0`), "pieces"},
		{"no pieces at all", stageWith(`"pieces":0,"pieces_done":0`), "pieces"},
		{"negative done", stageWith(`"pieces":3,"pieces_done":-1`), "pieces_done"},
		{"negative working", stageWith(`"pieces":3,"pieces_done":0,"pieces_working":-1`), "pieces_working"},
		{"piece 5 of 3", stageWith(`"pieces":3,"pieces_done":4,"pieces_working":0`), "pieces_done"},
		{"done and working over", stageWith(`"pieces":3,"pieces_done":2,"pieces_working":2`), "pieces_working"},
		{"all done, working left out", stageWith(`"pieces":3,"pieces_done":3`), "pieces_working"},
		{"pieces alone", stageWith(`"pieces":3`), "pieces_done"},
		{"done alone", stageWith(`"pieces_done":1`), "pieces"},
		{"working alone", stageWith(`"pieces_working":1`), "pieces"},
		{"absurd pieces", stageWith(`"pieces":51,"pieces_done":0`), "pieces"},
		{"huge working", stageWith(`"pieces":3,"pieces_done":1,"pieces_working":9223372036854775807`), "pieces_working"},
		{"a number too big to read", stageWith(`"pieces":1e30,"pieces_done":0`), "pieces"},
		{"a part of a piece", stageWith(`"pieces":2.5,"pieces_done":0`), "pieces"},
		{"negative allowed", stageWith(`"tries_allowed":-1,"tries_left":0`), "tries_allowed"},
		{"no tries allowed", stageWith(`"tries_allowed":0,"tries_left":0`), "tries_allowed"},
		{"absurd tries", stageWith(`"tries_allowed":21,"tries_left":1`), "tries_allowed"},
		{"negative left", stageWith(`"tries_allowed":3,"tries_left":-1`), "tries_left"},
		{"left over allowed", stageWith(`"tries_allowed":3,"tries_left":4`), "tries_left"},
		{"allowed alone", stageWith(`"tries_allowed":3`), "tries_left"},
		{"left alone", stageWith(`"tries_left":3`), "tries_allowed"},
		{"pieces on another kind", `{"agent_id":"a1","kind":"failure","text":"no","pieces":3,"pieces_done":0}`, "pieces"},
		{"working on another kind", step(`"pieces_working":0`), "pieces_working"},
		{"tries on another kind", step(`"tries_allowed":3,"tries_left":3`), "tries_allowed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, _, id := streamBoard(t)
			err := b.PostWorkLines("demo", "prog", id, []byte(streamGood+"\n"+c.line))
			wantKind(t, err, board.Invalid)
			if !strings.Contains(err.Error(), "line 2") || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("refusal %q does not name line 2 and %q", err, c.want)
			}
			if ls := streamLines(t, b, id); len(ls) != 0 {
				t.Fatalf("kept %d lines from a refused batch, want none", len(ls))
			}
		})
	}
}

// The desk's piece follows the stage lines of the story the agent is on.
func TestAnAgentsStateCarriesThePiece(t *testing.T) {
	b, _, id := streamBoard(t)
	piece := func() string {
		t.Helper()
		all, err := b.AgentStates()
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range all {
			if st.AgentID == "a1" {
				return st.Piece
			}
		}
		t.Fatal("no agent a1")
		return ""
	}
	post := func(line string) {
		t.Helper()
		if err := b.PostWorkLines("demo", "prog", id, []byte(line+"\n")); err != nil {
			t.Fatal(err)
		}
	}
	post(stageWith(`"pieces":4,"pieces_done":1`))
	post(streamGood)
	if got := piece(); got != "Building task 2 of 3" {
		t.Fatalf("piece %q", got)
	}
	post(`{"agent_id":"a1","kind":"step","text":"claude is running the decide job on m"}`)
	if got := piece(); got != "" {
		t.Fatalf("a question names a build piece: %q", got)
	}
	post(`{"agent_id":"a1","kind":"stage","text":"ok","stage":"build","try":1}`)
	if got := piece(); got != "" {
		t.Fatalf("piece kept after a stage line without one: %q", got)
	}
	post(`{"agent_id":"a1","kind":"stage","text":"ok","stage":"review","try":1,"pieces":4,"pieces_done":1}`)
	if got := piece(); got != "" {
		t.Fatalf("a review names a build piece: %q", got)
	}
}
