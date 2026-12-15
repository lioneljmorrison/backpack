package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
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
// nothing, it never being among them. A slow watcher is dropped by the hub
// and reconnects, as a workspace's feed does.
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
	changes, stop := s.live.SubscribeAll(slugs)
	defer stop()
	tok, _ := r.Cookie(cookieName) // there is one: the page is signed in

	rc := http.NewResponseController(w)
	// The server's write timeout would cut the stream; this response has none.
	rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	rc.Flush()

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
