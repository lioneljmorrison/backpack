package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A run is one story a program is working, told as one panel: what it is doing
// now, for how long, whether it needs the person, how far it has got and every
// attempt. It is built from the story and its kept lines alone, so it is the
// same after a restart, and the page and the pushed events render it with one
// template.

// runsEvery is the least time between two pushes of the panels to one page,
// however fast lines arrive. Tests shorten it.
var runsEvery = time.Second

var runStepNames = []string{"Plan", "Check tests", "Build", "Review", "Pull request", "Merged"}

// jobPast is each job as a finished attempt's row says it.
var jobPast = map[string]string{
	"planning the story":              "Planned the story",
	"sending the task to the builder": "Sent the task to the builder",
	"writing the tests":               "Wrote the tests",
	"writing and checking the tests":  "Wrote and checked the tests",
	"checking the tests":              "Checked the tests",
	"building the change":             "Built the change",
	"running the checks":              "Ran the checks",
	"reviewing the build":             "Reviewed the build",
	"publishing the pull request":     "Published the pull request",
	"arranging the merge":             "Arranged the merge",
	"looking for defects":             "Looked for defects",
	"checking the builder's claim":    "Checked the builder's claim",
	"judging the build":               "Judged the build",
	"writing a question":              "Wrote a question",
	"working out a rescue":            "Worked out a rescue",
}

// runView is what the run template is given.
type runView struct {
	WS, WSName, ID, Title string
	// Now is the status line; Since, when set, is what its time counts from.
	Now, Since, Elapsed string
	Join                string // what stands between Now and its time
	Until               *stamp // the time Now ends on, nil when it names none
	Detail              string
	// Need is the chip, and Tone its class: "calm", "warn" or "ask".
	Need, Tone string
	NeedsYou   bool
	// Started is when the first kept line was, empty when unknown.
	Started, StartedAgo string
	Steps               []runStep
	// Split is true when a step is shown in pieces, and Hearts is nil when the
	// lines said nothing of tries.
	Split  bool
	Hearts *runHearts
	Rows   []runRow
	// Checks is where each check stands, the struggling first.
	Checks     []runCheck
	Incomplete bool
	// Question is the open question the panel puts, nil when there is none
	// or the page asks it elsewhere.
	Question *board.Question
	PRURL    string
	// Held is true when a person paused the story, which the heading counts,
	// and Resume when the panel offers to undo it. OnStory is true on the
	// story's own page, which a press comes back to.
	Held, Resume, OnStory bool
	byViewer              bool
}

// runStep is one step of the bar. A step made of pieces has one class for each
// in Pieces, Count says which is being worked and Label says it in words.
type runStep struct {
	Name, Class  string
	Pieces       []string
	Count, Label string
}

// runHearts is the tries left on the current step: a heart for each allowed,
// true while it is left.
type runHearts struct {
	Left  []bool
	Label string
	None  bool
}

// runRow is one attempt.
type runRow struct {
	At, Heard                            *stamp // Heard is the time Result ends on
	What, Who, Took, Since, Result, Tone string
}

// runInput is everything a run is told from.
type runInput struct {
	ws, wsName string
	story      board.Story
	history    board.RunHistory
	unread     bool // its lines could not be read
	connected  bool // the story's program is connected
	pause      *board.ProgramPause
	actor      string // the program working it
	// asked is what the story keeps of a pause, and viewer who is reading.
	asked  board.InstructionView
	viewer string
	names  map[string]string // program + "/" + agent id → name
	now    time.Time
}

// runActor is the program whose run a story is, and whether it is one: a story
// in progress that a program took, one a program sent to review, or one put on
// hold out of either. A story a person works has no run.
func runActor(s board.Story, h board.RunHistory, unread bool) (string, bool) {
	worked := func(actor string) bool {
		return unread || slices.ContainsFunc(h.Attempts, func(a board.Attempt) bool { return a.Actor == actor })
	}
	switch s.Status {
	case board.InProgress:
		return s.TakenBy, s.TakenBy != ""
	case board.InReview:
		return s.MovedBy, s.MovedBy != "" && worked(s.MovedBy)
	case board.OnHold:
		if s.HeldFrom != board.InProgress && s.HeldFrom != board.InReview {
			return "", false
		}
		if n := len(h.Attempts); n > 0 {
			return h.Attempts[n-1].Actor, true
		}
		return "", unread
	}
	return "", false
}

