package web

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The Models page is one grid (S-247): a row per model that is on, grouped by
// service, and a column per job. Everything here is invented.

var (
	gridRow   = regexp.MustCompile(`(?s)<tr class="mg-model">(.*?)</tr>`)
	gridState = regexp.MustCompile(`class="mg-state mg-(on|off|none)"`)
)

// gridRowOf is the grid's row for a model, by its full id.
func gridRowOf(t *testing.T, page, model string) string {
	t.Helper()
	for _, m := range gridRow.FindAllStringSubmatch(page, -1) {
		if strings.Contains(m[1], `<strong title="`+model+`">`) {
			return m[1]
		}
	}
	t.Fatalf("no row for %s in %s", model, page)
	return ""
}

func inGrid(page, model string) bool {
	return slices.ContainsFunc(gridRow.FindAllStringSubmatch(page, -1), func(m []string) bool {
		return strings.Contains(m[1], `<strong title="`+model+`">`)
	})
}

// cellsOf is what a model's cells say, in the columns' order.
func cellsOf(t *testing.T, page, model string) string {
	t.Helper()
	var out []string
	for _, m := range gridState.FindAllStringSubmatch(gridRowOf(t, page, model), -1) {
		out = append(out, m[1])
	}
	return strings.Join(out, " ")
}

func (s *switchSite) models() string {
	s.t.Helper()
	w := getAt(s.h, "/models", modelsAt)
	wantPage(s.t, w)
	return w.Body.String()
}

func TestTheGridHasARowPerModelThatIsOnAndAColumnPerJob(t *testing.T) {
	off := tried("check_tests", "service-b", "model-b")
	off.InUse = false
	page := modelsPage(t,
		tried("write_tests", "service-b", "model-b"), off,
		tried("decide", "service-a", "model-a"), tried("new_job", "service-a", "model-a"))
	wantOrder(t, page, `<th scope="col">Model</th>`,
		`<th scope="col">Write tests</th>`, `<th scope="col">Check tests</th>`, `<th scope="col">Build</th>`,
		`<th scope="col">Find defects</th>`, `<th scope="col">Decide</th>`, `<th scope="col">Rescue</th>`,
		`<th scope="col">Write a question</th>`, `<th scope="col">new_job</th>`)
	// Grouped by service, by name, each linking to its service.
	wantOrder(t, page,
		`<th scope="rowgroup" colspan="9"><a href="/services?runner=prog&amp;service=service-a">service-a</a></th>`,
		`<strong title="model-a">`,
		`<th scope="rowgroup" colspan="9"><a href="/services?runner=prog&amp;service=service-b">service-b</a></th>`,
		`<strong title="model-b">`)
	// A dash where the scorecard has no row for that job, service and model.
	if got, want := cellsOf(t, page, "model-a"), "none none none none on none none on"; got != want {
		t.Errorf("model-a's cells say %q, want %q", got, want)
	}
	if got, want := cellsOf(t, page, "model-b"), "on off none none none none none none"; got != want {
		t.Errorf("model-b's cells say %q, want %q", got, want)
	}
	// The cells switch a model for a job (S-199); turning one off altogether
	// is on its service's card.
	wantNone(t, page, `action="/models/switch"`)
	// The off job keeps its record, marked, in the model's results.
	wantAll(t, page, `<span class="score-when tag">Not used</span>`)
	wantNone(t, page, "Tried before")
}

func TestAModelsResultsAreFoldedUnderItWithALineOfThem(t *testing.T) {
	placed := tried("write_tests", "s", "model-a")
	placed = withPlace(placed, 3, 1, 1, 0, "Free and quick.")
	page := modelsPage(t, placed, tried("decide", "s", "model-a"), untried("decide", "s", "model-new", "ok"))
	wantAll(t, page,
		`<details class="mg-results">`,
		`<summary>Results<span class="mg-sr"> for model-a from s</span>: 7 of last 10 usable, #3 for Write tests</summary>`,
		`<summary>Results<span class="mg-sr"> for model-new from s</span>: no tries yet</summary>`)
	wantNone(t, page, "<details open", `<details class="mg-results" open`)
	// The words at the top are a line, and the rest is folded under a question.
	wantOrder(t, page, "A model never checks its own work.", "<summary>How is the order decided?</summary>",
		"not that it was right", `<table class="mg">`)
}

