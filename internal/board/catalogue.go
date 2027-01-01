package board

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// The most services a catalogue may list, models a service and jobs a model,
// and the most characters a failed service's reason may hold.
const (
	catalogueServicesMax = 100
	catalogueModelsMax   = 1000
	catalogueJobsMax     = 50
	catalogueReasonMax   = 500
)

// CatalogueModel is one model a service offers. FirstListed is empty for a
// model the program's first scan found; Jobs are those the program offers it
// for now.
type CatalogueModel struct {
	ID          string   `json:"id"`
	FirstListed string   `json:"first_listed"`
	Jobs        []string `json:"jobs"`
}

// CatalogueService is what a program last heard of one service's models. Name
// is the source name of the scorecard and the source readings. A failed one
// carries the models the program last had from it.
type CatalogueService struct {
	Name  string `json:"name"`
	State string `json:"state"`
	// Reason is why the service couldn't be asked.
	Reason string `json:"reason"`
	// CheckedAt is when the service was last asked, answered or not; only a
	// service with no list to give may never have been.
	CheckedAt string           `json:"checked_at"`
	Models    []CatalogueModel `json:"models"`
	// Refreshed is the id of the request to ask again that this entry answers.
	Refreshed string `json:"refreshed,omitempty"`
}

// ProgramCatalogue is a program's latest catalogue and the actor whose token
// owns it, with the time the board received it.
type ProgramCatalogue struct {
	Actor    string             `json:"actor"`
	Services []CatalogueService `json:"services"`
	SentAt   string             `json:"sent_at"`
	// Askable names the services a person may ask for again, and Asked those
	// with a request waiting.
	Askable []string `json:"-"`
	Asked   []string `json:"-"`
}

// ValidateCatalogue checks a whole catalogue before it is written, naming the
// offending field in a refusal.
func ValidateCatalogue(services []CatalogueService) error {
	if len(services) > catalogueServicesMax {
		return refuse(Invalid, "services must hold at most %d", catalogueServicesMax)
	}
	seen := make(map[string]bool, len(services))
	for _, s := range services {
		if err := validateCatalogueService(s); err != nil {
			return err
		}
		if seen[s.Name] {
			return refuse(Invalid, "name %q is repeated in services", s.Name)
		}
		seen[s.Name] = true
	}
	return nil
}

func validateCatalogueService(s CatalogueService) error {
	if err := validateStaffText("name", s.Name, staffTextMax); err != nil {
		return err
	}
	if s.Refreshed != "" {
		if err := validateStaffText("refreshed", s.Refreshed, staffTextMax); err != nil {
			return err
		}
	}
	switch s.State {
	case "listed":
		if s.Reason != "" {
			return refuse(Invalid, "reason must be empty for a listed service")
		}
	case "failed", "no_list":
		if s.State == "failed" || s.Reason != "" {
			if err := validateStaffText("reason", s.Reason, catalogueReasonMax); err != nil {
				return err
			}
		}
	default:
		return refuse(Invalid, "state must be listed, no_list or failed")
	}
	if s.CheckedAt != "" || s.State != "no_list" {
		if _, err := time.Parse(time.RFC3339, s.CheckedAt); err != nil {
			return refuse(Invalid, "checked_at must be an RFC 3339 time, empty only for no_list")
		}
	}
	if len(s.Models) > catalogueModelsMax {
		return refuse(Invalid, "models of service %q must hold at most %d", s.Name, catalogueModelsMax)
	}
	seen := make(map[string]bool, len(s.Models))
	for _, m := range s.Models {
		if err := validateCatalogueModel(m); err != nil {
			return err
		}
		if seen[m.ID] {
			return refuse(Invalid, "id %q is repeated in service %q", m.ID, s.Name)
		}
		seen[m.ID] = true
	}
	return nil
}

func validateCatalogueModel(m CatalogueModel) error {
	if err := validateStaffText("id", m.ID, scoreModelMax); err != nil {
		return err
	}
	if m.FirstListed != "" {
		if _, err := time.Parse(time.RFC3339, m.FirstListed); err != nil {
			return refuse(Invalid, "first_listed must be empty or an RFC 3339 time")
		}
	}
	if len(m.Jobs) > catalogueJobsMax {
		return refuse(Invalid, "jobs of model %q must hold at most %d", m.ID, catalogueJobsMax)
	}
	seen := make(map[string]bool, len(m.Jobs))
	for _, job := range m.Jobs {
		if err := validateStaffText("jobs", job, scoreNameMax); err != nil {
			return err
		}
		if seen[job] {
			return refuse(Invalid, "jobs %q is repeated for model %q", job, m.ID)
		}
		seen[job] = true
	}
	return nil
}

// SetCatalogue replaces an actor's whole catalogue in one query. The time sent
// is the board's clock at receipt.
//
// A person's request to ask a service again is settled here, in the same
// query: it stays until the service is sent with its id as Refreshed, or is
// left out of the list, where nothing could carry it. A list on its way when
// the button was pressed has no id and settles nothing.
func (b *Board) SetCatalogue(actor string, services []CatalogueService) error {
	if services == nil {
		services = []CatalogueService{}
	}
	text, err := json.Marshal(services)
	if err != nil {
		return fmt.Errorf("encode catalogue: %w", err)
	}
	names, askable, refreshed := []string{}, []string{}, []string{}
	for _, s := range services {
		names = append(names, s.Name)
		if s.State != "no_list" {
			askable = append(askable, s.Name)
		}
		if s.Refreshed != "" {
			refreshed = append(refreshed, tryEntry(s.Name, s.Refreshed))
		}
	}
	res, err := b.system.Query(`
		MERGE (p:ProgramCatalogue {actor: $actor})
		WITH p, coalesce(p.refreshes, []) AS before
		SET p.services = $services, p.sent_at = $sent_at, p.askable = $askable,
			p.refreshes = [t IN before WHERE substring(t, $at) IN $names AND NOT t IN $refreshed]
		RETURN before`,
		map[string]any{"actor": actor, "services": string(text), "sent_at": now(), "askable": askable,
			"names": names, "refreshed": refreshed, "at": tryAt}, nil)
	if err != nil {
		return fmt.Errorf("set catalogue for %s: %w", actor, err)
	}
	if res.Next() && slices.ContainsFunc(strs(res.Record(), "before"), func(t string) bool {
		return !slices.Contains(names, t[tryAt:]) || slices.Contains(refreshed, t)
	}) {
		b.announcePause(actor) // the program's job stream drops the request
	}
	return nil
}

// ProgramCatalogues lists every actor that sent a catalogue, including those
// with an empty one. The order of programs is unspecified.
func (b *Board) ProgramCatalogues() ([]ProgramCatalogue, error) {
	res, err := b.system.ROQuery(`MATCH (p:ProgramCatalogue)
		RETURN p.actor AS actor, p.services AS services, p.sent_at AS sent_at,
			p.askable AS askable, p.refreshes AS refreshes`, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("list program catalogues: %w", err)
	}
	out := []ProgramCatalogue{}
	for res.Next() {
		r := res.Record()
		p := ProgramCatalogue{Actor: str(r, "actor"), SentAt: str(r, "sent_at"), Askable: strs(r, "askable")}
		for _, t := range strs(r, "refreshes") {
			p.Asked = append(p.Asked, t[tryAt:])
		}
		if err := json.Unmarshal([]byte(str(r, "services")), &p.Services); err != nil {
			return nil, fmt.Errorf("decode catalogue for %s: %w", p.Actor, err)
		}
		out = append(out, p)
	}
	return out, nil
}
