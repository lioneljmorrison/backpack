package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Source is one of a program's sources in its latest readings: what the
// source is, how it stands, and the windows it is read against. Text is kept
// as supplied.
type Source struct {
	Name    string         `json:"name"`
	State   string         `json:"state"`
	Reason  string         `json:"reason"`
	Free    bool           `json:"free"`
	Agents  []string       `json:"agents"`
	Windows []SourceWindow `json:"windows"`
	// Unreachable is whether the program can't get to the source at all. Only
	// a closed source may be.
	Unreachable bool `json:"unreachable,omitempty"`
}

// SourceWindow is one reading window of a source: the share of the source it
// covers, when it resets, how long it runs and the stop it is read against.
type SourceWindow struct {
	Name    string  `json:"name"`
	Share   float64 `json:"share"`
	ResetAt string  `json:"reset_at"`
	Length  string  `json:"length"`
	Stop    float64 `json:"stop"`
}

// ProgramSources is a program's latest readings and the actor whose token
// owns them, with the time the board read the list.
type ProgramSources struct {
	Actor   string   `json:"actor"`
	Sources []Source `json:"sources"`
	ReadAt  string   `json:"read_at"`
}

// ValidateSources checks a whole list of readings before it is written,
// naming the offending field in a refusal. Every agent id named in the list
// must be on the sender's current staff roster: an absent or empty roster
// refuses any named agent, one rule, no special case. Membership is checked
// at receipt only; stored readings are never revalidated when the roster
// changes later.
func (b *Board) ValidateSources(actor string, sources []Source) error {
	roster, err := b.roster(actor)
	if err != nil {
		return err
	}
	staff := make(map[string]bool, len(roster))
	for _, a := range roster {
		staff[a.ID] = true
	}
	seen := make(map[string]bool, len(sources))
	for _, s := range sources {
		if err := validateStaffText("name", s.Name, staffTextMax); err != nil {
			return err
		}
		switch s.State {
		case "open", "closed", "standby":
		default:
			return refuse(Invalid, "state must be open, closed or standby")
		}
		if s.Unreachable && s.State != "closed" {
			return refuse(Invalid, "unreachable can only be true when state is closed")
		}
		if err := plainText(s.Reason); err != nil {
			return refuse(Invalid, "reason cannot contain control or invisible formatting characters")
		}
		if strings.ContainsAny(s.Reason, "\r\n") {
			return refuse(Invalid, "reason must be a single line")
		}
		if seen[s.Name] {
			return refuse(Invalid, "name %q is repeated in sources", s.Name)
		}
		seen[s.Name] = true
		agents := make(map[string]bool, len(s.Agents))
		for _, id := range s.Agents {
			if agents[id] {
				return refuse(Invalid, "agents %q is repeated in source %q", id, s.Name)
			}
			agents[id] = true
			if !staff[id] {
				return refuse(Invalid, "agents %q is not on the program's staff", id)
			}
		}
		windows := make(map[string]bool, len(s.Windows))
		for _, w := range s.Windows {
			if err := validateStaffText("name", w.Name, staffTextMax); err != nil {
				return err
			}
			if windows[w.Name] {
				return refuse(Invalid, "name %q is repeated in the windows of source %q", w.Name, s.Name)
			}
			windows[w.Name] = true
			if w.Share < 0 || w.Share > 100 {
				return refuse(Invalid, "share of window %q in source %q must be between 0 and 100", w.Name, s.Name)
			}
			if w.Stop < 0 || w.Stop > 100 {
				return refuse(Invalid, "stop of window %q in source %q must be between 0 and 100", w.Name, s.Name)
			}
			if _, err := time.Parse(time.RFC3339, w.ResetAt); err != nil {
				return refuse(Invalid, "reset_at of window %q in source %q must be an RFC 3339 time", w.Name, s.Name)
			}
			d, err := time.ParseDuration(w.Length)
			if err != nil || d <= 0 {
				return refuse(Invalid, "length of window %q in source %q must be a positive duration such as 5h", w.Name, s.Name)
			}
		}
	}
	return nil
}

// OnSources sets the function told about an actor's new list of source
// readings, once per accepted write, carrying the actor and the list as
// supplied. Set it before the board is shared; it is not safe to change
// while writes run. It must never call back into the board.
func (b *Board) OnSources(f func(actor string, sources []Source)) { b.onSources = f }

// SetSources replaces an actor's whole list of readings in one query. An
// empty list gets its own node too, so the program is still listed after the
// write. The time read is the board's clock at receipt, never what the
// request carried.
func (b *Board) SetSources(actor string, sources []Source) error {
	text, err := encodeSources(sources)
	if err != nil {
		return fmt.Errorf("encode sources: %w", err)
	}
	if _, err := b.system.Query(`
		MERGE (p:ProgramSources {actor: $actor})
		SET p.sources = $sources, p.read_at = $read_at`,
		map[string]any{"actor": actor, "sources": text, "read_at": now()}, nil); err != nil {
		return fmt.Errorf("set sources for %s: %w", actor, err)
	}
	// The live trackers start and stop their timers from events only, so a
	// change to a source list announces the new one.
	b.announceSources(actor, sources)
	return nil
}

// announceSources tells the watcher of a program's new source readings.
func (b *Board) announceSources(actor string, sources []Source) {
	if b.onSources == nil {
		return
	}
	b.onSources(actor, sources)
}

// ProgramSources lists every actor that submitted readings, including those
// with an empty list. The order of programs is unspecified.
func (b *Board) ProgramSources() ([]ProgramSources, error) {
	res, err := b.system.ROQuery(`MATCH (p:ProgramSources) RETURN p.actor AS actor, p.sources AS sources, p.read_at AS read_at`, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("list program sources: %w", err)
	}
	out := []ProgramSources{}
	for res.Next() {
		r := res.Record()
		actor, text := str(r, "actor"), str(r, "sources")
		var sources []Source
		if err := json.Unmarshal([]byte(text), &sources); err != nil {
			return nil, fmt.Errorf("decode sources for %s: %w", actor, err)
		}
		if sources == nil {
			sources = []Source{}
		}
		out = append(out, ProgramSources{Actor: actor, Sources: sources, ReadAt: str(r, "read_at")})
	}
	return out, nil
}

// encodeSources writes the list as plain JSON text. HTML is not escaped:
// text is stored exactly as supplied and pages escape it when displaying it.
func encodeSources(sources []Source) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(sources); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}
