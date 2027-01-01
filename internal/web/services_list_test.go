package web

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The Services page is a short list of a runner's services with the chosen one
// beside it (S-248). The choice is in the address. Everything here is invented.

var (
	svRowRE  = regexp.MustCompile(`(?s)<a class="sv-row" href="([^"]*)"( aria-current="true")?>(.*?)</a>`)
	svNameRE = regexp.MustCompile(`<strong>(.*?)</strong>`)
)

// svRow is one service's row in the list.
type svRow struct {
	href, name, body string
	current          bool
}

func svRows(page string) []svRow {
	var out []svRow
	for _, m := range svRowRE.FindAllStringSubmatch(page, -1) {
		name := ""
		if n := svNameRE.FindStringSubmatch(m[3]); n != nil {
			name = n[1]
		}
		out = append(out, svRow{html.UnescapeString(m[1]), name, m[3], m[2] != ""})
	}
	return out
}

// everyService is the page with each service of the list at path chosen in
// turn, and the page itself where it lists none: all it can show of a runner.
func everyService(t *testing.T, h http.Handler, path string, at time.Time) string {
	t.Helper()
	w := getAt(h, path, at)
	wantPage(t, w)
	rows := svRows(w.Body.String())
	if len(rows) == 0 {
		return w.Body.String()
	}
	all := ""
	for _, r := range rows {
		w := getAt(h, r.href, at)
		wantPage(t, w)
		all += w.Body.String()
	}
	return all
}

// chosen is the names shown beside the list, one when the page is right.
func chosen(page string) string {
	var out []string
	for _, m := range regexp.MustCompile(`<h2>(.*?)</h2>`).FindAllStringSubmatch(page, -1) {
		out = append(out, m[1])
	}
	return strings.Join(out, " ")
}

func rowNames(page string) (names, current string) {
	var all, marked []string
	for _, r := range svRows(page) {
		all = append(all, r.name)
		if r.current {
			marked = append(marked, r.name)
		}
	}
	return strings.Join(all, " "), strings.Join(marked, " ")
}

const svNamed = `<div class="sv named">`

// wantChosen opens path and checks which service is shown, and whether the
// address is taken to name it.
func wantChosen(t *testing.T, h http.Handler, path, name string, named bool) string {
	t.Helper()
	w := getAt(h, path, modelsAt)
	wantPage(t, w)
	page := w.Body.String()
	_, current := rowNames(page)
	if chosen(page) != name || current != name || strings.Contains(page, svNamed) != named {
		t.Errorf("%s shows %q, marks %q, named %v; want %q, named %v",
			path, chosen(page), current, strings.Contains(page, svNamed), name, named)
	}
	return page
}

func TestWithNoServiceChosenTheFirstIsShownAndOneThatNeedsAPersonComesFirstAndIsMarked(t *testing.T) {
	h, b := connectedSite(t, "prog")
	setSources(t, b.SetSources("prog", []board.Source{
		sentSource("a-fine", "open", "the fine one"), refusedSrc("z-locked")}))
	page := wantChosen(t, h, "/services", "z-locked", false)
	if names, _ := rowNames(page); names != "z-locked a-fine" {
		t.Fatalf("the list is %q", names)
	}
	wantAll(t, svRows(page)[0].body, `<span class="sv-dot warn"`, `<span class="sv-health warn">Needs you</span>`, "paid")
	wantAll(t, svRows(page)[1].body, `<span class="sv-dot good"`, ">Working</span>")
	wantNone(t, page, "the fine one")
}

func TestTheAddressChoosesTheServiceBesideTheList(t *testing.T) {
	h, b := connectedSite(t, "prog")
	const odd = `a b&c#d`
	setSources(t, b.SetSources("prog", []board.Source{
		sentSource("first", "open", "the first one"), sentSource(odd, "open", "the odd one")}))
	list := wantChosen(t, h, "/services", "a b&amp;c#d", false)
	var href string
	for _, r := range svRows(list) {
		if r.name == "first" {
			href = r.href
		}
	}
	if want := "/services?" + (url.Values{"runner": {"prog"}, "service": {"first"}}).Encode(); href != want {
		t.Fatalf("the row leads to %q", href)
	}
	page := wantChosen(t, h, href, "first", true)
	wantAll(t, page, "the first one", `<a class="sv-back" href="/services?runner=prog">`)
	wantNone(t, page, "the odd one")
	if n := strings.Count(page, "<article"); n != 1 {
		t.Errorf("%d services shown", n)
	}
}

func TestAnUnknownOrRemovedServiceIsAsIfNoneWasChosen(t *testing.T) {
	h, b := connectedSite(t, "prog")
	setSources(t, b.SetSources("prog", []board.Source{sentSource("aa", "open", ""), sentSource("bb", "open", "")}))
	setSources(t, b.SetSources("other", []board.Source{sentSource("cc", "open", "")}))
	for _, path := range []string{"/services?service=nobody", "/services?service=", "/services?runner=prog&service=cc"} {
		wantChosen(t, h, path, "aa", false)
	}
	setSources(t, b.RemoveSource("tester", "prog", "bb"))
	page := wantChosen(t, h, "/services?runner=prog&service=bb", "aa", false)
	// Removed, it can still be reached: in the list of the removed.
	wantAll(t, page, "<summary>Removed (1)</summary>", `aria-label="Add back and start bb"`)
	setSources(t, b.RemoveSource("tester", "prog", "aa"))
	page = wantChosen(t, h, "/services?runner=prog&service=bb", "", false)
	wantAll(t, page, "No service is in use.", "Removed (2)")
	wantNone(t, page, `class="sv-grid"`)
}

