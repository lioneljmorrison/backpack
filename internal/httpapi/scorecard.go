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

// decodeScore reads one row from dec. Every member is required.
func decodeScore(dec *json.Decoder) (board.Score, error) {
	var s board.Score
	// Each member's destination and what it must be, in the contract's order.
	fields := []struct {
		name, kind string
		into       any
	}{
		{"job", "a string", &s.Job}, {"source", "a string", &s.Source}, {"model", "a string", &s.Model},
		{"usable", "an integer", &s.Usable}, {"tries", "an integer", &s.Tries},
		{"recent_usable", "an integer", &s.RecentUsable}, {"recent_tries", "an integer", &s.RecentTries},
		{"average_seconds", "a number", &s.AverageSeconds},
		{"last_used", "a string", &s.LastUsed}, {"group", "a string", &s.Group},
		{"in_use", "a boolean", &s.InUse},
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
		if !seen[f.name] {
			return board.Score{}, fmt.Errorf("missing field %s", f.name)
		}
	}
	return s, nil
}
