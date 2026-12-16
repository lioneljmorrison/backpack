package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/lioneljmorrison/backpack/internal/auth"
	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

const sourcesPath = "/v1/programs/sources"

func openSourcesAPI(t *testing.T, db *falkordb.FalkorDB, prefix string) (http.Handler, *auth.Store, *board.Board) {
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
	return New(nil, tokens.ActorFor, b, nil, nil, nil), tokens, b
}

func sourcesToken(t *testing.T, tokens *auth.Store, actor string) string {
	t.Helper()
	token, err := tokens.CreateToken(actor)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func sourcesCall(h http.Handler, method, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, sourcesPath, strings.NewReader(body))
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

// sourceMember is one source of a readings list, every member present. An
// empty agents or windows slice is sent as an empty array.
func sourceMember(name, state, reason string, free bool, agents []string, windows []map[string]any) map[string]any {
	if agents == nil {
		agents = []string{}
	}
	if windows == nil {
		windows = []map[string]any{}
	}
	return map[string]any{
		"name": name, "state": state, "reason": reason, "free": free,
		"agents": agents, "windows": windows,
	}
}

func windowMember(name string, share float64, resetAt, length string, stop float64) map[string]any {
	return map[string]any{
		"name": name, "share": share, "reset_at": resetAt, "length": length, "stop": stop,
	}
}

func sourcesJSON(t *testing.T, sources ...map[string]any) string {
	t.Helper()
	if sources == nil {
		sources = []map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"sources": sources})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// readSources answers the board's list of every program's readings, by actor.
func readSources(t *testing.T, b *board.Board) map[string]board.ProgramSources {
	t.Helper()
	list, err := b.ProgramSources()
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]board.ProgramSources, len(list))
	for _, ps := range list {
		if _, exists := out[ps.Actor]; exists {
			t.Fatalf("actor %q is listed more than once", ps.Actor)
		}
		out[ps.Actor] = ps
	}
	return out
}

