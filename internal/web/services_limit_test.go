package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// A service's stop limits on its card (S-208). Everything here is invented.

const (
	limitForm = `action="/programs/limit-source"`
	legend    = `class="pay-legend`
)

// limited is a service read with one window, which says the limits it uses.
func limited(limits ...board.ReportedLimit) board.Source {
	stop := 90.0
	if len(limits) > 0 {
		stop = limits[0].Stop
	}
	return board.Source{Name: "claude", State: "open", Limits: limits,
		Windows: []board.SourceWindow{{Name: "week", Share: 40, Stop: stop, ResetAt: "2099-01-01T00:00:00Z", Length: "168h"}}}
}

func inUse(stop float64) board.ReportedLimit {
	return board.ReportedLimit{Window: "week", Stop: stop}
}

func refusal(stop, refused float64, reason string) board.ReportedLimit {
	return board.ReportedLimit{Window: "week", Stop: stop, RefusedStop: &refused, RefusedReason: reason}
}

func saveLimit(t *testing.T, h http.Handler, window, stop string) string {
	t.Helper()
	w := post(h, "example.com", "/programs/limit-source", "bp_good",
		url.Values{"program": {"prog"}, "source": {"claude"}, "window": {window}, "stop": {stop}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/services?runner=prog&service=claude" {
		t.Fatalf("status %d to %q", w.Code, w.Header().Get("Location"))
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == flashName {
			msg, _ := url.QueryUnescape(c.Value)
			return msg
		}
	}
	return ""
}

// Asked until the engine confirms; the red line stays where the engine has it.
func TestALimitIsAskedUntilTheEngineConfirms(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{limited(inUse(90))}))
	page := servicesBody(h)
	wantAll(t, page, limitForm, `name="window" value="week"`, `value="90"`, "In use: stop at 90%.", `left: 90.0%`)
	wantNone(t, page, "Asked the engine", "Set by")

	if msg := saveLimit(t, h, "week", "70"); msg != "" {
		t.Fatalf("the save was not taken: %q", msg)
	}
	page = servicesBody(h)
	wantAll(t, page, "Asked the engine to stop at 70% (by tester, ", "It will be sent when it connects.",
		"In use: stop at 90%.", `value="70"`, `left: 90.0%`)
	wantNone(t, page, "Set by", `left: 70.0%`)

	setSources(t, b.SetSources("prog", []board.Source{limited(inUse(70))}))
	page = servicesBody(h)
	wantAll(t, page, "In use: stop at 70%.", "Set by tester on ", `left: 70.0%`)
	wantNone(t, page, "Asked the engine", "when it connects")
}

func TestAConnectedEngineIsNotSaidToBeAwayAfterASave(t *testing.T) {
	_, b, _, _ := payrollSite(t)
	programs := live.NewPrograms(func(string, string) error { return nil }, time.Hour)
	t.Cleanup(programs.Close)
	gone := programs.Connect("demo", "prog")
	defer gone()
	h := New(known, b, nil, nil, nil, nil, nil, programs)
	setSources(t, b.SetSources("prog", []board.Source{limited(inUse(90))}))
	saveLimit(t, h, "week", "70")
	page := servicesBody(h)
	wantAll(t, page, "Asked the engine to stop at 70%")
	wantNone(t, page, "when it connects")
}

// A refusal shows its reason and what is in use, and only for the value it
// names.
func TestARefusalCountsOnlyForTheValueItNames(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{limited(inUse(90))}))
	saveLimit(t, h, "week", "70")
	setSources(t, b.SetSources("prog", []board.Source{limited(refusal(90, 70, "Too low for this plan."))}))
	page := servicesBody(h)
	wantAll(t, page, "The engine refused 70%: Too low for this plan.", "In use: stop at 90%.")
	wantNone(t, page, "Asked the engine", "Set by")

	saveLimit(t, h, "week", "75")
	page = servicesBody(h)
	wantAll(t, page, "Asked the engine to stop at 75%")
	wantNone(t, page, "Too low for this plan.", "refused")
}

