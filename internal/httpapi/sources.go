package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// sourceRoutes serves a program's whole list of source readings. The actor on
// the bearer token owns the list; neither workspaces nor the jobs feed are
// involved, exactly the staff route's shape. There is no read-back route.
func sourceRoutes(v1 *http.ServeMux, b *board.Board) {
	v1.HandleFunc("PUT /v1/programs/sources", putSources(b))
}

func putSources(b *board.Board) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sources, adds, err := decodeSources(w, r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := b.ValidateSources(actor(r), sources); err != nil {
			fail(w, err)
			return
		}
		if err := b.SetProgramSources(actor(r), sources, adds); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// decodeSources reads exactly one JSON object with a sources array and,
// optionally, an adds array, which is nil when left out. Members
// are read in order at every level, so a repeated name is refused instead of
// silently replacing the earlier value, and a value that fails to parse is
// blamed on the field that named it. The body is capped like every other.
func decodeSources(w http.ResponseWriter, r *http.Request) ([]board.Source, []board.AddAnswer, error) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	sources := []board.Source{}
	var adds []board.AddAnswer
	seen, err := readJSONFields(dec, func(name string) error {
		if name == "adds" {
			return decodeSourceAdds(dec, &adds)
		}
		if name != "sources" {
			return fmt.Errorf("unknown field %q", name)
		}
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("sources: %w", err)
		}
		if d, ok := tok.(json.Delim); !ok || d != '[' {
			return errors.New("sources must be an array")
		}
		for i := 0; dec.More(); i++ {
			s, err := decodeSource(dec)
			if err != nil {
				return fmt.Errorf("sources[%d]: %w", i, err)
			}
			sources = append(sources, s)
		}
		end, err := dec.Token() // closing ']'
		if err != nil {
			return fmt.Errorf("sources: %w", err)
		}
		if d, ok := end.(json.Delim); !ok || d != ']' {
			return errors.New("sources must be an array")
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
			return nil, nil, errors.New("request body must contain one JSON object with a sources array")
		}
		return nil, nil, err
	}
	if !seen["sources"] {
		return nil, nil, errors.New("missing field sources")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		// Any value after the sources object -- object, array, null, number,
		// string or boolean -- or trailing text that is not valid JSON is
		// refused with the same message.
		return nil, nil, errors.New("unexpected content after the sources object")
	}
	return sources, adds, nil
}

