package httpapi

import (
	"io"
	"net/http"
	"strconv"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// chatRoutes serves the company-wide conversation routes: an answering
// program posts answer lines for one message and closes it when done.
// Neither involves a workspace; the actor on the bearer token answers, and
// the board answers the refusals (an unknown message is a 404, a message
// claimed by another program, already answered, or a program with no agent
// that answers chat is a 409).
func chatRoutes(v1 *http.ServeMux, b *board.Board) {
	v1.HandleFunc("POST /v1/programs/chat/{seq}/lines", postChatLines(b))
	v1.HandleFunc("POST /v1/programs/chat/{seq}/done", completeChat(b))
}

// postChatLines keeps a batch of answer lines for one message, in the
// answering program's name, and answers with the kept lines and their
// sequence numbers. The body is newline-delimited JSON, read up to the limit
// plus one byte, so an over-long batch is refused as too large rather than
// read whole; the board answers the refusals, in order, from the raw body.
func postChatLines(b *board.Board) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		seq, ok := chatSeq(w, r)
		if !ok {
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, board.MaxStreamBatch+1))
		if err != nil {
			fail(w, err)
			return
		}
		ls, err := b.PostChatLines(actor(r), seq, body)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"lines": ls})
	}
}

// completeChat closes one message: only the claiming program may do it, and
// only while the message is unanswered. The board answers the refusals.
func completeChat(b *board.Board) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		seq, ok := chatSeq(w, r)
		if !ok {
			return
		}
		if err := b.CompleteChat(actor(r), seq); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// chatSeq reads the message's sequence number from the path. A message is
// referred to by its whole number from 1; anything else is a bad request.
func chatSeq(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("seq"))
	if err != nil || n < 1 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a message is referred to by its sequence number"})
		return 0, false
	}
	return n, true
}
