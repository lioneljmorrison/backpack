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
	// AttemptRefused is a check that did its job and turned the tests down.
	AttemptRefused = "refused"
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
	Reason     string // why it failed or refused, in the program's words
	// Nth counts the goes at this job, or at this piece of it, since one last
	// ended well (done or refused), from 1.
	Nth int
	// Pieces is the pieces as they stood when it began, nil when the lines
	// named none.
	Pieces *StepPieces
	// Retried is true when another model was asked after this one.
	Retried bool
	// Note is its newest line saying how it is getting on.
	Note string

	// work is true once it has a line of its own beyond the opening of a stage
	// and its closing.
	work bool
	// overtaken is true when another agent began while it had not ended: a
	// stage with no work of its own was then only the frame round that work.
	overtaken bool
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
	// Pieces and Tries are the newest the lines said of Step, nil when none
	// did. Another step starts without them.
	Pieces *StepPieces
	Tries  *StepTries
	// Checks is where each check the lines named stands, in the order last
	// reported.
	Checks []CheckStatus
}

var (
	stageSteps = map[string]int{"plan": 0, "tests": 0, "build": 2, "check": 2, "review": 3, "pr": 4}
	jobSteps   = map[string]int{
		"planning the story": 0, "writing the tests": 0,
		"writing and checking the tests": 1, "checking the tests": 1,
		"building the change": 2, "running the checks": 2, claimJob: 2,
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
	// tryFailed ends a whole stage in failure, whichever agent's line it is on.
	tryFailed = regexp.MustCompile(`^.+, try \d+ failed: `)
	// sendLine says a try has nothing left to do but deliver a task already
	// written and checked: the engine's words today, and those it is to say.
	sendLine = regexp.MustCompile(`^(?:The tests are already written; only the send is left$|Sending the task to the build machine)`)
	// sendFailed is the engine's own words for a send that did not work: today's
	// and the older ones.
	sendFailed = regexp.MustCompile(`^.+, try \d+ failed: (?:the task could not be delivered to the build machine|send-task could not deliver or prove the task)\b`)
	retryLine  = regexp.MustCompile(`^Trying another model: (\S+?), (?:(second|third|fourth|fifth) attempt|attempt (\d+))$`)
	nthWords   = map[string]int{"second": 2, "third": 3, "fourth": 4, "fifth": 5}
)

// openStage is a program's newest stage, as its stage line opened it.
type openStage struct {
	key       heartbeatKey // the agent that opened it
	stage, at string
	from      int      // how many rows there were before it
	row       *Attempt // its opener's attempt
	sending   bool     // only the send is left of it
}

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
	low := wordsNow(strings.ToLower(text))
	if strings.HasPrefix(low, "refused the tests in ") {
		return "checking the tests"
	}
	for job, done := range jobsDone {
		done = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(done, " for"), " in"), " on")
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
	stages := map[string]*openStage{}    // each program's newest stage
	for _, l := range lines {
		// Read first: whatever the line is otherwise taken for, its checks are
		// a go of them.
		if len(l.Checks) > 0 {
			h.Checks = reportChecks(h.Checks, l.Checks)
		}
		k := heartbeatKey{l.Actor, l.AgentID}
		if l.Kind == "stage" {
			stageAt[k] = l.At
			stages[l.Actor] = &openStage{key: k, stage: l.Stage, at: l.At, from: len(rows)}
		}
		job := jobNamed(l)
		// Once the tests are being checked, the planning stage's own beat, under
		// whichever agent, is no job and says nothing of where the run is.
		if job == stageJobs["plan"] && h.Step == 1 {
			continue
		}
		// A send is one attempt, open until the stage ends: the line saying only
		// the send is left does not end it, and the stage's end is its end,
		// whichever agent's line that comes on.
		sent := false
		st := stages[l.Actor]
		if st != nil && st.row != nil {
			switch {
			case st.stage == "plan" && (l.Kind == "step" || l.Kind == "result") && sendLine.MatchString(l.Text):
				bare := st.row == rows[len(rows)-1] && st.row.End == "" && st.row.Model == "" && st.row.Job == stageJobs["plan"]
				if !st.sending && !bare {
					// Said after jobs of this try: the send is a row of its own.
					st.row = &Attempt{Actor: l.Actor, AgentID: st.key.agent,
						Start: l.At, Outcome: AttemptOpen}
					rows = append(rows, st.row)
					current[st.key] = st.row
				}
				st.sending, st.row.work, st.row.Note, st.row.Job = true, true, l.Text, sendJob
				h.Step = 1 // the tests are checked; the tries stay as said
				continue
			case !st.sending:
			case l.Kind == "step" && runningStep.MatchString(l.Text):
				st.sending = false // it is writing afresh
			case l.Kind == "step" && st.row.End == "":
				// A step said during the send, such as why it is sent again, is
				// part of it.
				st.row.Note = l.Text
				continue
			case EndsJob(l.Kind) && (k == st.key || closingLine.MatchString(l.Text) || tryFailed.MatchString(l.Text)):
				k, sent = st.key, true
			}
		}
		beat, heard := beats[k]
		if !heard {
			beat = &Heartbeat{}
			beats[k] = beat
		}
		// A still-working line from an agent whose job has ended, while another
		// is at work, is the program's beat for the stage that agent opened,
		// not a new job: a planner's stage holds the checker's job.
		if l.Kind == "still_running" && beat.Ended && othersAtWork(current, k) {
			continue
		}
		// What the line says of the step is read before any line is passed
		// over: a stage's closing line may be the one with the new count.
		step := h.Step
		if n, ok := stageSteps[l.Stage]; ok && l.Kind == "stage" {
			step = n
		}
		if n, ok := jobSteps[job]; ok {
			step = n
		}
		if step != h.Step {
			// Planning and checking the tests are one stage with one count of
			// tries.
			if h.Step < 0 || h.Step > 1 || step > 1 {
				h.Tries = nil
			}
			h.Step, h.Pieces = step, nil
		}
		if p := l.stepPieces(); p != nil {
			h.Pieces = p
		}
		if tr := l.stepTries(); tr != nil {
			h.Tries = tr
		}
		ends, closing := EndsJob(l.Kind), EndsJob(l.Kind) && closingLine.MatchString(l.Text)
		a := current[k]
		if a == nil && closing {
			continue // the close of a stage whose start is gone
		}
		began := beat.follow("run", l, heard || complete, l.At)
		retry := retryLine.FindStringSubmatch(l.Text)
		prev := a // the agent's attempt before this line
		if began {
			previous := a
			a = &Attempt{Actor: l.Actor, AgentID: l.AgentID, Start: beat.JobStart, Outcome: AttemptOpen}
			if retry != nil && previous != nil {
				previous.Retried = true
				a.Job, a.Pieces = previous.Job, previous.Pieces
			}
			// Whatever else was at work has been taken over from. A stage only
			// opened stays: its work may be this.
			for _, r := range rows {
				if r.Outcome == AttemptOpen && (r.work || r == previous) {
					r.Outcome = AttemptUnreported
				}
				if r.End == "" && (r.Actor != l.Actor || r.AgentID != l.AgentID) {
					r.overtaken = true
				}
			}
			a.Pieces = h.Pieces
			rows = append(rows, a)
			current[k] = a
			if l.Kind == "stage" {
				st.row = a
			}
		} else if ends && (a.End != "" || !a.work) && a != rows[len(rows)-1] && !endedWith.MatchString(l.Text) {
			// The stage closes after other agents' work: nothing to add, unless
			// it failed and none of that work says why.
			from := slices.Index(rows, a) + 1
			if st != nil {
				from = max(from, st.from)
			}
			later := rows[from:]
			if l.Kind == "failure" && !slices.ContainsFunc(later, func(r *Attempt) bool {
				return r.Outcome == AttemptFailed || r.Outcome == AttemptStopped
			}) {
				rows = append(rows, stageFailure(l, st, beat.Stage, stageAt[k]))
			}
			continue
		} else if st != nil && !sent && a == rows[len(rows)-1] && a.endedWell() &&
			a.Job != stageJobs[st.stage] && l.Kind == "failure" &&
			(tryFailed.MatchString(l.Text) || closingLine.MatchString(l.Text)) {
			// The job ended well and the stage then failed: each is said.
			rows = append(rows, stageFailure(l, st, beat.Stage, stageAt[k]))
			continue
		}
		if job == "" && ends {
			job = jobSaid(l.Text)
		}
		was := a.Job
		if job != "" {
			a.Job = job
		} else if a.Job == "" {
			a.Job = beat.Job
		}
		if !ends && changesCode(a.Job, l) {
			// A line heard after a job that ended well is only a trailing one,
			// unless it says that work is starting.
			announced := l.Kind == "stage" || retry != nil || l.Kind == "step" && runningStep.MatchString(l.Text)
			if began && (announced || prev == nil || !prev.endedWell()) || !began && a.Job != was {
				stalePasses(h.Checks)
			}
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
			if sent {
				a.End = l.At
			}
			if a.Job == stageJobs["plan"] && sendFailed.MatchString(l.Text) {
				a.Job = sendJob
			}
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

// stageFailure is the row for a stage that failed beyond the jobs done in it,
// under the agent that opened it; with no stage line kept, under the agent
// that said so.
func stageFailure(l WorkLine, st *openStage, stage, stageStart string) *Attempt {
	agent := l.AgentID
	if st != nil {
		agent, stage, stageStart = st.key.agent, st.stage, st.at
	}
	job := stageJobs[stage]
	if sendFailed.MatchString(l.Text) {
		job = sendJob
	}
	return &Attempt{Actor: l.Actor, AgentID: agent, Job: job, Start: l.At, End: l.At,
		Outcome: AttemptFailed, Reason: l.Text, work: true, stageFailed: true, stageStart: stageStart}
}

// othersAtWork says whether an agent other than k has an open attempt with
// work of its own.
func othersAtWork(current map[heartbeatKey]*Attempt, k heartbeatKey) bool {
	for other, a := range current {
		if other != k && a.Outcome == AttemptOpen && a.work {
			return true
		}
	}
	return false
}

// endedWell says whether the agent finished its job: a refusal is a finished
// check.
func (a Attempt) endedWell() bool {
	return a.Outcome == AttemptDone || a.Outcome == AttemptRefused
}

// end puts an end line on the attempt. A later end keeps the first end's time
// and a failure or refusal already remembered.
func (a *Attempt) end(l WorkLine, at string, closing bool) {
	a.End = at
	if m := endedWith.FindStringSubmatch(l.Text); m != nil {
		a.Model, a.work = shortModel(m[1]), true
	}
	if !closing {
		a.work = true
	}
	why, refused := refusal(l)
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
	case refused:
		a.Outcome, a.Reason = AttemptRefused, why
	case a.Outcome == AttemptRefused:
	case stoppedLine.MatchString(l.Text):
		a.Outcome = AttemptStopped
	case a.Outcome != AttemptStopped:
		a.Outcome = AttemptDone
	}
}

// SamePiece says whether two attempts are goes at the same thing: the same
// job, and the same piece of it when the lines named one.
func (a Attempt) SamePiece(b Attempt) bool {
	piece := func(p *StepPieces) int {
		if p == nil {
			return 0
		}
		return p.Done + 1
	}
	return a.Job == b.Job && piece(a.Pieces) == piece(b.Pieces)
}

// attemptsShown drops the rows that are only a stage round other agents' work,
// and numbers the goes at each job since one last succeeded. A go that only
// stopped used no try, so none is numbered by it.
func attemptsShown(rows []*Attempt) []Attempt {
	out := []Attempt{}
	for i, a := range rows {
		if !a.work && a.overtaken && i < len(rows)-1 {
			continue
		}
		if a.Nth == 0 {
			a.Nth = 1
			for j := len(out) - 1; j >= 0; j-- {
				if out[j].SamePiece(*a) && out[j].Outcome != AttemptStopped {
					if !out[j].endedWell() {
						a.Nth = out[j].Nth + 1
					}
					break
				}
			}
		}
		out = append(out, *a)
	}
	return out
}
