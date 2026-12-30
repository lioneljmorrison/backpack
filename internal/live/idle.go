package live

import (
	"cmp"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// IdleAfter is how long a free source may sit unused while work waits before
// the floor raises its alarm: five minutes. It is not configurable.
const IdleAfter = 5 * time.Minute

// idleText is what the alarm says on the desk.
const idleText = "free for 5 minutes while work waits"

// idleKey is one program's one source: the idle condition is a property of
// the pair, so two idle sources of one program are two timers and two
// alarms.
type idleKey struct{ actor, source string }

// idleEntry is one running idle timer: when the idle began (the alarm's
// since) and the timer itself. A timer that fired late, after it was
// stopped or replaced, is told apart by no longer being the one on record.
type idleEntry struct {
	t     *time.Timer
	since string
}

// Idle raises an alarm when a program's free source sits unused while work
// waits: a source that is open and free, none of whose agents holds a story
// (the agent's heartbeat names one), while some workspace has a story
// waiting to be built (the top backlog story that is not blocked). One
// timer per source, started and stopped by those changes; there is no
// polling. The timer fires after five minutes and reads the condition
// fresh: if it still holds, the alarm raises, and it stands until the
// condition breaks — an agent takes a story, the source closes or stops
// being free or is removed, or no workspace has a ready story — which stops
// it and clears the alarm.
//
// The board is reached through injected reads, the alarms tracker's own
// style: sources lists the programs' readings, heartbeats every agent's
// last kept line, and waiting answers whether some workspace has a story
// waiting to be built. The reads happen without the lock, on the event that
// re-evaluates the condition — a story's change, a program's new readings,
// a kept batch of work lines — and at each timer's fire. Start evaluates
// the condition once, for a restart: the heartbeats are empty then, so
// holding is vacuously false and the timers rear again; nothing is
// published until a timer fires. The alarms are in memory only, raised and
// cleared like the others through the same callbacks.
type Idle struct {
	sources    func() ([]board.ProgramSources, error)
	heartbeats func() []board.Heartbeat
	waiting    func() bool
	raise      func(Alarm)
	clear      func(Alarm)
	after      time.Duration

	mu     sync.Mutex
	timers map[idleKey]*idleEntry
	alarms map[raisedKey]Alarm
	closed bool
}

// NewIdle returns a tracker that reads the programs' sources through
// sources and the agents' heartbeats through heartbeats, answers whether
// some workspace has a story waiting to be built through waiting, tells
// raise and clear about each alarm as it is raised and cleared, and raises
// its alarm after (IdleAfter; only tests use another). The callbacks
// publish; they are never called while the tracker's lock is held.
func NewIdle(sources func() ([]board.ProgramSources, error), heartbeats func() []board.Heartbeat,
	waiting func() bool, raise, clear func(Alarm), after time.Duration) *Idle {
	return &Idle{sources: sources, heartbeats: heartbeats, waiting: waiting, raise: raise, clear: clear,
		after:  after,
		timers: map[idleKey]*idleEntry{}, alarms: map[raisedKey]Alarm{}}
}

// Start evaluates the condition once, for a restart, and rearms the timers
// for every source it holds: it publishes nothing, and an alarm comes only
// when a timer fires five minutes on. The heartbeats are empty at start-up
// — no agent is seen to hold a story — so an open free source with work
// waiting rearms its timer, as the settled restart semantics have it.
func (i *Idle) Start() {
	if i == nil {
		return
	}
	i.recheck()
}

// Changed re-evaluates the condition on a story's change: a story taken
// stops the source its program's agents work it, a story completed or
// blocked may end or start the waiting, and a story that becomes waiting
// arms the timers.
func (i *Idle) Changed(c board.Change) {
	if i == nil || c.Kind != board.KindStory {
		return
	}
	i.recheck()
}

// Lines re-evaluates the condition on a kept batch of work lines: the batch
// has updated the agents' heartbeats, and an agent whose line names a story
// now holds it, so its program's source is no longer idle.
func (i *Idle) Lines() {
	if i == nil {
		return
	}
	i.recheck()
}

// Sources re-evaluates the condition on a program's new readings: a source
// closed, taken out of the list or no longer free stops its timer and
// clears its alarm, and a fresh free source with work waiting arms one.
func (i *Idle) Sources() {
	if i == nil {
		return
	}
	i.recheck()
}

// List answers the alarms raised now, ordered by program and source: what
// the floor page reads at load and the company feed opens with. It is empty
// after a restart until the timers fire again. A nil tracker lists nothing.
func (i *Idle) List() []Alarm {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	out := make([]Alarm, 0, len(i.alarms))
	for _, al := range i.alarms {
		out = append(out, al)
	}
	slices.SortFunc(out, func(x, y Alarm) int {
		if c := cmp.Compare(x.Actor, y.Actor); c != 0 {
			return c
		}
		return cmp.Compare(x.Source, y.Source)
	})
	return out
}

// Close is for the server's shutdown: no timer fires after it, so nothing
// alarms because the server stopped.
func (i *Idle) Close() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.closed = true
	for k, e := range i.timers {
		e.t.Stop()
		delete(i.timers, k)
	}
}

