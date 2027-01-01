package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// The picker of a runner, as the pages call a program, at the top of the
// Services and Models pages (S-246). Everything here is invented.

type runnerFixture struct {
	t      *testing.T
	h      http.Handler
	b      *board.Board
	db     *falkordb.FalkorDB
	prefix string
}

func newRunnerSite(t *testing.T, connected ...string) *runnerFixture {
	t.Helper()
	_, b, db, prefix := payrollSite(t)
	programs := live.NewPrograms(func(string, string) error { return nil }, time.Hour)
	t.Cleanup(programs.Close)
	for _, p := range connected {
		t.Cleanup(programs.Connect("demo", p))
	}
	return &runnerFixture{t, New(known, b, nil, nil, nil, nil, nil, programs), b, db, prefix}
}

// reports sends a runner's one service, named after it, as read at the hour.
func (f *runnerFixture) reports(name, hour string) {
	f.t.Helper()
	setSources(f.t, f.b.SetSources(name, []board.Source{{Name: "svc-" + name, State: "open"}}))
	readAt(f.t, f.db, f.prefix, name, "2026-12-29T"+hour+":00:00Z")
}

func (f *runnerFixture) get(path string) string {
	f.t.Helper()
	w := getAt(f.h, path, modelsAt)
	wantPage(f.t, w)
	return w.Body.String()
}

var (
	pickedRE = regexp.MustCompile(`<a href="[^"]*\?runner=([^"]*)" aria-current="page"`)
	runnerRE = regexp.MustCompile(`(?s)<a href="/(?:services|models)\?runner=([^"]*)"[^>]*>\s*<span class="runner-who">.*?</a>`)
)

// picked is the runner the picker marks, empty when it marks none.
func picked(page string) string {
	if m := pickedRE.FindStringSubmatch(page); m != nil {
		return m[1]
	}
	return ""
}

// pickerLinks is each runner's link in the picker, by name, in order.
func pickerLinks(page string) (names []string, links map[string]string) {
	links = map[string]string{}
	for _, m := range runnerRE.FindAllStringSubmatch(page, -1) {
		names = append(names, m[1])
		links[m[1]] = m[0]
	}
	return names, links
}

func TestOfTwoConnectedRunnersTheFirstByNameIsPicked(t *testing.T) {
	f := newRunnerSite(t, "beta", "alpha")
	f.reports("alpha", "08")
	f.reports("beta", "11")
	page := f.get("/services")
	if got := picked(page); got != "alpha" {
		t.Errorf("picked %q", got)
	}
	wantAll(t, page, "svc-alpha")
	wantNone(t, page, "svc-beta", "is not connected", "last seen")
}

func TestAConnectedRunnerIsPickedBeforeOneThatReportedLater(t *testing.T) {
	f := newRunnerSite(t, "beta")
	f.reports("alpha", "11")
	f.reports("beta", "08")
	page := f.get("/services")
	if got := picked(page); got != "beta" {
		t.Errorf("picked %q", got)
	}
	names, links := pickerLinks(page)
	if strings.Join(names, " ") != "beta alpha" {
		t.Errorf("the picker lists %v", names)
	}
	wantAll(t, links["alpha"], "last seen 1h ago", `class="runner-dot away"`)
	wantNone(t, links["beta"], "last seen", "away")
}

func TestWithNoneConnectedTheRunnerThatReportedLastIsPickedAndSaidToBeAway(t *testing.T) {
	f := newRunnerSite(t)
	f.reports("alpha", "08")
	f.reports("beta", "11")
	page := f.get("/services")
	if got := picked(page); got != "beta" {
		t.Errorf("picked %q", got)
	}
	wantAll(t, page, "svc-beta", "<strong>beta</strong> is not connected")
	wantNone(t, page, "svc-alpha")
}

// A scorecard or a list of models is a report as much as a list of services.
func TestAScorecardCountsAsAReport(t *testing.T) {
	f := newRunnerSite(t)
	f.reports("alpha", "08")
	f.reports("beta", "09")
	setSources(t, f.b.SetScorecard("alpha", nil)) // sent now, long after both
	if got := picked(f.get("/services")); got != "alpha" {
		t.Errorf("picked %q", got)
	}
}

func TestRunnersThatReportedAtOnceArePickedByName(t *testing.T) {
	f := newRunnerSite(t)
	f.reports("beta", "09")
	f.reports("alpha", "09")
	if got := picked(f.get("/services")); got != "alpha" {
		t.Errorf("picked %q", got)
	}
}

