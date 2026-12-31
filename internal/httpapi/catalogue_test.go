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
)

// PUT /v1/programs/models (S-192) replaces the calling program's whole list of
// the models its services offer. Everything here is invented.

const cataloguePath = "/v1/programs/models"

func catalogueCall(h http.Handler, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("PUT", cataloguePath, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// modelMember and serviceMember are one model and one service, every member
// present.
func modelMember() map[string]any {
	return map[string]any{"id": "vendor/model-a:free", "first_listed": "2026-12-28T08:00:00Z", "jobs": []string{"build"}}
}

func serviceMember() map[string]any {
	return map[string]any{
		"name": "service-a", "state": "listed", "reason": "", "checked_at": "2026-12-29T08:00:00Z",
		"models": []any{modelMember()},
	}
}

func servicesJSON(t *testing.T, services ...map[string]any) string {
	t.Helper()
	if services == nil {
		services = []map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"services": services})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func catalogues(t *testing.T, b *board.Board) []board.ProgramCatalogue {
	t.Helper()
	list, err := b.ProgramCatalogues()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestCatalogueIsStoredUnderTheTokensActorAndReplaced(t *testing.T) {
	h, token, b := scorecardAPI(t)
	// A failed service is resent with the models last heard from it.
	failed := serviceMember()
	maps.Copy(failed, map[string]any{"name": "service-b", "state": "failed", "reason": "It did not answer."})
	typed := map[string]any{"name": "service-c", "state": "no_list", "reason": "", "checked_at": "", "models": []any{}}
	if w := catalogueCall(h, token, servicesJSON(t, serviceMember(), failed, typed)); w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("code %d body %q", w.Code, w.Body)
	}
	models := []board.CatalogueModel{{ID: "vendor/model-a:free", FirstListed: "2026-12-28T08:00:00Z", Jobs: []string{"build"}}}
	want := []board.CatalogueService{
		{Name: "service-a", State: "listed", CheckedAt: "2026-12-29T08:00:00Z", Models: models},
		{Name: "service-b", State: "failed", Reason: "It did not answer.", CheckedAt: "2026-12-29T08:00:00Z", Models: models},
		{Name: "service-c", State: "no_list", Models: []board.CatalogueModel{}},
	}
	list := catalogues(t, b)
	if len(list) != 1 || list[0].Actor != "prog" || !reflect.DeepEqual(list[0].Services, want) {
		t.Fatalf("stored %+v", list)
	}
	if w := catalogueCall(h, token, servicesJSON(t)); w.Code != http.StatusNoContent {
		t.Fatalf("an empty list: code %d body %q", w.Code, w.Body)
	}
	if list = catalogues(t, b); len(list) != 1 || len(list[0].Services) != 0 {
		t.Fatalf("after an empty list: %+v", list)
	}
}

func TestCatalogueRouteRequiresAToken(t *testing.T) {
	h, _, b := scorecardAPI(t)
	if w := catalogueCall(h, "", servicesJSON(t, serviceMember())); w.Code != http.StatusUnauthorized {
		t.Fatalf("code %d", w.Code)
	}
	if list := catalogues(t, b); len(list) != 0 {
		t.Fatalf("stored without a token: %+v", list)
	}
}

// Every refusal is a 400 naming the field, and leaves the saved list alone.
func TestCatalogueRefusesAndKeepsTheSavedList(t *testing.T) {
	h, token, b := scorecardAPI(t)
	if w := catalogueCall(h, token, servicesJSON(t, serviceMember())); w.Code != http.StatusNoContent {
		t.Fatalf("code %d body %q", w.Code, w.Body)
	}
	saved := catalogues(t, b)

	type refusal struct{ name, body, field string }
	whole := servicesJSON(t, serviceMember())
	service := strings.TrimSuffix(strings.TrimPrefix(whole, `{"services":[`), `]}`)
	oneModel, err := json.Marshal(modelMember())
	if err != nil {
		t.Fatal(err)
	}
	// swap is the whole body with the one model replaced by text.
	swap := func(text string) string { return strings.Replace(whole, string(oneModel), text, 1) }
	open := strings.TrimSuffix(string(oneModel), "}")
	cases := []refusal{
		{"no body", "", "services"},
		{"not an object", `[]`, "object"},
		{"half sent", whole[:len(whole)/2], "services[0]"},
		{"cut after a service", `{"services":[` + service, "services"},
		{"no services", `{}`, "services"},
		{"services not an array", `{"services":{}}`, "services"},
		{"services null", `{"services":null}`, "services"},
		{"unknown top field", `{"services":[],"actor":"other"}`, "actor"},
		{"repeated top field", `{"services":[],"services":[]}`, "services"},
		{"trailing content", whole + `{}`, "after"},
		{"service not an object", `{"services":[1]}`, "services[0]"},
		{"unknown member", `{"services":[` + strings.TrimSuffix(service, "}") + `,"free":true}]}`, "free"},
		{"repeated member", `{"services":[` + strings.TrimSuffix(service, "}") + `,"state":"listed"}]}`, "state"},
		{"models not an array", `{"services":[{"models":{}}]}`, "models"},
		{"model not an object", swap(`1`), "models[0]"},
		{"unknown model member", swap(open + `,"rank":1}`), "rank"},
		{"repeated model member", swap(open + `,"id":"x"}`), "id"},
		{"jobs not an array", swap(`{"jobs":"build"}`), "jobs"},
		{"job not a string", swap(`{"jobs":[1]}`), "jobs[0]"},
		{"job null", swap(`{"jobs":[null]}`), "jobs[0]"},
		{"unpaired surrogate in name", strings.Replace(whole, "service-a", `\ud800`, 1), "name"},
		{"invalid UTF-8 in id", strings.Replace(whole, "vendor/model-a", "\xff", 1), "id"},
		{"unpaired surrogate in job", strings.Replace(whole, `"build"`, `"\ud800"`, 1), "jobs[0]"},
		{"the same service twice", servicesJSON(t, serviceMember(), serviceMember()), "repeated"},
		{"too large", `{"services":[` + strings.Repeat(" ", maxBody) + `]}`, "services"},
	}
	wrong := func(member func() map[string]any, wrap func(map[string]any) string, values map[string]any) {
		for field, value := range values {
			missing, null, typed := member(), member(), member()
			delete(missing, field)
			null[field] = nil
			typed[field] = value
			cases = append(cases,
				refusal{"missing " + field, wrap(missing), field},
				refusal{"null " + field, wrap(null), field},
				refusal{"wrong type " + field, wrap(typed), field},
			)
		}
	}
	wrong(serviceMember, func(s map[string]any) string { return servicesJSON(t, s) }, map[string]any{
		"name": 1, "state": true, "reason": 2, "checked_at": 3, "models": "none",
	})
	wrong(modelMember, func(m map[string]any) string {
		s := serviceMember()
		s["models"] = []any{m}
		return servicesJSON(t, s)
	}, map[string]any{"id": 1, "first_listed": false, "jobs": 2})
	// A second service that breaks a rule spoils the whole list.
	untrue := serviceMember()
	untrue["name"], untrue["state"] = "service-b", "failed"
	cases = append(cases, refusal{"failed with no reason", servicesJSON(t, serviceMember(), untrue), "reason"})

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := catalogueCall(h, token, c.body)
			var answer struct{ Error string }
			if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil {
				t.Fatalf("code %d body %q", w.Code, w.Body)
			}
			if w.Code != http.StatusBadRequest || !strings.Contains(answer.Error, c.field) {
				t.Fatalf("code %d error %q, want 400 naming %q", w.Code, answer.Error, c.field)
			}
			if now := catalogues(t, b); !reflect.DeepEqual(now, saved) {
				t.Fatalf("the saved list changed: %+v", now)
			}
		})
	}
}