func TestAModelJustTurnedOnWaitsForTheEngine(t *testing.T) {
	s := newSwitchSite(t)
	s.lists(listed("service-a", offeredModel("vendor/model-a", "", "decide"), offeredModel("vendor/idle", "")))
	s.scores(tried("decide", "service-a", "vendor/model-a"))
	setSources(t, s.b.SwitchModel("sam", "prog", "service-a", "vendor/idle", true))
	page := s.models()
	wantAll(t, gridRowOf(t, page, "vendor/idle"), "Turned on: waiting for the engine. Asked by sam, <time",
		"It will be sent when the engine connects.", "No results yet")
	// Nothing says which jobs it can't do before the engine has said.
	if got := cellsOf(t, page, "vendor/idle"); got != "" {
		t.Errorf("a model with no results paints cells %q", got)
	}
	// With no scorecard at all it still shows.
	bare := newSwitchSite(t)
	bare.lists(listed("service-a", offeredModel("vendor/idle", "")))
	setSources(t, bare.b.SwitchModel("sam", "prog", "service-a", "vendor/idle", true))
	page = bare.models()
	wantAll(t, gridRowOf(t, page, "vendor/idle"), "waiting for the engine")
	wantNone(t, page, "has sent no scorecard yet", "No program has sent")
}

func TestAModelTurnedOffLeavesTheGridOnceTheEngineAgrees(t *testing.T) {
	s := newSwitchSite(t)
	s.lists(listed("service-a", offeredModel("vendor/model-a", "", "decide")))
	s.scores(tried("decide", "service-a", "vendor/model-a"))
	setSources(t, s.b.SwitchModel("sam", "prog", "service-a", "vendor/model-a", false))
	s.stamp("2026-12-29T10:00:00Z", "2026-12-29T09:00:00Z")
	page := s.models()
	wantAll(t, gridRowOf(t, page, "vendor/model-a"), "Turned off: waiting for the engine. Asked by sam, ")
	wantNone(t, page, "No model is on", "Tried before")

	// The engine's next scorecard agrees.
	old := tried("decide", "service-a", "vendor/model-a")
	old.InUse = false
	s.scores(old)
	s.stamp("2026-12-29T10:00:00Z", "2026-12-29T11:00:00Z")
	page = s.models()
	if inGrid(page, "vendor/model-a") {
		t.Errorf("still in the grid: %s", page)
	}
	wantAll(t, page, "Tried before, not used now (1)", `<strong title="vendor/model-a">`)
}

func TestAModelTriedBeforeAndNoLongerOfferedIsFolded(t *testing.T) {
	old := tried("decide", "s", "old-model")
	old.InUse = false
	older := tried("rescue", "s", "old-model")
	older.InUse = false
	page := modelsPage(t, old, older, tried("decide", "s", "current-model"))
	if inGrid(page, "old-model") {
		t.Errorf("a model no longer used has a row: %s", page)
	}
	// One entry a model, with each job's record.
	wantAll(t, page, `<details class="mg-tried">`, "<summary>Tried before, not used now (1)</summary>")
	_, fold, _ := strings.Cut(page, `<details class="mg-tried">`)
	wantOrder(t, fold, `<strong title="old-model">`, ">Decide<", ">Rescue<")
	wantNone(t, page, "No model is on")
}

