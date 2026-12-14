package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

func xstaffRaw(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestXStaffRoutesRequireABearerToken(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, _ := openStaffAPI(t, db, prefix)
	for _, c := range []struct{ method, body string }{
		{http.MethodGet, ""},
		{http.MethodPut, staffJSON(t)},
	} {
		if w := staffCall(h, c.method, "", c.body); w.Code != http.StatusUnauthorized {
			t.Errorf("%s without a token: status %d, want 401", c.method, w.Code)
		}
	}
}

func TestXStaffListsNoProgramsBeforeAnyRoster(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	token := staffToken(t, tokens, "reader")
	body := want(t, staffCall(h, http.MethodGet, token, ""), http.StatusOK)
	programs, ok := body["programs"].([]any)
	if !ok || len(programs) != 0 {
		t.Fatalf("programs = %v, want an empty array", body["programs"])
	}
	if len(readStaff(t, h, token)) != 0 {
		t.Fatal("a token alone should not submit a roster")
	}
}

func TestXStaffEmptyRosterClearsAndIsStillListed(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	const program = "empty-crew"
	token := staffToken(t, tokens, program)
	lead := staffMember("lead", "Iona", "Planner", "quartz-2", "#6A38E0", true)
	want(t, staffCall(h, http.MethodPut, token, staffJSON(t, lead)), http.StatusNoContent)
	want(t, staffCall(h, http.MethodPut, token, staffJSON(t)), http.StatusNoContent)

	rosters := readStaff(t, h, token)
	if len(rosters) != 1 {
		t.Fatalf("programs = %v, want just %s", rosters, program)
	}
	if got, ok := rosters[program]; !ok || len(got) != 0 {
		t.Fatalf("staff for %s = %v (listed %v), want an empty array", program, got, ok)
	}
}

func TestXStaffRefusesMalformedBodies(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	token := staffToken(t, tokens, "strict-crew")

	const (
		emptyMsg    = "request body must contain one JSON object with a staff array"
		trailingMsg = "unexpected content after the staff object"
	)

	for _, c := range []struct {
		name, body, field, message string
	}{
		{"empty body", "", "", emptyMsg},
		{"whitespace-only body", "   \n\t ", "", emptyMsg},
		{"array body", "[]", "", ""},
		{"null body", "null", "", ""},
		{"missing staff", "{}", "staff", ""},
		{"null staff", `{"staff":null}`, "staff", ""},
		{"object staff", `{"staff":{}}`, "staff", ""},
		{"unknown top field", `{"staff":[],"extra":1}`, "extra", ""},
		{"trailing null", `{"staff":[]} null`, "", trailingMsg},
		{"trailing object", `{"staff":[]} {"staff":[]}`, "", trailingMsg},
		{"trailing array", `{"staff":[]} []`, "", trailingMsg},
		{"trailing text", `{"staff":[]} oops`, "", ""},
		{"null agent", `{"staff":[null]}`, "staff", ""},
		{"agent not an object", `{"staff":[7]}`, "staff", ""},
		{"unknown agent field", xstaffRaw(t, map[string]any{"staff": []any{xstaffAgentWith("extra", 1)}}), "extra", ""},
		{"missing id", xstaffRaw(t, map[string]any{"staff": []any{xstaffAgentWithout("id")}}), "id", ""},
		{"null name", xstaffRaw(t, map[string]any{"staff": []any{xstaffAgentWith("name", nil)}}), "name", ""},
		{"numeric model", xstaffRaw(t, map[string]any{"staff": []any{xstaffAgentWith("model", 7)}}), "model", ""},
		{"string answers_chat", xstaffRaw(t, map[string]any{"staff": []any{xstaffAgentWith("answers_chat", "yes")}}), "answers_chat", ""},
		{"null answers_chat", xstaffRaw(t, map[string]any{"staff": []any{xstaffAgentWith("answers_chat", nil)}}), "answers_chat", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := staffCall(h, http.MethodPut, token, c.body)
			body := want(t, w, http.StatusBadRequest)
			if c.message != "" {
				if msg, ok := body["error"].(string); !ok || msg != c.message {
					t.Fatalf("error = %q, want %q", msg, c.message)
				}
				return
			}
			if c.field == "" {
				if msg, ok := body["error"].(string); !ok || msg == "" {
					t.Fatalf("refusal %v has no error string", body)
				}
				return
			}
			wantStaffFieldError(t, w, c.field)
		})
	}

	// A refused body never disturbs a roster that was already saved.
	const program = "strict-crew"
	good := staffMember("keep", "Kai", "Planner", "cloud-1", "#171C66", true)
	want(t, staffCall(h, http.MethodPut, token, staffJSON(t, good)), http.StatusNoContent)
	for _, body := range []string{
		"",
		"   \n\t ",
		`{"staff":[]} null`,
		`{"staff":[]} {"staff":[]}`,
		`{"staff":[]} []`,
		`{"staff":[]} oops`,
	} {
		w := staffCall(h, http.MethodPut, token, body)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body %q: status %d, want 400", body, w.Code)
		}
		wantStaffRoster(t, readStaff(t, h, token), program, good)
	}
}

