package live

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// SilentAfter is how long an agent may be without a line on a story in
// progress before the floor raises its alarm: two minutes, the same two the
// desk's dot turns amber on. It is not configurable.
const SilentAfter = 2 * time.Minute

// AlarmKindSilent is the kind of the alarm an agent that has gone silent on
// a story in progress raises. Kinds are fixed words: the floor's desks, the
// header's count and the company feed all read them, and the stories that
// follow this one raise their own kinds.
const AlarmKindSilent = "silent"

// AlarmKindLoop is the kind of the alarm an agent that loops raises: three
// or more tries at one stage, or the same failure text three times in a
// row.
const AlarmKindLoop = "loop"

// AlarmKindOverrun is the kind of the alarm a stage running past three
// times its usual length raises: the stage is trouble even while lines
// flow.
const AlarmKindOverrun = "overrun"

// AlarmKindIdle is the kind of the alarm a program's free source left
// unused raises: the source is open and free, none of its agents holds a
// story, and some workspace has a story waiting to be built, for five
// minutes. It is raised by the idle tracker (idle.go), not by the alarms
// tracker, and keys on the source rather than an agent.
const AlarmKindIdle = "idle"

// AlarmKindRefused is the kind of the alarm a program's source raises when
// its service turns the program away, so that a person is needed. It keys on
// the source, like the idle alarm. It is raised for Telegram only: the Models
// page reads the mark from the program's sources.
const AlarmKindRefused = "refused"

// silentText is what the alarm says, on the desk and in Telegram: who has
// gone quiet, doing what, for how long, and whether to act. It names the
// floor's two minutes (SilentAfter) as "over": the alarm is worded once, as it
// is raised, while the desk goes on counting.
func silentText(name, job, story string) string {
	if !strings.HasPrefix(name, "The ") {
		name = "The " + name
	}
	if job == "" {
		job = "working on " + story
	}
	return name + " has gone quiet while " + job +
		": nothing for over 2 minutes. Nothing for you to do unless it lasts."
}

// loopThreshold is how many tries at one stage, or how many of the same
// failure in a row, raise the loop alarm. It is not configurable.
const loopThreshold = 3

// loopFailText is what the failure alarm says on the desk.
const loopFailText = "same failure 3 times in a row"

// overrunFactor is how many times a stage's median length over the recent
// summaries its overrun alarm reads as trouble. It is not configurable.
const overrunFactor = 3

// overrunMinSummaries is how many summaries carrying real stage times — at
// least one time above zero — must exist before a stage can overrun: no
// history yet means no alarm.
const overrunMinSummaries = 5

// Alarm is one agent's alarm, as the floor's desk shows it, the header counts
// it and the company feed carries it: the kind, the agent (a program's
// actor and its roster id — the same two a heartbeat is kept under), the
// workspace and story it works, when the silence began or the loop was
// counted (the raising line's time) and the words it says. Cleared marks an
// alarm the tracker has just cleared, so one feed event type says both.
// The idle alarm has no agent, workspace or story: it names the program's
// actor and, in Source, the source left idle. Alarms live in the tracker's
// memory only: after a restart they are worked out again as lines arrive.
type Alarm struct {
	Kind      string `json:"kind"`
	Actor     string `json:"actor"`
	AgentID   string `json:"agent_id"`
	Source    string `json:"source,omitempty"`
	Workspace string `json:"workspace"`
	Story     string `json:"story"`
	Since     string `json:"since"`
	Text      string `json:"text"`
	Cleared   bool   `json:"cleared,omitempty"`
}

// alarmKey is one agent: the same two a heartbeat is kept under, so the same
// id under two programs is two agents, and one agent never has two alarms of
// the same kind.
type alarmKey struct{ actor, agent string }

// raisedKey is one agent's alarm of one kind: an agent looping and silent at
// once holds two, one per kind. The idle alarm keys on its source instead of
// an agent, so two idle sources of one program hold two alarms.
type raisedKey struct {
	kind         string
	actor, agent string
	source       string
}

