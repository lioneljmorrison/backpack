package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// A program may say, on the line that ends a job, how each check of the work
// came out. The run folds those into one list of where each check stands.

const (
	maxChecks    = 30
	maxCheckRuns = 20
	maxCheckName = 80
	maxCheckWhy  = 300
)

// How one try of a check came out, as a line says it.
const (
	RunPassed     = "passed"
	RunFailed     = "failed"
	RunSkipped    = "skipped"
	RunNotReached = "not_reached"
)

// Where a check stands in a run.
const (
	CheckPassed     = "passed"
	CheckFailing    = "failing"
	CheckSkipped    = "skipped"
	CheckNotReached = "not reached"
	// CheckNotChecked is a check the newest go left out, or a pass of code
	// that has changed since.
	CheckNotChecked = "not checked yet"
)

var (
	checkRuns   = []string{RunPassed, RunFailed, RunSkipped, RunNotReached}
	checkFields = []string{"name", "runs", "why"}
	runStates   = map[string]string{RunPassed: CheckPassed, RunFailed: CheckFailing,
		RunSkipped: CheckSkipped, RunNotReached: CheckNotReached}
)

// Check is one check as a line told it: how it came out on each try that was
// checked, oldest first, and why it last failed.
type Check struct {
	Name string   `json:"name"`
	Runs []string `json:"runs"`
	Why  string   `json:"why,omitempty"`
}

// CheckStatus is where one check stands in a run.
type CheckStatus struct {
	Name, State, Why string
	// Tries and Failures count the goes that passed or failed, and the failed
	// ones; InARow is the failures since it last passed.
	Tries, Failures, InARow int
}

// Struggling is true for a check that failed its last two goes or more.
func (c CheckStatus) Struggling() bool { return c.InARow >= 2 }

// parseChecks reads and checks the checks of line n, nil when none were sent.
// A refusal names the line and the field, never the text. Secrets are cut from
// each name and reason; a name that was nothing else is called by its place.
func parseChecks(raw json.RawMessage, kind string, n int, telegramToken string) ([]Check, error) {
	if raw == nil || string(raw) == "null" {
		return nil, nil
	}
	if kind != "result" && kind != "failure" {
		return nil, refuse(Invalid, "line %d: checks is given only on a result or failure line", n)
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil, refuse(Invalid, "line %d: checks is not a value it can hold", n)
	}
	if len(items) < 1 || len(items) > maxChecks {
		return nil, refuse(Invalid, "line %d: checks must hold from 1 to %d", n, maxChecks)
	}
	out := make([]Check, 0, len(items))
	for i, item := range items {
		at := fmt.Sprintf("line %d: checks[%d]", n, i+1)
		var fields map[string]json.RawMessage
		if json.Unmarshal(item, &fields) != nil {
			return nil, refuse(Invalid, "%s is not a value it can hold", at)
		}
		for name := range fields {
			if !slices.Contains(checkFields, name) {
				return nil, refuse(Invalid, "%s: unknown field %q", at, name)
			}
		}
		var c Check
		if err := json.Unmarshal(item, &c); err != nil {
			var wrong *json.UnmarshalTypeError
			if !errors.As(err, &wrong) {
				return nil, refuse(Invalid, "%s is not a value it can hold", at)
			}
			return nil, refuse(Invalid, "%s.%s is not a value it can hold", at, wrong.Field)
		}
		if strings.TrimSpace(c.Name) == "" {
			return nil, refuse(Invalid, "%s.name must not be empty", at)
		}
		for _, f := range []struct {
			name, text string
			most       int
		}{{"name", c.Name, maxCheckName}, {"why", c.Why, maxCheckWhy}} {
			switch {
			case utf8.RuneCountInString(f.text) > f.most:
				return nil, refuse(Invalid, "%s.%s is at most %d characters", at, f.name, f.most)
			case strings.ContainsAny(f.text, "\r\n"):
				return nil, refuse(Invalid, "%s.%s must be a single line", at, f.name)
			case plainText(f.text) != nil:
				return nil, refuse(Invalid, "%s.%s cannot contain control or invisible formatting characters", at, f.name)
			}
		}
		if len(c.Runs) < 1 || len(c.Runs) > maxCheckRuns {
			return nil, refuse(Invalid, "%s.runs must hold from 1 to %d", at, maxCheckRuns)
		}
		if slices.ContainsFunc(c.Runs, func(r string) bool { return !slices.Contains(checkRuns, r) }) {
			return nil, refuse(Invalid, "%s.runs must each be one of %s", at, strings.Join(checkRuns, ", "))
		}
		c.Name, c.Why = cutSecretShapes(c.Name, telegramToken), cutSecretShapes(c.Why, telegramToken)
		if strings.TrimSpace(c.Name) == "" {
			c.Name = fmt.Sprintf("Check %d", i+1)
		}
		if slices.ContainsFunc(out, func(o Check) bool { return o.Name == c.Name }) {
			return nil, refuse(Invalid, "%s.name is already in the list", at)
		}
		out = append(out, c)
	}
	return out, nil
}

// reportChecks folds one line's checks into where they stood: the line's in
// its order, then those it left out, which are no longer checked.
func reportChecks(had []CheckStatus, now []Check) []CheckStatus {
	out := make([]CheckStatus, 0, len(now))
	for _, c := range now {
		s := CheckStatus{Name: c.Name}
		if i := slices.IndexFunc(had, func(o CheckStatus) bool { return o.Name == c.Name }); i >= 0 {
			s = had[i]
		}
		failed := false
		for _, r := range c.Runs {
			s.State = runStates[r]
			switch r {
			case RunPassed:
				s.Tries, s.InARow = s.Tries+1, 0
			case RunFailed:
				s.Tries, s.Failures, s.InARow, failed = s.Tries+1, s.Failures+1, s.InARow+1, true
			}
		}
		if failed {
			s.Why = c.Why
		}
		out = append(out, s)
	}
	for _, s := range had {
		if !slices.ContainsFunc(now, func(c Check) bool { return c.Name == s.Name }) {
			s.State = CheckNotChecked
			out = append(out, s)
		}
	}
	return out
}

// changesCode says whether a job starting means earlier passes are of code
// that is no longer there: a build, or the tests written again. A build stage
// that says every piece is done starts none.
func changesCode(job string, l WorkLine) bool {
	if p := l.stepPieces(); p != nil && p.Working == 0 {
		return false
	}
	return job == stageJobs["build"] || job == stageJobs["tests"] || job == "writing and checking the tests"
}

// stalePasses marks every pass as not checked yet. The failures stay.
func stalePasses(checks []CheckStatus) {
	for i := range checks {
		if checks[i].State == CheckPassed {
			checks[i].State = CheckNotChecked
		}
	}
}