func TestAChoiceForAServiceTheRunnerDoesNotReportIsInTheListAndCanBeOpened(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "elsewhere", "model-a"))
	s.press("elsewhere", "model-a", "false")
	s.reports("service-a")
	list := wantChosen(t, s.h, "/services", "service-a", false)
	if names, _ := rowNames(list); names != "service-a elsewhere" {
		t.Fatalf("the list is %q", names)
	}
	wantNone(t, list, "does not report this service")
	page := wantChosen(t, s.h, "/services?runner=prog&service=elsewhere", "elsewhere", true)
	wantAll(t, page, "prog does not report this service. Your choice is kept.")
	// With nothing else to show it is the one shown.
	s.reports()
	wantChosen(t, s.h, "/services", "elsewhere", false)
}

// The row says how much of the fullest limit is used, counting only what has
// been read and has not reset, and how many models are on.
func TestARowShowsTheFullestLimitAndHowManyModelsAreOn(t *testing.T) {
	h, b := connectedSite(t, "prog")
	unread := sentSource("d-unread", "standby", "no reading yet")
	unread.Limits = []board.ReportedLimit{inUse(80)}
	setSources(t, b.SetSources("prog", []board.Source{
		sentSource("a-two", "open", "", used(20, 80, time.Hour), used(55.5, 80, time.Hour), used(99, 80, -time.Minute)),
		sentSource("b-reset", "open", "", used(95, 80, -time.Minute)),
		sentSource("c-none", "open", ""),
		unread,
	}))
	setSources(t, b.SetCatalogue("prog", []board.CatalogueService{
		listed("a-two", offeredModel("m1", "", "build"), offeredModel("m2", "")),
		listed("b-reset"),
	}))
	setSources(t, b.SetScorecard("prog", []board.Score{tried("build", "a-two", "m1")}))
	rows := map[string]string{}
	for _, r := range svRows(servicesPage(t, h)) {
		rows[r.name] = r.body
	}
	wantAll(t, rows["a-two"], `<span class="sv-mini"`, `style="width: 55.5%"`, "1 of 2 on")
	for name, says := range map[string]string{
		"b-reset": "this window has already reset", "c-none": "", "d-unread": "In use: stop at 80%.",
	} {
		wantNone(t, rows[name], "sv-mini", " on<")
		w := getAt(h, "/services?service="+name, modelsAt)
		wantAll(t, w.Body.String(), says)
	}
}

// A press, refused or not, comes back to the service it was made on.
func TestAPressComesBackToItsService(t *testing.T) {
	const name = `a b&c#d`
	back := "/services?" + url.Values{"runner": {"prog"}, "service": {name}}.Encode()
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{{Name: name, State: "open"}}))
	for _, path := range []string{"/programs/pause-source", "/programs/start-source", "/programs/limit-source",
		"/programs/try-source", "/programs/remove-source"} {
		w := post(h, "example.com", path, "bp_good", url.Values{"program": {"prog"}, "source": {name}})
		wantRedirect(t, w, back)
	}
}

// A switch's press keeps the long list open and comes back to the switch,
// refused or not.
func TestASwitchPressComesBackToItsServiceWithTheListOpenRefusedOrNot(t *testing.T) {
	s := newSwitchSite(t)
	s.lists(listed("service-a", numbered(13)...), listed("service-b", numbered(13)...))
	for on, refused := range map[string]bool{"true": false, "sideways": true} {
		w := post(s.h, "example.com", "/models/switch", "bp_good", switchForm("service-b", "model-13", on))
		to := "/services?runner=prog&service=service-b&open=1#" + anchor("m", "prog", "service-b", "model-13")
		wantRedirect(t, w, to)
		if (flashOf(w) != "") != refused {
			t.Errorf("on=%s: flash %q", on, flashOf(w))
		}
		path, _, _ := strings.Cut(to, "#")
		page := wantChosen(t, s.h, path, "service-b", true)
		wantAll(t, page, `<details class="more-models" open>`)
	}
	// Another service's row leads to it with its list folded.
	w := getAt(s.h, "/services?runner=prog&service=service-a", modelsAt)
	wantAll(t, w.Body.String(), `<details class="more-models">`)
}

// Links into the page name the service where they have one.
func TestLinksIntoThePageNameTheService(t *testing.T) {
	h, b := connectedSite(t, "prog")
	setSources(t, b.SetSources("prog", []board.Source{sentSource("fine", "open", ""), refusedSrc("locked"), cutOff("gone", "")}))
	setSources(t, b.SetScorecard("prog", []board.Score{tried("decide", "locked", "m"), tried("rescue", "gone", "m")}))
	named := func(name string) string {
		return fmt.Sprintf(`href="/services?runner=prog&amp;service=%s"`, name)
	}
	floor := getAt(h, "/", modelsAt).Body.String()
	wantAll(t, floor, named("locked")+`>services <span class="tag warn">2 need attention</span>`)
	models := getAt(h, "/models", modelsAt).Body.String()
	wantAll(t, models, `<a class="score-away-link" `+named("locked"))
}
