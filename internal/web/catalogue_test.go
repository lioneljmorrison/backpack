package web

import (
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The models page shows each service's whole list of models, as a program
// sends it (S-192). Everything here is invented.

const checked = "2026-12-29T08:00:00Z"

func listed(name string, models ...board.CatalogueModel) board.CatalogueService {
	return board.CatalogueService{Name: name, State: "listed", CheckedAt: checked, Models: models}
}

func offeredModel(id, firstListed string, jobs ...string) board.CatalogueModel {
	return board.CatalogueModel{ID: id, FirstListed: firstListed, Jobs: jobs}
}

// offerPage sends prog's scorecard and list and answers the page.
func offerPage(t *testing.T, scores []board.Score, services ...board.CatalogueService) string {
	t.Helper()
	h, b, _, _ := payrollSite(t)
	if scores != nil {
		setSources(t, b.SetScorecard("prog", scores))
	}
	setSources(t, b.SetCatalogue("prog", services))
	w := getAt(h, "/models", modelsAt)
	wantPage(t, w)
	return w.Body.String()
}

// offerRowHTML is a model's painted row with its mark.
func offerRowHTML(id, class, mark string) string {
	return `<li class="offer-row"><span class="offer-id">` + id + `</span> <span class="` + class + `">` + mark + `</span></li>`
}

func inUseRow(id string) string   { return offerRowHTML(id, "tag good", "In use") }
func newRow(id string) string     { return offerRowHTML(id, "tag new", "New") }
func notUsedRow(id string) string { return offerRowHTML(id, "tag", "Not used") }

func TestAServicesWholeListIsShownWithItsMarksAndWhenItWasChecked(t *testing.T) {
	// A catalogue with an empty scorecard is still shown.
	page := offerPage(t, []board.Score{}, listed("service-a",
		offeredModel("vendor/idle-one", ""),
		offeredModel("vendor/model-a:free", "", "build"),
		offeredModel("vendor/fresh", "2026-12-28T08:00:00Z"),
	))
	wantAll(t, page,
		"Models on offer", "prog", ">service-a</h3>",
		`Last checked <time datetime="2026-12-29T08:00:00Z">2026-12-29 08:00</time> · 4h ago`,
		inUseRow("vendor/model-a:free"), newRow("vendor/fresh"),
		`<summary class="muted">Not used (1)</summary>`, notUsedRow("vendor/idle-one"),
	)
	// Only the unused are folded away.
	wantOrder(t, page, inUseRow("vendor/model-a:free"), "<details>", notUsedRow("vendor/idle-one"))
	wantOrder(t, page, newRow("vendor/fresh"), "<details>")
	wantNone(t, page, "No program has sent", "score-sent", "Couldn't be asked", "typed in by hand")
}

func TestAModelIsInUseWhenTheSameProgramsScorecardSaysSoForItsServiceAndName(t *testing.T) {
	used := tried("decide", "service-a", "vendor/used")
	before := tried("decide", "service-a", "vendor/before")
	before.InUse = false
	elsewhere := tried("decide", "service-b", "vendor/elsewhere")
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetScorecard("prog", []board.Score{used, before, elsewhere}))
	setSources(t, b.SetScorecard("other", []board.Score{tried("decide", "service-a", "vendor/theirs")}))
	setSources(t, b.SetCatalogue("prog", []board.CatalogueService{listed("service-a",
		offeredModel("vendor/used", ""), offeredModel("vendor/before", ""),
		offeredModel("vendor/elsewhere", ""), offeredModel("vendor/theirs", ""),
		offeredModel("vendor/used:free", ""),
	)}))
	w := getAt(h, "/models", modelsAt)
	wantPage(t, w)
	wantAll(t, w.Body.String(), inUseRow("vendor/used"),
		notUsedRow("vendor/before"), notUsedRow("vendor/elsewhere"),
		notUsedRow("vendor/theirs"), notUsedRow("vendor/used:free"))
}

func TestAModelIsNewForSevenDaysFromWhenItWasFirstListed(t *testing.T) {
	typed := board.CatalogueService{Name: "service-b", State: "no_list",
		Models: []board.CatalogueModel{offeredModel("never-checked", "2026-12-29T08:00:00Z")}}
	page := offerPage(t, nil, listed("service-a",
		offeredModel("first-scan", ""),
		offeredModel("seven-days", "2026-12-22T08:00:00Z"),
		offeredModel("seven-days-and-a-second", "2026-12-22T07:59:59Z"),
		// The same moment as seven days before, written in another zone.
		offeredModel("seven-days-abroad", "2026-12-22T10:00:00+02:00"),
		offeredModel("in-use-and-recent", "2026-12-28T08:00:00Z", "build"),
	), typed)
	wantAll(t, page,
		newRow("seven-days"), newRow("seven-days-abroad"), inUseRow("in-use-and-recent"),
		notUsedRow("first-scan"), notUsedRow("seven-days-and-a-second"), notUsedRow("never-checked"),
	)
}

func TestAServiceThatCouldNotBeAskedSaysWhyAndKeepsItsLastList(t *testing.T) {
	failed := listed("service-a", offeredModel("vendor/model-a", "", "build"))
	failed.State, failed.Reason = "failed", "<b>It did not answer.</b>"
	page := offerPage(t, nil, failed)
	wantAll(t, page,
		`<span class="tag warn">Couldn't be asked</span>`, "&lt;b&gt;It did not answer.",
		"This is the list from when it last answered.",
		`Last asked <time datetime="2026-12-29T08:00:00Z">`,
		inUseRow("vendor/model-a"),
	)
	wantNone(t, page, "<b>It did", "Last checked")
}

func TestAServiceWithNothingToShowSaysWhy(t *testing.T) {
	typed := board.CatalogueService{Name: "typed-service", State: "no_list"}
	empty := listed("empty-service")
	never := listed("never-service")
	never.State, never.Reason = "failed", "No answer."
	page := offerPage(t, nil, typed, empty, never)
	wantAll(t, page,
		"It has no list to give: its models are typed in by hand.",
		"It lists no models.",
		"There is no list from it yet.",
	)
	wantNone(t, page, "offer-row", "<details", "This is the list from")
	// A service never asked says no time.
	typedSection := page[strings.Index(page, ">typed-service<"):strings.Index(page, ">empty-service<")]
	wantNone(t, typedSection, "<time", "Last ")
}

func TestThePageIsUnchangedWhenNoProgramSendsAList(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	for _, scores := range [][]board.Score{{}, {tried("decide", "service-a", "model-a")}} {
		setSources(t, b.SetScorecard("prog", scores))
		without := getAt(h, "/models", modelsAt)
		wantPage(t, without)
		setSources(t, b.SetCatalogue("quiet", nil))
		with := getAt(h, "/models", modelsAt)
		wantPage(t, with)
		if with.Body.String() != without.Body.String() {
			t.Errorf("an empty list changed the page: %s", with.Body)
		}
		wantNone(t, with.Body.String(), "Models on offer")
	}
}

// The times are the program's own, whose clock may run a little ahead.
func TestATimeAheadOfTheBoardsClockIsShownAsNow(t *testing.T) {
	ahead := listed("service-a", offeredModel("vendor/just-listed", "2026-12-29T12:00:09Z"))
	ahead.CheckedAt = "2026-12-29T12:00:05Z"
	page := offerPage(t, nil, ahead)
	// First listed after the last check is as new as can be.
	wantAll(t, page, "2026-12-29 12:00</time> · 0s ago", newRow("vendor/just-listed"))
}