func TestAModelOfAServiceThatCantBeAskedSaysSoOnItsRow(t *testing.T) {
	paused := sentSource("s", "closed", "Paused by a person.")
	paused.Paused = true
	refused := sentSource("s", "closed", "Not signed in.")
	refused.Refused = true
	for mark, src := range map[string]board.Source{
		`<span class="tag">Paused</span>`: paused,
		needsYou:                          refused,
		usedUp:                            sentSource("s", "open", "", used(90, 80, 1e12)),
	} {
		page := modelsPageWith(t, []board.Source{src}, tried("decide", "s", "m"))
		wantAll(t, gridRowOf(t, page, "m"), mark)
		// The source's own words are in the results, with the mark.
		if mark != usedUp {
			wantAll(t, page, `<span class="score-away">`+mark+` <span class="muted">`+src.Reason+`</span></span>`)
		}
	}
	// A model just turned on says so too, with no scorecard row to carry it.
	s := newSwitchSite(t)
	setSources(t, s.b.SetSources("prog", []board.Source{cutOff("service-a", "gone")}))
	s.lists(listed("service-a", offeredModel("vendor/idle", "")))
	s.scores(tried("decide", "service-a", "vendor/other"))
	setSources(t, s.b.SwitchModel("sam", "prog", "service-a", "vendor/idle", true))
	page := s.models()
	wantAll(t, gridRowOf(t, page, "vendor/idle"), notReachable)
	wantAll(t, page, `<span class="score-away">`+notReachable+` <span class="muted">gone</span></span>`)
}

func TestAPageWithNoModelOnSaysSoAndLinksToServices(t *testing.T) {
	old := tried("decide", "s", "old-model")
	old.InUse = false
	page := modelsPage(t, old)
	wantAll(t, page, `No model is on. <a href="/services?runner=prog">Turn one on under Services</a>.`,
		"Tried before, not used now (1)")
	wantNone(t, page, `<table class="mg">`)
}

// A runner whose services list models, none of them on, has no model on even
// when its scorecard holds no rows.
func TestARunnerWithModelsButNoneOnAndNoScorecardRowsSaysNoneIsOn(t *testing.T) {
	s := newSwitchSite(t)
	s.lists(listed("service-a", offeredModel("vendor/idle", "")))
	s.scores()
	page := s.models()
	wantAll(t, page, `No model is on. <a href="/services?runner=prog">Turn one on under Services</a>.`)
	wantNone(t, page, "sent no scorecard", "No program has sent", `<table class="mg">`)
}

// A service a person removed is on neither page (S-232), so its models are in
// neither the grid nor the fold of those tried before.
func TestARemovedServicesModelsAreOnTheModelsPageNoMore(t *testing.T) {
	s := newSwitchSite(t)
	old := tried("decide", "service-a", "old-model")
	old.InUse = false
	s.scores(tried("decide", "service-a", "model-a"), old, tried("decide", "service-b", "model-b"))

	// Paused only: it stays, and says so.
	setSources(t, s.b.PauseSource("sam", "prog", "service-a"))
	page := s.models()
	if !inGrid(page, "model-a") {
		t.Errorf("a paused service's model has no row: %s", page)
	}
	wantAll(t, page, "Tried before, not used now (1)")

	setSources(t, s.b.RemoveSource("sam", "prog", "service-a"))
	page = s.models()
	wantNone(t, page, "model-a", "old-model", "service=service-a", "Tried before")
	if !inGrid(page, "model-b") {
		t.Errorf("another service's model is gone too: %s", page)
	}

	// Added back and started, it returns with its rows.
	setSources(t, s.b.StartSource("sam", "prog", "service-a"))
	page = s.models()
	if !inGrid(page, "model-a") {
		t.Errorf("added back, its model has no row: %s", page)
	}
	wantAll(t, page, "Tried before, not used now (1)", `<strong title="old-model">`)
}

func TestWithTheOnlyServiceRemovedNoModelIsOn(t *testing.T) {
	const none = `No model is on. <a href="/services?runner=prog">Turn one on under Services</a>.`
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-a", "model-a"))
	setSources(t, s.b.RemoveSource("sam", "prog", "service-a"))
	page := s.models()
	wantAll(t, page, none)
	wantNone(t, page, `<table class="mg">`, "model-a")

	// With a list and no scorecard rows too.
	bare := newSwitchSite(t)
	bare.lists(listed("service-a", offeredModel("vendor/model-a", "", "decide")))
	setSources(t, bare.b.RemoveSource("sam", "prog", "service-a"))
	wantAll(t, bare.models(), none)
}
