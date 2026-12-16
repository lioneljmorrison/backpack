package live

import (
	"cmp"
	"fmt"
	"slices"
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

// silentText is what the alarm says on the desk.
const silentText = "no line for 2 minutes"

// loopThreshold is how many tries at one stage, or how many of the same
// failure in a row, raise the loop alarm. It is not configurable.
const loopThreshold = 3

// loopFailText is what the failure alarm says on the desk.
const loopFailText = "same failure 3 times in a row"

// Alarm is one agent's alarm, as the floor's desk shows it, the header counts
// it and the company feed carries it: the kind, the agent (a program's
// actor and its roster id — the same two a heartbeat is kept under), the
// workspace and story it works, when the silence began or the loop was
// counted (the raising line's time) and the words it says. Cleared marks an
// alarm the tracker has just cleared, so one feed event type says both.
// Alarms live in the tracker's memory only: after a restart they are worked
// out again as lines arrive.
type Alarm struct {
	Kind      string `json:"kind"`
	Actor     string `json:"actor"`
	AgentID   string `json:"agent_id"`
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
// once holds two, one per kind.
type raisedKey struct {
	kind         string
	actor, agent string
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
// changes or the story leaves in progress and in review. One agent can hold
// one alarm of each kind at once. Everything is in memory: after a restart
// the alarms are worked out again as lines arrive, and the loop count starts
// afresh.
type Alarms struct {
	inProgress func(ws, id string) bool
	inFlight   func(ws, id string) bool
	raise      func(Alarm)
	clear      func(Alarm)
	after      time.Duration

	mu     sync.Mutex
	timers map[alarmKey]*alarmEntry
	alarms map[raisedKey]Alarm
	loops  map[alarmKey]*loopState
	closed bool
}

// NewAlarms returns a tracker that raises its alarm after, reports whether
// a story is in progress through inProgress and whether it is in flight —
// in progress or in review — through inFlight, and tells raise and clear
// about each alarm as it is raised and cleared. The callbacks publish; they
// are never called while the tracker's lock is held.
func NewAlarms(inProgress, inFlight func(ws, id string) bool, raise, clear func(Alarm), after time.Duration) *Alarms {
	return &Alarms{inProgress: inProgress, inFlight: inFlight, raise: raise, clear: clear, after: after,
		timers: map[alarmKey]*alarmEntry{}, alarms: map[raisedKey]Alarm{}, loops: map[alarmKey]*loopState{}}
}

// Lines tells the tracker about one accepted batch of work lines: every
// agent the batch touched has its raised alarm cleared and its silence timer
// reset — the silence begins at the agent's last line of the batch — and
// each line is then run through the agent's loop count. A line always names
// the story it is kept for, so an agent with no story never alarms.
func (a *Alarms) Lines(ws, id string, lines []board.WorkLine) {
	if a == nil || len(lines) == 0 {
		return
	}
	order := []alarmKey{}
	last := map[alarmKey]string{} // the agent's last line of the batch, in the batch's order
	for _, l := range lines {
		k := alarmKey{l.Actor, l.AgentID}
		if _, ok := last[k]; !ok {
			order = append(order, k)
		}
		last[k] = l.At
	}
	for _, k := range order {
		a.touch(k, ws, id, last[k])
	}
	for _, l := range lines {
		a.loopLine(ws, id, l)
	}
}

// Changed clears the alarms of a story that has left them: a move out of
// progress — to review, to the backlog by a take back or a give-back, or by
// completing — ends the silence that matters, and the loop alarm stands
// through review, clearing when the story leaves in progress and in review.
// A story the alarm still stands for keeps its alarm. The board is read
// without the lock.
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
}

// touch clears k's raised silence alarm, if any, and rears its silence
// timer: the alarm clears because a line arrived, and the timer starts the
// fresh two minutes at this line. A loop alarm is not the silence's to
// clear: it clears on a stage change or the story moving on.
func (a *Alarms) touch(k alarmKey, ws, story, since string) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	sk := raisedKey{AlarmKindSilent, k.actor, k.agent}
	var cleared []Alarm
	if al, ok := a.alarms[sk]; ok {
		delete(a.alarms, sk)
		al.Cleared = true
		cleared = append(cleared, al)
	}
	if e, ok := a.timers[k]; ok {
		e.t.Stop()
		delete(a.timers, k)
	}
	e := &alarmEntry{ws: ws, story: story, since: since}
	e.t = time.AfterFunc(a.after, func() { a.fire(k, e) })
	a.timers[k] = e
	a.mu.Unlock()
	for _, al := range cleared {
		a.clear(al)
	}
}

// fire raises k's alarm, if e is still k's timer and the story is still in
// progress: one that was stopped as it fired, or replaced by a fresh line,
// is stale and does nothing. The board is read without the lock.
func (a *Alarms) fire(k alarmKey, e *alarmEntry) {
	a.mu.Lock()
	if a.closed || a.timers[k] != e {
		a.mu.Unlock()
		return
	}
	delete(a.timers, k)
	a.mu.Unlock()

	if !a.inProgress(e.ws, e.story) {
		return // the story moved on: the silence is no longer an alarm
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	if _, running := a.timers[k]; running {
		a.mu.Unlock()
		return // a line arrived meanwhile: the fresh timer speaks
	}
	al := Alarm{Kind: AlarmKindSilent, Actor: k.actor, AgentID: k.agent,
		Workspace: e.ws, Story: e.story, Since: e.since, Text: silentText}
	a.alarms[raisedKey{AlarmKindSilent, k.actor, k.agent}] = al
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
	rk := raisedKey{AlarmKindLoop, k.actor, k.agent}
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