func xstaffAgentWith(field string, value any) map[string]any {
	a := staffMember("base", "Base", "Reviewer", "cloud-1", "#171C66", true)
	a[field] = value
	return a
}

func xstaffAgentWithout(field string) map[string]any {
	a := staffMember("base", "Base", "Reviewer", "cloud-1", "#171C66", true)
	delete(a, field)
	return a
}

func TestXStaffRefusesEmptyAndControlTextNamingTheField(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	token := staffToken(t, tokens, "text-crew")

	for _, c := range []struct{ field, value string }{
		{"id", ""},
		{"name", ""},
		{"role", ""},
		{"id", "a\x00b"},
		{"name", "a\u2028b"},
		{"role", "a\rb"},
	} {
		t.Run(c.field+fmt.Sprintf("%q", c.value), func(t *testing.T) {
			member := staffMember("check", "Ari", "Reviewer", "cloud-1", "#171C66", true)
			member[c.field] = c.value
			wantStaffFieldError(t, staffCall(h, http.MethodPut, token, staffJSON(t, member)), c.field)
		})
	}
}

func TestXStaffCountsUnicodeCodePointsAndKeepsTextAsSupplied(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	const program = "unicode-crew"
	token := staffToken(t, tokens, program)

	happy := staffMember(strings.Repeat("🙂", 40), strings.Repeat("É", 36)+"\tbot", strings.Repeat("漢", 40),
		strings.Repeat("🙂", 60), "#aBcD09", false)
	want(t, staffCall(h, http.MethodPut, token, staffJSON(t, happy)), http.StatusNoContent)
	wantStaffRoster(t, readStaff(t, h, token), program, happy)

	member := staffMember(`a"b\c<tag> & 'q'`, "Élodie 😀", "Reviewer & builder", "quartz-2", "#Aa12ff", false)
	want(t, staffCall(h, http.MethodPut, token, staffJSON(t, member)), http.StatusNoContent)
	wantStaffRoster(t, readStaff(t, h, token), program, member)

	for _, c := range []struct{ field, value string }{
		{"name", strings.Repeat("🙂", 41)},
		{"model", strings.Repeat("🙂", 61)},
	} {
		bad := staffMember("check", "Ari", "Reviewer", "cloud-1", "#171C66", true)
		bad[c.field] = c.value
		wantStaffFieldError(t, staffCall(h, http.MethodPut, token, staffJSON(t, bad)), c.field)
	}
	// A refused request leaves the last good roster in place.
	wantStaffRoster(t, readStaff(t, h, token), program, member)
}

func TestXStaffTokensForTheSameActorShareOneRoster(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	const program = "shared-crew"
	first, second := staffToken(t, tokens, program), staffToken(t, tokens, program)
	lead := staffMember("lead", "Iona", "Planner", "quartz-2", "#6A38E0", true)
	want(t, staffCall(h, http.MethodPut, first, staffJSON(t, lead)), http.StatusNoContent)
	wantStaffRoster(t, readStaff(t, h, second), program, lead)

	maker := staffMember("maker", "Tavi", "Builder", "amber-1", "#23715C", false)
	want(t, staffCall(h, http.MethodPut, second, staffJSON(t, maker)), http.StatusNoContent)
	rosters := readStaff(t, h, first)
	if len(rosters) != 1 {
		t.Fatalf("programs = %v, want just %s", rosters, program)
	}
	wantStaffRoster(t, rosters, program, maker)
}

// xstaffRawRequest takes already-quoted JSON string tokens, so a test can send
// byte sequences that json.Marshal would otherwise normalise or escape.
func xstaffRawRequest(id, name, role, model, colour string) string {
	return fmt.Sprintf(`{"staff":[{"id":%s,"name":%s,"role":%s,"model":%s,"colour":%s,"answers_chat":true}]}`,
		id, name, role, model, colour)
}

func TestXStaffRefusesInvalidRawAgentStrings(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	token := staffToken(t, tokens, "raw-crew")

	const (
		name  = `"Ari"`
		role  = `"Reviewer"`
		model = `"cloud-1"`
		hex   = `"#171C66"`
	)
	for _, c := range []struct{ name, body, field string }{
		{"invalid UTF-8 in id", xstaffRawRequest("\"a\xffb\"", name, role, model, hex), "id"},
		{"invalid UTF-8 in name", xstaffRawRequest(`"lead"`, "\"a\xffb\"", role, model, hex), "name"},
		{"invalid UTF-8 in role", xstaffRawRequest(`"lead"`, name, "\"a\xffb\"", model, hex), "role"},
		{"invalid UTF-8 in model", xstaffRawRequest(`"lead"`, name, role, "\"a\xffb\"", hex), "model"},
		{"invalid UTF-8 in colour", xstaffRawRequest(`"lead"`, name, role, model, "\"#\xff12345\""), "colour"},
		{"unpaired high surrogate", xstaffRawRequest(`"\ud800"`, name, role, model, hex), "id"},
		{"unpaired low surrogate", xstaffRawRequest(`"lead"`, `"\udc00"`, role, model, hex), "name"},
		{"high surrogate then ordinary escape", xstaffRawRequest(`"lead"`, name, `"\ud800\u0041"`, model, hex), "role"},
		{"two high surrogates", xstaffRawRequest(`"\ud800\ud801"`, name, role, model, hex), "id"},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantStaffFieldError(t, staffCall(h, http.MethodPut, token, c.body), c.field)
		})
	}
}

