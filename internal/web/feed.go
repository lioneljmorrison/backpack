package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// feedEvent is all the company feed tells a page about a change: which
// workspace it came from, what kind of thing changed and its ID, never its
// content. The page fetches itself again to see it.
type feedEvent struct {
	Workspace string `json:"workspace"`
	Kind      string `json:"kind"`
	ID        string `json:"id"`
}

// companyFeed streams the board's changes from every workspace to a page as
// Server-Sent Events, so one connection carries the whole company until the
// page goes away, its token is revoked, or it falls behind. It watches the
// workspaces the board lists when the page connects: one created later is
// carried after reconnecting, and a workspace the token may not use sends
// nothing, it never being among them. It also watches the agents (S-129):
// the first message is every agent's state, then one update per agent per
// accepted batch of work lines and per staff change, carrying only each
// agent's latest line. A slow watcher is dropped by the hub and
// reconnects, as a workspace's feed does.
func (s *site) companyFeed(w http.ResponseWriter, r *http.Request) {
	all, err := s.board.Workspaces()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slugs := make([]string, len(all))
	for i := range all {
		slugs[i] = all[i].Slug
	}
	// Both subscriptions come before the opening state is read, so no
	// change or agent update falls into a gap between them.
	changes, stop := s.live.SubscribeAll(slugs)
	agents, stopAgents := s.live.SubscribeAgents()
	defer stop()
	defer stopAgents()
	states, err := s.board.AgentStates()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for i := range states {
		states[i] = carried(states[i], slugs)
	}
	tok, _ := r.Cookie(cookieName) // there is one: the page is signed in

	rc := http.NewResponseController(w)
	// The server's write timeout would cut the stream; this response has none.
	rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	rc.Flush()

	opening, _ := json.Marshal(states)
	fmt.Fprintf(w, "event: agents\ndata: %s\n\n", opening)
	if err := rc.Flush(); err != nil {
		return
	}

	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case c, ok := <-changes:
			if !ok {
				return // dropped or shut down: the page reconnects
			}
			data, _ := json.Marshal(feedEvent{Workspace: c.Workspace, Kind: c.Kind, ID: c.ID})
			fmt.Fprintf(w, "event: change\ndata: %s\n\n", data)
		case st, ok := <-agents:
			if !ok {
				return // dropped or shut down: the page reconnects
			}
			data, _ := json.Marshal(carried(st, slugs))
			fmt.Fprintf(w, "event: agent\ndata: %s\n\n", data)
		case <-ping.C:
			if _, ok, err := s.lookup(tok.Value); err != nil || !ok {
				return
			}
			fmt.Fprint(w, ": ping\n\n")
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}

// carried is the agent's state as this connection may show it. An agent
// whose story is in a workspace the connection does not carry — one created
// after the page connected, its changes never arriving on this stream — is
// shown without naming the story. Tokens are not scoped to workspaces
// today, so this is the closest real case of a workspace the page may not
// use.
func carried(st board.AgentState, slugs []string) board.AgentState {
	if !slices.Contains(slugs, st.Workspace) {
		st.Story = ""
	}
	return st
}
