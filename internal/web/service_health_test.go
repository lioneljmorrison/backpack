package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// A card's health mark (S-206). Every name here is invented.

// connectedSite serves the pages over an empty board with the named programs
// connected.
func connectedSite(t *testing.T, connected ...string) (http.Handler, *board.Board) {
	t.Helper()
	_, b, _, _ := payrollSite(t)
	programs := live.NewPrograms(func(string, string) error { return nil }, time.Hour)
	t.Cleanup(programs.Close)
	for _, p := range connected {
		t.Cleanup(programs.Connect("demo", p))
	}
	return New(known, b, nil, nil, nil, nil, nil, programs), b
}

func servicesPage(t *testing.T, h http.Handler) string {
	t.Helper()
	w := getAt(h, "/services", modelsAt)
	wantPage(t, w)
	return w.Body.String()
}

// healths is each card's mark, in the order the page shows them.
func healths(page string) []string {
	var out []string
	for _, card := range strings.Split(page, `<article class="pay-card">`)[1:] {
		_, rest, _ := strings.Cut(card, `<span class="service-health">`)
		_, rest, _ = strings.Cut(rest, `">`)
		mark, _, _ := strings.Cut(rest, "<")
		name, _, _ := strings.Cut(strings.SplitN(card, "<strong>", 2)[1], "</strong>")
		out = append(out, name+": "+mark)
	}
	return out
}

func wantHealths(t *testing.T, page string, want ...string) {
	t.Helper()
	if got := strings.Join(healths(page), "; "); got != strings.Join(want, "; ") {
		t.Errorf("the cards are %q, want %q", got, strings.Join(want, "; "))
	}
}

func refusedSrc(name string) board.Source {
	s := sentSource(name, "closed", "Not signed in.")
	s.Refused = true
	return s
}

// The engine is not connected: every card says how old its reading is, and
// none says Working.
func TestWithoutItsProgramNoServiceIsWorking(t *testing.T) {
	_, b, db, prefix := payrollSite(t)
	h := New(known, b, nil, nil, nil, nil, nil, nil)
	setSources(t, b.SetSources("prog", []board.Source{
		sentSource("fine", "open", "", used(10, 80, time.Hour)), refusedSrc("locked")}))
	readAt(t, db, prefix, "prog", "2026-12-29T09:00:00Z")
	page := servicesPage(t, h)
	wantHealths(t, page, "locked: Needs you", "fine: Last read 3h ago")
	wantNone(t, page, "Working")
	if n := strings.Count(page, "prog is not connected: this is its reading from 3h ago."); n != 2 {
		t.Errorf("%d cards say how old the reading is, want both: %s", n, page)
	}
}

func TestAnOpenSourceOfAConnectedProgramIsWorking(t *testing.T) {
	h, b := connectedSite(t, "prog")
	setSources(t, b.SetSources("prog", []board.Source{sentSource("fine", "open", "", used(10, 80, time.Hour))}))
	page := servicesPage(t, h)
	wantHealths(t, page, "fine: Working")
	wantAll(t, page, `<span class="service-health"><span class="tag good">Working</span></span>`, "Last report", "resets <time")
	wantNone(t, page, "not connected")
}

// A window has reset since the reading: it says so and does not say used up.
func TestAWindowResetSinceTheReadingIsNotUsedUp(t *testing.T) {
	h, b := connectedSite(t, "prog")
	setSources(t, b.SetSources("prog", []board.Source{sentSource("fine", "open", "", used(95, 80, -time.Minute))}))
	page := servicesPage(t, h)
	wantHealths(t, page, "fine: Working")
	wantAll(t, page, "this window has already reset")
	wantNone(t, page, "Allowance used up", "pay-fill", "resets <time")
}

// Two marks apply: the same order as the Models page, from one shared rule.
func TestBothPagesGiveASourceTheSameMark(t *testing.T) {
	atStop := used(90, 80, time.Hour)
	refused := sentSource("s", "closed", "no", atStop)
	refused.Refused = true
	gone := cutOff("s", "gone")
	gone.Windows = []board.SourceWindow{atStop}
	for name, c := range map[string]struct {
		source board.Source
		want   string
	}{
		"refused at its stop":     {refused, "Needs you"},
		"unreachable at its stop": {gone, "Not reachable"},
		"closed at its stop":      {sentSource("s", "closed", "shut", atStop), "Allowance used up"},
		"closed":                  {sentSource("s", "closed", "shut"), "Closed"},
		"standing by at its stop": {sentSource("s", "standby", "no reading yet", atStop), "Allowance used up"},
	} {
		t.Run(name, func(t *testing.T) {
			h, b := connectedSite(t, "prog")
			setSources(t, b.SetSources("prog", []board.Source{c.source}))
			setSources(t, b.SetScorecard("prog", []board.Score{tried("decide", "s", "m")}))
			wantHealths(t, servicesPage(t, h), "s: "+c.want)
			w := getAt(h, "/models", modelsAt)
			wantPage(t, w, ">"+c.want+"</span>")
		})
	}
}