// loopState is one agent's loop count: the story and the stage it is on, and
// the failure run — the last failure's text and how many of it in a row.
// Lines that are not failures do not break the run: a retry interleaved with
// a step is still the same failure repeated.
type loopState struct {
	story    string
	stage    string
	failText string
	failRun  int
}

// alarmEntry is one running silence timer: the story and the time the
// silence began, and the timer itself. A timer that fired late, after it was
// stopped or replaced by a fresh line, is told apart by no longer being the
// one on record.
type alarmEntry struct {
	t         *time.Timer
	ws, story string
	since     string
}

// overrunEntry is one running stage: the workspace, story and stage it runs
// on, the time the stage's first line was kept (the alarm's since), and the
// timer itself — nil until the stage's history read arms it, nil again once
// it has fired, and nil for good when the history is not enough: a stage
// with no history enough runs unarmed, and the entry stays on record so a
// line within the stage is told from a fresh stage.
type overrunEntry struct {
	t         *time.Timer
	ws, story string
	stage     string
	since     string
}

// Alarms raises an alarm when an agent goes silent on a story in progress:
// one timer per agent, armed by each accepted batch of work lines and reset
// by each line, like the give-back timer. There is no polling: the timer is
// set when a line is kept, and when it fires the board is read for the
// story's status — the alarm raises only while the story is in progress, and
// a story that has moved on clears the alarm instead. A line clears a
// raised alarm and rears the timer again.
//
// It raises a second alarm when an agent loops: three or more tries at one
// stage, or the same failure text three times in a row, counted per agent
// from the lines themselves — no clock. The loop alarm clears when the stage
// changes or the story leaves in progress and in review.
//
// It raises a third alarm when a stage overruns: one timer per running
// stage, armed at three times the stage's median length over the recent
// completed stories' summaries, read from the board in the stage's own
// goroutine — the line's callback must never call back into the board. The
// stage's clock starts at its first line on the story: a retry of the stage
// does not restart it, and a line within it does not reset it. With no
// history enough — fewer than five summaries carrying real stage times, or
// none above zero for the stage — the stage runs unarmed and the alarm never
// raises. The
// overrun alarm clears when the stage changes, when the story leaves in
// progress (a story that has moved on is no longer running a stage), and
// when the agent's lines move to another story. One agent can hold one alarm
// of each kind at once. Everything is in memory: after a restart the alarms
// are worked out again as lines arrive, the loop count starts afresh, and
// the summaries are read again from the graph, so the history needs no
// remembering.
type Alarms struct {
	inProgress func(ws, id string) bool
	inFlight   func(ws, id string) bool
	raise      func(Alarm)
	clear      func(Alarm)
	after      time.Duration
	// stageTimes answers the stage times of the workspace's recent completed
	// stories' summaries, newest first; a read that fails is no history.
	stageTimes func(ws string) ([]map[string]time.Duration, error)
	// describe answers an agent's display name and the job it is on, for
	// the alarm's words; see Describe.
	describe func(actor, agent string) (name, job string)

	mu sync.Mutex
	// ended holds the agents whose last line ended their job: no alarm of
	// silence or of overrun stands on them.
	ended       map[alarmKey]bool
	timers      map[alarmKey]*alarmEntry
	stageTimers map[alarmKey]*overrunEntry
	alarms      map[raisedKey]Alarm
	loops       map[alarmKey]*loopState
	closed      bool
}