// recheck reads the board and folds the condition into the timers and the
// alarms: every wanted source without a timer and without a raised alarm
// rearms its five minutes, and every source no longer wanted has its timer
// stopped and its alarm cleared. A read that fails is logged and the
// condition is left as it stands. The clear callbacks are called without
// the lock.
func (i *Idle) recheck() {
	i.mu.Lock()
	if i.closed {
		i.mu.Unlock()
		return
	}
	i.mu.Unlock()

	srcs, err := i.sources()
	if err != nil {
		log.Printf("idle: reading the sources failed: %v", err)
		return
	}
	held := map[[2]string]bool{} // the agents whose heartbeat names a story
	for _, h := range i.heartbeats() {
		if h.Story != "" {
			held[[2]string{h.Actor, h.AgentID}] = true
		}
	}
	want := map[idleKey]bool{}
	if i.waiting() {
		for _, ps := range srcs {
			for _, s := range ps.Sources {
				if freeIdle(ps.Actor, s, held) {
					want[idleKey{ps.Actor, s.Name}] = true
				}
			}
		}
	}

	var cleared []Alarm
	i.mu.Lock()
	if i.closed {
		i.mu.Unlock()
		return
	}
	for k, e := range i.timers {
		if want[k] {
			continue
		}
		e.t.Stop()
		delete(i.timers, k)
	}
	// A raised alarm's timer has fired and is no longer on record, so the
	// alarms are walked too: every source no longer wanted clears its alarm,
	// fired or running.
	for rk, al := range i.alarms {
		if want[idleKey{al.Actor, al.Source}] {
			continue
		}
		delete(i.alarms, rk)
		al.Cleared = true
		cleared = append(cleared, al)
	}
	for k := range want {
		rk := raisedKey{AlarmKindIdle, k.actor, "", k.source}
		if _, raised := i.alarms[rk]; raised {
			continue // the alarm stands; it clears when the condition breaks
		}
		if _, running := i.timers[k]; running {
			continue // the condition has held on: its timer keeps running
		}
		e := &idleEntry{since: time.Now().Format(time.RFC3339)}
		e.t = time.AfterFunc(i.after, func() { i.fire(k, e) })
		i.timers[k] = e
	}
	i.mu.Unlock()
	for _, al := range cleared {
		i.clear(al)
	}
}

// fire raises k's alarm, if e is still k's timer and the condition still
// holds on the fresh read: one stopped as it fired, or replaced by a fresh
// arm, is stale and does nothing. A source whose condition broke without an
// event to say so simply does not raise — the next event folds it away.
// The board is read without the lock.
func (i *Idle) fire(k idleKey, e *idleEntry) {
	i.mu.Lock()
	if i.closed || i.timers[k] != e {
		i.mu.Unlock()
		return
	}
	delete(i.timers, k)
	i.mu.Unlock()

	if !i.idleNow(k) {
		return // the condition broke meanwhile: the fire raises nothing
	}
	rk := raisedKey{AlarmKindIdle, k.actor, "", k.source}
	i.mu.Lock()
	if i.closed {
		i.mu.Unlock()
		return
	}
	if _, standing := i.alarms[rk]; standing {
		i.mu.Unlock()
		return // raised already: one alarm per source
	}
	al := Alarm{Kind: AlarmKindIdle, Actor: k.actor, Source: k.source, Since: e.since, Text: idleText}
	i.alarms[rk] = al
	i.mu.Unlock()
	i.raise(al)
}

// idleNow answers whether k's condition holds as it stands, on a fresh read
// of the board: the source open and free, none of its agents holding a
// story, and some workspace with a story waiting to be built. A read that
// fails answers false: no alarm raises on a board that cannot be read.
func (i *Idle) idleNow(k idleKey) bool {
	srcs, err := i.sources()
	if err != nil {
		return false
	}
	if !i.waiting() {
		return false
	}
	held := map[[2]string]bool{}
	for _, h := range i.heartbeats() {
		if h.Story != "" {
			held[[2]string{h.Actor, h.AgentID}] = true
		}
	}
	for _, ps := range srcs {
		if ps.Actor != k.actor {
			continue
		}
		for _, s := range ps.Sources {
			if s.Name == k.source {
				return freeIdle(k.actor, s, held)
			}
		}
	}
	return false // the source is gone
}

// freeIdle answers whether s of the program actor is open and free with
// none of its agents holding a story: held names the agents whose heartbeat
// names a story, by program and agent.
func freeIdle(actor string, s board.Source, held map[[2]string]bool) bool {
	if s.State != "open" || !s.Free || s.Paused {
		return false // a closed, standby or paused source, or one not free, does not count
	}
	for _, ag := range s.Agents {
		if held[[2]string{actor, ag}] {
			return false
		}
	}
	return true
}