func TestTheAddressPicksTheRunnerAndOneThatIsUnknownDoesNot(t *testing.T) {
	f := newRunnerSite(t, "alpha")
	f.reports("alpha", "11")
	f.reports("beta", "08")
	page := f.get("/services?runner=beta")
	if picked(page) != "beta" {
		t.Errorf("picked %q", picked(page))
	}
	wantAll(t, page, "svc-beta", "<strong>beta</strong> is not connected")
	wantNone(t, page, "svc-alpha")
	for _, path := range []string{"/services?runner=nobody", "/models?runner=nobody", "/services?runner="} {
		if got := picked(f.get(path)); got != "alpha" {
			t.Errorf("%s picks %q", path, got)
		}
	}
}

func TestOneRunnerAloneIsOnlyNamed(t *testing.T) {
	f := newRunnerSite(t, "alpha")
	f.reports("alpha", "11")
	for _, path := range []string{"/services", "/models"} {
		page := f.get(path)
		wantAll(t, page, `<p class="runner-only">`, `<span class="runner-name">alpha</span></span></p>`)
		wantNone(t, page, `class="runners"`, "is not connected")
	}
}

func TestWithNoRunnerThereIsNoPickerAndTodaysWords(t *testing.T) {
	f := newRunnerSite(t)
	services, models := f.get("/services"), f.get("/models")
	wantAll(t, services, "No program has reported its sources yet.", "No runner here can take a new service yet.")
	wantAll(t, models, "No program has sent its scorecard yet.")
	wantNone(t, services+models, "runner-only", `class="runners"`, "is not connected", "?runner=")
}

func TestARunnerKnownOnlyByAKeptChoiceIsStillInThePicker(t *testing.T) {
	f := newRunnerSite(t)
	f.reports("alpha", "11")
	if _, err := f.db.SelectGraph(f.prefix+"system").Query(
		`CREATE (:SourceChoice {actor: 'ghost', source: 's', paused: true, removed: false, by: 'tester', at: '2026-12-29T08:00:00Z'})`,
		nil, nil); err != nil {
		t.Fatal(err)
	}
	page := f.get("/services")
	names, links := pickerLinks(page)
	if strings.Join(names, " ") != "alpha ghost" {
		t.Fatalf("the picker lists %v", names)
	}
	wantAll(t, links["ghost"], "not seen yet")
	page = f.get("/services?runner=ghost")
	wantAll(t, page, "<strong>ghost</strong> is not connected", "ghost has reported no services.")
	wantNone(t, page, "No program has reported")
}

func TestARunnerNotPickedSaysWhenOneOfItsServicesNeedsAPerson(t *testing.T) {
	f := newRunnerSite(t, "alpha")
	f.reports("alpha", "11")
	setSources(t, f.b.SetSources("beta", []board.Source{refusedSrc("locked"), cutOff("gone", "")}))
	for _, path := range []string{"/services", "/models"} {
		_, links := pickerLinks(f.get(path))
		wantAll(t, links["beta"], `<span class="tag warn">2 need attention</span>`)
		wantNone(t, links["alpha"], "attention")
	}
	// The one picked says it on its cards.
	_, links := pickerLinks(f.get("/services?runner=beta"))
	wantNone(t, links["beta"], "attention")
	// A removed service is not one.
	post(f.h, "example.com", "/programs/remove-source", "bp_good", url.Values{"program": {"beta"}, "source": {"gone"}})
	_, links = pickerLinks(f.get("/services"))
	wantAll(t, links["beta"], ">1 needs attention<")
}

// The floor's count is of every runner's, and its link opens one that has one.
func TestTheFloorsLinkOpensARunnerWithAServiceThatNeedsAPerson(t *testing.T) {
	f := newRunnerSite(t, "alpha")
	f.reports("alpha", "11")
	wantAll(t, f.get("/"), `href="/services">services</a>`)
	setSources(t, f.b.SetSources("beta", []board.Source{refusedSrc("locked")}))
	wantAll(t, f.get("/"), `href="/services?runner=beta&amp;service=locked">services <span class="tag warn">1 needs attention</span></a>`)
}

func TestOnlyThePickedRunnersRemovedServicesRequestsAndChoicesShow(t *testing.T) {
	f := newRunnerSite(t)
	for _, name := range []string{"alpha", "beta"} {
		setSources(t, f.b.SetProgramSources(name, []board.Source{
			{Name: "kept-" + name, State: "open"}, {Name: "taken-" + name, State: "open"},
		}, []board.AddAnswer{}))
		setSources(t, f.b.SetScorecard(name, []board.Score{tried("decide", "other-"+name, "model")}))
		post(f.h, "example.com", "/programs/remove-source", "bp_good", url.Values{"program": {name}, "source": {"taken-" + name}})
		post(f.h, "example.com", "/models/switch", "bp_good",
			url.Values{"program": {name}, "source": {"other-" + name}, "model": {"model"}, "on": {"false"}})
		form := filled(name)
		form.Set("name", "asked-"+name)
		wantRedirect(t, sendAdd(f.h, form), "/services?runner="+name+"#add-service")
	}
	page := f.get("/services?runner=beta")
	wantAll(t, page, "kept-beta", "taken-beta", "other-beta", "asked-beta", "Removed (1)")
	wantNone(t, page, "kept-alpha", "taken-alpha", "other-alpha", "asked-alpha")
}

