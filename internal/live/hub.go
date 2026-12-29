// Package live passes the board's changes to the pages watching a
// workspace, or to the one watching the whole company, and the agents'
// states to the pages watching the company, so they can show them without
// being reloaded.
package live

import (
	"sync"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Buffer is how many changes a watcher may fall behind before it is
// dropped.
const Buffer = 32

// Hub passes each change to everyone watching its workspace, each agent
// state to every agent watcher, each alarm to every alarm watcher, each
// notable event to every notable watcher, each kept message of the
// company-wide conversation to every chat watcher, and each accepted batch
// of a story's work lines to everyone watching that story.
// It lives in the one Backpack process; nothing leaves the host.
type Hub struct {
	mu       sync.Mutex
	watchers map[string]map[chan board.Change]struct{}       // workspace → its watchers
	watched  map[chan board.Change]map[string]struct{}       // watcher → its workspaces
	agents   map[chan board.AgentState]struct{}              // agent watchers
	chats    map[chan board.ChatEntry]struct{}               // chat watchers
	alarms   map[chan Alarm]struct{}                         // alarm watchers
	notables map[chan Notable]struct{}                       // notable watchers
	pauses   map[chan string]struct{}                        // pause watchers
	lines    map[storyKey]map[chan []board.WorkLine]struct{} // story → its line watchers
	linesOf  map[chan []board.WorkLine]storyKey              // watcher → its story
}

// storyKey is one story of one workspace: a story's line watchers are keyed
// by it, so a line of another story never reaches them.
type storyKey struct{ ws, id string }

// New returns a hub with no watchers.
func New() *Hub {
	return &Hub{
		watchers: map[string]map[chan board.Change]struct{}{},
		watched:  map[chan board.Change]map[string]struct{}{},
		agents:   map[chan board.AgentState]struct{}{},
		chats:    map[chan board.ChatEntry]struct{}{},
		alarms:   map[chan Alarm]struct{}{},
		notables: map[chan Notable]struct{}{},
		pauses:   map[chan string]struct{}{},
		lines:    map[storyKey]map[chan []board.WorkLine]struct{}{},
		linesOf:  map[chan []board.WorkLine]storyKey{},
	}
}

// Subscribe watches workspace ws. The channel is closed when stop is
// called, or when the watcher falls behind and is dropped.
func (h *Hub) Subscribe(ws string) (<-chan board.Change, func()) {
	return h.SubscribeAll([]string{ws})
}

// SubscribeAll watches every workspace in wss with the one watcher: the
// channel carries the changes of all of them, on one buffer, and is closed
// when stop is called or the watcher falls behind on any of them.
func (h *Hub) SubscribeAll(wss []string) (<-chan board.Change, func()) {
	ch := make(chan board.Change, Buffer)
	h.mu.Lock()
	h.watched[ch] = map[string]struct{}{}
	for _, ws := range wss {
		if h.watchers[ws] == nil {
			h.watchers[ws] = map[chan board.Change]struct{}{}
		}
		h.watchers[ws][ch] = struct{}{}
		h.watched[ch][ws] = struct{}{}
	}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		h.drop(ch)
		h.mu.Unlock()
	}
}

// Publish passes c to its workspace's watchers, for the board's OnChange.
// It never waits: a watcher whose buffer is full is dropped, and its page
// reconnects and fetches itself again.
func (h *Hub) Publish(c board.Change) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.watchers[c.Workspace] {
		select {
		case ch <- c:
		default:
			h.drop(ch)
		}
	}
}