// Allowed below what is used; the mark follows once the engine confirms.
func TestALimitBelowWhatIsUsedIsAllowed(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{limited(inUse(90))}))
	if msg := saveLimit(t, h, "week", "30"); msg != "" {
		t.Fatalf("the save was not taken: %q", msg)
	}
	wantNone(t, servicesBody(h), "Allowance used up")
	setSources(t, b.SetSources("prog", []board.Source{limited(inUse(30))}))
	wantAll(t, servicesBody(h), "Allowance used up", "Set by tester on ")
}

func TestABadLimitIsSaidWhy(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{limited(inUse(90))}))
	saveLimit(t, h, "week", "70")
	for _, bad := range []string{"0", "150", "ninety", ""} {
		if msg := saveLimit(t, h, "week", bad); !strings.Contains(msg, "a whole number from 1 to 100") {
			t.Errorf("%q: %q", bad, msg)
		}
	}
	wantAll(t, servicesBody(h), "Asked the engine to stop at 70%")
}

// An engine that says nothing of limits leaves the bars as they were.
func TestNoLimitsSentMeansNoBoxes(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{limited(inUse(90))}))
	saveLimit(t, h, "week", "70")
	setSources(t, b.SetSources("prog", []board.Source{limited()}))
	page := servicesBody(h)
	wantAll(t, page, "pay-bar", legend)
	wantNone(t, page, limitForm, "Asked the engine", "In use: stop at")
}

// A service not read has no bar; its limits still show and can be changed.
// So does a window already reset. Neither explains the bars' lines: its
// legend is the handle's alone, and hidden without the script (S-249).
func TestLimitsShowWithoutAReadingAndWithoutTheLinesLegend(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	unread := board.Source{Name: "claude", State: "standby", Reason: "no reading yet",
		Limits: []board.ReportedLimit{inUse(87.5)}}
	setSources(t, b.SetSources("prog", []board.Source{unread}))
	page := servicesBody(h)
	wantAll(t, page, limitForm, "week", "In use: stop at 87.5%.", `value="87.5"`)
	wantAll(t, page, `<p class="pay-legend muted" hidden>`)
	wantNone(t, page, "pay-bar", "resets", "already reset", "White line", "Red line")

	stale := limited(inUse(90))
	stale.Windows[0].ResetAt = "2020-01-01T00:00:00Z"
	setSources(t, b.SetSources("prog", []board.Source{stale}))
	page = servicesBody(h)
	wantAll(t, page, "already reset", limitForm, `<p class="pay-legend muted" hidden>`)
	wantNone(t, page, "pay-bar", "White line", "Red line")
}

func TestTheLegendShowsOnceAboveTheLimits(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	wantNone(t, servicesBody(h), legend)
	two := limited()
	two.Name = "other"
	setSources(t, b.SetSources("prog", []board.Source{limited(), two}))
	page := servicesBody(h)
	wantAll(t, page, "how much of the time has passed.", "no new work starts past here.")
	if n := strings.Count(page, legend); n != 1 {
		t.Fatalf("%d legends", n)
	}
	wantOrder(t, page, "<h3>Limits</h3>", legend, `class="pay-windows"`)
}

// A bearer token saves nothing.
func TestAnAgentsTokenCannotSetALimit(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{limited(inUse(90))}))
	r := httptest.NewRequest("POST", "http://example.com/programs/limit-source",
		strings.NewReader("program=prog&source=claude&window=week&stop=50"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer bp_good")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/sign-in") {
		t.Fatalf("status %d to %q", w.Code, w.Header().Get("Location"))
	}
	if all, err := b.LimitChoices(); err != nil || len(all) != 0 {
		t.Fatalf("limits %+v, %v", all, err)
	}
}
