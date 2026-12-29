package board

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// How one attempt stands.
const (
	AttemptOpen    = "open"    // no end was reported and nothing came after
	AttemptDone    = "done"    // it ended with a result
	AttemptFailed  = "failed"  // it ended with a failure
	AttemptStopped = "stopped" // it was stopped part-way, not by a fault
	// AttemptUnreported is one that later work took over from without an end.
	AttemptUnreported = "unreported"
)

// Attempt is one agent's go at one job on a story, as its kept lines tell it.
type Attempt struct {
	Actor, AgentID string
	// Job is what was being done, in plain words.
	Job   string
	Model string
	// Start and End are the times of the job's first line and first end; Start
	// is empty when the history cannot tell.
	Start, End string
	Outcome    string
	Reason     string // why it failed, in the program's words
	// Nth counts the goes at this job, from 1.
	Nth int
	// Retried is true when another model was asked after this one.
	Retried bool
	// Note is its newest line saying how it is getting on.
	Note string

	// work is true once it has a line of its own beyond the opening of a stage
	// and its closing.
	work bool
	// stageFailed marks the failure added for a stage whose work other agents
	// did: its Start and End are the failure's own moment, while the summary
	// times it from stageStart.
	stageFailed bool
	// stageStart is the time of this agent's latest stage line, for the
	// summary's time on the failure stageFailed marks. It is empty when no
	// stage line of this agent was kept.
	stageStart string
}

// RunHistory is a story's run as its kept lines tell it.
type RunHistory struct {
	Attempts []Attempt // oldest first
	// Incomplete is true when the size limit dropped older lines.
	Incomplete bool
	// First and Last are the times of the oldest and newest kept line; First
	// is empty when older lines are gone.
	First, Last string
	// Step is how far it has got: 0 plan, 1 check tests, 2 build, 3 review,
	// 4 pull request, and -1 when no line says.
	Step int
}

var (
	stageSteps = map[string]int{"plan": 0, "tests": 0, "build": 2, "check": 2, "review": 3, "pr": 4}
	jobSteps   = map[string]int{
		"planning the story": 0, "writing the tests": 0,
		"writing and checking the tests": 1, "checking the tests": 1,
		"building the change": 2, "running the checks": 2,
		"looking for defects": 3, "reviewing the build": 3,
		"publishing the pull request": 4, "arranging the merge": 4,
	}

	runningOn = regexp.MustCompile(`\bis running the \w+ job on (\S+)`)
	// endedWith is the model an attempt's own end line names.
	endedWith   = regexp.MustCompile(`\b(?:in|after) \d+ (?:s|min) with ([^\s:]+)`)
	failedWhy   = regexp.MustCompile(`\b(?:in|after) \d+ (?:s|min) with [^\s:]+: (.+)$`)
	stoppedLine = regexp.MustCompile(`\bstopped after \d+ (?:s|min)\b`)
	// closingLine ends a whole stage, under the agent that opened it.
	closingLine = regexp.MustCompile(`^(?:.+, try \d+ finished|The job was interrupted)$`)
	retryLine   = regexp.MustCompile(`^Trying another model: (\S+?), (?:(second|third|fourth|fifth) attempt|attempt (\d+))$`)
	nthWords    = map[string]int{"second": 2, "third": 3, "fourth": 4, "fifth": 5}
)

// Run reads a story's run from its kept lines. It reads no graph.
func (b *Board) Run(ws, id string) (RunHistory, error) {
	if b.files == nil {
		return RunHistory{}, fmt.Errorf("read the run: no files directory")
	}
	// The count of every line posted is read first: read after the lines, an
	// append in between would look like dropped lines.
	posted, recordErr := b.files.ReadStreamRecord(ws, id)
	data, err := b.files.ReadWorkLines(ws, id)
	if err != nil {
		return RunHistory{}, err
	}
	lines := parseWorkLines(data)
	return WalkRun(lines, recordErr != nil || posted <= len(lines)), nil
}

// jobSaid is the job an attempt's own end line names, such as "Checked the
// tests in 17 min with m" or "Checking the tests failed after 20 s with m".
func jobSaid(text string) string {
	low := strings.ToLower(text)
	for job, done := range jobsDone {
		done = strings.TrimSuffix(strings.TrimSuffix(done, " for"), " in")
		if strings.HasPrefix(low, done+" in ") || strings.HasPrefix(low, job+" failed after ") ||
			strings.HasPrefix(low, job+" stopped after ") {
			return job
		}
	}
	return ""
}

// shortModel is a model's name without the providers it came through or the
// free mark.
func shortModel(model string) string {
	return strings.TrimSuffix(model[strings.LastIndex(model, "/")+1:], ":free")
}