// NewAlarms returns a tracker that raises its alarm after, reports whether
// a story is in progress through inProgress and whether it is in flight —
// in progress or in review — through inFlight, tells raise and clear about
// each alarm as it is raised and cleared, and reads the recent completed
// stories' stage times through stageTimes when a stage starts, to arm its
// overrun clock. The callbacks publish; they are never called while the
// tracker's lock is held.
func NewAlarms(inProgress, inFlight func(ws, id string) bool, raise, clear func(Alarm), after time.Duration,
	stageTimes func(ws string) ([]map[string]time.Duration, error)) *Alarms {
	return &Alarms{inProgress: inProgress, inFlight: inFlight, raise: raise, clear: clear, after: after,
		stageTimes: stageTimes,
		timers:     map[alarmKey]*alarmEntry{}, stageTimers: map[alarmKey]*overrunEntry{},
		alarms: map[raisedKey]Alarm{}, loops: map[alarmKey]*loopState{}, ended: map[alarmKey]bool{}}
}

// Describe sets how the tracker learns an agent's display name and the job it
// is on, in plain words, for the silence alarm; an empty answer leaves the
// agent's id and its story to speak. Set it before lines arrive. It is called
// off the lines' callback, so it may read the board.
func (a *Alarms) Describe(f func(actor, agent string) (name, job string)) { a.describe = f }

// Lines tells the tracker about one accepted batch of work lines: every
// agent the batch touched has its raised silence alarm cleared, and the
// agent's last line of the batch decides what follows. A line that ends the
// job (board.EndsJob) stops the silence timer and clears a raised overrun
// alarm: a finished agent is free, not silent. Any other restarts the timer,
// the silence beginning at that line. Each line is then run through the agent's loop count and its running
// stage's overrun clock. A line always names the story it is kept for, so an
// agent with no story never alarms. The board is not read here: the line's
// callback must never call back into the board, so a stage that starts has
// its history read in the goroutine armOverrun starts.
func (a *Alarms) Lines(ws, id string, lines []board.WorkLine) {
	if a == nil || len(lines) == 0 {
		return
	}
	order := []alarmKey{}
	last := map[alarmKey]board.WorkLine{} // the agent's last line of the batch, in the batch's order
	for _, l := range lines {
		k := alarmKey{l.Actor, l.AgentID}
		if _, ok := last[k]; !ok {
			order = append(order, k)
		}
		last[k] = l
	}
	for _, k := range order {
		a.touch(k, ws, id, last[k])
	}
	for _, l := range lines {
		a.loopLine(ws, id, l)
	}
	for _, l := range lines {
		a.overrunLine(ws, id, l)
	}
}

// Changed clears the alarms of a story that has left them: a move out of
// progress — to review, to the backlog by a take back or a give-back, or by
// completing — ends the silence that matters and the overrun that runs on
// it (a story that has moved on is no longer running a stage), while the
// loop alarm stands through review, clearing when the story leaves in
// progress and in review. A story the alarm still stands for keeps its
// alarm. The board is read without the lock.
func (a *Alarms) Changed(c board.Change) {
	if a == nil || c.Kind != board.KindStory {
		return
	}
	a.mu.Lock()
	var matched []raisedKey
	for k, al := range a.alarms {
		if al.Workspace == c.Workspace && al.Story == c.ID {
			matched = append(matched, k)
		}
	}
	a.mu.Unlock()
	for _, k := range matched {
		a.mu.Lock()
		al, ok := a.alarms[k]
		a.mu.Unlock()
		if !ok {
			continue
		}
		standing := a.inProgress(al.Workspace, al.Story)
		if al.Kind == AlarmKindLoop {
			// A program may post lines on a story it sent to review: the
			// loop alarm stands through review.
			standing = a.inFlight(al.Workspace, al.Story)
		}
		if standing {
			continue // the story still stands the alarm
		}
		a.mu.Lock()
		cur, ok := a.alarms[k]
		if !ok || cur != al {
			a.mu.Unlock()
			continue // a line cleared or moved it meanwhile
		}
		delete(a.alarms, k)
		a.mu.Unlock()
		cur.Cleared = true
		a.clear(cur)
	}
}

