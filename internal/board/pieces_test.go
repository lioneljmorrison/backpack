package board

import (
	"testing"
)

// Everything here is invented: the agents and the lines.

// piece is a stage line of a build made of pieces; nil leaves a field out.
func pieces(l WorkLine, total, done int, working ...int) WorkLine {
	l.Pieces, l.PiecesDone = &total, &done
	if len(working) > 0 {
		l.PiecesWorking = &working[0]
	}
	return l
}

func tries(l WorkLine, allowed, left int) WorkLine {
	l.TriesAllowed, l.TriesLeft = &allowed, &left
	return l
}

func wantStep(t *testing.T, h RunHistory, p *StepPieces, tr *StepTries) {
	t.Helper()
	if (h.Pieces == nil) != (p == nil) || p != nil && *h.Pieces != *p {
		t.Fatalf("pieces %+v, want %+v", h.Pieces, p)
	}
	if (h.Tries == nil) != (tr == nil) || tr != nil && *h.Tries != *tr {
		t.Fatalf("tries %+v, want %+v", h.Tries, tr)
	}
}

// With no fields there is nothing to show: no number is made up.
func TestARunWithNoPiecesOrTriesHasNone(t *testing.T) {
	wantStep(t, WalkRun(runLines("builder|stage|build:3 Building the change, try 3"), true), nil, nil)
}

// The newest line says how many pieces there are: a task planned again
// changes the count, and working left out means one.
func TestTheNewestLineSaysThePieces(t *testing.T) {
	ls := runLines("builder|stage|build:1 Building", "builder|result|Built one", "builder|stage|build:1 Building")
	ls[0] = tries(pieces(ls[0], 4, 0), 5, 5)
	ls[2] = pieces(ls[2], 6, 1)
	wantStep(t, WalkRun(ls, true), &StepPieces{Total: 6, Done: 1, Working: 1}, &StepTries{Allowed: 5, Left: 5})
}

// A failure empties a heart, and the stage's closing line and another agent's
// lines after it keep it empty.
func TestALostTryStaysThroughLaterLines(t *testing.T) {
	ls := runLines("planner|stage|build:1 Building", "builder|step|Writing", "builder|failure|The build failed",
		"planner|failure|Building, try 1 finished", "checker|step|Reading")
	ls[0] = tries(pieces(ls[0], 3, 1), 5, 5)
	ls[2] = tries(ls[2], 5, 4)
	wantStep(t, WalkRun(ls, true), &StepPieces{Total: 3, Done: 1, Working: 1}, &StepTries{Allowed: 5, Left: 4})
}

// A closing line whose stage start is gone still carries the count.
func TestAClosingLineAloneCarriesTries(t *testing.T) {
	ls := runLines("builder|stage|build:1 Building", "planner|failure|Building, try 1 finished")
	ls[1] = tries(ls[1], 3, 2)
	wantStep(t, WalkRun(ls, true), nil, &StepTries{Allowed: 3, Left: 2})
}

// Hearts and pieces belong to one step: the next starts without them, and a
// step entered again starts from its own newest line.
func TestAStepEnteredAgainStartsAfresh(t *testing.T) {
	ls := runLines("builder|stage|build:1 Building", "reviewer|stage|review:1 Reviewing")
	ls[0] = tries(pieces(ls[0], 3, 2), 5, 1)
	wantStep(t, WalkRun(ls, true), nil, nil)

	ls = runLines("builder|stage|build:1 Building", "reviewer|stage|review:1 Reviewing", "builder|stage|build:2 Building")
	ls[0] = tries(pieces(ls[0], 3, 2), 5, 1)
	wantStep(t, WalkRun(ls, true), nil, nil)

	ls[2] = tries(ls[2], 4, 4)
	wantStep(t, WalkRun(ls, true), nil, &StepTries{Allowed: 4, Left: 4})
}

// Each piece's build is its first attempt; only doing the same piece again is
// a second.
func TestAttemptsAreNumberedWithinAPiece(t *testing.T) {
	ls := runLines("builder|stage|build:1 Building", "builder|result|Built the change in 2 min with m",
		"builder|stage|build:1 Building", "builder|failure|Building the change failed after 2 s with m: no",
		"builder|stage|build:2 Building")
	ls[0], ls[2], ls[4] = pieces(ls[0], 3, 0), pieces(ls[2], 3, 1), pieces(ls[4], 3, 1)
	wantRows(t, WalkRun(ls, true),
		"builder: building the change #1 m done",
		"builder: building the change #1 m failed",
		"builder: building the change #2  open")
}

func TestThePieceInWords(t *testing.T) {
	for _, c := range []struct {
		p    StepPieces
		want string
	}{
		{StepPieces{4, 0, 1}, "Building task 1 of 3"},
		{StepPieces{4, 1, 1}, "Building task 2 of 3"},
		{StepPieces{4, 1, 2}, "Building 2 tasks at once"},
		{StepPieces{4, 3, 1}, "Checking everything together"},
		{StepPieces{4, 2, 2}, "Building task 3 of 3"},
		{StepPieces{4, 4, 0}, ""},
		{StepPieces{4, 2, 0}, ""},
		{StepPieces{1, 0, 1}, ""},
	} {
		if got := PieceWords(c.p); got != c.want {
			t.Errorf("%+v says %q, want %q", c.p, got, c.want)
		}
	}
}
