package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// staffRoutes serves a program's whole staff roster. The actor on the bearer
// token owns the roster; neither workspaces nor the jobs feed are involved.
func staffRoutes(v1 *http.ServeMux, b *board.Board) {
	v1.HandleFunc("PUT /v1/programs/staff", putStaff(b))
	v1.HandleFunc("GET /v1/programs/staff", getStaff(b))
}

func putStaff(b *board.Board) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		staff, err := decodeStaff(w, r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := board.ValidateStaff(staff); err != nil {
			fail(w, err)
			return
		}
		if err := b.SetStaff(actor(r), staff); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func getStaff(b *board.Board) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		programs, err := b.ProgramStaff()
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"programs": programs})
	}
}

// decodeStaff reads exactly one JSON object with a staff array of agents.
// Members are read in order at both the request and agent level, so a repeated
// name is refused instead of silently replacing the earlier value, and a value
// that fails to parse is blamed on the field that named it. Every field is
// checked before any of the roster is written, and every refusal names the
// offending field when there is one.
func decodeStaff(w http.ResponseWriter, r *http.Request) ([]board.Agent, error) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	staff := []board.Agent{}
	seen, err := readJSONFields(dec, func(name string) error {
		if name != "staff" {
			return fmt.Errorf("unknown field %q", name)
		}
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("staff: %w", err)
		}
		if d, ok := tok.(json.Delim); !ok || d != '[' {
			return errors.New("staff must be an array")
		}
		for i := 0; dec.More(); i++ {
			a, err := decodeAgent(dec)
			if err != nil {
				return fmt.Errorf("staff[%d]: %w", i, err)
			}
			staff = append(staff, a)
		}
		end, err := dec.Token() // closing ']'
		if err != nil {
			return fmt.Errorf("staff: %w", err)
		}
		if d, ok := end.(json.Delim); !ok || d != ']' {
			return errors.New("staff must be an array")
		}
		return nil
	})
	if err != nil {
		// A body with no JSON at all makes the first Token in readJSONFields
		// return a bare io.EOF (or io.ErrUnexpectedEOF). Report that as a
		// request-shape error rather than leaking "EOF" to the client. An EOF
		// wrapped with a field name keeps its wording, so it still names the
		// offending field.
		if errors.Unwrap(err) == nil && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
			return nil, errors.New("request body must contain one JSON object with a staff array")
		}
		return nil, err
	}
	if !seen["staff"] {
		return nil, errors.New("missing field staff")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		// Any value after the staff object -- object, array, null, number,
		// string or boolean -- or trailing text that is not valid JSON is
		// refused with the same message.
		return nil, errors.New("unexpected content after the staff object")
	}
	return staff, nil
}

// readJSONFields reads a JSON object's members one at a time, in the order
// they appear, calling read for each member so it can consume that member's
// value from dec. A name that appears twice is refused, naming the field,
// rather than letting the later value silently win. The set of names read is
// returned so callers can check that every required field was present.
func readJSONFields(dec *json.Decoder, read func(name string) error) (map[string]bool, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("want a JSON object")
	}
	seen := make(map[string]bool)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, ok := tok.(string)
		if !ok {
			return nil, errors.New("want a JSON object field name")
		}
		if seen[name] {
			return nil, fmt.Errorf("repeated field %q", name)
		}
		seen[name] = true
		if err := read(name); err != nil {
			return nil, err
		}
	}
	end, err := dec.Token() // closing '}'
	if err != nil {
		return nil, err
	}
	if d, ok := end.(json.Delim); !ok || d != '}' {
		return nil, errors.New("want a JSON object")
	}
	return seen, nil
}

// decodeAgent reads one agent object from dec. Its members are read in order
// and a repeated one is refused; a value that fails to parse names its field.
func decodeAgent(dec *json.Decoder) (board.Agent, error) {
	var a board.Agent
	textFields := map[string]*string{
		"id": &a.ID, "name": &a.Name, "role": &a.Role, "model": &a.Model, "colour": &a.Colour,
	}
	seen, err := readJSONFields(dec, func(name string) error {
		if !staffField[name] {
			return fmt.Errorf("unknown field %q", name)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if isNull(v) {
			return fmt.Errorf("%s cannot be null", name)
		}
		if name == "answers_chat" {
			if err := json.Unmarshal(v, &a.AnswersChat); err != nil {
				return errors.New("answers_chat must be a boolean")
			}
			return nil
		}
		// encoding/json silently turns invalid UTF-8 and unpaired surrogate
		// escapes into U+FFFD, which the board's plain-text rule accepts. Check
		// the raw token first so neither can smuggle a replacement character in.
		if err := checkRawString(v); err != nil {
			return fmt.Errorf("%s %w", name, err)
		}
		if err := json.Unmarshal(v, textFields[name]); err != nil {
			return fmt.Errorf("%s must be a string", name)
		}
		return nil
	})
	if err != nil {
		return board.Agent{}, err
	}
	for _, f := range []string{"id", "name", "role", "model", "colour", "answers_chat"} {
		if !seen[f] {
			return board.Agent{}, fmt.Errorf("missing field %s", f)
		}
	}
	return a, nil
}

var staffField = map[string]bool{
	"id": true, "name": true, "role": true, "model": true, "colour": true, "answers_chat": true,
}

func isNull(raw json.RawMessage) bool { return string(raw) == "null" }

// checkRawString inspects a raw JSON string token before its value is decoded.
// It refuses invalid UTF-8 bytes and unpaired UTF-16 surrogate escapes, both
// of which encoding/json would silently replace with U+FFFD. Valid surrogate
// pairs, escaped backslashes and an explicitly supplied U+FFFD are left alone.
// Non-string tokens are left to json.Unmarshal, which reports a type mismatch.
func checkRawString(raw json.RawMessage) error {
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return nil
	}
	s := raw[1 : len(raw)-1]
	if !utf8.Valid(s) {
		return errors.New("contains invalid UTF-8")
	}
	for i := 0; i < len(s); {
		if s[i] != '\\' {
			_, n := utf8.DecodeRune(s[i:])
			i += n
			continue
		}
		i++ // consume the backslash
		if i >= len(s) {
			return errors.New("has an incomplete escape")
		}
		if s[i] != 'u' {
			i++ // \", \\, \/, \b, \f, \n, \r or \t
			continue
		}
		if i+4 >= len(s) {
			return errors.New("has an incomplete escape")
		}
		cp, ok := hexQuad(s[i+1 : i+5])
		if !ok {
			return errors.New("has a bad escape")
		}
		i += 5
		switch {
		case cp >= 0xD800 && cp <= 0xDBFF:
			// A high surrogate is only valid immediately followed by a low one.
			if i+6 <= len(s) && s[i] == '\\' && s[i+1] == 'u' {
				if lo, ok := hexQuad(s[i+2 : i+6]); ok && lo >= 0xDC00 && lo <= 0xDFFF {
					i += 6
					continue
				}
			}
			return errors.New("has an unpaired UTF-16 surrogate escape")
		case cp >= 0xDC00 && cp <= 0xDFFF:
			return errors.New("has an unpaired UTF-16 surrogate escape")
		}
	}
	return nil
}

// hexQuad reads the four hex digits of a JSON \u escape.
func hexQuad(s []byte) (rune, bool) {
	var v rune
	for _, c := range s {
		var d rune
		switch {
		case c >= '0' && c <= '9':
			d = rune(c - '0')
		case c >= 'a' && c <= 'f':
			d = rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = rune(c-'A') + 10
		default:
			return 0, false
		}
		v = v<<4 | d
	}
	return v, true
}
