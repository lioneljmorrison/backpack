package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// The Services page (S-144, S-206, S-248) shows a card for a source a program
// reports, chosen from a list of them: its
// health and reason, whether it is free, the agents that use it, and one bar
// per window — the share used, the stop and the pace marks — with its
// program and the time that program's readings were read. A reading whose window has
// already reset shows its age instead of a bar a capped pace would mislead.

// payrollSite serves the pages over an empty board, holding the connection
// too, so a test can set a program's read time directly.
func payrollSite(t *testing.T) (http.Handler, *board.Board, *falkordb.FalkorDB, string) {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	return New(known, b, nil, nil, nil, nil, nil, nil), b, db, prefix
}

// setSources fails the test on a board refusal.
func setSources(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// readAt sets a program's read time directly, as a fixture.
func readAt(t *testing.T, db *falkordb.FalkorDB, prefix, actor, at string) {
	t.Helper()
	if _, err := db.SelectGraph(prefix+"system").Query(
		"MATCH (p:ProgramSources {actor: $actor}) SET p.read_at = $at",
		map[string]any{"actor": actor, "at": at}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestTheServicesPageShowsACardPerSource(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{{
		Name: "Main account", State: "open", Reason: "In use", Free: true,
		Agents: []string{"a1", "a2"},
		Windows: []board.SourceWindow{{
			Name: "5-hour window", Share: 42.5, ResetAt: "2026-12-16T12:00:00Z",
			Length: "2h", Stop: 80,
		}},
	}}))

	wantPage(t, getAt(h, "/services", time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)),
		"Main account", "Last read", "In use", "free",
		"a1", "a2",
		"5-hour window",
		// The bar: the share used filled, the stop mark at its place.
		`width: 42.5%`, `left: 80.0%`,
		// A way back to the floor, as the desk has.
		`href="/">← The floor</a>`,
	)
}

func TestPaceIsTheShareOfTheWindowAlreadyGone(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{{
		Name: "S", State: "open",
		Windows: []board.SourceWindow{{
			Name: "W", Share: 10, ResetAt: "2026-12-16T12:00:00Z", Length: "2h", Stop: 90,
		}},
	}}))

	// The window runs 10:00–12:00; at 11:00 half of it is gone.
	page := getAt(h, "/services", time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)).Body.String()
	if !strings.Contains(page, `left: 50.0%`) {
		t.Errorf("the pace mark is not at half the window: %s", page)
	}
}

// Pace is capped to 0..100, and a window already reset at render time is
// stale: the reading is shown with its age instead.
func TestPaceIsCappedAndAStaleWindowIsFlagged(t *testing.T) {
	now := time.Date(2026, 12, 16, 13, 0, 0, 0, time.UTC)
	// The window ran 12:00–13:00: past its end, so the pace is capped.
	pace, hasPace, stale := windowPace(board.SourceWindow{ResetAt: "2026-12-16T13:00:00Z", Length: "1h"}, now)
	if !hasPace || !stale || pace != 100 {
		t.Errorf("past the end of a window: pace %v hasPace %v stale %v", pace, hasPace, stale)
	}
	// Before the window opens (it runs 15:00–20:00), the pace is 0, not negative.
	pace, hasPace, stale = windowPace(board.SourceWindow{ResetAt: "2026-12-16T20:00:00Z", Length: "5h"}, now)
	if !hasPace || stale || pace != 0 {
		t.Errorf("before the window opens: pace %v hasPace %v stale %v", pace, hasPace, stale)
	}
	// A window that cannot be read carries no pace mark.
	if _, hasPace, _ = windowPace(board.SourceWindow{ResetAt: "not a time", Length: "1h"}, now); hasPace {
		t.Error("an unreadable window carries a pace mark")
	}
}

func TestAStaleReadingIsShownWithItsAge(t *testing.T) {
	h, b, db, prefix := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{{
		Name: "Old window", State: "closed", Reason: "Stopped",
		Windows: []board.SourceWindow{{
			Name: "W", Share: 42.5, ResetAt: "2026-12-16T10:00:00Z", Length: "1h", Stop: 80,
		}},
	}}))
	readAt(t, db, prefix, "prog", "2026-12-16T09:00:00Z")

	// At 12:00 the window has reset and the reading is 3 hours old.
	page := getAt(h, "/services", time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)).Body.String()
	if !strings.Contains(page, "Read 3h ago") || !strings.Contains(page, "already reset") {
		t.Errorf("the stale reading does not show its age: %s", page)
	}
	// The capped bar is not shown to mislead.
	if strings.Contains(page, "pay-fill") {
		t.Errorf("a stale window still shows its bar: %s", page)
	}
}

func TestEachCardNamesItsProgramAndSaysWhenItWasRead(t *testing.T) {
	h, b, db, prefix := payrollSite(t)
	setSources(t, b.SetSources("beta", []board.Source{{Name: "Beta source", State: "open"}}))
	setSources(t, b.SetSources("alpha", []board.Source{{Name: "Alpha source", State: "open"}}))
	readAt(t, db, prefix, "alpha", "2026-12-16T09:30:00Z")

	at := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
	alpha := getAt(h, "/services?runner=alpha", at).Body.String()
	wantAll(t, alpha, "Alpha source", "2026-12-16 09:30")
	if got := picked(alpha); got != "alpha" {
		t.Errorf("alpha's page marks %q", got)
	}
	wantNone(t, alpha, "Beta source")
	beta := getAt(h, "/services?runner=beta", at).Body.String()
	wantAll(t, beta, "Beta source")
	if got := picked(beta); got != "beta" {
		t.Errorf("beta's page marks %q", got)
	}
	wantNone(t, beta, "Alpha source")
}

func TestTheServicesPageSaysSoWhenNothingIsReported(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	if page := getAt(h, "/services", time.Now()).Body.String(); !strings.Contains(page, "No program has reported") {
		t.Errorf("an empty services page does not say so: %s", page)
	}
	// A program that reported an empty list is kept on the board, but the
	// page has nothing to show it.
	setSources(t, b.SetSources("prog", []board.Source{}))
	if page := getAt(h, "/services", time.Now()).Body.String(); !strings.Contains(page, "No program has reported") {
		t.Errorf("a services page with only empty readings does not say so: %s", page)
	}
}

// The floor leads to the Services page, as the waiting count leads to the
// desk.
func TestTheFloorLeadsToTheServicesPage(t *testing.T) {
	h, _ := withDemo(t)
	page := get(h, "/", "bp_good").Body.String()
	wantAll(t, page, `href="/services">services</a>`)
	wantNone(t, page, "payroll", "attention")
}

func TestTheOldAddressGoesToTheNewOne(t *testing.T) {
	h, _, _, _ := payrollSite(t)
	w := get(h, "/payroll", "bp_good")
	if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "/services" {
		t.Errorf("status %d to %q", w.Code, w.Header().Get("Location"))
	}
}
