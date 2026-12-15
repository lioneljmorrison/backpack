package httpapi

import (
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The page of work lines a read answers: the default limit, and the most one
// may ask for.
const (
	defaultWorkLinesLimit = 100
	maxWorkLinesLimit     = 1000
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

// getWorkLines answers one page of a story's kept work lines, newest first.
// Any signed-in caller reads any story's lines; the board answers the
// refusals (an unknown workspace or story is a 404).
func (a boardAPI) getWorkLines(w http.ResponseWriter, r *http.Request) {
	offset, limit, ok := workLinesPaging(r)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "offset is a whole number from 0 and limit a whole number from 1 to " + strconv.Itoa(maxWorkLinesLimit) + ", each given at most once"})
		return
	}
	ls, err := a.b.ReadWorkLinesPage(r.PathValue("ws"), r.PathValue("id"), offset, limit)
	respond(w, http.StatusOK, map[string]any{"lines": ls}, err)
}

// workLinesPaging reads the offset and limit query values: the whole-number
// offset and limit, each given at most once and within its range, or the
// defaults when not given. ok is false when a value breaks any of that.
func workLinesPaging(r *http.Request) (offset, limit int, ok bool) {
	q := r.URL.Query()
	offset, ok = pageValue(q, "offset", 0, 0, math.MaxInt)
	if !ok {
		return
	}
	limit, ok = pageValue(q, "limit", defaultWorkLinesLimit, 1, maxWorkLinesLimit)
	return
}

// pageValue answers one paging query value: given at most once, a whole
// number within lo..hi, or def when it is not given. ok is false when the
// value breaks any of that.
func pageValue(q url.Values, name string, def, lo, hi int) (int, bool) {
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
