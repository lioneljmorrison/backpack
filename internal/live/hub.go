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

// Hub passes each change to everyone watching its workspace, and each agent
// state to every agent watcher. It lives in the one Backpack process;
// nothing leaves the host.
type Hub struct {
	mu       sync.Mutex
	watchers map[string]map[chan board.Change]struct{} // workspace → its watchers
	watched  map[chan board.Change]map[string]struct{} // watcher → its workspaces
	agents   map[chan board.AgentState]struct{}        // agent watchers
}

// New returns a hub with no watchers.
func New() *Hub {
	return &Hub{
		watchers: map[string]map[chan board.Change]struct{}{},
		watched:  map[chan board.Change]map[string]struct{}{},
		agents:   map[chan board.AgentState]struct{}{},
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
}
