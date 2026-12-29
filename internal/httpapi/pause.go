package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// pauseRoutes lets a program say it cannot work, and why. The actor on the
// bearer token is the program, as on the staff and sources routes.
func pauseRoutes(v1 *http.ServeMux, b *board.Board) {
	v1.HandleFunc("PUT /v1/programs/pause", putPause(b))
}

func putPause(b *board.Board) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		problems, err := decodePause(w, r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := board.ValidatePause(problems); err != nil {
			fail(w, err)
			return
		}
		if err := b.SetPause(actor(r), problems); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// decodePause reads exactly one JSON object with a problems array, refusing a
// repeated or unknown member at either level.
func decodePause(w http.ResponseWriter, r *http.Request) ([]board.PauseProblem, error) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	problems := []board.PauseProblem{}
	seen, err := readJSONFields(dec, func(name string) error {
		if name != "problems" {
			return fmt.Errorf("unknown field %q", name)
		}
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("problems: %w", err)
		}
		if d, ok := tok.(json.Delim); !ok || d != '[' {
			return errors.New("problems must be an array")
		}
		for i := 0; dec.More(); i++ {
			p, err := decodePauseProblem(dec)
			if err != nil {
				return fmt.Errorf("problems[%d]: %w", i, err)
			}
			problems = append(problems, p)
		}
		if _, err := dec.Token(); err != nil { // closing ']'
			return fmt.Errorf("problems: %w", err)
		}
		return nil
	})
	if err != nil {
		if errors.Unwrap(err) == nil && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
			return nil, errors.New("request body must contain one JSON object with a problems array")
		}
		return nil, err
	}
	if !seen["problems"] {
		return nil, errors.New("missing field problems")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("unexpected content after the problems object")
	}
	return problems, nil
}

func decodePauseProblem(dec *json.Decoder) (board.PauseProblem, error) {
	var p board.PauseProblem
	into := map[string]*string{"text": &p.Text, "fix": &p.Fix}
	seen, err := readJSONFields(dec, func(name string) error {
		if into[name] == nil {
			return fmt.Errorf("unknown field %q", name)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if isNull(v) {
			return fmt.Errorf("%s cannot be null", name)
		}
		if err := checkRawString(v); err != nil {
			return fmt.Errorf("%s %w", name, err)
		}
		if err := json.Unmarshal(v, into[name]); err != nil {
			return fmt.Errorf("%s must be a string", name)
		}
		return nil
	})
	if err != nil {
		return p, err
	}
	for _, f := range []string{"text", "fix"} {
		if !seen[f] {
			return p, fmt.Errorf("missing field %s", f)
		}
	}
	return p, nil
}