func TestAddAServiceAddsToThePickedRunner(t *testing.T) {
	f := newRunnerSite(t, "alpha")
	f.reports("alpha", "11")
	setSources(t, f.b.SetProgramSources("beta", nil, []board.AddAnswer{}))

	// The picked one can't take one, though another could.
	page := f.get("/services")
	wantAll(t, page, "alpha can't take a new service yet.")
	wantNone(t, page, addAction, "services.js")

	page = f.get("/services?runner=beta")
	wantAll(t, page, addAction, `<input type="hidden" name="program" value="beta">`, "Adds to <strong>beta</strong>.", "services.js")
	wantNone(t, page, `<select name="program"`, "can't take")

	// Refused, the page stays on the runner the form was for.
	form := filled("beta")
	form.Set("name", "Acme Co")
	w := sendAdd(f.h, form)
	if w.Code != http.StatusBadRequest || picked(w.Body.String()) != "beta" {
		t.Fatalf("%d, picked %q", w.Code, picked(w.Body.String()))
	}
	wantAll(t, w.Body.String(), `<details class="add-service" open>`, `value="Acme Co"`,
		`<input type="hidden" name="program" value="beta">`, `href="/services?runner=alpha"`)
}

// Every press, refused or not, comes back to the runner it was made on, its
// name safe in the address.
func TestAPressComesBackToItsRunner(t *testing.T) {
	const name = `a b&c#d`
	runner := "/services?" + url.Values{"runner": {name}}.Encode()
	back := runner + "&service=s"
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources(name, []board.Source{{Name: "s", State: "open"}}))
	for path, to := range map[string]string{
		"/programs/pause-source":  back,
		"/programs/start-source":  back,
		"/programs/remove-source": back,
		"/programs/limit-source":  back, // refused: no window
		"/programs/try-source":    back, // refused: not refused
		"/programs/cancel-add":    runner + "#add-service",
		"/models/switch":          back + "&open=1#" + anchor("m", name, "s", ""), // refused: no model
	} {
		w := post(h, "example.com", path, "bp_good", url.Values{"program": {name}, "source": {"s"}})
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != to {
			t.Errorf("%s: %d to %q, want %q", path, w.Code, w.Header().Get("Location"), to)
		}
	}
}

// A body that cannot be read names no runner and acts on nothing.
func TestAFormThatCannotBeReadGoesBackWithNoRunner(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{{Name: "s", State: "open"}}))
	for _, path := range []string{"/programs/pause-source", "/programs/limit-source", "/programs/add-source",
		"/programs/cancel-add", "/models/switch"} {
		r := httptest.NewRequest("POST", "http://example.com"+path, strings.NewReader("program=prog&source=s&bad=%zz"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.AddCookie(&http.Cookie{Name: cookieName, Value: "bp_good"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/services" || flashOf(w) == "" {
			t.Errorf("%s: %d to %q", path, w.Code, w.Header().Get("Location"))
		}
	}
	if c := must[map[string]map[string]board.SourceChoice](t)(b.SourceChoices()); len(c) != 0 {
		t.Errorf("acted on an unreadable form: %v", c)
	}
}

func TestTheModelsPageShowsThePickedRunnerAndThePickCarriesBetweenThePages(t *testing.T) {
	f := newRunnerSite(t, "alpha")
	f.reports("alpha", "11")
	setSources(t, f.b.SetSources("beta", []board.Source{refusedSrc("s")}))
	setSources(t, f.b.SetScorecard("alpha", []board.Score{tried("decide", "s", "alpha-model")}))
	setSources(t, f.b.SetScorecard("beta", []board.Score{tried("decide", "s", "beta-model")}))
	page := f.get("/models")
	wantAll(t, page, ">alpha-model<", `href="/services?runner=alpha">Services</a>`, `href="/models?runner=beta"`)
	wantNone(t, page, ">beta-model<")
	page = f.get("/models?runner=beta")
	wantAll(t, page, ">beta-model<", `href="/services?runner=beta">Services</a>`,
		`<a class="score-away-link" href="/services?runner=beta&amp;service=s">`)
	wantNone(t, page, ">alpha-model<")
	wantAll(t, f.get("/services?runner=beta"), `href="/models?runner=beta">Models</a>`)

	// A runner with no scorecard is named, while another has one.
	f.reports("gamma", "10")
	page = f.get("/models?runner=gamma")
	wantAll(t, page, "gamma has sent no scorecard yet.")
	wantNone(t, page, "No program has sent")
}
