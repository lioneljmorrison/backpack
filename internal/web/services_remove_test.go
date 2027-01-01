package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Remove and Add back on a service's card (S-232). Everything here is
// invented.

const (
	removeForm  = `action="/programs/remove-source"`
	removedList = `<details class="removed-services">`
)

// splitRemoved is the page cut in two: the services in use, and the Removed list.
func splitRemoved(h http.Handler) (inUse, removed string) {
	before, rest, _ := strings.Cut(servicesBody(h), removedList)
	removed, after, _ := strings.Cut(rest, "</details>")
	return before + after, removed
}

func TestRemovingMovesTheCardToTheRemovedListAndAddingBackReturnsIt(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	src := claude(false)
	src.Limits = []board.ReportedLimit{{Window: "weekly", Stop: 80}}
	src.Refused = true
	setSources(t, b.SetSources("prog", []board.Source{src}))
	inUse, removed := splitRemoved(h)
	wantAll(t, inUse, removeForm, "<article", `aria-label="Remove claude"`)
	if removed != "" {
		t.Fatalf("a Removed list with nothing removed: %s", removed)
	}

	if msg := pressChoice(t, h, "/programs/remove-source", "claude"); msg != "" {
		t.Fatalf("the press was not taken: %q", msg)
	}
	inUse, removed = splitRemoved(h)
	wantNone(t, inUse, "<article", "pay-legend", "No program has reported")
	wantAll(t, inUse, "No service is in use.")
	wantAll(t, removed, "<summary>Removed (1)</summary>", "claude", "prog", "Removed by tester on ",
		"Asked the engine to pause it: it will when it connects.",
		startForm, `aria-label="Add back and start claude"`, ">Add back and start</button>")
	wantNone(t, removed, "pay-limit", tryForm, removeForm, pauseForm)

	// The engine confirms, and no longer is asked.
	src.Paused = true
	setSources(t, b.SetSources("prog", []board.Source{src}))
	_, removed = splitRemoved(h)
	wantAll(t, removed, "Removed by tester on ")
	wantNone(t, removed, "Asked the engine")

	pressChoice(t, h, "/programs/start-source", "claude")
	inUse, removed = splitRemoved(h)
	wantAll(t, inUse, "<article", removeForm, "pay-limit", tryForm)
	if removed != "" {
		t.Fatalf("still in the Removed list: %s", removed)
	}
}

// An already paused card offers Remove too, and the engine leaving a removed
// service out takes its entry with it.
func TestAPausedCardCanBeRemovedAndAnUnlistedOneHasNoEntry(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{claude(true)}))
	pressChoice(t, h, "/programs/pause-source", "claude")
	wantAll(t, servicesBody(h), startForm, removeForm)
	pressChoice(t, h, "/programs/remove-source", "claude")
	_, removed := splitRemoved(h)
	wantAll(t, removed, "Add back and start")

	setSources(t, b.SetSources("prog", []board.Source{}))
	page := servicesBody(h)
	wantAll(t, page, "No program has reported")
	wantNone(t, page, removedList)
	setSources(t, b.SetSources("prog", []board.Source{claude(true)}))
	_, removed = splitRemoved(h)
	wantAll(t, removed, "claude")
}

// Removing the last service of a job or agent is warned about first, by the
// Pause warning.
func TestRemovingTheLastServiceWarnsAsPausingDoes(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{claude(false)}))
	setSources(t, b.SetScorecard("prog", []board.Score{tried("decide", "claude", "m")}))
	wantAll(t, servicesBody(h), "Removing it pauses it too.",
		"Pausing this leaves no unpaused service for the Decide job.")
	setSources(t, b.SetScorecard("prog", []board.Score{}))
	wantNone(t, servicesBody(h), "Removing it pauses it too.", "Pausing this leaves")
}

// A removed service has no card, so it is not counted as needing attention,
// even before the engine confirms.
func TestARemovedServiceIsNotCountedBeforeTheEngineConfirms(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{{Name: "claude", State: "closed", Refused: true}}))
	pressChoice(t, h, "/programs/remove-source", "claude")
	cards, err := (&site{board: b}).serviceCards(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 1 || cards[0].needsAttention() {
		t.Fatalf("cards %+v", cards)
	}
	wantNone(t, get(h, "/", "bp_good").Body.String(), "need attention", "needs attention")
}

func TestAnAgentsTokenCannotRemove(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{claude(false)}))
	r := httptest.NewRequest("POST", "http://example.com/programs/remove-source", strings.NewReader("program=prog&source=claude"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer bp_good")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/sign-in") {
		t.Fatalf("status %d to %q", w.Code, w.Header().Get("Location"))
	}
	if all, err := b.SourceChoices(); err != nil || len(all) != 0 {
		t.Fatalf("choices %+v, %v", all, err)
	}
}
