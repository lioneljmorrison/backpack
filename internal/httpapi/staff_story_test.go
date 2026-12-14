package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/lioneljmorrison/backpack/internal/auth"
	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

const staffPath = "/v1/programs/staff"

func openStaffAPI(t *testing.T, db *falkordb.FalkorDB, prefix string) (http.Handler, *auth.Store) {
	t.Helper()
	system := prefix + "system"
	tokens, err := auth.NewStore(db.SelectGraph(system))
	if err != nil {
		t.Fatal(err)
	}
	b, err := board.New(db, system, prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	return New(nil, tokens.ActorFor, b, nil, nil, nil), tokens
}

func staffToken(t *testing.T, tokens *auth.Store, actor string) string {
	t.Helper()
	token, err := tokens.CreateToken(actor)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func staffCall(h http.Handler, method, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, staffPath, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func staffMember(id, name, role, model, colour string, answersChat bool) map[string]any {
	return map[string]any{
		"id": id, "name": name, "role": role, "model": model, "colour": colour, "answers_chat": answersChat,
	}
}

func staffJSON(t *testing.T, members ...map[string]any) string {
	t.Helper()
	if members == nil {
		members = []map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"staff": members})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func readStaff(t *testing.T, h http.Handler, token string) map[string][]map[string]any {
	t.Helper()
	body := want(t, staffCall(h, http.MethodGet, token, ""), http.StatusOK)
	programs, ok := body["programs"].([]any)
	if !ok {
		t.Fatalf("want a programs array, got %v", body)
	}
	rosters := make(map[string][]map[string]any)
	for _, item := range programs {
		program, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("want a program object, got %v", item)
		}
		actor, actorOK := program["actor"].(string)
		staff, staffOK := program["staff"].([]any)
		if !actorOK || !staffOK {
			t.Fatalf("want an actor and a staff array, got %v", program)
		}
		if _, exists := rosters[actor]; exists {
			t.Fatalf("actor %q is listed more than once", actor)
		}
		rosters[actor] = make([]map[string]any, 0, len(staff))
		for _, item := range staff {
			member, ok := item.(map[string]any)
			if !ok {
				t.Fatalf("want an agent object, got %v", item)
			}
			rosters[actor] = append(rosters[actor], member)
		}
	}
	return rosters
}

func wantStaffRoster(t *testing.T, rosters map[string][]map[string]any, actor string, members ...map[string]any) {
	t.Helper()
	got, ok := rosters[actor]
	if !ok || len(got) != len(members) {
		t.Fatalf("staff for %q is %v (listed %v), want %v", actor, got, ok, members)
	}
	byID := make(map[string]map[string]any)
	for _, member := range got {
		id, ok := member["id"].(string)
		if !ok {
			t.Fatalf("want an agent id, got %v", member)
		}
		byID[id] = member
	}
	for _, member := range members {
		id := member["id"].(string)
		for field, value := range member {
			if actual := byID[id][field]; actual != value {
				t.Errorf("agent %q field %s = %v, want %v", id, field, actual, value)
			}
		}
	}
}

// wantStaffFieldError wants a 400 whose error names field as what is wrong:
// after an optional "staff[n]: " position, the message starts with the field
// (bare or quoted) or with "missing/unknown/repeated field" and then the field.
// Containing the field's letters is not enough: "invalid JSON body" does not
// name id. An empty field wants any error at all.
func wantStaffFieldError(t *testing.T, w *httptest.ResponseRecorder, field string) {
	t.Helper()
	body := want(t, w, http.StatusBadRequest)
	message, ok := body["error"].(string)
	if !ok || message == "" {
		t.Fatalf("refusal %v has no error message", body)
	}
	if field == "" {
		return
	}
	names := regexp.MustCompile(`^(staff\[\d+\]: )?((missing|unknown|repeated) field )?"?` +
		regexp.QuoteMeta(field) + `"?([ :\[]|$)`)
	if !names.MatchString(message) {
		t.Fatalf("refusal %q should name %q", message, field)
	}
}

func TestProgramStaffReplacesWholeRosterOverHTTP(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	const program = "copper-crew"
	token := staffToken(t, tokens, program)

	lead := staffMember("lead", "Iona", "Planner", "quartz-2", "#6A38E0", true)
	maker := staffMember("maker", "Tavi", "Builder", "amber-1", "#23715C", false)
	want(t, staffCall(h, http.MethodPut, token, staffJSON(t, lead, maker)), http.StatusNoContent)
	wantStaffRoster(t, readStaff(t, h, token), program, lead, maker)

	lead = staffMember("lead", "Iona Vale", "Reviewer", "quartz-3", "#C45108", false)
	want(t, staffCall(h, http.MethodPut, token, staffJSON(t, lead)), http.StatusNoContent)
	wantStaffRoster(t, readStaff(t, h, token), program, lead)
}

func TestProgramStaffRefusesEachInvalidField(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	token := staffToken(t, tokens, "plum-crew")

	for _, c := range []struct {
		field string
		value any
	}{
		{"id", "line\nbreak"},
		{"name", strings.Repeat("n", 41)},
		{"role", "first\nsecond"},
		{"model", strings.Repeat("m", 61)},
		{"colour", "#12X456"},
		{"answers_chat", "yes"},
	} {
		t.Run(c.field, func(t *testing.T) {
			member := staffMember("check", "Ari", "Reviewer", "cloud-1", "#171C66", true)
			member[c.field] = c.value
			wantStaffFieldError(t, staffCall(h, http.MethodPut, token, staffJSON(t, member)), c.field)
		})
	}

	t.Run("duplicate id", func(t *testing.T) {
		first := staffMember("repeat", "Sev", "Planner", "fern-1", "#3B77CB", false)
		second := staffMember("repeat", "Uma", "Builder", "fern-1", "#973C8E", true)
		wantStaffFieldError(t, staffCall(h, http.MethodPut, token, staffJSON(t, first, second)), "id")
	})

	t.Run("too many agents", func(t *testing.T) {
		members := make([]map[string]any, 33)
		for i := range members {
			members[i] = staffMember(fmt.Sprintf("agent-%d", i), "Bo", "Builder", "fern-1", "#333333", false)
		}
		wantStaffFieldError(t, staffCall(h, http.MethodPut, token, staffJSON(t, members...)), "staff")
	})
}

func TestProgramStaffListsAllProgramsAfterRestart(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	const first, second = "birch-lab", "clover-lab"
	a, b := staffToken(t, tokens, first), staffToken(t, tokens, second)
	reviewer := staffMember("review", "Rin", "Reviewer", "rain-1", "#AB3535", true)
	planner := staffMember("review", "Mal", "Planner", "fog-4", "#2066A1", false)
	want(t, staffCall(h, http.MethodPut, a, staffJSON(t, reviewer)), http.StatusNoContent)
	want(t, staffCall(h, http.MethodPut, b, staffJSON(t, planner)), http.StatusNoContent)

	reopened, err := falkor.Connect(falkortest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Conn.Close() })
	h, _ = openStaffAPI(t, reopened, prefix)

	rosters := readStaff(t, h, b)
	if len(rosters) != 2 {
		t.Fatalf("listed staff for %v, want both programs", rosters)
	}
	wantStaffRoster(t, rosters, first, reviewer)
	wantStaffRoster(t, rosters, second, planner)
}