// finished says whether a story's work is over: its lines are gone, and what
// is left of its run is kept with it.
func finished(s board.Story) bool {
	return s.Status == board.Merged || s.Status == board.Released || s.Status == board.Closed
}

// buildRun tells the run, and when its words next change without an event: the
// moment a quiet run counts as silent. The zero time means never.
func buildRun(in runInput) (runView, time.Time) {
	s, h, now := in.story, in.history, in.now
	v := runView{WS: in.ws, WSName: in.wsName, ID: s.ID, Title: s.Title, Incomplete: h.Incomplete,
		Need: "Nothing needs you", Tone: "calm", PRURL: s.PRURL}
	var next time.Time
	since := func(at string) {
		if t, err := time.Parse(time.RFC3339, at); err == nil {
			v.Join, v.Since, v.Elapsed = ", ", at, spanText(now.Sub(t))
		}
	}
	since2 := func(at string) string {
		t, err := time.Parse(time.RFC3339, at)
		if err != nil {
			return ""
		}
		return spanText(now.Sub(t))
	}
	needs := func(chip string) { v.Need, v.Tone, v.NeedsYou = chip, "warn", true }

	var last *board.Attempt
	if n := len(h.Attempts); n > 0 {
		last = &h.Attempts[n-1]
	}
	lastJob := ""
	if last != nil {
		lastJob = jobOrStory(last.Job)
	}
	heard, heardErr := time.Parse(time.RFC3339, h.Last)
	silent := heardErr == nil && now.Sub(heard) >= silentAfter
	open := last != nil && last.Outcome == board.AttemptOpen
	// A wait is known when the engine says what for, and stands until
	// silentAfter past the time it gave, if it gave one.
	until, untilErr := time.Parse(time.RFC3339, s.WaitingUntil)
	waits := s.Status == board.InProgress && s.Activity == "waiting" && s.WaitingOn != "" &&
		(untilErr != nil || now.Sub(until) < silentAfter)
	// working is the one state in which the last attempt is shown as running.
	working := false
	lastResult := "No end reported"
	var lastHeard *stamp
	watch := func() {
		if heardErr == nil && !silent {
			next = heard.Add(silentAfter)
		}
	}
	gone := func() {
		v.Now = "Lost contact with " + in.actor
		since(h.Last)
		v.Detail = "Backpack puts its stories back in the backlog if it stays away."
		if lastJob != "" {
			v.Detail = "It was " + lastJob + " when last heard. " + v.Detail
		}
		needs("Needs you")
		lastResult = "Not finished"
	}
	// silence counts up on an open page, as the other times do.
	silence := func() {
		v.Now = "Nothing heard"
		if heardErr == nil {
			v.Now = "Nothing heard for"
			since(h.Last)
			v.Join = " "
		}
		v.Detail = "Last heard: " + lastJob + "."
		v.Need, v.Tone = "Gone quiet", "warn"
	}
	// wait says what the story waits for: nothing is wrong with a run that says
	// nothing while it does. One whose last try failed says so, as a warning.
	wait := func() {
		v.Now = "Waiting for " + s.WaitingOn
		if !until.IsZero() {
			next = until.Add(silentAfter)
		}
		if last == nil || last.Outcome != board.AttemptFailed {
			if !until.IsZero() {
				v.Now += ", until"
				v.Until = clockStamp(until, now)
			}
			return
		}
		what := sentence(lastJob)
		if piece := pieceNow(h, last); piece != "" {
			what = piece
		}
		v.Now = what + " failed"
		if !until.IsZero() {
			v.Now += ", trying again at"
			v.Until = clockStamp(until, now)
		}
		if reason := strings.TrimSuffix(last.Reason, "."); reason != "" {
			v.Detail = sentence(reason) + ". "
		}
		v.Detail += "Waiting for " + s.WaitingOn + "."
		v.Need, v.Tone = "Trying again", "warn"
	}
	work := func() {
		if silent {
			silence()
			lastResult = "Nothing heard since"
			lastHeard = hmStamp(heard)
			return
		}
		working = true
		watch()
		v.Now = sentence(lastJob) + ordinalOf(h.Attempts, len(h.Attempts)-1)
		if piece := pieceNow(h, last); piece != "" {
			v.Now = piece
		}
		since(last.Start)
		var parts []string
		if before := attemptBefore(h.Attempts); before != nil && last.Nth > 1 {
			switch {
			case before.Retried:
				which := "The first attempt"
				if last.Nth > 2 {
					which = "An earlier attempt"
				}
				parts = append(parts, which+" failed, so another model is trying.")
			case before.Outcome == board.AttemptUnreported:
				// The job's start was sent again with no end between.
				parts = append(parts, "The engine started again during this step.")
			}
		}
		if n := progressNote(last.Note); n != "" {
			parts = append(parts, n)
		}
		v.Detail = strings.Join(parts, " ")
	}

	// by is who paused the story, as its words say it; empty when unnamed.
	by := ""
	switch in.asked.PausedBy {
	case "":
	case in.viewer:
		by = " by you"
	default:
		by = " by " + in.asked.PausedBy
	}
	// unconfirmed is a pause the program has not yet said it took.
	unconfirmed := slices.ContainsFunc(in.asked.Open, func(i board.Instruction) bool { return i.Kind == board.Pause })
	paused := s.Status == board.InProgress && in.asked.Paused
	v.Held, v.Resume, v.byViewer = paused, paused, in.asked.PausedBy == in.viewer
	// add puts a sentence after what the detail already says.
	add := func(words string) { v.Detail = strings.TrimSpace(v.Detail + " " + words) }
	// pausing is a step still running, or a pause not yet confirmed; the next
	// step is held.
	pausing := func() {
		v.Now, v.Need, v.Since = "Pausing after this step", "Paused"+by, ""
		if working {
			what := sentence(lastJob)
			if piece := pieceNow(h, last); piece != "" {
				what = piece
			}
			add(what + " is still running.")
			return
		}
		add(in.actor + " has not confirmed it yet.")
	}

	switch {
	case s.Status == board.Merged || s.Status == board.Released:
		v.Now = "Merged"
	case s.Status == board.Closed:
		v.Now = "Closed"
	case s.Status == board.Backlog || s.Status == board.Proposed:
		v.Now = "In the backlog, no run going"
	case s.Question != nil && s.Question.State == board.QuestionOpen:
		v.Now = "Waiting for your answer"
		since(s.Question.AskedAt)
		v.Detail = "The run cannot go on until you answer."
		v.Question = s.Question
		needs("Needs your answer")
		v.Tone = "ask"
		lastResult = "Stopped for your answer"
		// A question asked before the pause was confirmed: it is asked
		// first, and there is nothing to resume while it stands.
		if unconfirmed && in.asked.Paused {
			who := "You"
			if in.asked.PausedBy != in.viewer {
				who = in.asked.PausedBy
			}
			add(who + " also asked to pause it.")
		}
	case s.Status == board.OnHold:
		v.Now, v.Detail = "On hold", s.HoldReason
		needs("Needs you")
	case s.Status == board.InProgress && in.pause != nil:
		v.Now = "Paused: " + in.actor + " cannot work"
		since(in.pause.Since)
		if len(in.pause.Problems) > 0 {
			v.Detail = in.pause.Problems[0].Text
		}
		needs("Needs you")
		lastResult = "Not finished"
		if paused {
			add("Also paused" + by + ".")
		}
	case s.Status == board.InProgress && !in.connected:
		gone()
		if paused {
			add("Also paused" + by + ".")
		}
	case s.Status == board.InReview:
		switch {
		case open && !silent && in.connected && in.pause == nil:
			work()
		case s.ChecksFailed != "":
			// The program's job list carries the failure to it, so only one
			// that cannot act on it leaves it to the person.
			v.Now, v.Detail = "GitHub's checks failed", strings.TrimSuffix(s.ChecksFailed, ".")+". "
			switch {
			case !in.connected:
				v.Detail += in.actor + " is not connected, so nobody is fixing it."
				needs("Needs you")
			case in.pause != nil:
				v.Detail += in.actor + " is paused, so nobody is fixing it."
				needs("Needs you")
			default:
				v.Detail += in.actor + " has been told and can send it back for a fix."
			}
		default:
			v.Now = "In review, waiting to be merged"
			if s.PRURL != "" {
				v.Now = "Pull request open, waiting for GitHub"
			}
			since(s.MovedAt)
			v.Detail = "No agent is working on it. It moves on when the pull request is merged."
			if !in.connected {
				v.Detail += " " + in.actor + " is not connected."
			}
		}
	// A held story says nothing between steps: it is paused, not quiet.
	case paused && !open:
		if last != nil && last.Outcome == board.AttemptFailed {
			what := sentence(lastJob)
			if piece := pieceNow(h, last); piece != "" {
				what = piece
			}
			add(what + " failed.")
		}
		if unconfirmed {
			pausing()
			v.Tone = "warn"
			break
		}
		v.Now = "Paused" + by
		v.Need, v.Tone = "Needs you", "warn"
		if in.asked.PausedBy == in.viewer {
			add("The next step waits until you resume it.")
		} else {
			add("The next step waits until it is resumed.")
		}
	case paused && !silent:
		work()
		v.Detail = ""
		pausing()
	case waits && !(open && !silent):
		wait()
	case in.unread:
		v.Now = "Being worked"
	case last == nil:
		v.Now = "Taken by " + in.actor + ", no work reported yet"
	case open:
		work()
	case silent:
		silence()
	default:
		watch()
		v.Now = "Waiting for the next step"
		if last.Outcome == board.AttemptFailed {
			what := sentence(lastJob)
			if piece := pieceNow(h, last); piece != "" {
				what = piece
			}
			v.Now = what + " failed, waiting for the next step"
		}
		since(last.End)
	}
	// Only an open attempt gone quiet reaches here paused.
	if paused && open && silent && in.pause == nil && in.connected {
		add("Paused" + by + ".")
	}
	if finished(s) && last == nil && !in.unread {
		v.Detail = "Its list of tries was not kept. The log below has a summary of the work."
	}
	if in.unread {
		v.Detail = strings.TrimSpace("This run's history could not be read. Reload to try again. " + v.Detail)
	}

	// idle is a story with no run going: its bar keeps what was done and marks
	// nothing as current.
	idle := s.Status == board.Backlog || s.Status == board.Proposed || finished(s)
	if h.First != "" && !idle {
		v.Started, v.StartedAgo = h.First, since2(h.First)
	}
	at := h.Step
	switch s.Status {
	case board.InReview:
		if !working {
			at = 4
		}
	case board.Merged, board.Released:
		at = len(runStepNames)
	}
	for i, name := range runStepNames {
		class := ""
		switch {
		case i < at:
			class = "done"
		case i == at && idle:
		case i == at && (v.Tone != "calm" || s.Status == board.InReview && s.ChecksFailed != "" && !working):
			// Stopped or gone quiet: the step it stopped at, not one running.
			class = "ask"
		case i == at:
			class = "now"
		}
		step := runStep{Name: name, Class: class}
		if p := h.Pieces; p != nil && p.Total > 1 && i == at && i == h.Step && !idle {
			step.fill(*p)
			v.Split = true
		}
		v.Steps = append(v.Steps, step)
	}
	if t := h.Tries; t != nil && at == h.Step && !idle && s.Status != board.Closed {
		v.Hearts = heartsOf(*t)
	}
	v.Rows = runRows(in, working, lastResult, lastHeard)
	v.Checks = runChecks(h.Checks, h.Incomplete)
	return v, next
}

