package httpapi

import (
	"io"
	"net/http"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// postWorkLines keeps a batch of a program's work lines for a story. The body
// is newline-delimited JSON, read up to the limit plus one byte, so an over-
// long batch is refused as too large rather than read whole; the board
// answers the refusals, in order, from the raw body.
func (a boardAPI) postWorkLines(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, board.MaxStreamBatch+1))
	if err != nil {
		fail(w, err)
		return
	}
	if err := a.b.PostWorkLines(r.PathValue("ws"), actor(r), r.PathValue("id"), body); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
