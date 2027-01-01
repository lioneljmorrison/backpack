package web

import (
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A service's card shows its whole list of models, as a program sends it
// (S-192, S-245). Everything here is invented.

const checked = "2026-12-29T08:00:00Z"

func listed(name string, models ...board.CatalogueModel) board.CatalogueService {
	return board.CatalogueService{Name: name, State: "listed", CheckedAt: checked, Models: models}
}

func offeredModel(id, firstListed string, jobs ...string) board.CatalogueModel {
	return board.CatalogueModel{ID: id, FirstListed: firstListed, Jobs: jobs}
}

// offerPage sends prog's sources, scorecard and list, and answers the Services
// page.
func offerPage(t *testing.T, scores []board.Score, services ...board.CatalogueService) string {
	t.Helper()
	h, b, _, _ := payrollSite(t)
	sources := make([]board.Source, 0, len(services))
	for _, s := range services {
		sources = append(sources, board.Source{Name: s.Name, State: "open"})
	}
	setSources(t, b.SetSources("prog", sources))
	if scores != nil {
		setSources(t, b.SetScorecard("prog", scores))
	}
	setSources(t, b.SetCatalogue("prog", services))
	w := getAt(h, "/services", modelsAt)
	wantPage(t, w)
	return w.Body.String()
}

// row is a model's painted row up to its switch: its name, and New where it is.
func row(id string) string {
	return `<li class="offer-row"><span class="offer-id">` + id + `</span><form`
}
func newRow(id string) string {
	return `<li class="offer-row"><span class="offer-id">` + id + `</span> <span class="tag new">New</span><form`
}

func TestAServicesWholeListIsShownWithWhenItWasChecked(t *testing.T) {
	// A catalogue with an empty scorecard is still shown.
	page := offerPage(t, []board.Score{}, listed("service-a",
		offeredModel("vendor/idle-one", ""),
		offeredModel("vendor/model-a:free", "", "build"),
		offeredModel("vendor/fresh", "2026-12-28T08:00:00Z"),
	))
	wantAll(t, page, "1 of 3 on", "· checked 4h ago",
		row("vendor/model-a:free"), row("vendor/idle-one"), newRow("vendor/fresh"))
	// The one that is on comes first; the switch alone says on or off.
	wantOrder(t, page, row("vendor/model-a:free"), row("vendor/idle-one"), newRow("vendor/fresh"))
	wantNone(t, page, "In use</span>", "Not used", "<details class=\"more-models\"", "Couldn't be asked", "typed in by hand")
}

func TestAModelIsOnWhenTheSameProgramsScorecardSaysSoForItsServiceAndName(t *testing.T) {
	used := tried("decide", "service-a", "vendor/used")
	before := tried("decide", "service-a", "vendor/before")
	before.InUse = false
	elsewhere := tried("decide", "service-b", "vendor/elsewhere")
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{{Name: "service-a", State: "open"}}))
	setSources(t, b.SetScorecard("prog", []board.Score{used, before, elsewhere}))
	setSources(t, b.SetScorecard("other", []board.Score{tried("decide", "service-a", "vendor/theirs")}))
	setSources(t, b.SetCatalogue("prog", []board.CatalogueService{listed("service-a",
		offeredModel("vendor/used", ""), offeredModel("vendor/before", ""),
		offeredModel("vendor/elsewhere", ""), offeredModel("vendor/theirs", ""),
		offeredModel("vendor/used:free", ""),
	)}))
	w := getAt(h, "/services?runner=prog", modelsAt)
	wantPage(t, w)
	page := w.Body.String()
	wantAll(t, page, "1 of 5 on")
	wantSwitch(t, rowOf(t, page, "service-a", "vendor/used"), true, "On")
	for _, id := range []string{"vendor/before", "vendor/elsewhere", "vendor/theirs", "vendor/used:free"} {
		wantSwitch(t, rowOf(t, page, "service-a", id), false, "Off")
	}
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
		newRow("seven-days"), newRow("seven-days-abroad"),
		row("in-use-and-recent"), // on: it needs no mark
		row("first-scan"), row("seven-days-and-a-second"), row("never-checked"),
	)
}

func TestAServiceThatCouldNotBeAskedSaysWhyAndKeepsItsLastList(t *testing.T) {
	failed := listed("service-a", offeredModel("vendor/model-a", "", "build"))
	failed.State, failed.Reason = "failed", "<b>It did not answer.</b>"
	page := offerPage(t, nil, failed)
	wantAll(t, page,
		`<span class="tag warn">Couldn't be asked</span>`, "&lt;b&gt;It did not answer.",
		"Showing the last list.", "· asked 4h ago", row("vendor/model-a"),
	)
	wantNone(t, page, "<b>It did", "checked ")
}

func TestAServiceWithNothingToShowSaysWhy(t *testing.T) {
	typed := board.CatalogueService{Name: "typed-service", State: "no_list"}
	empty := listed("empty-service")
	never := listed("never-service")
	never.State, never.Reason = "failed", "No answer."
	page := offerPage(t, nil, typed, empty, never)
	wantAll(t, page,
		"Typed in by hand: this service gives no list.",
		"It lists no models.",
		"There is no list from it yet.",
	)
	wantNone(t, page, "offer-row", "more-models", "Showing the last list", " on <", "0 of 0")
	// A service never asked says no time.
	for _, card := range strings.Split(page, "<article")[1:] {
		if strings.Contains(card, "<strong>typed-service</strong>") {
			wantNone(t, card, "checked ", "asked ")
		}
	}
}

// The times are the program's own, whose clock may run a little ahead.
func TestATimeAheadOfTheBoardsClockIsShownAsNow(t *testing.T) {
	ahead := listed("service-a", offeredModel("vendor/just-listed", "2026-12-29T12:00:09Z"))
	ahead.CheckedAt = "2026-12-29T12:00:05Z"
	page := offerPage(t, nil, ahead)
	// First listed after the last check is as new as can be.
	wantAll(t, page, "· checked 0s ago", newRow("vendor/just-listed"))
}

// The time of the check is in the page, not in a tooltip: a phone has no
// pointer to hover with, and times.js puts it on the reader's clock.
func TestWhenTheListWasCheckedIsATimeOnTheReadersClock(t *testing.T) {
	failed := listed("service-b", offeredModel("vendor/model-b", ""))
	failed.State = "failed"
	page := offerPage(t, nil, listed("service-a", offeredModel("vendor/model-a", "")), failed)
	at := `<time datetime="` + checked + `">2026-12-29 08:00</time>`
	wantAll(t, page, "· checked 4h ago, "+at, "· asked 4h ago, "+at)
	wantNone(t, page, `title="`+checked)
}