// attemptBefore is the go before the last one at the same job, or the same
// piece of it. One that only stopped used no try and is passed over.
func attemptBefore(attempts []board.Attempt) *board.Attempt {
	last := attempts[len(attempts)-1]
	for i := len(attempts) - 2; i >= 0; i-- {
		if a := &attempts[i]; a.SamePiece(last) && a.Outcome != board.AttemptStopped {
			return a
		}
	}
	return nil
}

// pieceNow names the piece being built, empty when the attempt is not part of
// the build or the lines named no piece.
func pieceNow(h board.RunHistory, a *board.Attempt) string {
	if h.Pieces == nil || h.Step != board.BuildStep || !board.IsBuildJob(a.Job) {
		return ""
	}
	return board.PieceWords(*h.Pieces)
}

// fill splits the step into its pieces: the done, then those being worked,
// amber when the run has stopped, then the rest.
func (s *runStep) fill(p board.StepPieces) {
	for i := range p.Total {
		class := ""
		switch {
		case i < p.Done:
			class = "done"
		case i < p.Done+p.Working:
			class = s.Class
		}
		s.Pieces = append(s.Pieces, class)
	}
	s.Label = fmt.Sprintf("%d of %d pieces done", p.Done, p.Total)
	if p.Working > 0 {
		s.Label += fmt.Sprintf(", %d being worked", p.Working)
	}
	if p.Working > 1 {
		s.Count = fmt.Sprintf("%d–%d of %d", p.Done+1, p.Done+p.Working, p.Total)
	} else {
		s.Count = fmt.Sprintf("%d of %d", p.Done+p.Working, p.Total)
	}
}

