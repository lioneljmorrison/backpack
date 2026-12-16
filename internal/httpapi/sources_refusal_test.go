package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// wantSourceFieldError wants a 400 whose error names field as what is wrong:
// after an optional "sources[n]: " (and "windows[n]: " or "agents[n]: ")
// position, the message starts with the field (bare or quoted) or with
// "missing/unknown/repeated field" and then the field. Containing the field's
// letters is not enough. An empty field wants any error at all.
func wantSourceFieldError(t *testing.T, w *httptest.ResponseRecorder, field string) {
	t.Helper()
	body := want(t, w, http.StatusBadRequest)
	message, ok := body["error"].(string)
	if !ok || message == "" {
		t.Fatalf("refusal %v has no error message", body)
	}
	if field == "" {
		return
	}
	names := regexp.MustCompile(`^(sources\[\d+\]: )?((windows\[\d+\]: )?(agents\[\d+\]: )?)?((missing|unknown|repeated) field )?"?` +
		regexp.QuoteMeta(field) + `"?([ :\[]|$)`)
	if !names.MatchString(message) {
		t.Fatalf("refusal %q should name %q", message, field)
	}
}

// sourcesSnapshot is the whole board list as one string, so a refused request
// can be shown to have left it untouched.
func sourcesSnapshot(t *testing.T, b *board.Board) string {
	t.Helper()
	list, err := b.ProgramSources()
	if err != nil {
		t.Fatal(err)
	}
	snap, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	return string(snap)
}

// sourcesRawBody puts one raw, already-quoted JSON string token in a source's
// name or reason, so a test can send byte sequences json.Marshal would
// otherwise normalise or escape.
func sourcesRawBody(field, token string) string {
	if field == "name" {
		return fmt.Sprintf(`{"sources":[{"name":%s,"state":"open","reason":"","free":true,"agents":[],"windows":[]}]}`, token)
	}
	return fmt.Sprintf(`{"sources":[{"name":"a","state":"open","reason":%s,"free":true,"agents":[],"windows":[]}]}`, token)
}

// baseSource is a complete valid source with one complete window.
func baseSource() map[string]any {
	return sourceMember("base", "open", "why", true, nil,
		[]map[string]any{windowMember("w1", 50, "2026-12-16T08:00:00Z", "1h", 90)})
}

func sourceWith(field string, value any) map[string]any {
	s := baseSource()
	s[field] = value
	return s
}

func sourceWithout(field string) map[string]any {
	s := baseSource()
	delete(s, field)
	return s
}

func windowWith(field string, value any) map[string]any {
	s := baseSource()
	w := windowMember("w1", 50, "2026-12-16T08:00:00Z", "1h", 90)
	w[field] = value
	s["windows"] = []map[string]any{w}
	return s
}

func windowWithout(field string) map[string]any {
	s := baseSource()
	w := windowMember("w1", 50, "2026-12-16T08:00:00Z", "1h", 90)
	delete(w, field)
	s["windows"] = []map[string]any{w}
	return s
}

