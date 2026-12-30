package board

import "fmt"

// SourceChoice is what a person last chose for one of a program's services:
// paused or started, who chose it and when. It is kept apart from the
// program's own list, so resending the list never changes it. Removed is a
// paused service a person also took off the Services page's cards in use; the
// program is told only that it is paused.
type SourceChoice struct {
	Paused, Removed bool
	By, At          string
}

// PauseSource keeps a program's service from new work until it is started.
func (b *Board) PauseSource(by, actor, source string) error {
	return b.chooseSource(by, actor, source, true, false)
}

// RemoveSource pauses a program's service and marks it removed.
func (b *Board) RemoveSource(by, actor, source string) error {
	return b.chooseSource(by, actor, source, true, true)
}

// StartSource ends a pause, and adds back a removed service.
func (b *Board) StartSource(by, actor, source string) error {
	return b.chooseSource(by, actor, source, false, false)
}

// chooseSource keeps a person's choice. The rule and the write are one query:
// the last choice stands, and repeating it keeps the first who and when. A
// pause leaves a removed service removed: only starting it adds it back.
func (b *Board) chooseSource(by, actor, source string, paused, remove bool) error {
	if err := validateStaffText("source", source, staffTextMax); err != nil {
		return err
	}
	res, err := b.system.Query(`
		MATCH (p:ProgramSources {actor: $actor})
		MERGE (c:SourceChoice {actor: $actor, source: $source})
		WITH c, coalesce(c.paused, false) AS was, coalesce(c.removed, false) AS hid
		WITH c, was, hid, $paused AND (hid OR $remove) AS hides
		SET c.paused = $paused, c.removed = hides,
			c.by = CASE WHEN was = $paused AND hid = hides THEN c.by ELSE $by END,
			c.at = CASE WHEN was = $paused AND hid = hides THEN c.at ELSE $at END
		RETURN was <> $paused AS changed`,
		map[string]any{"actor": actor, "source": source, "paused": paused, "remove": remove, "by": by, "at": now()}, nil)
	if err != nil {
		return fmt.Errorf("pause or start %s of %s: %w", source, actor, err)
	}
	if !res.Next() {
		return refuse(Conflict, "%s has not reported its sources", actor)
	}
	if changed, _ := res.Record().Get("changed"); changed == true {
		b.announcePause(actor) // wakes the program's job stream
	}
	return nil
}

// SourceChoices is every choice made, by program and then source.
func (b *Board) SourceChoices() (map[string]map[string]SourceChoice, error) {
	res, err := b.system.ROQuery(`MATCH (c:SourceChoice)
		RETURN c.actor AS actor, c.source AS source, c.paused AS paused, c.removed AS removed, c.by AS by, c.at AS at`, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("list source choices: %w", err)
	}
	out := map[string]map[string]SourceChoice{}
	for res.Next() {
		r := res.Record()
		actor := str(r, "actor")
		if out[actor] == nil {
			out[actor] = map[string]SourceChoice{}
		}
		paused, _ := r.Get("paused")
		removed, _ := r.Get("removed")
		out[actor][str(r, "source")] = SourceChoice{Paused: paused == true, Removed: removed == true,
			By: str(r, "by"), At: str(r, "at")}
	}
	return out, nil
}

// pausedSources is the names a person has paused for the program, in order:
// the job stream compares lists byte for byte.
func (b *Board) pausedSources(actor string) ([]string, error) {
	res, err := b.system.ROQuery(`MATCH (c:SourceChoice {actor: $actor}) WHERE c.paused
		RETURN c.source AS source ORDER BY c.source`, map[string]any{"actor": actor}, nil)
	if err != nil {
		return nil, fmt.Errorf("list the paused sources of %s: %w", actor, err)
	}
	var out []string
	for res.Next() {
		out = append(out, str(res.Record(), "source"))
	}
	return out, nil
}