func heartsOf(t board.StepTries) *runHearts {
	h := &runHearts{Left: make([]bool, t.Allowed), None: t.Left == 0,
		Label: fmt.Sprintf("%d of %d tries left", t.Left, t.Allowed)}
	if t.Allowed == 1 {
		h.Label = fmt.Sprintf("%d of 1 try left", t.Left)
	}
	for i := range t.Left {
		h.Left[i] = true
	}
	return h
}

// runRows is the attempts, newest first. Only the newest of a working run is
// shown as running.
func runRows(in runInput, working bool, unfinished string, heard *stamp) []runRow {
	attempts := in.history.Attempts
	rows := make([]runRow, 0, len(attempts))
	for i := len(attempts) - 1; i >= 0; i-- {
		a := attempts[i]
		running := working && i == len(attempts)-1
		job := jobOrStory(a.Job)
		// Only an attempt that ended is said in the past: one still going, or
		// never heard to end, is said as the job.
		what := sentence(job)
		if a.Outcome == board.AttemptDone || a.Outcome == board.AttemptFailed || a.Outcome == board.AttemptRefused {
			what = jobPast[a.Job]
			if what == "" {
				what = "Worked on the story"
			}
		}
		if a.Pieces != nil && board.IsBuildJob(a.Job) {
			words := board.PieceWords(*a.Pieces)
			if a.Outcome == board.AttemptDone || a.Outcome == board.AttemptFailed {
				words = board.PieceDoneWords(*a.Pieces)
			}
			if words != "" {
				what = words
			}
		}
		who := in.names[a.Actor+"/"+a.AgentID]
		if who == "" {
			who = a.AgentID
		}
		if a.Model != "" {
			who += ", " + a.Model
		}
		r := runRow{What: what + ordinalOf(attempts, i), Who: who}
		start, startErr := time.Parse(time.RFC3339, a.Start)
		end, endErr := time.Parse(time.RFC3339, a.End)
		switch {
		case startErr == nil:
			r.At = clockStamp(start, in.now)
		case endErr == nil:
			r.At = clockStamp(end, in.now)
		}
		if startErr == nil && endErr == nil {
			r.Took = spanText(end.Sub(start))
		}
		switch a.Outcome {
		case board.AttemptDone:
			r.Result, r.Tone = "Done", "ok"
		case board.AttemptRefused:
			r.Result, r.Tone = "Refused", "ask"
			if a.Reason != "" {
				r.Result += ": " + strings.TrimSuffix(a.Reason, ".") + "."
			}
		case board.AttemptFailed:
			r.Result, r.Tone = "Failed: "+strings.TrimSuffix(a.Reason, ".")+".", "bad"
			if a.Retried {
				r.Result += " Trying another model."
			}
		case board.AttemptStopped:
			r.Result = "Stopped"
		case board.AttemptUnreported:
			r.Result = "No end reported"
		default:
			switch {
			case running:
				r.Result, r.Tone = "Working", "now"
				if startErr == nil {
					r.Since, r.Took = a.Start, spanText(in.now.Sub(start))
				}
			case i == len(attempts)-1:
				r.Result, r.Heard = unfinished, heard
				if in.story.Question != nil && in.story.Question.State == board.QuestionOpen {
					r.Tone = "ask"
				}
			default:
				r.Result = "No end reported"
			}
		}
		rows = append(rows, r)
	}
	return rows
}