func TestProgramSourcesRefusesEachMalformedBody(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens, b := openSourcesAPI(t, db, prefix)
	const program = "strict-house"
	token := sourcesToken(t, tokens, program)

	good := baseSource()
	want(t, sourcesCall(h, http.MethodPut, token, sourcesJSON(t, good)), http.StatusNoContent)
	intact := sourcesSnapshot(t, b)

	const (
		emptyMsg    = "request body must contain one JSON object with a sources array"
		trailingMsg = "unexpected content after the sources object"
	)
	for _, c := range []struct {
		name, body, field, message string
	}{
		{"empty body", "", "", emptyMsg},
		{"array body", "[]", "", "want a JSON object"},
		{"null body", "null", "", "want a JSON object"},
		{"missing sources", "{}", "sources", ""},
		{"null sources", `{"sources":null}`, "sources", ""},
		{"object sources", `{"sources":{}}`, "sources", ""},
		{"unknown top field", `{"sources":[],"extra":1}`, "extra", ""},
		{"repeated sources", `{"sources":[],"sources":[]}`, "sources", ""},
		{"trailing null", `{"sources":[]} null`, "", trailingMsg},
		{"trailing object", `{"sources":[]} {"sources":[]}`, "", trailingMsg},
		{"trailing text", `{"sources":[]} oops`, "", trailingMsg},
		{"content after the object", `{"sources":[]} []`, "", trailingMsg},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := sourcesCall(h, http.MethodPut, token, c.body)
			if c.message != "" {
				body := want(t, w, http.StatusBadRequest)
				if msg, ok := body["error"].(string); !ok || msg != c.message {
					t.Fatalf("error = %q, want %q", msg, c.message)
				}
			} else {
				wantSourceFieldError(t, w, c.field)
			}
			if got := sourcesSnapshot(t, b); got != intact {
				t.Errorf("a refused body changed the list: %s", got)
			}
		})
	}

	// Every source member is required: one subtest per member left out.
	for _, field := range []string{"name", "state", "reason", "free", "agents", "windows"} {
		t.Run("source missing "+field, func(t *testing.T) {
			wantSourceFieldError(t, sourcesCall(h, http.MethodPut, token, sourcesJSON(t, sourceWithout(field))), field)
			if got := sourcesSnapshot(t, b); got != intact {
				t.Errorf("a refused body changed the list: %s", got)
			}
		})
	}

	// Every window member is required: one subtest per member left out.
	for _, field := range []string{"name", "share", "reset_at", "length", "stop"} {
		t.Run("window missing "+field, func(t *testing.T) {
			wantSourceFieldError(t, sourcesCall(h, http.MethodPut, token, sourcesJSON(t, windowWithout(field))), field)
			if got := sourcesSnapshot(t, b); got != intact {
				t.Errorf("a refused body changed the list: %s", got)
			}
		})
	}

	for _, c := range []struct {
		name  string
		body  string
		field string
	}{
		{"unknown source field", sourcesJSON(t, sourceWith("extra", 1)), "extra"},
		{"unknown window field", sourcesJSON(t, windowWith("extra", 1)), "extra"},
		{
			"repeated source field",
			`{"sources":[{"name":"a","name":"b","state":"open","reason":"","free":true,"agents":[],"windows":[]}]}`,
			"name",
		},
		{
			"repeated window field",
			`{"sources":[{"name":"a","state":"open","reason":"","free":true,"agents":[],"windows":[{"name":"w","name":"v","share":50,"reset_at":"2026-12-16T08:00:00Z","length":"1h","stop":90}]}]}`,
			"name",
		},
		{"null source field", sourcesJSON(t, sourceWith("name", nil)), "name"},
		{"null window field", sourcesJSON(t, windowWith("share", nil)), "share"},
		{"null agents", sourcesJSON(t, sourceWith("agents", nil)), "agents"},
		{"null windows", sourcesJSON(t, sourceWith("windows", nil)), "windows"},
		{"string share", sourcesJSON(t, windowWith("share", "50")), "share"},
		{"number free", sourcesJSON(t, sourceWith("free", 1)), "free"},
		{"string agents", sourcesJSON(t, sourceWith("agents", "x")), "agents"},
		{"object windows", sourcesJSON(t, sourceWith("windows", map[string]any{})), "windows"},
		{"number reset_at", sourcesJSON(t, windowWith("reset_at", 7)), "reset_at"},
		{"number length", sourcesJSON(t, windowWith("length", 7)), "length"},
		{"number name", sourcesJSON(t, sourceWith("name", 7)), "name"},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantSourceFieldError(t, sourcesCall(h, http.MethodPut, token, c.body), c.field)
			if got := sourcesSnapshot(t, b); got != intact {
				t.Errorf("a refused body changed the list: %s", got)
			}
		})
	}

	// Text that is not valid UTF-8, or an unpaired \u surrogate escape, is
	// refused in name and reason rather than turned into U+FFFD.
	for _, c := range []struct{ name, field, token string }{
		{"invalid UTF-8 in name", "name", "\"a\xffb\""},
		{"unpaired high surrogate in name", "name", `"\ud800"`},
		{"unpaired low surrogate in reason", "reason", `"\udc00"`},
		{"invalid UTF-8 in reason", "reason", "\"a\xffb\""},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantSourceFieldError(t, sourcesCall(h, http.MethodPut, token, sourcesRawBody(c.field, c.token)), c.field)
			if got := sourcesSnapshot(t, b); got != intact {
				t.Errorf("a refused body changed the list: %s", got)
			}
		})
	}
}

