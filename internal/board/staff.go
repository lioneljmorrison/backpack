package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Agent is one member of a program's staff roster. Text is kept as supplied.
type Agent struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	Model       string `json:"model"`
	Colour      string `json:"colour"`
	AnswersChat bool   `json:"answers_chat"`
}

// ProgramStaff is a program's roster and the actor whose token owns it.
type ProgramStaff struct {
	Actor string  `json:"actor"`
	Staff []Agent `json:"staff"`
}

// maxStaffAgents is the most agents a single roster may hold.
const maxStaffAgents = 32

const (
	staffTextMax  = 40
	staffModelMax = 60
)

var staffColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// ValidateStaff checks a whole roster before it is written, naming the
// offending field in a refusal. A roster with a repeated id is refused as a
// whole, so no half-checked roster can reach the graph.
func ValidateStaff(staff []Agent) error {
	if len(staff) > maxStaffAgents {
		return refuse(Invalid, "staff has %d agents, at most %d are allowed", len(staff), maxStaffAgents)
	}
	seen := make(map[string]bool, len(staff))
	for _, a := range staff {
		if err := validateAgent(a); err != nil {
			return err
		}
		if seen[a.ID] {
			return refuse(Invalid, "id %q is repeated in staff", a.ID)
		}
		seen[a.ID] = true
	}
	return nil
}

func validateAgent(a Agent) error {
	for _, f := range []struct {
		name  string
		value string
		max   int
	}{
		{"id", a.ID, staffTextMax},
		{"name", a.Name, staffTextMax},
		{"role", a.Role, staffTextMax},
	} {
		if err := validateStaffText(f.name, f.value, f.max); err != nil {
			return err
		}
	}
	if utf8.RuneCountInString(a.Model) > staffModelMax {
		return refuse(Invalid, "model must be at most %d characters", staffModelMax)
	}
	if err := plainText(a.Model); err != nil {
		return refuse(Invalid, "model cannot contain control or invisible formatting characters")
	}
	if !staffColour.MatchString(a.Colour) {
		return refuse(Invalid, "colour must be a hash followed by six hexadecimal digits")
	}
	return nil
}

// validateStaffText applies the board's plain-text rule and the extra
// single-line and non-empty rules for a roster's identifying text.
func validateStaffText(field, value string, max int) error {
	if err := plainText(value); err != nil {
		return refuse(Invalid, "%s cannot contain control or invisible formatting characters", field)
	}
	if value == "" {
		return refuse(Invalid, "%s must not be empty", field)
	}
	if strings.ContainsAny(value, "\r\n") {
		return refuse(Invalid, "%s must be a single line", field)
	}
	if utf8.RuneCountInString(value) > max {
		return refuse(Invalid, "%s must be at most %d characters", field, max)
	}
	return nil
}

// SetStaff replaces an actor's whole roster in one query. An empty roster
// gets its own node too, so it is still listed after the write.
func (b *Board) SetStaff(actor string, staff []Agent) error {
	roster, err := encodeStaff(staff)
	if err != nil {
		return fmt.Errorf("encode staff: %w", err)
	}
	if _, err := b.system.Query(`
		MERGE (p:ProgramStaff {actor: $actor})
		SET p.roster = $roster`,
		map[string]any{"actor": actor, "roster": roster}, nil); err != nil {
		return fmt.Errorf("set staff for %s: %w", actor, err)
	}
	// The live feed's pages see every agent's state, so a change to a
	// roster announces the new one's agents, each with its heartbeat.
	b.announceStaff(actor, staff)
	return nil
}

// roster answers an actor's roster. A program that never submitted one has
// none.
func (b *Board) roster(actor string) ([]Agent, error) {
	res, err := b.system.ROQuery(`MATCH (p:ProgramStaff {actor: $actor}) RETURN p.roster AS roster`,
		map[string]any{"actor": actor}, nil)
	if err != nil {
		return nil, fmt.Errorf("look up staff for %s: %w", actor, err)
	}
	if !res.Next() {
		return nil, nil
	}
	var staff []Agent
	if err := json.Unmarshal([]byte(str(res.Record(), "roster")), &staff); err != nil {
		return nil, fmt.Errorf("decode staff for %s: %w", actor, err)
	}
	return staff, nil
}

// ProgramStaff lists every actor that submitted a roster, including those
// with an empty one. The order of programs and agents is unspecified.
func (b *Board) ProgramStaff() ([]ProgramStaff, error) {
	res, err := b.system.ROQuery(`MATCH (p:ProgramStaff) RETURN p.actor AS actor, p.roster AS roster`, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("list program staff: %w", err)
	}
	out := []ProgramStaff{}
	for res.Next() {
		r := res.Record()
		actor, roster := str(r, "actor"), str(r, "roster")
		var staff []Agent
		if err := json.Unmarshal([]byte(roster), &staff); err != nil {
			return nil, fmt.Errorf("decode staff for %s: %w", actor, err)
		}
		if staff == nil {
			staff = []Agent{}
		}
		out = append(out, ProgramStaff{Actor: actor, Staff: staff})
	}
	return out, nil
}

// encodeStaff writes the roster as plain JSON text. HTML is not escaped:
// text is stored exactly as supplied and pages escape it when displaying it.
func encodeStaff(staff []Agent) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(staff); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}