// ordinalOf is ", second attempt" for an attempt at a job there was more than
// one go at, and nothing otherwise.
func ordinalOf(attempts []board.Attempt, i int) string {
	a := attempts[i]
	several := a.Nth > 1
	if j := slices.IndexFunc(attempts[i+1:], a.SamePiece); j >= 0 {
		several = several || attempts[i+1+j].Nth > a.Nth
	}
	if !several {
		return ""
	}
	if names := []string{"first", "second", "third", "fourth", "fifth"}; a.Nth <= len(names) {
		return ", " + names[a.Nth-1] + " attempt"
	}
	return ", attempt " + strconv.Itoa(a.Nth)
}

func jobOrStory(job string) string {
	if job == "" {
		return "working on the story"
	}
	return job
}

func sentence(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// progressNote is what an attempt's newest progress line adds to the status
// line: a still-working line without the job it repeats, any other line whole.
func progressNote(line string) string {
	if rest, ok := strings.CutPrefix(line, "Still working: "); ok {
		_, rest, ok = strings.Cut(rest, ", ")
		if !ok || strings.HasPrefix(rest, "try ") {
			return ""
		}
		line = rest
	}
	if line == "" {
		return ""
	}
	return sentence(strings.TrimSuffix(line, ".")) + "."
}

// stamp is a time a page paints: the instant, which times.js puts on the
// reader's clock, and the UTC text shown without it.
type stamp struct{ At, Text string }

func clockStamp(t, now time.Time) *stamp {
	return &stamp{t.UTC().Format(time.RFC3339), clockText(t, now)}
}

// hmStamp is a time shown as its hour and minute alone.
func hmStamp(t time.Time) *stamp {
	return &stamp{t.UTC().Format(time.RFC3339), t.UTC().Format("15:04")}
}

// clockText is a row's time in UTC, with the date when it was not today.
func clockText(t, now time.Time) string {
	t, now = t.UTC(), now.UTC()
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04")
	}
	return t.Format("2 Jan 15:04")
}

