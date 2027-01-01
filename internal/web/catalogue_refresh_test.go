package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Refresh models on a service's card (S-198). Everything here is invented.

const refreshForm = `action="/models/refresh"`

const askingModels = "Asking the engine for its list."

func (s *switchSite) cardOf(source string) string {
	s.t.Helper()
	w := getAt(s.h, "/services?runner=prog&service="+source, modelsAt)
	wantPage(s.t, w)
	return w.Body.String()
}

// refresh presses the button and answers what the page it leads to says.
func (s *switchSite) refresh(source string) string {
	s.t.Helper()
	w := post(s.h, "example.com", "/models/refresh", "bp_good", url.Values{"program": {"prog"}, "source": {source}})
	to := "/services?runner=prog&service=" + source + "#" + anchor("l", "prog", source)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != to {
		s.t.Fatalf("status %d to %q", w.Code, w.Header().Get("Location"))
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == flashName {
			msg, _ := url.QueryUnescape(c.Value)
			return msg
		}
	}
	return ""
}

func TestRefreshModelsAsksAndSaysSoUntilItsAnswer(t *testing.T) {
	s := newSwitchSite(t)
	typed := board.CatalogueService{Name: "service-b", State: "no_list"}
	s.lists(listed("service-a", offeredModel("vendor/model-a", "")), typed)
	page := s.cardOf("service-a")
	wantAll(t, page, refreshForm, `name="source" value="service-a"`,
		`aria-label="Refresh models from service-a">Refresh models</button>`,
		`id="`+anchor("l", "prog", "service-a")+`"`)
	wantNone(t, page, askingModels)
	// Typed in by hand, and a service the program sent no list of: no button.
	wantNone(t, s.cardOf("service-b"), refreshForm)
	wantNone(t, s.cardOf("service-c"), refreshForm)

	if msg := s.refresh("service-a"); msg != "" {
		t.Fatalf("the press was not taken: %q", msg)
	}
	page = s.cardOf("service-a")
	wantAll(t, page, askingModels, "It will be sent when the engine connects.")
	wantNone(t, page, refreshForm)
	if msg := s.refresh("service-a"); !strings.Contains(msg, "already asked") {
		t.Errorf("a second press says %q", msg)
	}

	// An older list doesn't clear it.
	s.lists(listed("service-a", offeredModel("vendor/model-a", "")))
	wantAll(t, s.cardOf("service-a"), askingModels)

	programs, err := s.b.ProgramCatalogues()
	if err != nil {
		t.Fatal(err)
	}
	l := refreshes(t, s.b)
	if len(programs) != 1 || len(l) != 1 {
		t.Fatalf("catalogues %+v, requests %+v", programs, l)
	}
	s.lists(board.CatalogueService{Name: "service-a", State: "failed", Reason: "It did not <answer>.",
		CheckedAt: checked, Refreshed: l[0].ID})
	page = s.cardOf("service-a")
	wantAll(t, page, "Couldn't be asked", "It did not &lt;answer&gt;.", refreshForm)
	wantNone(t, page, askingModels)
}

func refreshes(t *testing.T, b *board.Board) []board.SourceTry {
	t.Helper()
	b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}) // refused the second time
	l, err := b.Jobs("demo", "prog")
	if err != nil {
		t.Fatal(err)
	}
	return l.RefreshModels
}

func TestAConnectedEngineIsNotSaidToBeAwayWhileAsking(t *testing.T) {
	s := newSwitchSite(t)
	gone := s.programs.Connect("demo", "prog")
	defer gone()
	s.lists(listed("service-a"))
	setSources(t, s.b.RefreshModels("prog", "service-a"))
	page := s.cardOf("service-a")
	wantAll(t, page, askingModels)
	wantNone(t, page, "when the engine connects", refreshForm)
}

// A bearer token presses nothing: the route takes only a signed-in browser.
func TestAnAgentsTokenCannotPressRefreshModels(t *testing.T) {
	s := newSwitchSite(t)
	s.lists(listed("service-a"))
	r := httptest.NewRequest("POST", "http://example.com/models/refresh", strings.NewReader("program=prog&source=service-a"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer bp_good")
	w := httptest.NewRecorder()
	s.h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/sign-in") {
		t.Fatalf("status %d to %q", w.Code, w.Header().Get("Location"))
	}
	if got := refreshes(t, s.b); len(got) != 0 {
		t.Fatalf("requests %+v", got)
	}
}