// SubscribeAgents watches every agent state, whoever it concerns: the
// company feed's pages, which are not keyed by a workspace. The channel is
// closed when stop is called, or when the watcher falls behind and is
// dropped.
func (h *Hub) SubscribeAgents() (<-chan board.AgentState, func()) {
	ch := make(chan board.AgentState, Buffer)
	h.mu.Lock()
	h.agents[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if _, ok := h.agents[ch]; ok {
			delete(h.agents, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
}

// PublishAgent passes s to every agent watcher, for the board's OnAgents.
// It never waits: a watcher whose buffer is full is dropped, and its page
// reconnects and reads the agents' states again.
func (h *Hub) PublishAgent(s board.AgentState) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.agents {
		select {
		case ch <- s:
		default:
			delete(h.agents, ch)
			close(ch)
		}
	}
}

// SubscribeChats watches every kept message of the company-wide
// conversation: the company feed's pages, which are not keyed by a
// workspace. The channel is closed when stop is called, or when the watcher
// falls behind and is dropped.
func (h *Hub) SubscribeChats() (<-chan board.ChatEntry, func()) {
	ch := make(chan board.ChatEntry, Buffer)
	h.mu.Lock()
	h.chats[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if _, ok := h.chats[ch]; ok {
			delete(h.chats, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
}

// PublishChat passes e to every chat watcher, for the board's OnChat. It
// never waits: a watcher whose buffer is full is dropped, and its page
// reconnects and rebuilds the panel from the opening.
func (h *Hub) PublishChat(e board.ChatEntry) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.chats {
		select {
		case ch <- e:
		default:
			delete(h.chats, ch)
			close(ch)
		}
	}
}

// SubscribeAlarms watches every alarm raised or cleared, whoever it concerns:
// the company feed's pages, which are not keyed by an agent. The channel is
// closed when stop is called, or when the watcher falls behind and is
// dropped.
func (h *Hub) SubscribeAlarms() (<-chan Alarm, func()) {
	ch := make(chan Alarm, Buffer)
	h.mu.Lock()
	h.alarms[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if _, ok := h.alarms[ch]; ok {
			delete(h.alarms, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
}

// PublishAlarm passes al to every alarm watcher, for the alarms tracker's
// raise and clear. It never waits: a watcher whose buffer is full is
// dropped, and its page reconnects and reads the alarms again.
func (h *Hub) PublishAlarm(al Alarm) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.alarms {
		select {
		case ch <- al:
		default:
			delete(h.alarms, ch)
			close(ch)
		}
	}
}

// SubscribePauses watches for a program whose pause changed, by its name: the
// company feed's pages and the programs' own job streams, which then read the
// pauses. The channel is closed when stop is called, or when the watcher falls
// behind and is dropped.
func (h *Hub) SubscribePauses() (<-chan string, func()) {
	ch := make(chan string, Buffer)
	h.mu.Lock()
	h.pauses[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if _, ok := h.pauses[ch]; ok {
			delete(h.pauses, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
}

// PublishPause passes the program's name to every pause watcher, for the
// board's OnPause. It never waits: a watcher whose buffer is full is dropped,
// and reconnects and reads the pauses again.
func (h *Hub) PublishPause(actor string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.pauses {
		select {
		case ch <- actor:
		default:
			delete(h.pauses, ch)
			close(ch)
		}
	}
}

// SubscribeNotables watches every notable event on the company feed,
// whoever it concerns: the company feed's pages, which are not keyed by a
// workspace. The channel is closed when stop is called, or when the watcher
// falls behind and is dropped.
func (h *Hub) SubscribeNotables() (<-chan Notable, func()) {
	ch := make(chan Notable, Buffer)
	h.mu.Lock()
	h.notables[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if _, ok := h.notables[ch]; ok {
			delete(h.notables, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
}

// PublishNotable passes nt to every notable watcher, for the notables
// tracker. It never waits: a watcher whose buffer is full is dropped, and
// its page reconnects and reads the feed again.
func (h *Hub) PublishNotable(nt Notable) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.notables {
		select {
		case ch <- nt:
		default:
			delete(h.notables, ch)
			close(ch)
		}
	}
}

// SubscribeLines watches one story's work lines: every accepted batch of
// them, whole and in the order the board kept them. The channel is closed
// when stop is called, or when the watcher falls behind and is dropped.
func (h *Hub) SubscribeLines(ws, id string) (<-chan []board.WorkLine, func()) {
	ch := make(chan []board.WorkLine, Buffer)
	k := storyKey{ws, id}
	h.mu.Lock()
	h.linesOf[ch] = k
	if h.lines[k] == nil {
		h.lines[k] = map[chan []board.WorkLine]struct{}{}
	}
	h.lines[k][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		h.dropLines(ch)
		h.mu.Unlock()
	}
}

// PublishLines passes a kept batch to the watchers of that one story, for
// the board's OnWorkLines. It never waits: a watcher whose buffer is full
// is dropped, and its page reconnects and catches up from the read route.
func (h *Hub) PublishLines(ws, id string, lines []board.WorkLine) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.lines[storyKey{ws, id}] {
		select {
		case ch <- lines:
		default:
			h.dropLines(ch)
		}
	}
}

// dropLines closes a story-line watcher once and forgets its story. The
// caller holds the lock.
func (h *Hub) dropLines(ch chan []board.WorkLine) {
	k, ok := h.linesOf[ch]
	if !ok {
		return
	}
	delete(h.lines[k], ch)
	if len(h.lines[k]) == 0 {
		delete(h.lines, k)
	}
	delete(h.linesOf, ch)
	close(ch)
}

// drop closes a watcher once, out of every workspace it watched. The
// caller holds the lock.
func (h *Hub) drop(ch chan board.Change) {
	wss, ok := h.watched[ch]
	if !ok {
		return
	}
	for ws := range wss {
		delete(h.watchers[ws], ch)
		if len(h.watchers[ws]) == 0 {
			delete(h.watchers, ws)
		}
	}
	delete(h.watched, ch)
	close(ch)
}

// Close ends every watcher's stream, for the server's shutdown: a stream
// never finishes on its own, and the pages reconnect to the next server.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	chans := make([]chan board.Change, 0, len(h.watched))
	for ch := range h.watched {
		chans = append(chans, ch)
	}
	for _, ch := range chans {
		h.drop(ch)
	}
	for ch := range h.agents {
		delete(h.agents, ch)
		close(ch)
	}
	for ch := range h.chats {
		delete(h.chats, ch)
		close(ch)
	}
	for ch := range h.alarms {
		delete(h.alarms, ch)
		close(ch)
	}
	for ch := range h.notables {
		delete(h.notables, ch)
		close(ch)
	}
	for ch := range h.pauses {
		delete(h.pauses, ch)
		close(ch)
	}
	lineChans := make([]chan []board.WorkLine, 0, len(h.linesOf))
	for ch := range h.linesOf {
		lineChans = append(lineChans, ch)
	}
	for _, ch := range lineChans {
		h.dropLines(ch)
	}
}
