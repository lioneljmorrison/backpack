package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/lioneljmorrison/backpack/internal/auth"
	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// jobsPingEvery is how often an idle jobs stream sends a keep-alive and
// re-checks its token. Tests shorten it.
var jobsPingEvery = 25 * time.Second

// jobs streams a program the work waiting for it as Server-Sent Events: the
// whole list at once, then a fresh one whenever it changes. The list is the
// state, never an event to act on: the program still has to take a story.
// Any board change, and any movement in the company conversation, makes it
// look again, so no way for a story to become ready — or a question to
// arrive — can be missed, and a dropped stream is mended by reconnecting.
func jobs(b *board.Board, hub *live.Hub, programs *live.Programs, lookup auth.LookupFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws := r.PathValue("ws")
		program, _ := auth.ActorFrom(r.Context())
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")

		// Subscribe before the first read, so a change in between is not lost.
		// The conversation is company-wide, so its events come from their own
		// group beside the workspace's; either one makes the list look again.
		changes, stop := hub.Subscribe(ws)
		chats, stopChats := hub.SubscribeChats()
		defer stop()
		defer stopChats()
		pauses, stopPauses := hub.SubscribePauses()
		defer stopPauses()
		var last []byte
		read := func() ([]byte, error) {
			l, err := b.Jobs(ws, program)
			if err != nil {
				return nil, err
			}
			return json.Marshal(l)
		}
		data, err := read()
		if err != nil {
			fail(w, err) // an ordinary error, before any stream headers
			return
		}

		// The workspace is good: this program is connected until the stream
		// ends, and 15 minutes after its last one ends its stories go back.
		if programs != nil {
			gone := programs.Connect(ws, program)
			hub.PublishPause(program) // the floor says whether a paused program is connected
			defer func() { gone(); hub.PublishPause(program) }()
		}

		rc := http.NewResponseController(w)
		// The server's write timeout would cut the stream; this response has none.
		rc.SetWriteDeadline(time.Time{})
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		send := func() bool {
			if bytes.Equal(data, last) {
				return true
			}
			last = data
			fmt.Fprintf(w, "event: jobs\ndata: %s\n\n", data)
			return rc.Flush() == nil
		}
		if !send() {
			return
		}

		ping := time.NewTicker(jobsPingEvery)
		defer ping.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case _, ok := <-changes:
				if !ok {
					return // dropped or shut down: the program reconnects
				}
				// Whatever else changed meanwhile is covered by one fresh read.
				open := true
				for drained := false; open && !drained; {
					select {
					case _, open = <-changes:
					default:
						drained = true
					}
				}
				if data, err = read(); err != nil || !send() || !open {
					return
				}
			case _, ok := <-chats:
				if !ok {
					return // dropped or shut down: the program reconnects
				}
				// A conversation event may have moved the chat list; send()
				// skips the push when the list is what it already sent.
				if data, err = read(); err != nil || !send() {
					return
				}
			case who, ok := <-pauses:
				if !ok {
					return // dropped or shut down: the program reconnects
				}
				if who != program {
					continue
				}
				// A person asked this program to check again, or it answered.
				if data, err = read(); err != nil || !send() {
					return
				}
			case <-ping.C:
				if _, ok, err := lookup(token); err != nil || !ok {
					return
				}
				fmt.Fprint(w, ": ping\n\n")
				if rc.Flush() != nil {
					return
				}
			}
		}
	}
}