// List answers the alarms raised now, ordered by program, agent and kind:
// the opening the company feed sends, and what the floor page reads at
// load. It is empty after a restart until the agents' next lines raise them
// again.
func (a *Alarms) List() []Alarm {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Alarm, 0, len(a.alarms))
	for _, al := range a.alarms {
		out = append(out, al)
	}
	slices.SortFunc(out, func(x, y Alarm) int {
		if c := cmp.Compare(x.Actor, y.Actor); c != 0 {
			return c
		}
		if c := cmp.Compare(x.AgentID, y.AgentID); c != 0 {
			return c
		}
		return cmp.Compare(x.Kind, y.Kind)
	})
	return out
}

// Close is for the server's shutdown: no timer fires after it, so nothing
// alarms because the server stopped.
func (a *Alarms) Close() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	for k := range a.timers {
		a.timers[k].t.Stop()
		delete(a.timers, k)
	}
	for k, e := range a.stageTimers {
		if e.t != nil {
			e.t.Stop()
		}
		delete(a.stageTimers, k)
	}
}

// touch clears k's raised silence alarm, if any, because a line arrived, and
// rears or stops its silence timer by that line: a line that ends the job
// stops it and clears a raised overrun alarm, any other starts the fresh two
// minutes. A loop alarm is not the silence's to clear: it clears on a stage
// change or the story moving on, and a failure that ends a job still counts
// towards it.
func (a *Alarms) touch(k alarmKey, ws, story string, l board.WorkLine) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	ends := board.EndsJob(l.Kind)
	kinds := []string{AlarmKindSilent}
	if ends {
		kinds = append(kinds, AlarmKindOverrun)
		a.ended[k] = true
	} else {
		delete(a.ended, k)
	}
	var cleared []Alarm
	for _, kind := range kinds {
		rk := raisedKey{kind, k.actor, k.agent, ""}
		if al, ok := a.alarms[rk]; ok {
			delete(a.alarms, rk)
			al.Cleared = true
			cleared = append(cleared, al)
		}
	}
	if e, ok := a.timers[k]; ok {
		e.t.Stop()
		delete(a.timers, k)
	}
	if !ends {
		e := &alarmEntry{ws: ws, story: story, since: l.At}
		e.t = time.AfterFunc(a.after, func() { a.fire(k, e) })
		a.timers[k] = e
	}
	a.mu.Unlock()
	for _, al := range cleared {
		a.clear(al)
	}
}

// fire raises k's alarm, if e is still k's timer and the story is still in
// progress: one that was stopped as it fired, or replaced by a fresh line,
// is stale and does nothing. The board is read without the lock, and e stays
// on record while it is, so a line that arrives meanwhile — a fresh one, or
// the job's end — is seen afterwards.
func (a *Alarms) fire(k alarmKey, e *alarmEntry) {
	a.mu.Lock()
	stale := a.closed || a.timers[k] != e
	a.mu.Unlock()
	if stale {
		return
	}

	standing := a.inProgress(e.ws, e.story)
	var name, job string
	if standing && a.describe != nil {
		name, job = a.describe(k.actor, k.agent)
	}
	if name == "" {
		name = k.agent
	}
	a.mu.Lock()
	if a.closed || a.timers[k] != e {
		a.mu.Unlock()
		return // a line arrived meanwhile: it speaks
	}
	delete(a.timers, k)
	if !standing {
		a.mu.Unlock()
		return // the story moved on: the silence is no longer an alarm
	}
	al := Alarm{Kind: AlarmKindSilent, Actor: k.actor, AgentID: k.agent,
		Workspace: e.ws, Story: e.story, Since: e.since, Text: silentText(name, job, e.story)}
	a.alarms[raisedKey{AlarmKindSilent, k.actor, k.agent, ""}] = al
	a.mu.Unlock()
	a.raise(al)
}

