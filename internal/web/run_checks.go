package web

import (
	"fmt"
	"slices"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The run's list of checks: where each stands now, how many goes it took and,
// for one that is failing or struggling, why.

// runCheck is one check of the run's list.
type runCheck struct {
	Mark, Tone, Name, State, Goes, Why string
	Struggling                         bool
}

// checkLooks is each state's mark, its words and its colour. The words say the
// state; the mark and the colour only repeat it.
var checkLooks = map[string]struct{ mark, words, tone string }{
	board.CheckPassed:     {"✓", "Passed", "ok"},
	board.CheckFailing:    {"✕", "Failing", "bad"},
	board.CheckSkipped:    {"–", "Skipped", ""},
	board.CheckNotReached: {"○", "Not reached", ""},
	board.CheckNotChecked: {"?", "Not checked yet", ""},
}

// runChecks is the list as shown: the struggling first, then the others
// failing, then the rest, each as reported. incomplete says older lines were
// dropped, so no count is exact.
func runChecks(checks []board.CheckStatus, incomplete bool) []runCheck {
	rank := func(c board.CheckStatus) int {
		switch {
		case c.Struggling():
			return 0
		case c.State == board.CheckFailing:
			return 1
		}
		return 2
	}
	sorted := slices.Clone(checks)
	slices.SortStableFunc(sorted, func(a, b board.CheckStatus) int { return rank(a) - rank(b) })
	out := make([]runCheck, 0, len(sorted))
	for _, c := range sorted {
		look := checkLooks[c.State]
		r := runCheck{Mark: look.mark, Tone: look.tone, Name: c.Name, State: look.words,
			Struggling: c.Struggling(), Goes: checkGoes(c, incomplete)}
		if c.Struggling() || c.State == board.CheckFailing {
			r.Mark, r.Tone, r.Why = checkLooks[board.CheckFailing].mark, "bad", c.Why
		}
		out = append(out, r)
	}
	return out
}

// checkGoes is a check's tries in words, empty when there is nothing to add to
// its state.
func checkGoes(c board.CheckStatus, incomplete bool) string {
	passed := c.State == board.CheckPassed
	switch {
	case incomplete && c.Struggling():
		return "failed more than once in a row"
	case c.Struggling():
		return fmt.Sprintf("failed %d times in a row", c.InARow)
	case c.Failures == 0:
		switch {
		case incomplete || !passed:
			return ""
		case c.Tries == 1:
			return "passed first time"
		}
		return fmt.Sprintf("passed all %d times", c.Tries)
	}
	failed := fmt.Sprintf("failed %d times", c.Failures)
	switch {
	case incomplete:
		failed = "failed"
	case c.Failures == 1:
		failed = "failed once"
	}
	switch {
	case passed:
		return failed + ", then passed"
	case c.State != board.CheckFailing:
		return failed + " before"
	case incomplete:
		return ""
	}
	return failed
}