// TestProgramSourcesRefusesEachInvalidValue covers the rules checked before
// the write: the value of every member, not just its shape. Each refusal is
// a 400 naming the field, and the previous list is left intact.
func TestProgramSourcesRefusesEachInvalidValue(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens, b := openSourcesAPI(t, db, prefix)
	const program = "value-house"
	token := sourcesToken(t, tokens, program)

	good := baseSource()
	want(t, sourcesCall(h, http.MethodPut, token, sourcesJSON(t, good)), http.StatusNoContent)
	intact := sourcesSnapshot(t, b)

	for _, c := range []struct {
		name  string
		body  string
		field string
	}{
		{"bad state", sourcesJSON(t, sourceWith("state", "busy")), "state"},
		{"duplicate source name", sourcesJSON(t,
			sourceMember("twin", "open", "", true, nil, nil),
			sourceMember("twin", "closed", "", false, nil, nil)), "name"},
		{"duplicate window name", sourcesJSON(t, sourceWith("windows", []map[string]any{
			windowMember("w", 50, "2026-12-16T08:00:00Z", "1h", 90),
			windowMember("w", 50, "2026-12-16T09:00:00Z", "1h", 90),
		})), "name"},
		{"duplicate agent", sourcesJSON(t, sourceWith("agents", []string{"a1", "a1"})), "agents"},
		{"share over 100", sourcesJSON(t, windowWith("share", 100.5)), "share"},
		{"share under 0", sourcesJSON(t, windowWith("share", -1)), "share"},
		{"stop over 100", sourcesJSON(t, windowWith("stop", 100.5)), "stop"},
		{"stop under 0", sourcesJSON(t, windowWith("stop", -0.5)), "stop"},
		{"reset_at not a time", sourcesJSON(t, windowWith("reset_at", "tomorrow")), "reset_at"},
		{"empty reset_at", sourcesJSON(t, windowWith("reset_at", "")), "reset_at"},
		{"length not a duration", sourcesJSON(t, windowWith("length", "5 hours")), "length"},
		{"zero length", sourcesJSON(t, windowWith("length", "0s")), "length"},
		{"negative length", sourcesJSON(t, windowWith("length", "-1h")), "length"},
		{"long source name", sourcesJSON(t, sourceWith("name", strings.Repeat("n", 41))), "name"},
		{"control character in name", sourcesJSON(t, sourceWith("name", "a\x00b")), "name"},
		{"multi-line reason", sourcesJSON(t, sourceWith("reason", "first\nsecond")), "reason"},
		{"empty source name", sourcesJSON(t, sourceWith("name", "")), "name"},
		{"empty window name", sourcesJSON(t, windowWith("name", "")), "name"},
		{"client-sent read_at", `{"sources":[],"read_at":"2026-12-16T08:00:00Z"}`, "read_at"},
		{"client-sent actor", `{"sources":[],"actor":"someone-else"}`, "actor"},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantSourceFieldError(t, sourcesCall(h, http.MethodPut, token, c.body), c.field)
			if got := sourcesSnapshot(t, b); got != intact {
				t.Errorf("a refused body changed the list: %s", got)
			}
		})
	}

	// An agent must be on the sender's current roster, read through the same
	// rule the jobs feed uses: an id off the roster is refused, and with no
	// roster at all any named agent is refused.
	const crew = "roster-house"
	crewToken := sourcesToken(t, tokens, crew)
	staffPath := "/v1/programs/staff"
	rosterBody := `{"staff":[{"id":"a1","name":"Ari","role":"Builder","model":"elm-7","colour":"#171C66","answers_chat":true},{"id":"a2","name":"Bo","role":"Builder","model":"elm-7","colour":"#171C66","answers_chat":true}]}`
	r := httptest.NewRequest(http.MethodPut, staffPath, strings.NewReader(rosterBody))
	r.Header.Set("Authorization", "Bearer "+crewToken)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	want(t, w, http.StatusNoContent)

	for _, c := range []struct {
		name   string
		agents []string
	}{
		{"unknown agent", []string{"a1", "ghost"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantSourceFieldError(t, sourcesCall(h, http.MethodPut, crewToken,
				sourcesJSON(t, sourceWith("agents", c.agents))), "agents")
		})
	}

	// A known agent on the roster is accepted, and once stored the readings
	// are never revalidated against the roster (pinned below).
	want(t, sourcesCall(h, http.MethodPut, crewToken,
		sourcesJSON(t, sourceWith("agents", []string{"a1"}))), http.StatusNoContent)

	// No roster at all: any named agent is refused, one rule, no special case.
	const bare = "no-roster-house"
	bareToken := sourcesToken(t, tokens, bare)
	wantSourceFieldError(t, sourcesCall(h, http.MethodPut, bareToken,
		sourcesJSON(t, sourceWith("agents", []string{"a1"}))), "agents")
	// An empty agents array passes without a roster.
	want(t, sourcesCall(h, http.MethodPut, bareToken, sourcesJSON(t)), http.StatusNoContent)
}

// TestProgramSourcesReadingsAreNotRevalidated pins the rule checked at
// receipt only: stored readings are never revalidated when the roster
// changes later.
func TestProgramSourcesReadingsAreNotRevalidated(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens, b := openSourcesAPI(t, db, prefix)
	const program = "later-house"
	token := sourcesToken(t, tokens, program)

	staffPath := "/v1/programs/staff"
	putStaff := func(body string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPut, staffPath, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		want(t, w, http.StatusNoContent)
	}
	putStaff(`{"staff":[{"id":"a1","name":"Ari","role":"Builder","model":"elm-7","colour":"#171C66","answers_chat":true}]}`)
	want(t, sourcesCall(h, http.MethodPut, token,
		sourcesJSON(t, sourceWith("agents", []string{"a1"}))), http.StatusNoContent)
	before := sourcesSnapshot(t, b)

	// The roster is replaced without the agent the readings name.
	putStaff(`{"staff":[{"id":"a2","name":"Bo","role":"Builder","model":"elm-7","colour":"#171C66","answers_chat":true}]}`)

	if got := sourcesSnapshot(t, b); got != before {
		t.Errorf("readings changed after the roster did: %s, want %s", got, before)
	}
	got := readSources(t, b)[program]
	if len(got.Sources) != 1 || len(got.Sources[0].Agents) != 1 || got.Sources[0].Agents[0] != "a1" {
		t.Fatalf("sources = %v, want the readings naming a1 unchanged", got.Sources)
	}
}