// loopLine runs one line through the agent's loop count. A stage line at a
// stage the agent has not been on clears the count and any raised loop
// alarm — a new stage starts its count again — and a try of three or more
// raises; three failure lines of the same text in a row raise, counted
// against the agent's previous failure line, however many other kinds of
// line come between. One agent never has two loop alarms. Lines on another
// story clear the alarm raised on the first and start the count again on
// the new one, as the silence alarm does. The board is not read: a line is
// kept only for a story the program holds or sent to review. The callbacks
// are called without the lock.
func (a *Alarms) loopLine(ws, id string, l board.WorkLine) {
	if l.Kind != "stage" && l.Kind != "failure" {
		return
	}
	k := alarmKey{l.Actor, l.AgentID}
	rk := raisedKey{AlarmKindLoop, k.actor, k.agent, ""}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	st, ok := a.loops[k]
	if !ok {
		st = &loopState{}
	}
	var cleared []Alarm
	if ok && st.story != id {
		if al, has := a.alarms[rk]; has {
			delete(a.alarms, rk)
			al.Cleared = true
			cleared = append(cleared, al)
		}
		st = &loopState{} // the new story's count starts from nothing
	}
	st.story = id
	var raised Alarm
	var hasRaised bool
	if l.Kind == "stage" {
		if l.Stage != st.stage {
			if al, has := a.alarms[rk]; has {
				delete(a.alarms, rk)
				al.Cleared = true
				cleared = append(cleared, al)
			}
			st.failText, st.failRun = "", 0
			st.stage = l.Stage
		}
		if l.Try >= loopThreshold {
			if _, standing := a.alarms[rk]; !standing {
				raised = Alarm{Kind: AlarmKindLoop, Actor: k.actor, AgentID: k.agent,
					Workspace: ws, Story: id, Since: l.At,
					Text: fmt.Sprintf("try %d at %s", l.Try, l.Stage)}
				hasRaised = true
			}
		}
	} else { // failure
		if l.Text == st.failText {
			st.failRun++
		} else {
			st.failText, st.failRun = l.Text, 1
		}
		if st.failRun >= loopThreshold {
			if _, standing := a.alarms[rk]; !standing {
				raised = Alarm{Kind: AlarmKindLoop, Actor: k.actor, AgentID: k.agent,
					Workspace: ws, Story: id, Since: l.At, Text: loopFailText}
				hasRaised = true
			}
		}
	}
	a.loops[k] = st
	if hasRaised {
		a.alarms[rk] = raised
	}
	a.mu.Unlock()
	for _, al := range cleared {
		a.clear(al)
	}
	if hasRaised {
		a.raise(raised)
	}
}

// overrunLine runs one stage line past the agent's running stage. A stage
// line at a different stage — or at the same stage on another story — ends
// the running stage: a raised overrun alarm clears, the stage's timer stops
// and the fresh stage starts its own clock from its first line. A line at
// the stage already running leaves the clock alone: the stage keeps running,
// however many lines it posts, and a retry of it does not restart it. The
// board is not read here — the line's callback must never call back into
// the board — the fresh stage's history is read in the goroutine armOverrun
// starts.
func (a *Alarms) overrunLine(ws, id string, l board.WorkLine) {
	if l.Kind != "stage" {
		return
	}
	k := alarmKey{l.Actor, l.AgentID}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	if e, ok := a.stageTimers[k]; ok && e.story == id && e.stage == l.Stage {
		a.mu.Unlock()
		return // the running stage posts on: its clock and alarm are its own
	}
	rk := raisedKey{AlarmKindOverrun, k.actor, k.agent, ""}
	var cleared []Alarm
	if al, ok := a.alarms[rk]; ok {
		delete(a.alarms, rk)
		al.Cleared = true
		cleared = append(cleared, al)
	}
	if e, ok := a.stageTimers[k]; ok && e.t != nil {
		e.t.Stop()
	}
	e := &overrunEntry{ws: ws, story: id, stage: l.Stage, since: l.At}
	a.stageTimers[k] = e
	a.mu.Unlock()
	for _, al := range cleared {
		a.clear(al)
	}
	go a.armOverrun(k, e)
}