// decodeSource reads one source object from dec. Its members are all required
// but unreachable, refused, tried, paused and limits; agents, windows and limits
// are arrays read in the same order.
func decodeSource(dec *json.Decoder) (board.Source, error) {
	var s board.Source
	textFields := map[string]*string{
		"name": &s.Name, "state": &s.State, "reason": &s.Reason, "tried": &s.Tried,
	}
	flags := map[string]*bool{"free": &s.Free, "unreachable": &s.Unreachable, "refused": &s.Refused, "paused": &s.Paused}
	seen, err := readJSONFields(dec, func(name string) error {
		if !sourceField[name] {
			return fmt.Errorf("unknown field %q", name)
		}
		// The arrays are read straight from dec, so their members keep
		// their order and position; every other member is read as one token.
		switch name {
		case "agents":
			return decodeSourceAgents(dec, &s.Agents)
		case "windows":
			return decodeSourceWindows(dec, &s.Windows)
		case "limits":
			return decodeSourceLimits(dec, &s.Limits)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if isNull(v) {
			return fmt.Errorf("%s cannot be null", name)
		}
		if flag := flags[name]; flag != nil {
			if err := json.Unmarshal(v, flag); err != nil {
				return fmt.Errorf("%s must be a boolean", name)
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
		return board.Source{}, err
	}
	for _, f := range []string{"name", "state", "reason", "free", "agents", "windows"} {
		if !seen[f] {
			return board.Source{}, fmt.Errorf("missing field %s", f)
		}
	}
	return s, nil
}

var sourceField = map[string]bool{
	"name": true, "state": true, "reason": true, "free": true, "agents": true, "windows": true,
	"unreachable": true, "refused": true, "tried": true, "paused": true, "limits": true,
}

// decodeSourceAgents reads the agents array from dec's current position: an
// array of strings, read in order, each checked raw before it is decoded.
func decodeSourceAgents(dec *json.Decoder, into *[]string) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("agents: %w", err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return errors.New("agents must be an array of strings")
	}
	agents := []string{}
	for i := 0; dec.More(); i++ {
		var item json.RawMessage
		if err := dec.Decode(&item); err != nil {
			return fmt.Errorf("agents[%d]: %w", i, err)
		}
		if isNull(item) {
			return fmt.Errorf("agents[%d] cannot be null", i)
		}
		if err := checkRawString(item); err != nil {
			return fmt.Errorf("agents[%d] %w", i, err)
		}
		var id string
		if err := json.Unmarshal(item, &id); err != nil {
			return fmt.Errorf("agents[%d] must be a string", i)
		}
		agents = append(agents, id)
	}
	end, err := dec.Token() // closing ']'
	if err != nil {
		return fmt.Errorf("agents: %w", err)
	}
	if d, ok := end.(json.Delim); !ok || d != ']' {
		return errors.New("agents must be an array of strings")
	}
	*into = agents
	return nil
}

// decodeSourceWindows reads the windows array from dec's current position.
func decodeSourceWindows(dec *json.Decoder, into *[]board.SourceWindow) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("windows: %w", err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return errors.New("windows must be an array")
	}
	windows := []board.SourceWindow{}
	for i := 0; dec.More(); i++ {
		w, err := decodeSourceWindow(dec)
		if err != nil {
			return fmt.Errorf("windows[%d]: %w", i, err)
		}
		windows = append(windows, w)
	}
	end, err := dec.Token() // closing ']'
	if err != nil {
		return fmt.Errorf("windows: %w", err)
	}
	if d, ok := end.(json.Delim); !ok || d != ']' {
		return errors.New("windows must be an array")
	}
	*into = windows
	return nil
}

// decodeSourceWindow reads one window object from dec. Its five members are
// all required, read in order like an agent's.
func decodeSourceWindow(dec *json.Decoder) (board.SourceWindow, error) {
	var w board.SourceWindow
	textFields := map[string]*string{
		"name": &w.Name, "reset_at": &w.ResetAt, "length": &w.Length,
	}
	seen, err := readJSONFields(dec, func(name string) error {
		if !sourceWindowField[name] {
			return fmt.Errorf("unknown field %q", name)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if isNull(v) {
			return fmt.Errorf("%s cannot be null", name)
		}
		switch name {
		case "share":
			if err := json.Unmarshal(v, &w.Share); err != nil {
				return errors.New("share must be a number")
			}
			return nil
		case "stop":
			if err := json.Unmarshal(v, &w.Stop); err != nil {
				return errors.New("stop must be a number")
			}
			return nil
		}
		if err := checkRawString(v); err != nil {
			return fmt.Errorf("%s %w", name, err)
		}
		if err := json.Unmarshal(v, textFields[name]); err != nil {
			return fmt.Errorf("%s must be a string", name)
		}
		return nil
	})
	if err != nil {
		return board.SourceWindow{}, err
	}
	for _, f := range []string{"name", "share", "reset_at", "length", "stop"} {
		if !seen[f] {
			return board.SourceWindow{}, fmt.Errorf("missing field %s", f)
		}
	}
	return w, nil
}

var sourceWindowField = map[string]bool{
	"name": true, "share": true, "reset_at": true, "length": true, "stop": true,
}

// decodeSourceLimits reads the limits array from dec's current position.
func decodeSourceLimits(dec *json.Decoder, into *[]board.ReportedLimit) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("limits: %w", err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return errors.New("limits must be an array")
	}
	limits := []board.ReportedLimit{}
	for i := 0; dec.More(); i++ {
		l, err := decodeSourceLimit(dec)
		if err != nil {
			return fmt.Errorf("limits[%d]: %w", i, err)
		}
		limits = append(limits, l)
	}
	end, err := dec.Token() // closing ']'
	if err != nil {
		return fmt.Errorf("limits: %w", err)
	}
	if d, ok := end.(json.Delim); !ok || d != ']' {
		return errors.New("limits must be an array")
	}
	*into = limits
	return nil
}

// decodeSourceLimit reads one limit object from dec. window and stop are
// required; refused_stop and refused_reason come together or not at all.
func decodeSourceLimit(dec *json.Decoder) (board.ReportedLimit, error) {
	var l board.ReportedLimit
	textFields := map[string]*string{"window": &l.Window, "refused_reason": &l.RefusedReason}
	seen, err := readJSONFields(dec, func(name string) error {
		if !sourceLimitField[name] {
			return fmt.Errorf("unknown field %q", name)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if isNull(v) {
			return fmt.Errorf("%s cannot be null", name)
		}
		switch name {
		case "stop":
			if err := json.Unmarshal(v, &l.Stop); err != nil {
				return errors.New("stop must be a number")
			}
			return nil
		case "refused_stop":
			if err := json.Unmarshal(v, &l.RefusedStop); err != nil {
				return errors.New("refused_stop must be a number")
			}
			return nil
		}
		if err := checkRawString(v); err != nil {
			return fmt.Errorf("%s %w", name, err)
		}
		if err := json.Unmarshal(v, textFields[name]); err != nil {
			return fmt.Errorf("%s must be a string", name)
		}
		return nil
	})
	if err != nil {
		return board.ReportedLimit{}, err
	}
	for _, f := range []string{"window", "stop"} {
		if !seen[f] {
			return board.ReportedLimit{}, fmt.Errorf("missing field %s", f)
		}
	}
	if seen["refused_stop"] != seen["refused_reason"] {
		return board.ReportedLimit{}, errors.New("refused_stop and refused_reason come together")
	}
	return l, nil
}

var sourceLimitField = map[string]bool{
	"window": true, "stop": true, "refused_stop": true, "refused_reason": true,
}

// decodeSourceAdds reads the adds array from dec's current position: the
// program's answers to requests to add a service.
func decodeSourceAdds(dec *json.Decoder, into *[]board.AddAnswer) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("adds: %w", err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return errors.New("adds must be an array")
	}
	adds := []board.AddAnswer{}
	for i := 0; dec.More(); i++ {
		a, err := decodeSourceAdd(dec)
		if err != nil {
			return fmt.Errorf("adds[%d]: %w", i, err)
		}
		adds = append(adds, a)
	}
	end, err := dec.Token() // closing ']'
	if err != nil {
		return fmt.Errorf("adds: %w", err)
	}
	if d, ok := end.(json.Delim); !ok || d != ']' {
		return errors.New("adds must be an array")
	}
	*into = adds
	return nil
}

// decodeSourceAdd reads one answer object from dec. id and state are required;
// reason comes with refused and not with added.
func decodeSourceAdd(dec *json.Decoder) (board.AddAnswer, error) {
	var a board.AddAnswer
	textFields := map[string]*string{"id": &a.ID, "state": &a.State, "reason": &a.Reason}
	seen, err := readJSONFields(dec, func(name string) error {
		into := textFields[name]
		if into == nil {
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
		if err := json.Unmarshal(v, into); err != nil {
			return fmt.Errorf("%s must be a string", name)
		}
		return nil
	})
	if err != nil {
		return board.AddAnswer{}, err
	}
	for _, f := range []string{"id", "state"} {
		if !seen[f] {
			return board.AddAnswer{}, fmt.Errorf("missing field %s", f)
		}
	}
	if a.State == "added" && seen["reason"] {
		return board.AddAnswer{}, errors.New("reason is only for a refused add")
	}
	return a, nil
}
