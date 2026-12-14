package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

func TestProgramStaffAcceptsTheFullValidRoster(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	const program = "atlas-team"
	token := staffToken(t, tokens, program)
	members := make([]map[string]any, 32)
	for i := range members {
		members[i] = staffMember(fmt.Sprintf("crew-%02d", i), "Suki", "Builder", "elm-7", "#31B7eF", i%2 == 0)
	}
	members[9] = staffMember(strings.Repeat("é", 40), "Nia <Ops> & \"QA\"", strings.Repeat("界", 40), strings.Repeat("λ", 60), "#00000a", false)
	members[19]["name"] = strings.Repeat("ö", 40)

	want(t, staffCall(h, http.MethodPut, token, staffJSON(t, members...)), http.StatusNoContent)
	wantStaffRoster(t, readStaff(t, h, token), program, members...)
}

func TestProgramStaffUsesTheActorForEmptyAndNonemptyRosters(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	const program, otherProgram = "saffron-room", "willow-room"
	first := staffToken(t, tokens, program)
	second := staffToken(t, tokens, program)
	other := staffToken(t, tokens, otherProgram)
	reader := staffToken(t, tokens, "orchid-desk")

	if got := readStaff(t, h, reader); len(got) != 0 {
		t.Fatalf("programs before any roster was sent: %v", got)
	}
	member := staffMember("p1", "Leif", "Editor", "azure-8", "#9910BE", true)
	neighbour := staffMember("p2", "Fenn", "Publisher", "ruby-9", "#13450B", false)
	want(t, staffCall(h, http.MethodPut, first, staffJSON(t, member)), http.StatusNoContent)
	want(t, staffCall(h, http.MethodPut, other, staffJSON(t, neighbour)), http.StatusNoContent)
	want(t, staffCall(h, http.MethodPut, second, staffJSON(t)), http.StatusNoContent)

	rosters := readStaff(t, h, reader)
	if len(rosters) != 2 {
		t.Fatalf("want exactly the two programs that sent a roster, got %v", rosters)
	}
	wantStaffRoster(t, rosters, program)
	wantStaffRoster(t, rosters, otherProgram, neighbour)
}

func TestProgramStaffRefusesAnInvalidReplacementAsAWhole(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	const program = "juniper-house"
	token := staffToken(t, tokens, program)
	initial := staffMember("original", "Pax", "Coordinator", "sun-3", "#3FA074", false)
	next := staffMember("new", "Kit", "Planner", "sun-5", "#CC8D5A", true)
	noChat := staffMember("copy", "Jo", "Publisher", "sun-8", "#AF085B", false)
	delete(noChat, "answers_chat")
	emptyName := staffMember("other", "", "Builder", "sun-4", "#0350AD", true)
	badText := staffMember("next", "Zev\u0000", "Builder", "star-6", "#57B3F1", true)
	longID := staffMember(strings.Repeat("å", 41), "Tess", "Builder", "star-7", "#40276C", true)
	longRole := staffMember("anchor", "Ren", strings.Repeat("r", 41), "ash-5", "#21750E", false)
	shortColour := staffMember("s3", "Mo", "Builder", "ash-5", "#0AB", false)
	noBoolean := staffMember("m5", "Bex", "Reviewer", "ash-6", "#7F1390", false)
	noBoolean["answers_chat"] = nil

	want(t, staffCall(h, http.MethodPut, token, staffJSON(t, initial)), http.StatusNoContent)
	for _, c := range []struct {
		name  string
		body  string
		field string
	}{
		{"null roster", "{\"staff\":null}", "staff"},
		{"no roster", "{}", "staff"},
		{"foreign actor", "{\"actor\":\"moss-house\",\"staff\":[]}", "actor"},
		{"missing flag", staffJSON(t, next, noChat), "answers_chat"},
		{"empty name", staffJSON(t, next, emptyName), "name"},
		{"control character", staffJSON(t, next, badText), "name"},
		{"long id", staffJSON(t, longID), "id"},
		{"long role", staffJSON(t, longRole), "role"},
		{"short colour", staffJSON(t, shortColour), "colour"},
		{"null flag", staffJSON(t, noBoolean), "answers_chat"},
		{"truncated JSON", "{\"staff\":[", ""},
		{"second JSON value", "{\"staff\":[]} []", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantStaffFieldError(t, staffCall(h, http.MethodPut, token, c.body), c.field)
			wantStaffRoster(t, readStaff(t, h, token), program, initial)
		})
	}
}

func TestProgramStaffRoutesRequireLiveBearerTokens(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	h, tokens := openStaffAPI(t, db, prefix)
	const program = "marigold-office"
	revoked := staffToken(t, tokens, program)
	if _, err := tokens.Revoke(program); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", "bp_never-issued-here", revoked} {
		want(t, staffCall(h, http.MethodGet, token, ""), http.StatusUnauthorized)
		want(t, staffCall(h, http.MethodPut, token, staffJSON(t)), http.StatusUnauthorized)
	}
}
