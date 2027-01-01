package board_test

import (
	"slices"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A person asks a program to ask a service for its models again (S-198).
// Everything here is invented.

func refreshes(t *testing.T, b *board.Board, actor string) []board.SourceTry {
	t.Helper()
	b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}) // refused the second time
	l, err := b.Jobs("demo", actor)
	if err != nil {
		t.Fatal(err)
	}
	return l.RefreshModels
}

func oneRefresh(t *testing.T, b *board.Board) board.SourceTry {
	t.Helper()
	got := refreshes(t, b, "prog")
	if len(got) != 1 {
		t.Fatalf("requests %+v, want one", got)
	}
	return got[0]
}

func sendModels(t *testing.T, b *board.Board, services ...board.CatalogueService) {
	t.Helper()
	if err := b.SetCatalogue("prog", services); err != nil {
		t.Fatal(err)
	}
}

func modelService(name, state, refreshed string) board.CatalogueService {
	s := board.CatalogueService{Name: name, State: state, CheckedAt: "2026-12-29T08:00:00Z", Refreshed: refreshed}
	if state == "failed" {
		s.Reason = "It did not answer."
	}
	return s
}

func refreshFor(t *testing.T, b *board.Board, source string) {
	t.Helper()
	if err := b.RefreshModels("prog", source); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshPressedTwiceIsOneRequestAndRequestsKeepTheirOrder(t *testing.T) {
	b := newBoard(t)
	sendModels(t, b, modelService("service-b", "listed", ""), modelService("service-a", "failed", ""))
	if got := refreshes(t, b, "prog"); got == nil || len(got) != 0 {
		t.Fatalf("before a press: %#v, want an empty list", got)
	}
	refreshFor(t, b, "service-b")
	first := oneRefresh(t, b)
	if first.Source != "service-b" || first.ID == "" {
		t.Fatalf("request %+v", first)
	}
	wantNotTaken(t, b.RefreshModels("prog", "service-b"), "already asked")
	if again := oneRefresh(t, b); again != first {
		t.Fatalf("request %+v, was %+v", again, first)
	}
	refreshFor(t, b, "service-a") // one that couldn't be asked can be asked again
	got := refreshes(t, b, "prog")
	if len(got) != 2 || got[0] != first || got[1].Source != "service-a" || got[1].ID == first.ID {
		t.Fatalf("requests %+v", got)
	}
	if others := refreshes(t, b, "other"); len(others) != 0 {
		t.Fatalf("another program is handed %+v", others)
	}
}

func TestThereIsNothingToRefreshWithoutAListToGive(t *testing.T) {
	b := newBoard(t)
	wantNotTaken(t, b.RefreshModels("prog", "service-a"), "no list") // a program never heard from
	sendModels(t, b, modelService("service-a", "listed", ""), modelService("typed", "no_list", ""))
	wantNotTaken(t, b.RefreshModels("prog", "typed"), "no list")
	wantNotTaken(t, b.RefreshModels("prog", "nobody"), "no list")
	wantNotTaken(t, b.RefreshModels("prog", ""), "no list")
	wantNotTaken(t, b.RefreshModels("other", "service-a"), "no list")
	if got := refreshes(t, b, "prog"); len(got) != 0 {
		t.Fatalf("requests %+v", got)
	}
}

// An older list on its way has no id, or another request's.
func TestOnlyTheAnswerCarryingTheIDSettlesARefresh(t *testing.T) {
	b := newBoard(t)
	sendModels(t, b, modelService("service-a", "listed", ""), modelService("service-b", "listed", ""))
	refreshFor(t, b, "service-a")
	asked := oneRefresh(t, b)
	for name, services := range map[string][]board.CatalogueService{
		"listed without it":  {modelService("service-a", "listed", "")},
		"failed without it":  {modelService("service-a", "failed", "")},
		"no_list without it": {modelService("service-a", "no_list", "")},
		"an older id":        {modelService("service-a", "listed", "0000000000000000")},
		"on another service": {modelService("service-a", "listed", ""), modelService("service-b", "listed", asked.ID)},
	} {
		sendModels(t, b, services...)
		if got := oneRefresh(t, b); got != asked {
			t.Fatalf("%s: the request became %+v", name, got)
		}
	}
}

func TestAnAnswerWithTheIDSettlesARefreshInEveryState(t *testing.T) {
	for _, state := range []string{"listed", "failed", "no_list"} {
		t.Run(state, func(t *testing.T) {
			b := newBoard(t)
			sendModels(t, b, modelService("service-a", "listed", ""))
			refreshFor(t, b, "service-a")
			asked := oneRefresh(t, b)
			sendModels(t, b, modelService("service-a", state, asked.ID))
			if left := refreshes(t, b, "prog"); len(left) != 0 {
				t.Fatalf("still waiting: %+v", left)
			}
		})
	}
}

// A service that is gone has no entry to carry the id.
func TestARefreshIsDroppedWithAServiceLeftOutOfTheList(t *testing.T) {
	b := newBoard(t)
	sendModels(t, b, modelService("service-a", "listed", ""), modelService("service-b", "listed", ""))
	refreshFor(t, b, "service-a")
	refreshFor(t, b, "service-b")
	sendModels(t, b, modelService("service-b", "listed", ""))
	if got := oneRefresh(t, b); got.Source != "service-b" {
		t.Fatalf("request %+v", got)
	}
}

func TestACatalogueSaysWhatCanBeAskedAndWhatIs(t *testing.T) {
	b := newBoard(t)
	sendModels(t, b, modelService("service-a", "listed", ""), modelService("service-b", "failed", ""),
		modelService("typed", "no_list", ""))
	refreshFor(t, b, "service-b")
	got, err := b.ProgramCatalogues()
	if err != nil || len(got) != 1 {
		t.Fatalf("catalogues %+v, %v", got, err)
	}
	if !slices.Equal(got[0].Askable, []string{"service-a", "service-b"}) || !slices.Equal(got[0].Asked, []string{"service-b"}) {
		t.Fatalf("askable %v, asked %v", got[0].Askable, got[0].Asked)
	}
}

// The program keeps sending the id it answered on every later list of that
// service, so a newer request must not be taken for answered by it.
func TestAnAnsweredIDSentAgainDoesNotSettleANewerRequest(t *testing.T) {
	b := newBoard(t)
	sendModels(t, b, modelService("service-a", "listed", ""))
	refreshFor(t, b, "service-a")
	old := oneRefresh(t, b)
	sendModels(t, b, modelService("service-a", "listed", old.ID))
	refreshFor(t, b, "service-a")
	newer := oneRefresh(t, b)
	if newer.ID == old.ID {
		t.Fatal("the id was reused")
	}
	sendModels(t, b, modelService("service-a", "listed", old.ID)) // the weekly one
	if got := oneRefresh(t, b); got != newer {
		t.Fatalf("the request became %+v, want %+v", got, newer)
	}
	// A service with no list to give answers with no time or reason.
	none := board.CatalogueService{Name: "service-a", State: "no_list", Refreshed: newer.ID}
	if err := board.ValidateCatalogue([]board.CatalogueService{none}); err != nil {
		t.Fatal(err)
	}
	sendModels(t, b, none)
	if left := refreshes(t, b, "prog"); len(left) != 0 {
		t.Fatalf("still waiting: %+v", left)
	}
}

// A switch is checked against the kept list's text, which the id is part of.
func TestModelsCanStillBeSwitchedWhenAServiceKeepsItsID(t *testing.T) {
	b := newBoard(t)
	first := modelService("service-a", "listed", "0000000000000000")
	first.Models = []board.CatalogueModel{{ID: "model-a"}}
	second := modelService("service-b", "listed", "")
	second.Models = []board.CatalogueModel{{ID: "model-b"}}
	sendModels(t, b, first, second)
	for source, model := range map[string]string{"service-a": "model-a", "service-b": "model-b"} {
		if err := b.SwitchModel("ann", "prog", source, model, true); err != nil {
			t.Fatalf("%s of %s: %v", model, source, err)
		}
	}
	wantNotTaken(t, b.SwitchModel("ann", "prog", "service-a", "model-b", true), "has not reported")
}