// runsView is the floor's panels, the sentence above them and, with none, what
// finished last.
type runsView struct {
	Sentence string
	Panels   []runView
	Last     *lastMerged
	// Queued is the first of the stories waiting to be taken, and More how
	// many it leaves out.
	Queued []queuedRow
	More   int
	// next is when the words next change without an event.
	next time.Time
}

type lastMerged struct{ WS, ID, Title, At, Clock string }

// openWorkspace is a workspace the floor can read, with where it stands.
type openWorkspace struct {
	board.Workspace
	where board.Where
}

// openWorkspaces reads where every workspace stands. One whose reads refuse —
// being joined into another — is left out.
func (s *site) openWorkspaces() ([]openWorkspace, error) {
	all, err := s.board.Workspaces()
	if err != nil {
		return nil, err
	}
	out := make([]openWorkspace, 0, len(all))
	for _, ws := range all {
		w, err := s.board.Where(ws.Slug)
		var be *board.Error
		if errors.As(err, &be) && (be.Kind == board.NotFound || be.Kind == board.Conflict) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, openWorkspace{ws, w})
	}
	return out, nil
}

// runReader reads what every run needs once: the programs' pauses and their
// agents' names.
func (s *site) runReader(now time.Time, viewer string) (func(ws board.Workspace, story board.Story) (runView, bool, time.Time), []board.ProgramPause, error) {
	pauses, err := s.board.Pauses()
	if err != nil {
		return nil, nil, err
	}
	staff, err := s.board.ProgramStaff()
	if err != nil {
		return nil, nil, err
	}
	names := map[string]string{}
	for _, p := range staff {
		for _, a := range p.Staff {
			names[p.Actor+"/"+a.ID] = a.Name
		}
	}
	return func(ws board.Workspace, story board.Story) (runView, bool, time.Time) {
		in := runInput{ws: ws.Slug, wsName: ws.Name, story: story, names: names, now: now, connected: true, viewer: viewer}
		readRun := s.board.Run
		if finished(story) {
			readRun = s.board.FinishedRun
		}
		h, err := readRun(ws.Slug, story.ID)
		if err != nil {
			log.Printf("web: read the run of %s in %s: %v", story.ID, ws.Slug, err)
			in.unread = true
		}
		in.history = h
		actor, is := runActor(story, h, in.unread)
		in.actor = actor
		if actor != "" && (story.Status == board.InProgress || story.Question != nil && story.Question.State == board.QuestionOpen) {
			if in.asked, err = s.board.InstructionView(ws.Slug, story.ID); err != nil {
				log.Printf("web: read the instructions of %s in %s: %v", story.ID, ws.Slug, err)
			}
		}
		if s.programs != nil && actor != "" {
			in.connected = s.programs.Connected(actor)
		}
		for i := range pauses {
			if pauses[i].Actor == actor {
				in.pause = &pauses[i]
			}
		}
		v, next := buildRun(in)
		return v, is, next
	}, pauses, nil
}