// WalkRun turns a story's lines, oldest first, into its attempts. complete
// says no older line was dropped. Where a job starts and ends is follow's
// rule, the one the desks and alarms read, kept here per agent.
func WalkRun(lines []WorkLine, complete bool) RunHistory {
	h := RunHistory{Incomplete: !complete, Step: -1}
	if len(lines) == 0 {
		return h
	}
	h.Last = lines[len(lines)-1].At
	if complete {
		h.First = lines[0].At
	}
	var rows []*Attempt
	beats := map[heartbeatKey]*Heartbeat{}
	current := map[heartbeatKey]*Attempt{}
	stageAt := map[heartbeatKey]string{} // each agent's latest stage line
	for _, l := range lines {
		k := heartbeatKey{l.Actor, l.AgentID}
		if l.Kind == "stage" {
			stageAt[k] = l.At
		}
		beat, heard := beats[k]
		if !heard {
			beat = &Heartbeat{}
			beats[k] = beat
		}
		ends, closing := EndsJob(l.Kind), EndsJob(l.Kind) && closingLine.MatchString(l.Text)
		a := current[k]
		if a == nil && closing {
			continue // the close of a stage whose start is gone
		}
		began := beat.follow("run", l, heard || complete, l.At)
		job := jobNamed(l)
		if n, ok := stageSteps[l.Stage]; ok && l.Kind == "stage" {
			h.Step = n
		}
		if n, ok := jobSteps[job]; ok {
			h.Step = n
		}
		retry := retryLine.FindStringSubmatch(l.Text)
		if began {
			previous := a
			a = &Attempt{Actor: l.Actor, AgentID: l.AgentID, Start: beat.JobStart, Outcome: AttemptOpen}
			if retry != nil && previous != nil {
				previous.Retried = true
				a.Job = previous.Job
			}
			// Whatever else was at work has been taken over from. A stage only
			// opened stays: its work may be this.
			for _, r := range rows {
				if r.Outcome == AttemptOpen && (r.work || r == previous) {
					r.Outcome = AttemptUnreported
				}
			}
			rows = append(rows, a)
			current[k] = a
		} else if ends && (a.End != "" || !a.work) && a != rows[len(rows)-1] && !endedWith.MatchString(l.Text) {
			// The stage closes after other agents' work: nothing to add, unless
			// it failed and none of that work says why.
			later := rows[slices.Index(rows, a)+1:]
			if l.Kind == "failure" && !slices.ContainsFunc(later, func(r *Attempt) bool {
				return r.Outcome == AttemptFailed || r.Outcome == AttemptStopped
			}) {
				rows = append(rows, &Attempt{Actor: l.Actor, AgentID: l.AgentID, Job: stageJobs[beat.Stage],
					Start: l.At, End: l.At, Outcome: AttemptFailed, Reason: l.Text, work: true,
					stageFailed: true, stageStart: stageAt[k]})
			}
			continue
		}
		if job == "" && ends {
			job = jobSaid(l.Text)
		}
		if job != "" {
			a.Job = job
		} else if a.Job == "" {
			a.Job = beat.Job
		}
		if m := runningOn.FindStringSubmatch(l.Text); m != nil && l.Kind == "step" {
			a.Model = shortModel(m[1])
		}
		switch {
		case retry != nil:
			a.Model, a.work = shortModel(retry[1]), true
			a.Nth, _ = strconv.Atoi(retry[3])
			if retry[2] != "" {
				a.Nth = nthWords[retry[2]]
			}
		case ends:
			a.end(l, beat.JobEnd, closing)
		case l.Kind != "stage" && l.Kind != "still_running":
			a.work = true
		}
		if (l.Kind == "still_running" || l.Kind == "step") && retry == nil && !runningOn.MatchString(l.Text) {
			a.Note = l.Text
		}
	}
	h.Attempts = attemptsShown(rows)
	return h
}

// end puts an end line on the attempt. A later end keeps the first end's time
// and a failure already remembered.
func (a *Attempt) end(l WorkLine, at string, closing bool) {
	a.End = at
	if m := endedWith.FindStringSubmatch(l.Text); m != nil {
		a.Model, a.work = shortModel(m[1]), true
	}
	if !closing {
		a.work = true
	}
	switch {
	case l.Kind == "failure":
		reason := l.Text
		if m := failedWhy.FindStringSubmatch(l.Text); m != nil {
			reason = m[1]
		}
		// The engine's own reason stands over the stage's later close.
		if a.Outcome != AttemptFailed || !closing {
			a.Reason = reason
		}
		a.Outcome = AttemptFailed
	case a.Outcome == AttemptFailed:
	case stoppedLine.MatchString(l.Text):
		a.Outcome = AttemptStopped
	case a.Outcome != AttemptStopped:
		a.Outcome = AttemptDone
	}
}

// attemptsShown drops the rows that are only a stage opening and closing round
// other agents' work, and numbers the goes at each job.
func attemptsShown(rows []*Attempt) []Attempt {
	out := []Attempt{}
	goes := map[string]int{}
	for i, a := range rows {
		if !a.work && i < len(rows)-1 {
			continue
		}
		goes[a.Job]++
		if a.Nth == 0 {
			a.Nth = goes[a.Job]
		}
		out = append(out, *a)
	}
	return out
}