func sourceByName(t *testing.T, sources []board.Source, name string) board.Source {
	t.Helper()
	for _, s := range sources {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("source %q is not in %v", name, sources)
	return board.Source{}
}

func TestProgramSourcesStoresReadings(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens, b := openSourcesAPI(t, db, prefix)
	const program = "amber-works"
	token := sourcesToken(t, tokens, program)

	sources := []map[string]any{
		sourceMember("boiler-one", "open", "a < b & c", true, nil, []map[string]any{
			windowMember("morning", 40, "2026-12-16T08:00:00Z", "5h", 80),
			windowMember("evening", 60, "2026-12-16T17:30:00Z", "90m", 100),
		}),
		sourceMember("boiler-two", "closed", "", false, nil, nil),
		sourceMember("chiller", "standby", "between shifts", true, nil, nil),
	}
	before := time.Now()
	want(t, sourcesCall(h, http.MethodPut, token, sourcesJSON(t, sources...)), http.StatusNoContent)
	after := time.Now()

	got, ok := readSources(t, b)[program]
	if !ok {
		t.Fatalf("program %q is not listed after sending readings", program)
	}
	if len(got.Sources) != len(sources) {
		t.Fatalf("sources = %v, want the %d sent", got.Sources, len(sources))
	}
	first := sourceByName(t, got.Sources, "boiler-one")
	if first.State != "open" || first.Reason != "a < b & c" || !first.Free {
		t.Errorf("boiler-one = %+v, want the text and flag as supplied", first)
	}
	if len(first.Agents) != 0 {
		t.Errorf("boiler-one agents = %v, want an empty array", first.Agents)
	}
	if len(first.Windows) != 2 {
		t.Fatalf("boiler-one windows = %v, want two", first.Windows)
	}
	morning := first.Windows[0]
	if morning.Name != "morning" || morning.Share != 40 || morning.ResetAt != "2026-12-16T08:00:00Z" ||
		morning.Length != "5h" || morning.Stop != 80 {
		t.Errorf("morning window = %+v, want the values as supplied (length \"5h\" unchanged)", morning)
	}
	evening := first.Windows[1]
	if evening.Length != "90m" || evening.Stop != 100 {
		t.Errorf("evening window = %+v, want length \"90m\" and stop 100", evening)
	}
	second := sourceByName(t, got.Sources, "boiler-two")
	if second.State != "closed" || second.Reason != "" || second.Free || len(second.Windows) != 0 {
		t.Errorf("boiler-two = %+v, want the empty reason, closed and standby-free shape sent", second)
	}
	if third := sourceByName(t, got.Sources, "chiller"); third.State != "standby" || third.Reason != "between shifts" {
		t.Errorf("chiller = %+v, want the shape sent", third)
	}

	readAt, err := time.Parse(time.RFC3339, got.ReadAt)
	if err != nil {
		t.Fatalf("read_at %q is not RFC 3339: %v", got.ReadAt, err)
	}
	if readAt.Before(before.Add(-time.Minute)) || readAt.After(after.Add(time.Minute)) {
		t.Errorf("read_at %v is not near the request time %v..%v", readAt, before, after)
	}
}

func TestProgramSourcesReplacesWholeList(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens, b := openSourcesAPI(t, db, prefix)
	const program = "copper-rooms"
	token := sourcesToken(t, tokens, program)

	first := sourceMember("hall-heat", "open", "", true, nil, nil)
	second := sourceMember("kitchen-heat", "closed", "", false, nil, nil)
	want(t, sourcesCall(h, http.MethodPut, token, sourcesJSON(t, first, second)), http.StatusNoContent)

	// A second PUT replaces the whole list: the source left out is gone.
	want(t, sourcesCall(h, http.MethodPut, token, sourcesJSON(t, second)), http.StatusNoContent)
	got, ok := readSources(t, b)[program]
	if !ok {
		t.Fatalf("program %q is not listed", program)
	}
	if len(got.Sources) != 1 || got.Sources[0].Name != "kitchen-heat" {
		t.Fatalf("sources = %v, want just kitchen-heat", got.Sources)
	}

	// An empty array clears the list while the program stays listed.
	want(t, sourcesCall(h, http.MethodPut, token, sourcesJSON(t)), http.StatusNoContent)
	got, ok = readSources(t, b)[program]
	if !ok {
		t.Fatalf("program %q is not listed after clearing", program)
	}
	if len(got.Sources) != 0 {
		t.Fatalf("sources = %v, want an empty list", got.Sources)
	}
}

func TestProgramSourcesKeepsProgramsApart(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens, b := openSourcesAPI(t, db, prefix)
	const first, second = "ash-lab", "birch-lab"
	a := sourcesToken(t, tokens, first)
	c := sourcesToken(t, tokens, second)

	aSource := sourceMember("ash-boiler", "open", "", true, nil, nil)
	cSource := sourceMember("birch-boiler", "standby", "", false, nil, nil)
	want(t, sourcesCall(h, http.MethodPut, a, sourcesJSON(t, aSource)), http.StatusNoContent)
	want(t, sourcesCall(h, http.MethodPut, c, sourcesJSON(t, cSource)), http.StatusNoContent)

	rosters := readSources(t, b)
	if len(rosters) != 2 {
		t.Fatalf("listed %v, want both programs", rosters)
	}
	if got := rosters[first]; len(got.Sources) != 1 || got.Sources[0].Name != "ash-boiler" {
		t.Errorf("%s sources = %v, want just ash-boiler", first, got.Sources)
	}
	if got := rosters[second]; len(got.Sources) != 1 || got.Sources[0].Name != "birch-boiler" {
		t.Errorf("%s sources = %v, want just birch-boiler", second, got.Sources)
	}

	// A replacement by one program touches only its own list.
	want(t, sourcesCall(h, http.MethodPut, a, sourcesJSON(t)), http.StatusNoContent)
	rosters = readSources(t, b)
	if got := rosters[first]; len(got.Sources) != 0 {
		t.Errorf("%s sources = %v, want the empty list it sent", first, got.Sources)
	}
	if got := rosters[second]; len(got.Sources) != 1 || got.Sources[0].Name != "birch-boiler" {
		t.Errorf("%s sources = %v, want birch-boiler untouched", second, got.Sources)
	}
}

func TestProgramSourcesRoutesRequireLiveBearerTokens(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens, _ := openSourcesAPI(t, db, prefix)
	const program = "marigold-office"
	revoked := sourcesToken(t, tokens, program)
	if _, err := tokens.Revoke(program); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", "bp_never-issued-here", revoked} {
		want(t, sourcesCall(h, http.MethodPut, token, sourcesJSON(t)), http.StatusUnauthorized)
	}
	// A live token reaches the route.
	live := sourcesToken(t, tokens, program)
	want(t, sourcesCall(h, http.MethodPut, live, sourcesJSON(t)), http.StatusNoContent)
}