// runs builds the floor's panels from where every workspace stands.
func (s *site) runs(open []openWorkspace, now time.Time, viewer string) (runsView, error) {
	read, pauses, err := s.runReader(now, viewer)
	if err != nil {
		return runsView{}, err
	}
	var out runsView
	answers, others := 0, len(pauses)
	held, heldByViewer := 0, 0
	paused := map[string]bool{}
	for _, p := range pauses {
		paused[p.Actor] = true
	}
	for _, ws := range open {
		answers += len(ws.where.Questions)
		for _, st := range slices.Concat(ws.where.InProgress, ws.where.InReview, ws.where.Questions, ws.where.OnHold) {
			if st.Status == board.InProgress && st.TakenBy == "" {
				continue
			}
			v, is, next := read(ws.Workspace, st)
			if !is {
				continue
			}
			out.Panels = append(out.Panels, v)
			if !next.IsZero() && (out.next.IsZero() || next.Before(out.next)) {
				out.next = next
			}
			// A question is counted above and a paused program once.
			counted := st.Status == board.InProgress && paused[st.TakenBy] || st.Status == board.InReview && paused[st.MovedBy]
			switch {
			case v.NeedsYou && v.Question == nil && !counted:
				others++
			case v.Held && !v.NeedsYou:
				held++
				if v.byViewer {
					heldByViewer++
				}
			}
		}
	}
	slices.SortStableFunc(out.Panels, func(a, b runView) int { return strings.Compare(a.Started, b.Started) })
	out.Sentence = runSentence(len(out.Panels), answers, others)
	if held > 0 {
		words := " paused"
		if heldByViewer == held {
			words = " paused by you"
		}
		out.Sentence = strings.TrimSuffix(out.Sentence, ", nothing needs you") + ", " + strconv.Itoa(held) + words
	}
	if len(out.Panels) == 0 {
		out.Last = s.lastMerged(open, now)
	}
	out.Queued, out.More = queueOf(open, func(ws string) bool { return s.programs == nil || s.programs.Serving(ws) })
	return out, nil
}

func runSentence(running, answers, others int) string {
	text := "Nothing running"
	switch {
	case running == 1:
		text = "1 story running"
	case running > 1:
		text = fmt.Sprintf("%d stories running", running)
	}
	verb := func(n int) string {
		if n == 1 {
			return "needs"
		}
		return "need"
	}
	switch n := answers + others; {
	case n == 0:
		return text + ", nothing needs you"
	case others == 0:
		return fmt.Sprintf("%s, %d %s your answer", text, n, verb(n))
	default:
		return fmt.Sprintf("%s, %d %s you", text, n, verb(n))
	}
}

// lastMerged is the newest merge the workspaces' logs hold among their latest
// notable entries, nil when there is none or the read refuses.
func (s *site) lastMerged(open []openWorkspace, now time.Time) *lastMerged {
	var best *lastMerged
	for _, ws := range open {
		entries, err := s.board.NotableEntries(ws.Slug, "", 50)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.To == board.Merged && (best == nil || e.At > best.At) {
				best = &lastMerged{WS: ws.Slug, ID: e.StoryID, Title: e.StoryTitle, At: e.At}
			}
		}
	}
	if best != nil {
		if t, err := time.Parse(time.RFC3339, best.At); err == nil {
			best.Clock = clockText(t, now)
		}
	}
	return best
}