// armOverrun reads the recent completed stories' summaries and arms e's
// timer at three times the stage's median length: when it fires, the stage
// has run that long. The read happens in this goroutine, off the line's
// callback, which must never call back into the board. With no history
// enough, or a read that fails, no timer is armed: the stage runs unarmed
// and the alarm never raises. A stage that has changed, or a server that has
// stopped, meanwhile leaves the entry stale and arms nothing.
func (a *Alarms) armOverrun(k alarmKey, e *overrunEntry) {
	summaries, err := a.stageTimes(e.ws)
	if err != nil {
		summaries = nil // a read that fails is no history
	}
	limit, ok := overrunLimit(summaries, e.stage)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.stageTimers[k] != e {
		return // the stage changed, or the server stopped, meanwhile
	}
	if !ok {
		return // no history enough: the stage runs unarmed until it changes
	}
	e.t = time.AfterFunc(limit, func() { a.overrunFire(k, e) })
}

// overrunFire raises the stage's overrun alarm, if e is still the running
// stage's entry: one stopped as it fired, or replaced by a fresh stage, is
// stale and does nothing. The alarm has had its one raising whether or not
// it raises — the stage runs on, and a fresh alarm comes with a fresh stage.
// The board is read without the lock: the alarm raises only while the story
// is in progress, for a story that has moved on is no longer running a
// stage. The stage has run three times its median by construction — the
// timer was armed at that length — so the fire only checks the alarm still
// stands.
func (a *Alarms) overrunFire(k alarmKey, e *overrunEntry) {
	a.mu.Lock()
	if a.closed || a.stageTimers[k] != e {
		a.mu.Unlock()
		return
	}
	e.t = nil
	a.mu.Unlock()

	if !a.inProgress(e.ws, e.story) {
		return // the story moved on: the stage is no longer running
	}
	a.mu.Lock()
	if a.closed || a.stageTimers[k] != e || a.ended[k] {
		a.mu.Unlock()
		return // a fresh stage arrived, or the job ended: the agent is free
	}
	al := Alarm{Kind: AlarmKindOverrun, Actor: k.actor, AgentID: k.agent,
		Workspace: e.ws, Story: e.story, Since: e.since,
		Text: fmt.Sprintf("%s running more than %d times its usual length", e.stage, overrunFactor)}
	a.alarms[raisedKey{AlarmKindOverrun, k.actor, k.agent, ""}] = al
	a.mu.Unlock()
	a.raise(al)
}

// overrunLimit answers how long a stage may run before its overrun alarm:
// three times the median of the stage's lengths above zero over the summaries
// that carry real stage times. A stage time of zero or less is no time: it is
// left out of the median, and a summary counts towards overrunMinSummaries
// only when at least one of its stages has a time above zero. ok is false with
// fewer than overrunMinSummaries such summaries, or no time above zero for
// the stage: no history enough, no alarm.
func overrunLimit(summaries []map[string]time.Duration, stage string) (time.Duration, bool) {
	counted := 0
	var ds []time.Duration
	for _, m := range summaries {
		real := false
		for _, d := range m {
			if d > 0 {
				real = true
				break
			}
		}
		if !real {
			continue // a summary without real stage times is skipped
		}
		counted++
		if d, ok := m[stage]; ok && d > 0 {
			ds = append(ds, d)
		}
	}
	if counted < overrunMinSummaries || len(ds) == 0 {
		return 0, false
	}
	return overrunFactor * median(ds), true
}

// median answers the middle of ds, or the mean of the two middles when the
// count is even. ds need not be sorted; an empty ds answers 0.
func median(ds []time.Duration) time.Duration {
	s := slices.Clone(ds)
	slices.Sort(s)
	if len(s) == 0 {
		return 0
	}
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}
