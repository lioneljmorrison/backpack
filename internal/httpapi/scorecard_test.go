package httpapi

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// PUT /v1/programs/scorecard (S-190) replaces the calling program's whole
// scorecard. Everything here is invented.

const scorecardPath = "/v1/programs/scorecard"

func scorecardCall(h http.Handler, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("PUT", scorecardPath, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// scoreMember is one row, every member present.
func scoreMember() map[string]any {
	return map[string]any{
		"job": "check_tests", "source": "service-a", "model": "vendor/model-a:free",
		"usable": 3, "tries": 4, "recent_usable": 3, "recent_tries": 4,
		"average_seconds": 30.5, "last_used": "2026-12-29T08:00:00.123456789Z",
		"group": "ok", "in_use": true,
	}
}

func scoresJSON(t *testing.T, rows ...map[string]any) string {
	t.Helper()
	if rows == nil {
		rows = []map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"scores": rows})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// scorecardAPI is the API over an empty board with one program's token.
func scorecardAPI(t *testing.T) (http.Handler, string, *board.Board) {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	h, tokens, b := openSourcesAPI(t, db, prefix)
	return h, sourcesToken(t, tokens, "prog"), b
}

func scorecards(t *testing.T, b *board.Board) []board.ProgramScorecard {
	t.Helper()
	list, err := b.ProgramScorecards()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestScorecardIsStoredUnderTheTokensActorAndReplaced(t *testing.T) {
	h, token, b := scorecardAPI(t)
	if w := scorecardCall(h, token, scoresJSON(t, scoreMember())); w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("code %d body %q", w.Code, w.Body)
	}
	list := scorecards(t, b)
	want := []board.Score{{
		Job: "check_tests", Source: "service-a", Model: "vendor/model-a:free",
		Usable: 3, Tries: 4, RecentUsable: 3, RecentTries: 4,
		AverageSeconds: 30.5, LastUsed: "2026-12-29T08:00:00.123456789Z", Group: "ok", InUse: true,
	}}
	if len(list) != 1 || list[0].Actor != "prog" || !reflect.DeepEqual(list[0].Scores, want) {
		t.Fatalf("stored %+v", list)
	}
	if w := scorecardCall(h, token, scoresJSON(t)); w.Code != http.StatusNoContent {
		t.Fatalf("an empty list: code %d body %q", w.Code, w.Body)
	}
	if list = scorecards(t, b); len(list) != 1 || len(list[0].Scores) != 0 {
		t.Fatalf("after an empty list: %+v", list)
	}
}

func TestScorecardRouteRequiresAToken(t *testing.T) {
	h, _, b := scorecardAPI(t)
	if w := scorecardCall(h, "", scoresJSON(t, scoreMember())); w.Code != http.StatusUnauthorized {
		t.Fatalf("code %d", w.Code)
	}
	if list := scorecards(t, b); len(list) != 0 {
		t.Fatalf("stored without a token: %+v", list)
	}
}

// Every refusal is a 400 naming the field, and leaves the saved list alone.
func TestScorecardRefusesAndKeepsTheSavedList(t *testing.T) {
	h, token, b := scorecardAPI(t)
	if w := scorecardCall(h, token, scoresJSON(t, scoreMember())); w.Code != http.StatusNoContent {
		t.Fatalf("code %d body %q", w.Code, w.Body)
	}
	saved := scorecards(t, b)

	type refusal struct{ name, body, field string }
	whole := scoresJSON(t, scoreMember())
	row := strings.TrimSuffix(strings.TrimPrefix(whole, `{"scores":[`), `]}`)
	cases := []refusal{
		{"no body", "", "scores"},
		{"not an object", `[]`, "object"},
		{"half sent", whole[:len(whole)/2], "scores[0]"},
		{"cut after a row", `{"scores":[` + row, "scores"},
		{"no scores", `{}`, "scores"},
		{"scores not an array", `{"scores":{}}`, "scores"},
		{"scores null", `{"scores":null}`, "scores"},
		{"unknown top field", `{"scores":[],"actor":"other"}`, "actor"},
		{"repeated top field", `{"scores":[],"scores":[]}`, "scores"},
		{"trailing content", whole + `{}`, "after"},
		{"row not an object", `{"scores":[1]}`, "scores[0]"},
		{"unknown member", `{"scores":[` + strings.TrimSuffix(row, "}") + `,"rank":1}]}`, "rank"},
		{"repeated member", `{"scores":[` + strings.TrimSuffix(row, "}") + `,"tries":4}]}`, "tries"},
		{"unpaired surrogate", `{"scores":[` + strings.Replace(row, "service-a", `\ud800`, 1) + `]}`, "source"},
		{"invalid UTF-8", `{"scores":[` + strings.Replace(row, "service-a", "\xff", 1) + `]}`, "source"},
		{"the same row twice", scoresJSON(t, scoreMember(), scoreMember()), "repeated"},
		{"too large", `{"scores":[` + strings.Repeat(" ", maxBody) + `]}`, "scores"},
	}
	wrong := map[string]any{
		"job": 1, "source": true, "model": []int{}, "usable": "3", "tries": 4.5,
		"recent_usable": "3", "recent_tries": 1e300, "average_seconds": "30",
		"last_used": 5, "group": 1, "in_use": "yes",
	}
	for field, value := range wrong {
		missing, null, typed := scoreMember(), scoreMember(), scoreMember()
		delete(missing, field)
		null[field] = nil
		maps.Copy(typed, map[string]any{field: value})
		cases = append(cases,
			refusal{"missing " + field, scoresJSON(t, missing), field},
			refusal{"null " + field, scoresJSON(t, null), field},
			refusal{"wrong type " + field, scoresJSON(t, typed), field},
		)
	}
	untrue := scoreMember()
	untrue["usable"] = 9
	cases = append(cases, refusal{"usable above tries", scoresJSON(t, scoreMember(), untrue), "usable"})

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := scorecardCall(h, token, c.body)
			var answer struct{ Error string }
			if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil {
				t.Fatalf("code %d body %q", w.Code, w.Body)
			}
			if w.Code != http.StatusBadRequest || !strings.Contains(answer.Error, c.field) {
				t.Fatalf("code %d error %q, want 400 naming %q", w.Code, answer.Error, c.field)
			}
			if now := scorecards(t, b); !reflect.DeepEqual(now, saved) {
				t.Fatalf("the saved list changed: %+v", now)
			}
		})
	}
}
