package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// maxShoulderLimit is the most lines one page read may ask for, as the API's
// stream read allows.
const maxShoulderLimit = 1000

// workLinePage answers one page of a story's kept work lines as JSON, newest
// first, for the floor's panel: the board's paged read — the same one the
// API's stream route answers from — reached with the browser's cookie, which
// the API's bearer token cannot be. The paging is checked first, as the API's
// is: offset a whole number from 0 and limit a whole number from 1 to
// maxShoulderLimit, each given at most once.
func (s *site) workLinePage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	whole := func(name string, def, lo, hi int) (int, bool) {
		vs, given := q[name]
		if !given {
			return def, true
		}
		if len(vs) != 1 {
			return 0, false
		}
		n, err := strconv.Atoi(vs[0])
		if err != nil || n < lo || n > hi {
			return 0, false
		}
		return n, true
	}
	offset, ok := whole("offset", 0, 0, math.MaxInt)
	limit, ok2 := whole("limit", shoulderLinesPage, 1, maxShoulderLimit)
	if !ok || !ok2 {
		writeLinesJSON(w, http.StatusBadRequest, map[string]string{"error": "offset is a whole number from 0 and limit a whole number from 1 to " + strconv.Itoa(maxShoulderLimit) + ", each given at most once"})
		return
	}
	ls, err := s.board.ReadWorkLinesPage(r.PathValue("ws"), r.PathValue("id"), offset, limit)
	if err != nil {
		var e *board.Error
		switch {
		case errors.As(err, &e) && e.Kind == board.NotFound:
			writeLinesJSON(w, http.StatusNotFound, map[string]string{"error": e.Msg})
		case errors.As(err, &e) && e.Kind == board.Conflict:
			writeLinesJSON(w, http.StatusConflict, map[string]string{"error": e.Msg})
		default:
			log.Printf("web: %s %s: %v", r.Method, r.URL.Path, err)
			writeLinesJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the board is unavailable"})
		}
		return
	}
	writeLinesJSON(w, http.StatusOK, map[string]any{"lines": ls})
}

// writeLinesJSON answers a fetch from the floor's panel with JSON.
func writeLinesJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the response is already under way
}

// storyLines streams a story's accepted work lines to a page watching it as
// Server-Sent Events: each line of each accepted batch, in the order the
// board kept them and with their secrets already cut, never a line of
// another story. The stream also carries the story's view of its
// instructions: a change to the story that leaves that view as it was sends
// nothing, so the view travels only when an instruction is posted or
// answered. History is not streamed: a page that connects reads it from
// the work-lines read route, and a watcher that falls behind is dropped by
// the hub and reconnects to catch up from there. The stream ends when the
// page goes away, its token is revoked, or it is dropped; a story that
// completes simply hears no more lines, none being accepted for it.
// The story's page asks with ?run=1: it is also sent its run panel as the
// server renders it (run), and no lines.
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
	changes, stopChanges := s.live.Subscribe(ws.Slug)
	defer stopChanges()
	// The view the stream has last sent: a change to the story re-reads its
	// instructions and sends the new view only when it differs from this one.
	lastView := ""
	// A story already told something opens the stream with its view: the page
	// that subscribes may have been rendered before it was told.
	told := false
	if v, err := s.board.InstructionView(ws.Slug, id); err == nil {
		if data, err := json.Marshal(v); err == nil {
			lastView = string(data)
			told = len(v.Open) > 0 || v.Last != nil
		}
	}

	rc := http.NewResponseController(w)
	// The server's write timeout would cut the stream; this response has none.
	rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if told && !r.URL.Query().Has("run") {
		fmt.Fprintf(w, "event: instruction\ndata: %s\n\n", lastView)
	}
	rc.Flush()

	panel := &pusher{}
	var pauses <-chan string
	sendRun := func() {
		if data := panel.data(); data != nil {
			fmt.Fprintf(w, "event: run\ndata: %s\n\n", data)
		}
	}
	watching := r.URL.Query().Has("run")
	if watching {
		ch, stopPauses := s.live.SubscribePauses()
		defer stopPauses()
		pauses = ch
		panel.render = func(now time.Time) ([]byte, time.Time, error) { return s.storyPush(*ws, id, now, actor(r)) }
		sendRun()
		rc.Flush()
	}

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
			if watching {
				panel.changed()
				continue
			}
			for _, l := range batch {
				data, _ := json.Marshal(l)
				fmt.Fprintf(w, "event: line\ndata: %s\n\n", data)
			}
		case c, ok := <-changes:
			if !ok {
				return // dropped or shut down: the page reconnects
			}
			if c.Kind == board.KindStory && c.ID == id {
				panel.changed()
			}
			if watching || c.Kind != board.KindStory || c.ID != id {
				continue // not this story's change
			}
			v, err := s.board.InstructionView(ws.Slug, id)
			if err != nil {
				continue // the read refuses: there is no view to send
			}
			data, err := json.Marshal(v)
			if err != nil || string(data) == lastView {
				continue // the view is as the stream last sent it
			}
			lastView = string(data)
			fmt.Fprintf(w, "event: instruction\ndata: %s\n\n", data)
		case _, ok := <-pauses:
			if !ok {
				return // dropped: the page reconnects
			}
			panel.changed()
		case <-panel.due:
			sendRun()
		case <-panel.quiet:
			panel.quiet = nil
			sendRun()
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
