package board

import (
	"fmt"
	"strings"
)

// A step of a run may be made of pieces, and may allow only so many tries. A
// program says both on its work lines; the board never makes either up.

const (
	// MaxStepPieces and MaxStepTries are the most a line may claim: far more
	// than a program plans, and few enough for a page to draw them all.
	MaxStepPieces = 50
	MaxStepTries  = 20

	// BuildStep is the build in RunHistory.Step's numbering.
	BuildStep = 2
)

// StepPieces is a step's pieces as a line told them: how many there are, how
// many are done and how many are being worked now.
type StepPieces struct{ Total, Done, Working int }

// StepTries is the tries a step allows and how many are left.
type StepTries struct{ Allowed, Left int }

// PieceWords names what is being built in a build made of pieces, whose last
// piece is the check of everything together. It is empty when the pieces do
// not tell: none being worked, or no tasks beside the check.
func PieceWords(p StepPieces) string {
	tasks := p.Total - 1
	switch {
	case tasks < 1 || p.Working < 1 || p.Done >= p.Total:
		return ""
	case p.Done == tasks:
		return "Checking everything together"
	}
	if n := min(p.Working, tasks-p.Done); n > 1 {
		return fmt.Sprintf("Building %d tasks at once", n)
	}
	return fmt.Sprintf("Building task %d of %d", p.Done+1, tasks)
}

// PieceDoneWords is PieceWords for a piece that has ended.
func PieceDoneWords(p StepPieces) string {
	words := PieceWords(p)
	if rest, ok := strings.CutPrefix(words, "Building "); ok {
		return "Built " + rest
	}
	return strings.Replace(words, "Checking", "Checked", 1)
}

// IsBuildJob says whether a job is part of the build, the step whose pieces
// are named. Reading a builder's claim is done at that step but is no piece of
// it.
func IsBuildJob(job string) bool {
	step, ok := jobSteps[job]
	return ok && step == BuildStep && job != claimJob
}

// stepPieces is the pieces a kept line carries, nil for none. Working left out
// means one.
func (l WorkLine) stepPieces() *StepPieces {
	if l.Pieces == nil || l.PiecesDone == nil {
		return nil
	}
	p := StepPieces{Total: *l.Pieces, Done: *l.PiecesDone, Working: 1}
	if l.PiecesWorking != nil {
		p.Working = *l.PiecesWorking
	}
	return &p
}

// stepTries is the tries a kept line carries, nil for none.
func (l WorkLine) stepTries() *StepTries {
	if l.TriesAllowed == nil || l.TriesLeft == nil {
		return nil
	}
	return &StepTries{Allowed: *l.TriesAllowed, Left: *l.TriesLeft}
}

// checkPiecesAndTries refuses a line whose pieces or tries make no sense,
// naming the field. Each number is checked on its own before any are added.
func checkPiecesAndTries(in streamLine, n int) error {
	stage := in.Kind == "stage"
	for _, f := range []struct {
		name  string
		given *int
	}{{"pieces", in.Pieces}, {"pieces_done", in.PiecesDone}, {"pieces_working", in.PiecesWorking}} {
		if f.given != nil && !stage {
			return refuse(Invalid, "line %d: %s is given only on a stage line", n, f.name)
		}
	}
	for _, f := range []struct {
		name  string
		given *int
	}{{"tries_allowed", in.TriesAllowed}, {"tries_left", in.TriesLeft}} {
		if f.given != nil && !stage && in.Kind != "failure" {
			return refuse(Invalid, "line %d: %s is given only on a stage or failure line", n, f.name)
		}
	}
	switch {
	case (in.Pieces == nil) != (in.PiecesDone == nil):
		return refuse(Invalid, "line %d: pieces and pieces_done are given together", n)
	case in.PiecesWorking != nil && in.Pieces == nil:
		return refuse(Invalid, "line %d: pieces_working is given only with pieces and pieces_done", n)
	case (in.TriesAllowed == nil) != (in.TriesLeft == nil):
		return refuse(Invalid, "line %d: tries_allowed and tries_left are given together", n)
	}
	if in.Pieces != nil {
		total, done, working := *in.Pieces, *in.PiecesDone, 1
		if in.PiecesWorking != nil {
			working = *in.PiecesWorking
		}
		switch {
		case total < 1 || total > MaxStepPieces:
			return refuse(Invalid, "line %d: pieces must be from 1 to %d", n, MaxStepPieces)
		case done < 0 || done > total:
			return refuse(Invalid, "line %d: pieces_done must be from 0 to pieces", n)
		case working < 0 || working > total-done:
			return refuse(Invalid, "line %d: pieces_working must be from 0, and no more than pieces less pieces_done (left out, it is 1)", n)
		}
	}
	if in.TriesAllowed != nil {
		switch allowed, left := *in.TriesAllowed, *in.TriesLeft; {
		case allowed < 1 || allowed > MaxStepTries:
			return refuse(Invalid, "line %d: tries_allowed must be from 1 to %d", n, MaxStepTries)
		case left < 0 || left > allowed:
			return refuse(Invalid, "line %d: tries_left must be from 0 to tries_allowed", n)
		}
	}
	return nil
}
