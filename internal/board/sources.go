package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"slices"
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
	// Refused is whether the service turned the program away, so that a person
	// is needed. Only a closed source that can be reached may be.
	Refused bool `json:"refused,omitempty"`
	// Tried is the id of a person's request to try the source again, sent back
	// by a program that has checked it since. It settles that request.
	Tried string `json:"tried,omitempty"`
	// Paused is the program saying it gives the source no new work because a
	// person paused it.
	Paused bool `json:"paused,omitempty"`
	// Limits is the stop the program uses for each window a person may change,
	// sent even for a source it has not read. A program that cannot take limits
	// sends none.
	Limits []ReportedLimit `json:"limits,omitempty"`
}

// ReportedLimit is what a program says of one window's stop: the one in use,
// and, when it would not take a person's, that value and why.
type ReportedLimit struct {
	Window        string   `json:"window"`
	Stop          float64  `json:"stop"`
	RefusedStop   *float64 `json:"refused_stop,omitempty"`
	RefusedReason string   `json:"refused_reason,omitempty"`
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
	// Asked names the sources a person has asked the program to try again.
	Asked []string `json:"-"`
	// TakesAdds is whether the program said, with this list, that it can add
	// services.
	TakesAdds bool `json:"-"`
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
		if s.Refused && s.State != "closed" {
			return refuse(Invalid, "refused can only be true when state is closed")
		}
		if s.Refused && s.Unreachable {
			return refuse(Invalid, "refused cannot be true together with unreachable")
		}
		if s.Tried != "" {
			if err := validateStaffText("tried", s.Tried, staffTextMax); err != nil {
				return err
			}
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
		if err := validateLimits(s); err != nil {
			return err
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

// validateLimits checks the limits one source reports.
func validateLimits(s Source) error {
	seen := make(map[string]bool, len(s.Limits))
	for _, l := range s.Limits {
		if err := validateStaffText("window", l.Window, staffTextMax); err != nil {
			return err
		}
		if seen[l.Window] {
			return refuse(Invalid, "window %q is repeated in the limits of source %q", l.Window, s.Name)
		}
		seen[l.Window] = true
		if l.Stop < 0 || l.Stop > 100 {
			return refuse(Invalid, "stop of limit %q in source %q must be between 0 and 100", l.Window, s.Name)
		}
		if l.RefusedStop == nil {
			if l.RefusedReason != "" {
				return refuse(Invalid, "refused_reason of limit %q in source %q needs a refused_stop", l.Window, s.Name)
			}
			continue
		}
		if *l.RefusedStop < 0 || *l.RefusedStop > 100 {
			return refuse(Invalid, "refused_stop of limit %q in source %q must be between 0 and 100", l.Window, s.Name)
		}
		// The reason's rule is a source's reason's, and it must say something.
		if l.RefusedReason == "" || strings.ContainsAny(l.RefusedReason, "\r\n") || plainText(l.RefusedReason) != nil {
			return refuse(Invalid, "refused_reason of limit %q in source %q must be one line of plain text", l.Window, s.Name)
		}
	}
	return nil
}

// OnSources sets the function told about an actor's new list of source
// readings, once per accepted write, carrying the actor and the list as
// supplied. Set it before the board is shared; it is not safe to change
// while writes run. It must never call back into the board.
func (b *Board) OnSources(f func(actor string, sources []Source)) { b.onSources = f }

// OnRefusal sets the function told of a source that has become refused
// (s.Refused is true) or has stopped being, or has left the list while
// refused (s.Refused is false). Sending a refused source again tells nothing,
// unless it answers a person's request to try the source again.
// Set it before the board is shared, and never call back into the board.
func (b *Board) OnRefusal(f func(actor string, s Source)) { b.onRefusal = f }

// SetSources is SetProgramSources for a program that says nothing of adding
// services.
func (b *Board) SetSources(actor string, sources []Source) error {
	return b.SetProgramSources(actor, sources, nil)
}

// SetProgramSources replaces an actor's whole list of readings in one query. An
// empty list gets its own node too, so the program is still listed after the
// write. The time read is the board's clock at receipt, never what the
// request carried. A refused source's reason has the known secret shapes cut
// before it is kept. The same query answers the list it replaced, which is
// how a refusal is told apart from one already known, a restart included.
//
// A person's request to try a source again is settled here, in the same
// query: it stays only while the list has the source refused and does not
// send the request's id back as the source's Tried.
//
// Adds is the program's answers to requests to add a service; nil means it
// does not speak of them, so no request can be made to it. The same query
// keeps that and settles the waiting requests answered. A refusal's reason has
// the known secret shapes cut; an unknown or settled id is ignored.
func (b *Board) SetProgramSources(actor string, sources []Source, adds []AddAnswer) error {
	if err := checkAnswers(adds); err != nil {
		return err
	}
	ids, states, reasons := []string{}, []string{}, []string{}
	for _, a := range adds {
		ids, states = append(ids, a.ID), append(states, a.State)
		reasons = append(reasons, cutSecretShapes(a.Reason, b.telegramToken))
	}
	sources = slices.Clone(sources) // the caller's list is left as it is
	for i := range sources {
		if sources[i].Refused {
			sources[i].Reason = cutStreamSecrets(sources[i].Reason, b.telegramToken)
		}
	}
	text, err := encodeSources(sources)
	if err != nil {
		return fmt.Errorf("encode sources: %w", err)
	}
	refused, tried := []string{}, []string{}
	for _, s := range sources {
		if !s.Refused {
			continue
		}
		refused = append(refused, s.Name)
		if s.Tried != "" {
			tried = append(tried, tryEntry(s.Name, s.Tried))
		}
	}
	res, err := b.system.Query(`
		MERGE (p:ProgramSources {actor: $actor})
		WITH p, coalesce(p.sources, '[]') AS before, coalesce(p.tries, []) AS tries
		SET p.sources = $sources, p.read_at = $read_at, p.refused = $refused,
			p.tries = [t IN tries WHERE substring(t, $at) IN $refused AND NOT t IN $tried],
			p.takes_adds = $takes_adds
		WITH before, tries
		OPTIONAL MATCH (a:ServiceAdd {actor: $actor}) WHERE a.state = 'waiting' AND a.id IN $ids
		SET a.state = head([i IN range(0, size($ids) - 1) WHERE $ids[i] = a.id | $states[i]]),
			a.reason = head([i IN range(0, size($ids) - 1) WHERE $ids[i] = a.id | $reasons[i]])
		RETURN before, tries, count(a) AS answered`,
		map[string]any{"actor": actor, "sources": text, "read_at": now(), "refused": refused, "tried": tried, "at": tryAt,
			"takes_adds": adds != nil, "ids": ids, "states": states, "reasons": reasons}, nil)
	if err != nil {
		return fmt.Errorf("set sources for %s: %w", actor, err)
	}
	if res.Next() {
		answered, settled := map[string]bool{}, false
		for _, t := range strs(res.Record(), "tries") {
			switch {
			case slices.Contains(tried, t):
				answered[t[tryAt:]], settled = true, true
			case !slices.Contains(refused, t[tryAt:]):
				settled = true
			}
		}
		b.announceRefusals(actor, str(res.Record(), "before"), sources, answered)
		if settled || num(res.Record(), "answered") > 0 {
			b.announcePause(actor) // the program's job stream drops the request
		}
	}
	// The live trackers start and stop their timers from events only, so a
	// change to a source list announces the new one.
	b.announceSources(actor, sources)
	return nil
}

// announceRefusals tells of each source whose refusal differs between the
// replaced list, as kept, and the new one, and of each still refused after a
// person's request was answered. The list is already written, so a
// replaced one that cannot be read is logged, never a failed request.
func (b *Board) announceRefusals(actor, before string, sources []Source, answered map[string]bool) {
	if b.onRefusal == nil {
		return
	}
	var old []Source
	if err := json.Unmarshal([]byte(before), &old); err != nil {
		log.Printf("sources: reading %s's replaced list failed: %v", actor, err)
		return
	}
	was := map[string]Source{} // the sources refused until now
	for _, s := range old {
		if s.Refused {
			was[s.Name] = s
		}
	}
	for _, s := range sources {
		if _, ok := was[s.Name]; ok != s.Refused || answered[s.Name] {
			b.onRefusal(actor, s)
		}
		delete(was, s.Name)
	}
	for _, s := range was { // left out of the list
		s.Refused = false
		b.onRefusal(actor, s)
	}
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
	res, err := b.system.ROQuery(`MATCH (p:ProgramSources) RETURN p.actor AS actor, p.sources AS sources, p.read_at AS read_at, p.tries AS tries, p.takes_adds AS takes_adds`, nil, nil)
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
		var asked []string
		for _, t := range strs(r, "tries") {
			asked = append(asked, t[tryAt:])
		}
		out = append(out, ProgramSources{Actor: actor, Sources: sources, ReadAt: str(r, "read_at"), Asked: asked, TakesAdds: flag(r, "takes_adds")})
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
