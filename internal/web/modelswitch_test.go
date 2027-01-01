package web

import (
	"fmt"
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

// A person turns a model on or off on its service's card (S-243, S-245).
// Everything here is invented.

type switchSite struct {
	t        *testing.T
	h        http.Handler
	b        *board.Board
	db       *falkordb.FalkorDB
	prefix   string
	programs *live.Programs
}

func newSwitchSite(t *testing.T) *switchSite {
	t.Helper()
	_, b, db, prefix := payrollSite(t)
	programs := live.NewPrograms(func(string, string) error { return nil }, time.Minute)
	t.Cleanup(programs.Close)
	s := &switchSite{t, New(known, b, nil, nil, nil, nil, nil, programs), b, db, prefix, programs}
	s.reports("service-a", "service-b", "service-c")
	return s
}

// reports is the program's list of sources, a card each.
func (s *switchSite) reports(names ...string) {
	s.t.Helper()
	sources := make([]board.Source, 0, len(names))
	for _, name := range names {
		sources = append(sources, board.Source{Name: name, State: "open"})
	}
	setSources(s.t, s.b.SetSources("prog", sources))
}

func (s *switchSite) lists(services ...board.CatalogueService) {
	s.t.Helper()
	setSources(s.t, s.b.SetCatalogue("prog", services))
}

func (s *switchSite) scores(scores ...board.Score) {
	s.t.Helper()
	setSources(s.t, s.b.SetScorecard("prog", scores))
}

// stamp sets when every choice was made and the scorecard received, since the
// board's clock counts whole seconds.
func (s *switchSite) stamp(chosen, sent string) {
	s.t.Helper()
	g := s.db.SelectGraph(s.prefix + "system")
	if _, err := g.Query("MATCH (c:ModelChoice) SET c.at = $at", map[string]any{"at": chosen}, nil); err != nil {
		s.t.Fatal(err)
	}
	if _, err := g.Query("MATCH (p:ProgramScorecard) SET p.sent_at = $at", map[string]any{"at": sent}, nil); err != nil {
		s.t.Fatal(err)
	}
}

// page is the Services page with each service of its list chosen in turn.
func (s *switchSite) page() string {
	s.t.Helper()
	return everyService(s.t, s.h, "/services", modelsAt)
}

func switchForm(source, model, on string) url.Values {
	return url.Values{"program": {"prog"}, "source": {source}, "model": {model}, "on": {on}}
}

func (s *switchSite) press(source, model, on string) *httptest.ResponseRecorder {
	s.t.Helper()
	w := post(s.h, "example.com", "/models/switch", "bp_good", switchForm(source, model, on))
	to := "/services?runner=prog&service=" + source + "&open=1#" + anchor("m", "prog", source, model)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != to {
		s.t.Fatalf("status %d to %q: %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	return w
}

func (s *switchSite) choices() map[board.ModelRef]board.ModelChoice {
	s.t.Helper()
	return must[map[string]map[board.ModelRef]board.ModelChoice](s.t)(s.b.ModelChoices())["prog"]
}

var offerRowRE = regexp.MustCompile(`(?s)<li class="offer-row">.*?</li>`)

// rowOf is the painted row of a service's model.
func rowOf(t *testing.T, page, source, model string) string {
	t.Helper()
	for _, row := range offerRowRE.FindAllString(page, -1) {
		if strings.Contains(row, `aria-label="Use `+model+` from `+source+`"`) {
			return row
		}
	}
	t.Fatalf("no switch for %s from %s in %s", model, source, page)
	return ""
}

// wantSwitch checks which way a model's switch stands, its word, and what
// pressing it would ask for.
func wantSwitch(t *testing.T, row string, on bool, word string) {
	t.Helper()
	checked, next := "false", "true"
	if on {
		checked, next = "true", "false"
	}
	wantAll(t, row, `role="switch" aria-checked="`+checked+`"`, `name="on" value="`+next+`"`,
		`<span class="switch-word">`+word+`</span>`)
}

func idle(job, source, model string) board.Score {
	r := tried(job, source, model)
	r.InUse = false
	return r
}

func TestAModelNobodySwitchedIsOnWhenTheEngineUsesItAndOffWhenOnlyListed(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-a", "scored"), idle("decide", "service-a", "once"))
	s.lists(listed("service-a", offeredModel("scored", ""), offeredModel("with-a-job", "", "build"),
		offeredModel("only-listed", ""), offeredModel("once", "")))
	page := s.page()
	for _, id := range []string{"scored", "with-a-job"} {
		wantSwitch(t, rowOf(t, page, "service-a", id), true, "On")
	}
	for _, id := range []string{"only-listed", "once"} {
		wantSwitch(t, rowOf(t, page, "service-a", id), false, "Off")
	}
	wantAll(t, rowOf(t, page, "service-a", "scored"), `method="post" action="/models/switch"`, `id="m-`,
		`name="program" value="prog"`, `name="source" value="service-a"`, `name="model" value="scored"`)
	wantNone(t, page, "Asked o", "Asked by", "Turned o")
}

// No engine need send lists: the scorecard's models still get switches,
// without the page saying there is a list.
func TestWithOnlyAScorecardEveryModelOnItHasASwitch(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-b", "zeta"), idle("build", "service-a", "old"), tried("build", "service-b", "zeta"))
	page := s.page()
	wantAll(t, page, "No list sent: these are the ones it has used.")
	wantNone(t, page, "checked ", "It lists no models")
	wantNone(t, rowOf(t, page, "service-b", "zeta"), `class="tag`)
	wantSwitch(t, rowOf(t, page, "service-a", "old"), false, "Off")
	wantSwitch(t, rowOf(t, page, "service-b", "zeta"), true, "On")
	// One switch a model, however many jobs it has.
	if n := strings.Count(page, `role="switch"`); n != 2 {
		t.Errorf("%d switches", n)
	}
	wantOrder(t, page, `<strong>service-a</strong>`, `<strong>service-b</strong>`)
}

func TestAPressIsKeptUnderTheSignedInNameAndSaysAskedUntilTheEngineAgrees(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-a", "model-a"))
	s.lists(listed("service-a", offeredModel("model-a", "")))
	s.press("service-a", "model-a", "false")
	c := s.choices()[board.ModelRef{Source: "service-a", Model: "model-a"}]
	if c.On || c.By != "tester" {
		t.Fatalf("choice %+v", c)
	}
	s.stamp("2026-12-29T11:00:00Z", "2026-12-29T10:00:00Z")
	row := rowOf(t, s.page(), "service-a", "model-a")
	wantSwitch(t, row, false, "Asked off")
	wantAll(t, row, `Asked by tester, <time datetime="2026-12-29T11:00:00Z">2026-12-29 11:00</time>.`,
		"Will be sent when the engine connects.")
	defer s.programs.Connect("demo", "prog")()
	row = rowOf(t, s.page(), "service-a", "model-a")
	wantAll(t, row, "Asked by tester, ")
	wantNone(t, row, "engine connects")
}

func TestOffIsConfirmedOnlyByAScorecardNotBeforeTheChoiceThatDoesNotUseTheModel(t *testing.T) {
	const chosen, later = "2026-12-29T11:00:00Z", "2026-12-29T11:00:01Z"
	for _, tc := range []struct {
		name, sent string
		scores     []board.Score
		jobs       []string
		confirmed  bool
	}{
		{"an older scorecard", "2026-12-29T10:59:59Z", []board.Score{idle("decide", "service-a", "model-a")}, nil, false},
		// The engine's one answer to a choice may land within its second.
		{"one in the same second", chosen, []board.Score{idle("decide", "service-a", "model-a")}, nil, true},
		{"one in the same second still using it", chosen, []board.Score{tried("decide", "service-a", "model-a")}, nil, false},
		{"an older engine still using it", later, []board.Score{idle("build", "service-a", "model-a"), tried("decide", "service-a", "model-a")}, nil, false},
		// The scorecard alone says, and the list's older job marks nothing.
		{"its list still giving it a job", later, nil, []string{"build"}, true},
		{"tried before only", later, []board.Score{idle("decide", "service-a", "model-a")}, nil, true},
		{"not on the scorecard", later, []board.Score{tried("decide", "service-b", "model-a")}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSwitchSite(t)
			s.lists(listed("service-a", offeredModel("model-a", "", tc.jobs...)),
				listed("service-b", offeredModel("model-a", "")))
			s.scores(tc.scores...)
			s.press("service-a", "model-a", "false")
			s.stamp(chosen, tc.sent)
			row := rowOf(t, s.page(), "service-a", "model-a")
			if !tc.confirmed {
				wantSwitch(t, row, false, "Asked off")
				wantAll(t, row, "Asked by tester, ")
				return
			}
			// Nor is it still on there, to the same model sold elsewhere.
			wantNone(t, rowOf(t, s.page(), "service-b", "model-a"), "Also on at service-a")
			wantSwitch(t, row, false, "Off")
			// Confirmed: the switch says it, and nothing more is said.
			wantNone(t, row, "Asked", "Turned o")
		})
	}
}

func TestWithNoScorecardOffStaysAsked(t *testing.T) {
	s := newSwitchSite(t)
	s.lists(listed("service-a", offeredModel("model-a", "")))
	s.press("service-a", "model-a", "false")
	wantSwitch(t, rowOf(t, s.page(), "service-a", "model-a"), false, "Asked off")
}

func TestOnIsConfirmedByAJobOnTheScorecardOrTheList(t *testing.T) {
	s := newSwitchSite(t)
	s.lists(listed("service-a", offeredModel("scored", ""), offeredModel("with-a-job", ""), offeredModel("waiting", "")))
	for _, id := range []string{"scored", "with-a-job", "waiting"} {
		s.press("service-a", id, "true")
	}
	page := s.page()
	for _, id := range []string{"scored", "with-a-job", "waiting"} {
		wantSwitch(t, rowOf(t, page, "service-a", id), true, "Asked on")
	}
	wantAll(t, rowOf(t, page, "service-a", "waiting"), "Asked by tester, ")
	s.scores(tried("decide", "service-a", "scored"))
	s.lists(listed("service-a", offeredModel("scored", ""), offeredModel("with-a-job", "", "build"), offeredModel("waiting", "")))
	page = s.page()
	for _, id := range []string{"scored", "with-a-job"} {
		row := rowOf(t, page, "service-a", id)
		wantSwitch(t, row, true, "On")
		wantNone(t, row, "Asked", "Turned o")
	}
	wantSwitch(t, rowOf(t, page, "service-a", "waiting"), true, "Asked on")
}

// numbered is a service's list of n invented models, model-01 first.
func numbered(n int) []board.CatalogueModel {
	out := make([]board.CatalogueModel, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, offeredModel(fmt.Sprintf("model-%02d", i), ""))
	}
	return out
}

// shownAndFolded is how many rows stand in sight and how many are folded.
func shownAndFolded(page string) (int, int) {
	shown, folded, _ := strings.Cut(page, `<details class="more-models"`)
	return strings.Count(shown, `role="switch"`), strings.Count(folded, `role="switch"`)
}

func TestAListLongerThanTwelveFoldsTheRestAndOneOfTwelveDoesNot(t *testing.T) {
	s := newSwitchSite(t)
	s.lists(listed("service-a", numbered(12)...))
	page := s.page()
	wantNone(t, page, "more-models", "Show all")
	if shown, folded := shownAndFolded(page); shown != 12 || folded != 0 {
		t.Errorf("%d shown, %d folded", shown, folded)
	}
	s.lists(listed("service-a", numbered(13)...))
	page = s.page()
	wantAll(t, page, `<details class="more-models">`, "Show all (13)", "0 of 13 on")
	if shown, folded := shownAndFolded(page); shown != 12 || folded != 1 {
		t.Errorf("%d shown, %d folded", shown, folded)
	}
}

func TestModelsThatAreOnComeFirstAndAreNeverFolded(t *testing.T) {
	s := newSwitchSite(t)
	var scores []board.Score
	for i := 6; i <= 19; i++ {
		scores = append(scores, tried("decide", "service-a", fmt.Sprintf("model-%02d", i)))
	}
	s.scores(scores...)
	s.lists(listed("service-a", numbered(20)...))
	page := s.page()
	wantAll(t, page, "14 of 20 on")
	if shown, folded := shownAndFolded(page); shown != 14 || folded != 6 {
		t.Errorf("%d shown, %d folded", shown, folded)
	}
	wantOrder(t, page, "Use model-06 from", "Use model-19 from", "more-models", "Use model-01 from")
}

// A model a person switched off stays in sight, after those that are on.
func TestASwitchedModelIsNotFoldedAway(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-a", "model-18"))
	s.lists(listed("service-a", numbered(20)...))
	s.press("service-a", "model-20", "false")
	page := s.page()
	wantOrder(t, page, "Use model-18 from", "Use model-20 from", "Use model-01 from", "more-models")
}

// A press comes back to the service with its whole list still open.
func TestTheListOfTheCardPressedIsOpenAfterwards(t *testing.T) {
	s := newSwitchSite(t)
	s.lists(listed("service-a", numbered(13)...), listed("service-b", numbered(13)...))
	to, _, _ := strings.Cut(s.press("service-b", "model-13", "true").Header().Get("Location"), "#")
	w := getAt(s.h, to, modelsAt)
	wantPage(t, w)
	page := w.Body.String()
	if n := strings.Count(page, `<details class="more-models" open>`); n != 1 {
		t.Fatalf("%d lists open", n)
	}
	wantOrder(t, page, "<h2>service-b</h2>", `<details class="more-models" open>`)
}

func TestASwitchedModelGoneFromItsListSaysSoAndCanStillBeChanged(t *testing.T) {
	s := newSwitchSite(t)
	s.lists(listed("service-a", offeredModel("model-a", ""), offeredModel("model-b", "")))
	s.press("service-a", "model-a", "false")
	s.lists(listed("service-a", offeredModel("model-b", "")))
	row := rowOf(t, s.page(), "service-a", "model-a")
	wantAll(t, row, "Gone: service-a no longer lists it.")
	wantSwitch(t, row, false, "Asked off")
	wantNone(t, rowOf(t, s.page(), "service-a", "model-b"), "Gone")
	s.press("service-a", "model-a", "true")
	wantSwitch(t, rowOf(t, s.page(), "service-a", "model-a"), true, "Asked on")
	// Every list dropped: still there to change.
	s.lists()
	row = rowOf(t, s.page(), "service-a", "model-a")
	wantAll(t, row, "Gone: the engine no longer reports it.")
	s.press("service-a", "model-a", "false")
	wantSwitch(t, rowOf(t, s.page(), "service-a", "model-a"), false, "Asked off")
}

func TestAModelIsNotCalledGoneWhenThereIsNoListToTell(t *testing.T) {
	s := newSwitchSite(t)
	never := listed("service-a")
	never.State, never.Reason = "failed", "No answer."
	s.scores(tried("decide", "service-a", "used"), tried("decide", "service-b", "typed"))
	s.lists(never, board.CatalogueService{Name: "service-b", State: "no_list"})
	wantNone(t, s.page(), "Gone")
	s.scores(tried("decide", "service-a", "used"))
	s.press("service-a", "used", "false")
	s.scores()
	wantNone(t, s.page(), "Gone")
}

func TestAModelSoldByTwoServicesSaysWhereElseItIsOn(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-a", "shared"), tried("decide", "service-b", "shared"))
	s.lists(listed("service-c", offeredModel("shared", ""), offeredModel("vendor/shared", "", "build")))
	page := s.page()
	wantAll(t, rowOf(t, page, "service-a", "shared"), "Also on at service-b.")
	wantAll(t, rowOf(t, page, "service-b", "shared"), "Also on at service-a.")
	wantAll(t, rowOf(t, page, "service-c", "shared"), "Also on at service-a and service-b.")
	// Only the very same name is the same model.
	wantNone(t, rowOf(t, page, "service-c", "vendor/shared"), "Also on")
	s.press("service-a", "shared", "false")
	s.stamp("2026-12-29T11:00:00Z", "2026-12-29T10:00:00Z")
	// Still used there until the engine agrees, so it is still on there.
	wantAll(t, rowOf(t, s.page(), "service-b", "shared"), "Also on at service-a.")
	s.scores(idle("decide", "service-a", "shared"), tried("decide", "service-b", "shared"))
	wantNone(t, rowOf(t, s.page(), "service-b", "shared"), "Also on")
}

func TestTheLastUsableModelOfAJobWarnsBeforeItIsTurnedOff(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(
		tried("write_tests", "service-a", "only"),
		tried("decide", "service-a", "only"), idle("decide", "service-a", "other"),
		tried("build", "service-a", "only"), tried("build", "service-b", "other"),
		tried("rescue", "service-a", "pair"), tried("rescue", "service-a", "twin"),
	)
	page := s.page()
	wantAll(t, rowOf(t, page, "service-a", "only"), "Turning this off leaves no model for the Write tests job or the Decide job.")
	for _, m := range [][2]string{{"service-b", "other"}, {"service-a", "pair"}, {"service-a", "other"}} {
		wantNone(t, rowOf(t, page, m[0], m[1]), "Turning this off")
	}
	// A model turned off no longer counts.
	s.press("service-a", "twin", "false")
	page = s.page()
	wantAll(t, rowOf(t, page, "service-a", "pair"), "Turning this off leaves no model for the Rescue job.")
	wantNone(t, rowOf(t, page, "service-a", "twin"), "Turning this off")
	// Nor does one whose service a person paused.
	wantNone(t, rowOf(t, page, "service-b", "other"), "Turning this off")
	setSources(t, s.b.PauseSource("ann", "prog", "service-b"))
	wantAll(t, rowOf(t, s.page(), "service-a", "only"), "no model for the Write tests job, the Build job or the Decide job.")
}

func TestASwitchThePageNeverOfferedIsRefusedAndStoresNothing(t *testing.T) {
	s := newSwitchSite(t)
	s.lists(listed("service-a", offeredModel("model-a", "")))
	for _, form := range []url.Values{
		switchForm("service-a", "made-up", "false"),
		switchForm("service-a", "model-a", ""),
		switchForm("service-a", "model-a", "off"),
		{"program": {"prog"}, "source": {"service-a"}, "model": {"model-a"}},
		{},
	} {
		w := post(s.h, "example.com", "/models/switch", "bp_good", form)
		// Back to the service it was made on, where the form named one.
		to := "/services"
		if source := form.Get("source"); source != "" {
			to += "?runner=prog&service=" + source + "&open=1#" + anchor("m", "prog", source, form.Get("model"))
		}
		if w.Code != http.StatusSeeOther || flashOf(w) == "" || w.Header().Get("Location") != to {
			t.Errorf("%v: status %d, flash %q", form, w.Code, flashOf(w))
		}
	}
	if c := s.choices(); len(c) != 0 {
		t.Fatalf("stored %v", c)
	}
}

func TestOnlyASignedInPersonOnThePageCanSwitchAModel(t *testing.T) {
	s := newSwitchSite(t)
	s.lists(listed("service-a", offeredModel("model-a", "")))
	form := switchForm("service-a", "model-a", "false")
	for _, token := range []string{"", "bp_wrong"} {
		w := post(s.h, "example.com", "/models/switch", token, form)
		if !strings.HasPrefix(w.Header().Get("Location"), "/sign-in") {
			t.Errorf("token %q: status %d to %q", token, w.Code, w.Header().Get("Location"))
		}
	}
	r := httptest.NewRequest("POST", "http://example.com/models/switch", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.AddCookie(&http.Cookie{Name: cookieName, Value: "bp_good"})
	w := httptest.NewRecorder()
	s.h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("cross-site: status %d", w.Code)
	}
	if c := s.choices(); len(c) != 0 {
		t.Fatalf("stored %v", c)
	}
}

func TestTheModelsPageHasNoWholeModelSwitchAndNoCardLinksToIt(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-a", "model-a"))
	s.lists(listed("service-a", offeredModel("model-a", "")))
	s.press("service-a", "model-a", "false")
	models := getAt(s.h, "/models", modelsAt).Body.String()
	wantNone(t, models, `action="/models/switch"`, "Models on offer", "Turn models on or off")
	wantNone(t, s.page(), "Models of ", `href="/models#`)
}

// The plain count of what the switches show, gone models left out of it.
func TestACardSaysHowManyOfItsModelsAreOnAndWhenItWasChecked(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-a", "model-a"), idle("decide", "service-a", "left"))
	s.lists(listed("service-a", offeredModel("model-a", ""), offeredModel("model-b", ""), offeredModel("model-c", "")))
	page := s.page()
	wantAll(t, page, "1 of 3 on", "· checked 4h ago")
	// One it tried once and no longer lists is not on offer.
	wantNone(t, page, "Use left from")
}

func TestASourceWithNoModelsSaysNoListWasSent(t *testing.T) {
	s := newSwitchSite(t)
	s.reports("service-a")
	page := s.page()
	wantAll(t, page, "Models: no list sent.")
	wantNone(t, page, `role="switch"`)
}

func TestARemovedServicesModelsAreNotShown(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-b", "shared"))
	s.lists(listed("service-a", offeredModel("shared", "")), listed("service-b", offeredModel("shared", "")))
	s.press("service-a", "shared", "false")
	pressChoice(t, s.h, "/programs/remove-source", "service-a")
	page := s.page()
	wantNone(t, page, "from service-a", "does not report this service")
	// Nor is it said to be on there.
	wantNone(t, rowOf(t, page, "service-b", "shared"), "Also on")
}

// A choice for a service with no card is kept where it can be seen and changed.
func TestAChoiceForAServiceWithNoCardIsStillShown(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "elsewhere", "model-a"), tried("decide", "elsewhere", "model-b"))
	page := s.page()
	// Nothing chosen: nothing to keep in sight.
	wantNone(t, page, "elsewhere")
	s.press("elsewhere", "model-a", "false")
	page = s.page()
	wantAll(t, page, "prog does not report this service. Your choice is kept.")
	wantSwitch(t, rowOf(t, page, "elsewhere", "model-a"), false, "Asked off")
	wantNone(t, page, "Use model-b from elsewhere")
	// Once the service has a card, it is there and only there.
	s.reports("elsewhere")
	page = s.page()
	wantNone(t, page, "does not report this service")
	if n := strings.Count(page, "Use model-a from elsewhere"); n != 1 {
		t.Errorf("%d switches", n)
	}
}

// Two engines' services of one name are each on their engine's page, with
// their own list.
func TestTwoProgramsServicesOfOneNameKeepTheirOwnModels(t *testing.T) {
	s := newSwitchSite(t)
	setSources(t, s.b.SetSources("other", []board.Source{{Name: "service-a", State: "open"}}))
	s.lists(listed("service-a", offeredModel("mine", "")))
	setSources(t, s.b.SetCatalogue("other", []board.CatalogueService{listed("service-a", offeredModel("theirs", ""))}))
	for program, c := range map[string][2]string{"prog": {"mine", "theirs"}, "other": {"theirs", "mine"}} {
		page := getAt(s.h, "/services?runner="+program, modelsAt).Body.String()
		wantAll(t, page, "Use "+c[0]+" from service-a", `name="program" value="`+program+`"`)
		wantNone(t, page, "Use "+c[1]+" from")
	}
}

// flashOf is the message an action left for the next page.
func flashOf(w *httptest.ResponseRecorder) string {
	for _, c := range w.Result().Cookies() {
		if c.Name == flashName {
			return c.Value
		}
	}
	return ""
}
