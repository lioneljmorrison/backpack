package board

import (
	"fmt"
	"strconv"
)

// LimitChoice is the stop a person last chose for one window of a program's
// service: how much of that allowance it may use, who chose it and when. It
// is kept apart from the program's own list, so resending the list never
// changes it.
type LimitChoice struct {
	Stop   int
	By, At string
}

// SourceLimit is one chosen stop as the program's job list carries it.
type SourceLimit struct {
	Source string `json:"source"`
	Window string `json:"window"`
	Stop   int    `json:"stop"`
}

// LimitSource keeps a person's stop for one window of a program's service.
// The rule and the write are one query: the last choice stands, and repeating
// it keeps the first who and when.
func (b *Board) LimitSource(by, actor, source, window, stop string) error {
	if err := validateStaffText("source", source, staffTextMax); err != nil {
		return err
	}
	if err := validateStaffText("window", window, staffTextMax); err != nil {
		return err
	}
	n, err := strconv.Atoi(stop)
	if err != nil || n < 1 || n > 100 {
		return refuse(Invalid, "the limit must be a whole number from 1 to 100")
	}
	// No choice is 0, which no limit can be, so a first save counts as a change.
	res, err := b.system.Query(`
		MATCH (p:ProgramSources {actor: $actor})
		MERGE (l:SourceLimit {actor: $actor, source: $source, window: $window})
		WITH l, coalesce(l.stop, 0) AS was
		SET l.stop = $stop,
			l.by = CASE WHEN was = $stop THEN l.by ELSE $by END,
			l.at = CASE WHEN was = $stop THEN l.at ELSE $at END
		RETURN was <> $stop AS changed`,
		map[string]any{"actor": actor, "source": source, "window": window, "stop": n, "by": by, "at": now()}, nil)
	if err != nil {
		return fmt.Errorf("limit %s of %s: %w", source, actor, err)
	}
	if !res.Next() {
		return refuse(Conflict, "%s has not reported its sources", actor)
	}
	if changed, _ := res.Record().Get("changed"); changed == true {
		b.announcePause(actor) // wakes the program's job stream
	}
	return nil
}

// LimitChoices is every stop chosen, by program, then source, then window.
func (b *Board) LimitChoices() (map[string]map[string]map[string]LimitChoice, error) {
	res, err := b.system.ROQuery(`MATCH (l:SourceLimit)
		RETURN l.actor AS actor, l.source AS source, l.window AS window, l.stop AS stop, l.by AS by, l.at AS at`, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("list source limits: %w", err)
	}
	out := map[string]map[string]map[string]LimitChoice{}
	for res.Next() {
		r := res.Record()
		actor, source := str(r, "actor"), str(r, "source")
		if out[actor] == nil {
			out[actor] = map[string]map[string]LimitChoice{}
		}
		if out[actor][source] == nil {
			out[actor][source] = map[string]LimitChoice{}
		}
		out[actor][source][str(r, "window")] = LimitChoice{Stop: num(r, "stop"), By: str(r, "by"), At: str(r, "at")}
	}
	return out, nil
}

// sourceLimits is every stop chosen for the program, by source and then
// window: the job stream compares lists byte for byte. None is an empty list,
// never nil, as its presence tells the program limits are understood here.
func (b *Board) sourceLimits(actor string) ([]SourceLimit, error) {
	res, err := b.system.ROQuery(`MATCH (l:SourceLimit {actor: $actor})
		RETURN l.source AS source, l.window AS window, l.stop AS stop ORDER BY l.source, l.window`,
		map[string]any{"actor": actor}, nil)
	if err != nil {
		return nil, fmt.Errorf("list the source limits of %s: %w", actor, err)
	}
	out := []SourceLimit{}
	for res.Next() {
		r := res.Record()
		out = append(out, SourceLimit{Source: str(r, "source"), Window: str(r, "window"), Stop: num(r, "stop")})
	}
	return out, nil
}
