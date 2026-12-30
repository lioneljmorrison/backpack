package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// scorecardRoutes serves a program's whole scorecard. The actor on the bearer
// token owns the list, exactly the sources route's shape. There is no
// read-back route.
func scorecardRoutes(v1 *http.ServeMux, b *board.Board) {
	v1.HandleFunc("PUT /v1/programs/scorecard", putScorecard(b))
}

func putScorecard(b *board.Board) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scores, err := decodeScores(w, r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := board.ValidateScorecard(scores); err != nil {
			fail(w, err)
			return
		}
		if err := b.SetScorecard(actor(r), scores); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// decodeScores reads exactly one JSON object with a scores array, as strictly
// as decodeSources does.
func decodeScores(w http.ResponseWriter, r *http.Request) ([]board.Score, error) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	scores := []board.Score{}
	seen, err := readJSONFields(dec, func(name string) error {
		if name != "scores" {
			return fmt.Errorf("unknown field %q", name)
		}
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("scores: %w", err)
		}
		if d, ok := tok.(json.Delim); !ok || d != '[' {
			return errors.New("scores must be an array")
		}
		for i := 0; dec.More(); i++ {
			s, err := decodeScore(dec)
			if err != nil {
				return fmt.Errorf("scores[%d]: %w", i, err)
			}
			scores = append(scores, s)
		}
		if _, err := dec.Token(); err != nil { // closing ']'
			return fmt.Errorf("scores: %w", err)
		}
		return nil
	})
	if err != nil {
		// A body with no JSON at all, as in decodeSources.
		if errors.Unwrap(err) == nil && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
			return nil, errors.New("request body must contain one JSON object with a scores array")
		}
		return nil, err
	}
	if !seen["scores"] {
		return nil, errors.New("missing field scores")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("unexpected content after the scores object")
	}
	return scores, nil
}

// decodeScore reads one row from dec. Every member but the last five, the
// program's order, is required.
func decodeScore(dec *json.Decoder) (board.Score, error) {
	var s board.Score
	// Each member's destination and what it must be, in the contract's order.
	fields := []struct {
		name, kind string
		into       any
		optional   bool
	}{
		{name: "job", kind: "a string", into: &s.Job},
		{name: "source", kind: "a string", into: &s.Source},
		{name: "model", kind: "a string", into: &s.Model},
		{name: "usable", kind: "an integer", into: &s.Usable},
		{name: "tries", kind: "an integer", into: &s.Tries},
		{name: "recent_usable", kind: "an integer", into: &s.RecentUsable},
		{name: "recent_tries", kind: "an integer", into: &s.RecentTries},
		{name: "average_seconds", kind: "a number", into: &s.AverageSeconds},
		{name: "last_used", kind: "a string", into: &s.LastUsed},
		{name: "group", kind: "a string", into: &s.Group},
		{name: "in_use", kind: "a boolean", into: &s.InUse},
		{name: "place", kind: "an integer", into: &s.Place, optional: true},
		{name: "risk", kind: "an integer", into: &s.Risk, optional: true},
		{name: "time", kind: "an integer", into: &s.Time, optional: true},
		{name: "cost", kind: "an integer", into: &s.Cost, optional: true},
		{name: "note", kind: "a string", into: &s.Note, optional: true},
	}
	seen, err := readJSONFields(dec, func(name string) error {
		for _, f := range fields {
			if f.name != name {
				continue
			}
			var v json.RawMessage
			if err := dec.Decode(&v); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if isNull(v) {
				return fmt.Errorf("%s cannot be null", name)
			}
			// Before decoding, which would replace bad text with U+FFFD.
			if f.kind == "a string" {
				if err := checkRawString(v); err != nil {
					return fmt.Errorf("%s %w", name, err)
				}
			}
			if err := json.Unmarshal(v, f.into); err != nil {
				return fmt.Errorf("%s must be %s", name, f.kind)
			}
			return nil
		}
		return fmt.Errorf("unknown field %q", name)
	})
	if err != nil {
		return board.Score{}, err
	}
	for _, f := range fields {
		if !seen[f.name] && !f.optional {
			return board.Score{}, fmt.Errorf("missing field %s", f.name)
		}
	}
	return s, nil
}