func TestXStaffKeepsValidRawAgentStrings(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	const program = "raw-good-crew"
	token := staffToken(t, tokens, program)

	// A surrogate pair, an escaped backslash, an explicit U+FFFD escape, and a
	// line feed in model (the only staff text that may hold one) all survive.
	body := xstaffRawRequest(`"\ud83d\ude00"`, `"a\\b"`, `"\ufffd"`, `"\ud83d\ude00\n"`, `"#aB12FF"`)
	want(t, staffCall(h, http.MethodPut, token, body), http.StatusNoContent)
	rosters := readStaff(t, h, token)
	if len(rosters[program]) != 1 {
		t.Fatalf("staff for %s = %v, want one agent", program, rosters[program])
	}
	for field, value := range map[string]any{
		"id": "😀", "name": `a\b`, "role": "\ufffd", "model": "😀\n",
		"colour": "#aB12FF", "answers_chat": true,
	} {
		if got := rosters[program][0][field]; got != value {
			t.Errorf("agent field %s = %q, want %q", field, got, value)
		}
	}

	// The same replacement character sent as literal UTF-8 is valid too.
	body = xstaffRawRequest(`"lead"`, `"Rin"`, `"`+string([]byte{0xEF, 0xBF, 0xBD})+`"`, `"cloud-1"`, `"#171C66"`)
	want(t, staffCall(h, http.MethodPut, token, body), http.StatusNoContent)
	rosters = readStaff(t, h, token)
	if got := rosters[program][0]["role"]; got != "\ufffd" {
		t.Errorf("role = %q, want an explicit U+FFFD", got)
	}
}

func TestXStaffRefusedRawStringLeavesSavedRosterIntact(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	const program = "keep-crew"
	token := staffToken(t, tokens, program)
	good := staffMember("keep", "Kai", "Planner", "cloud-1", "#171C66", true)
	want(t, staffCall(h, http.MethodPut, token, staffJSON(t, good)), http.StatusNoContent)

	for _, body := range []string{
		xstaffRawRequest(`"\ud800"`, `"Ari"`, `"Reviewer"`, `"cloud-1"`, `"#171C66"`),
		xstaffRawRequest("\"a\xffb\"", `"Ari"`, `"Reviewer"`, `"cloud-1"`, `"#171C66"`),
	} {
		wantStaffFieldError(t, staffCall(h, http.MethodPut, token, body), "id")
		wantStaffRoster(t, readStaff(t, h, token), program, good)
	}
}

// A JSON object's members are read in order, so a member cannot be repeated
// and a value that fails to parse is blamed on the field that named it. A
// refusal never disturbs the roster already saved for the actor.
func TestXStaffRefusesRepeatedAndMalformedJSONMembers(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	const program = "repeat-crew"
	token := staffToken(t, tokens, program)
	good := staffMember("keep", "Kai", "Planner", "cloud-1", "#171C66", true)
	want(t, staffCall(h, http.MethodPut, token, staffJSON(t, good)), http.StatusNoContent)

	for _, c := range []struct{ name, body, field string }{
		{
			name:  "null staff then empty staff",
			body:  `{"staff":null,"staff":[]}`,
			field: "staff",
		},
		{
			name:  "repeated staff",
			body:  `{"staff":[],"staff":[]}`,
			field: "staff",
		},
		{
			name:  "null agent field then valid value",
			body:  `{"staff":[{"id":"a","name":null,"name":"Ari","role":"Reviewer","model":"cloud-1","colour":"#171C66","answers_chat":true}]}`,
			field: "name",
		},
		{
			name:  "repeated agent field",
			body:  `{"staff":[{"id":"a","name":"Ari","name":"Bo","role":"Reviewer","model":"cloud-1","colour":"#171C66","answers_chat":true}]}`,
			field: "name",
		},
		{
			name:  "malformed value after staff",
			body:  `{"staff":tru}`,
			field: "staff",
		},
		{
			name:  "malformed value after an agent field",
			body:  `{"staff":[{"id":"a","name":"Ari","role":"Reviewer","model":"cloud-1","colour":tru,"answers_chat":true}]}`,
			field: "colour",
		},
		{
			name:  "unterminated staff array",
			body:  `{"staff":[}`,
			field: "staff",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantStaffFieldError(t, staffCall(h, http.MethodPut, token, c.body), c.field)
			wantStaffRoster(t, readStaff(t, h, token), program, good)
		})
	}
}