// storyRun is the panel on a story's own page, nil when the story has none:
// no run, and no lines of one that stopped. Its question is left to the page.
func (s *site) storyRun(ws board.Workspace, story board.Story, hadRun bool, now time.Time, viewer string) (*runView, time.Time, error) {
	read, _, err := s.runReader(now, viewer)
	if err != nil {
		return nil, time.Time{}, err
	}
	v, is, next := read(ws, story)
	switch {
	case is:
	case story.Status == board.Backlog && len(v.Rows) > 0:
	case hadRun && finished(story):
	default:
		return nil, time.Time{}, nil
	}
	v.Question, v.OnStory = nil, true
	return &v, next, nil
}

// worked is true when the log holds the summary of work lines a story gains
// as it completes: it had a run.
func worked(log []board.LogEntry) bool {
	return slices.ContainsFunc(log, func(e board.LogEntry) bool {
		return e.Actor == board.BackpackActor && strings.HasPrefix(e.Text, "Work summary: ")
	})
}

// runPush is one pushed set of panels.
type runPush struct {
	Sentence string `json:"sentence"`
	HTML     string `json:"html"`
}

// renderRuns renders a template of the floor page's.
func (s *site) renderRuns(name string, data any) (string, error) {
	var buf bytes.Buffer
	if err := s.pages["floor"].ExecuteTemplate(&buf, name, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// floorPush is the floor's panels as the feed pushes them to viewer.
func (s *site) floorPush(now time.Time, viewer string) ([]byte, time.Time, error) {
	open, err := s.openWorkspaces()
	if err != nil {
		return nil, time.Time{}, err
	}
	v, err := s.runs(open, now, viewer)
	if err != nil {
		return nil, time.Time{}, err
	}
	html, err := s.renderRuns("runs", v)
	if err != nil {
		return nil, time.Time{}, err
	}
	data, err := json.Marshal(runPush{Sentence: v.Sentence, HTML: html})
	return data, v.next, err
}

// storyPush is one story's panel as its stream pushes it: empty HTML when it
// has none.
func (s *site) storyPush(ws board.Workspace, id string, now time.Time, viewer string) ([]byte, time.Time, error) {
	story, err := s.board.Story(ws.Slug, id)
	if err != nil {
		return nil, time.Time{}, err
	}
	hadRun := false
	if finished(story) {
		entries, err := s.board.Log(ws.Slug, id)
		if err != nil {
			return nil, time.Time{}, err
		}
		hadRun = worked(entries)
	}
	v, next, err := s.storyRun(ws, story, hadRun, now, viewer)
	if err != nil {
		return nil, time.Time{}, err
	}
	var html template.HTML
	if v != nil {
		text, err := s.renderRuns("run", v)
		if err != nil {
			return nil, time.Time{}, err
		}
		html = template.HTML(text)
	}
	data, err := json.Marshal(runPush{HTML: string(html)})
	return data, next, err
}

var sinceText = regexp.MustCompile(`data-since=\\"[^"]*\\"\\u003e[^\\]*\\u003c`)

// pusher sends a page its panels when something has changed them: at most once
// in runsEvery, only when they differ from the last sent, and again when a
// quiet run turns silent. It sets no other timer: nothing is polled.
type pusher struct {
	render func(time.Time) ([]byte, time.Time, error)
	due    <-chan time.Time
	quiet  <-chan time.Time
	sent   string
}

// changed asks for a push.
func (p *pusher) changed() {
	if p.render != nil && p.due == nil {
		p.due = time.After(runsEvery)
	}
}

// data is what to send now, nil when nothing differs. A read that fails sends
// nothing: the page keeps what it shows and the next change tries again.
func (p *pusher) data() []byte {
	p.due = nil
	now := time.Now()
	data, next, err := p.render(now)
	if err != nil {
		log.Printf("web: push the run panels: %v", err)
		return nil
	}
	p.quiet = nil
	if !next.IsZero() {
		p.quiet = time.After(next.Sub(now) + time.Second)
	}
	// The counting times alone are no reason to send again: the page counts
	// them itself.
	if key := sinceText.ReplaceAllString(string(data), ""); key != p.sent {
		p.sent = key
		return data
	}
	return nil
}