// Two programs report a service of the same name: each on its own page.
func TestTheSameNameFromTwoProgramsIsShownApart(t *testing.T) {
	h, b := connectedSite(t, "alpha")
	setSources(t, b.SetSources("beta", []board.Source{sentSource("twin", "open", "beta's")}))
	setSources(t, b.SetSources("alpha", []board.Source{sentSource("twin", "open", "alpha's")}))
	alpha := servicesPage(t, h)
	wantHealths(t, alpha, "twin: Working")
	wantAll(t, alpha, `<span class="muted service-program">alpha</span>`, "alpha&#39;s")
	wantNone(t, alpha, "beta&#39;s")
	beta := get(h, "/services?runner=beta", "bp_good").Body.String()
	if got := healths(beta); len(got) != 1 || !strings.HasPrefix(got[0], "twin: Last read ") {
		t.Fatalf("the cards are %q", got)
	}
	wantAll(t, beta, `<span class="muted service-program">beta</span>`, "beta&#39;s")
	wantNone(t, beta, "alpha&#39;s")
}

// Those that need the person come first, then by name.
func TestTheServicesAreOrderedByHealthThenName(t *testing.T) {
	h, b := connectedSite(t, "alpha")
	setSources(t, b.SetSources("alpha", []board.Source{
		sentSource("a-new", "standby", "no reading yet"),
		sentSource("b-fine", "open", ""),
		sentSource("c-shut", "closed", "shut"),
		sentSource("d-spent", "open", "", used(90, 80, time.Hour)),
		sentSource("e-off", "standby", "emergency use only, and a person has not turned it on"),
		sentSource("a-fine", "open", ""),
		cutOff("f-gone", "gone"), refusedSrc("g-locked"),
	}))
	wantHealths(t, servicesPage(t, h),
		"g-locked: Needs you", "f-gone: Not reachable", "d-spent: Allowance used up", "c-shut: Closed",
		"a-fine: Working", "b-fine: Working", "e-off: On standby", "a-new: Not checked yet")
}

// The floor says how many services need attention: those that need the person
// and those that can't be reached.
func TestTheFloorCountsTheServicesThatNeedAttention(t *testing.T) {
	h, b := connectedSite(t, "prog")
	setSources(t, b.SetSources("prog", []board.Source{sentSource("shut", "closed", "shut")}))
	wantNone(t, get(h, "/", "bp_good").Body.String(), "attention")
	setSources(t, b.SetSources("prog", []board.Source{refusedSrc("locked")}))
	wantAll(t, get(h, "/", "bp_good").Body.String(), `>services <span class="tag warn">1 needs attention</span></a>`)
	setSources(t, b.SetSources("prog", []board.Source{refusedSrc("locked"), cutOff("gone", "")}))
	wantAll(t, get(h, "/", "bp_good").Body.String(), `>services <span class="tag warn">2 need attention</span></a>`)
}

// The Models page keeps the mark on its rows and leads to the service's card;
// the list and its button are no longer on it.
func TestTheModelsPageLeadsToTheServiceThatNeedsYou(t *testing.T) {
	h, b := connectedSite(t, "prog")
	setSources(t, b.SetSources("prog", []board.Source{refusedSrc("s"), cutOff("t", "gone")}))
	setSources(t, b.SetScorecard("prog", []board.Score{tried("decide", "s", "m"), tried("rescue", "t", "m")}))
	page := getAt(h, "/models", modelsAt).Body.String()
	wantAll(t, page, `<a class="score-away-link" href="/services?runner=prog"><span class="score-away"><span class="tag warn">Needs you</span>`)
	wantNone(t, page, "Refused services", tryForm)
	if n := strings.Count(page, `class="score-away-link"`); n != 1 {
		t.Errorf("%d links to the services, want the refused row's alone: %s", n, page)
	}
}

// Malformed input: a press with nothing in it goes back to the page.
func TestAPressNamingNoServiceIsRefused(t *testing.T) {
	h, _ := connectedSite(t)
	w := post(h, "example.com", "/programs/try-source", "bp_good", url.Values{})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/services" {
		t.Errorf("status %d to %q", w.Code, w.Header().Get("Location"))
	}
}
