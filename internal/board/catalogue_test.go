package board_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The catalogue is a program's whole list of the models each of its services
// offers (S-192). Everything here is invented.

// offered is one valid listed service; a test changes what it is about.
func offered() board.CatalogueService {
	return board.CatalogueService{
		Name: "service-a", State: "listed", CheckedAt: "2026-12-29T08:00:00.5Z",
		Models: []board.CatalogueModel{
			{ID: "vendor/model-a:free", FirstListed: "", Jobs: []string{"build"}},
			{ID: "vendor/model-b", FirstListed: "2026-12-28T08:00:00Z", Jobs: []string{}},
		},
	}
}

func TestValidateCatalogueAcceptsEveryShapeTheContractAllows(t *testing.T) {
	failed := offered()
	failed.Name, failed.State, failed.Reason = "service-b", "failed", strings.Repeat("r", 500)
	never := board.CatalogueService{Name: "service-c", State: "failed", Reason: "No answer.", CheckedAt: "2026-12-29T08:00:00Z"}
	typed := board.CatalogueService{Name: "service-d", State: "no_list"}
	long := offered()
	long.Name = strings.Repeat("s", 40)
	long.Models = []board.CatalogueModel{{ID: strings.Repeat("m", 200), Jobs: []string{strings.Repeat("j", 40)}}}
	empty := board.CatalogueService{Name: "service-e", State: "listed", CheckedAt: "2026-12-29T08:00:00Z"}
	if err := board.ValidateCatalogue([]board.CatalogueService{offered(), failed, never, typed, long, empty}); err != nil {
		t.Fatal(err)
	}
	if err := board.ValidateCatalogue(nil); err != nil {
		t.Fatal(err)
	}
}

func TestValidateCatalogueRefusesAndNamesTheField(t *testing.T) {
	cases := []struct {
		name, field string
		change      func(*board.CatalogueService)
	}{
		{"empty name", "name", func(s *board.CatalogueService) { s.Name = "" }},
		{"long name", "name", func(s *board.CatalogueService) { s.Name = strings.Repeat("s", 41) }},
		{"two-line name", "name", func(s *board.CatalogueService) { s.Name = "a\nb" }},
		{"unknown state", "state", func(s *board.CatalogueService) { s.State = "open" }},
		{"failed with no reason", "reason", func(s *board.CatalogueService) { s.State = "failed" }},
		{"listed with a reason", "reason", func(s *board.CatalogueService) { s.Reason = "why" }},
		{"long reason", "reason", func(s *board.CatalogueService) { s.State, s.Reason = "failed", strings.Repeat("r", 501) }},
		{"two-line reason", "reason", func(s *board.CatalogueService) { s.State, s.Reason = "failed", "a\nb" }},
		{"listed never asked", "checked_at", func(s *board.CatalogueService) { s.CheckedAt = "" }},
		{"failed never asked", "checked_at", func(s *board.CatalogueService) { s.State, s.Reason, s.CheckedAt = "failed", "why", "" }},
		{"checked_at not a time", "checked_at", func(s *board.CatalogueService) { s.State, s.CheckedAt = "no_list", "today" }},
		{"empty id", "id", func(s *board.CatalogueService) { s.Models[0].ID = "" }},
		{"long id", "id", func(s *board.CatalogueService) { s.Models[0].ID = strings.Repeat("m", 201) }},
		{"control character in id", "id", func(s *board.CatalogueService) { s.Models[0].ID = "m\x00" }},
		{"the same model twice", "repeated", func(s *board.CatalogueService) { s.Models[1].ID = s.Models[0].ID }},
		{"first_listed not a time", "first_listed", func(s *board.CatalogueService) { s.Models[0].FirstListed = "today" }},
		{"empty job", "jobs", func(s *board.CatalogueService) { s.Models[0].Jobs = []string{""} }},
		{"long job", "jobs", func(s *board.CatalogueService) { s.Models[0].Jobs = []string{strings.Repeat("j", 41)} }},
		{"the same job twice", "repeated", func(s *board.CatalogueService) { s.Models[0].Jobs = []string{"build", "build"} }},
		{"too many jobs", "jobs", func(s *board.CatalogueService) {
			for i := range 51 {
				s.Models[1].Jobs = append(s.Models[1].Jobs, fmt.Sprintf("job-%d", i))
			}
		}},
		{"too many models", "models", func(s *board.CatalogueService) {
			for i := range 999 {
				s.Models = append(s.Models, board.CatalogueModel{ID: fmt.Sprintf("m-%d", i)})
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := offered()
			c.change(&s)
			err := board.ValidateCatalogue([]board.CatalogueService{s})
			if err == nil || !strings.Contains(err.Error(), c.field) {
				t.Fatalf("err = %v, want a refusal naming %s", err, c.field)
			}
		})
	}
}

func TestValidateCatalogueRefusesTheSameServiceTwiceAndTooManyServices(t *testing.T) {
	err := board.ValidateCatalogue([]board.CatalogueService{offered(), offered()})
	if err == nil || !strings.Contains(err.Error(), "repeated") {
		t.Fatalf("err = %v, want a refusal of the repeated service", err)
	}
	var many []board.CatalogueService
	for i := range 101 {
		s := offered()
		s.Name = fmt.Sprintf("service-%d", i)
		many = append(many, s)
	}
	err = board.ValidateCatalogue(many)
	if err == nil || !strings.Contains(err.Error(), "services") {
		t.Fatalf("err = %v, want a refusal of too many services", err)
	}
}

func TestSetCatalogueReplacesTheWholeList(t *testing.T) {
	b := newWorkspace(t)
	if err := b.SetCatalogue("prog", []board.CatalogueService{offered()}); err != nil {
		t.Fatal(err)
	}
	list, err := b.ProgramCatalogues()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Actor != "prog" || list[0].SentAt == "" ||
		!reflect.DeepEqual(list[0].Services, []board.CatalogueService{offered()}) {
		t.Fatalf("stored %+v", list)
	}
	if err := b.SetCatalogue("prog", nil); err != nil {
		t.Fatal(err)
	}
	if list, err = b.ProgramCatalogues(); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Services == nil || len(list[0].Services) != 0 {
		t.Fatalf("after an empty list: %+v", list)
	}
}
