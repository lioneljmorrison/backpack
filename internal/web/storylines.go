package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// storyLines streams a story's accepted work lines to a page watching it as
// Server-Sent Events: each line of each accepted batch, in the order the
// board kept them and with their secrets already cut, never a line of
// another story. History is not streamed: a page that connects reads it from
// the work-lines read route, and a watcher that falls behind is dropped by
// the hub and reconnects to catch up from there. The stream ends when the
// page goes away, its token is revoked, or it is dropped; a story that
// completes simply hears no more lines, none being accepted for it.
func (s *site) storyLines(w http.ResponseWriter, r *http.Request) {
	ws, err := s.workspace(r.PathValue("ws"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id := r.PathValue("id")
	if _, err := s.board.Story(ws.Slug, id); err != nil {
		s.fail(w, r, err)
		return
	}
	tok, _ := r.Cookie(cookieName) // there is one: the page is signed in
	lines, stop := s.live.SubscribeLines(ws.Slug, id)
	defer stop()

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
		case batch, ok := <-lines:
			if !ok {
				return // dropped or shut down: the page reconnects
			}
			for _, l := range batch {
				data, _ := json.Marshal(l)
				fmt.Fprintf(w, "event: line\ndata: %s\n\n", data)
			}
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
