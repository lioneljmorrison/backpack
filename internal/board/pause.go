package board

import (
	"encoding/json"
	"fmt"
)

// PauseProblem is one thing that keeps a program from working, and what a
// person does to fix it.
type PauseProblem struct {
	Text string `json:"text"`
	Fix  string `json:"fix"`
}

// ProgramPause is a program that says it cannot work: what is wrong, since
// when, whether a person has asked it to check again, and when it last
// checked because a person asked.
type ProgramPause struct {
	Actor     string         `json:"actor"`
	ID        string         `json:"id"`
	Problems  []PauseProblem `json:"problems"`
	Since     string         `json:"since"`
	TryAsked  bool           `json:"try_asked"`
	CheckedAt string         `json:"checked_at,omitempty"`
}

const (
	maxPauseProblems = 16
	pauseTextMax     = 500
)

// ValidatePause checks a whole report before it is written, naming the
// offending field in a refusal.
func ValidatePause(problems []PauseProblem) error {
	if len(problems) > maxPauseProblems {
		return refuse(Invalid, "problems has %d entries, at most %d are allowed", len(problems), maxPauseProblems)
	}
	for i, p := range problems {
		if err := validateStaffText(fmt.Sprintf("problems[%d].text", i), p.Text, pauseTextMax); err != nil {
			return err
		}
		if err := validateStaffText(fmt.Sprintf("problems[%d].fix", i), p.Fix, pauseTextMax); err != nil {
			return err
		}
	}
	return nil
}

// OnPause sets the function told of a program whose pause changed: it began,
// its problems changed, a person asked it to check again, it did, or it ended.
// The pause is read back with Pauses. Set it before the board is used.
func (b *Board) OnPause(f func(actor string)) { b.onPause = f }

func (b *Board) announcePause(actor string) {
	if b.onPause != nil {
		b.onPause(actor)
	}
}

// SetPause replaces what actor says keeps it from working; no problems means
// it carries on. The pause keeps its id and its start while it lasts, and any
// report settles a person's request to check again. An ended pause leaves its
// node with an empty id. The known secret shapes are cut first.
func (b *Board) SetPause(actor string, problems []PauseProblem) error {
	kept := make([]PauseProblem, len(problems))
	for i, p := range problems {
		kept[i] = PauseProblem{Text: cutSecretShapes(p.Text, b.telegramToken), Fix: cutSecretShapes(p.Fix, b.telegramToken)}
	}
	text, err := json.Marshal(kept)
	if err != nil {
		return fmt.Errorf("encode pause: %w", err)
	}
	res, err := b.system.Query(`
		MERGE (p:ProgramPause {actor: $actor})
		WITH p, coalesce(p.id, '') AS id, coalesce(p.problems, '[]') AS problems,
			coalesce(p.since, '') AS since, coalesce(p.try_at, '') AS asked, coalesce(p.checked_at, '') AS checked
		SET p.id = CASE WHEN NOT $paused THEN '' WHEN id = '' THEN $id ELSE id END,
			p.since = CASE WHEN NOT $paused THEN '' WHEN id = '' THEN $now ELSE since END,
			p.checked_at = CASE WHEN NOT $paused OR id = '' THEN '' WHEN asked <> '' THEN $now ELSE checked END,
			p.problems = $problems, p.try_at = ''
		RETURN problems <> $problems OR asked <> '' AS changed`,
		map[string]any{"actor": actor, "paused": len(kept) > 0, "id": newQuestionID(), "now": now(), "problems": string(text)}, nil)
	if err != nil {
		return fmt.Errorf("set pause of %s: %w", actor, err)
	}
	if res.Next() {
		if changed, _ := res.Record().Get("changed"); changed == true {
			b.announcePause(actor)
		}
	}
	return nil
}

// Pauses lists the programs that say they cannot work, by name.
func (b *Board) Pauses() ([]ProgramPause, error) {
	res, err := b.system.ROQuery(`
		MATCH (p:ProgramPause) WHERE p.id <> ''
		RETURN p.actor AS actor, p.id AS id, p.problems AS problems, p.since AS since,
			p.try_at AS asked, p.checked_at AS checked
		ORDER BY p.actor`, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("list pauses: %w", err)
	}
	out := []ProgramPause{}
	for res.Next() {
		r := res.Record()
		p := ProgramPause{Actor: str(r, "actor"), ID: str(r, "id"), Since: str(r, "since"),
			TryAsked: str(r, "asked") != "", CheckedAt: str(r, "checked")}
		if err := json.Unmarshal([]byte(str(r, "problems")), &p.Problems); err != nil {
			return nil, fmt.Errorf("decode pause of %s: %w", p.Actor, err)
		}
		out = append(out, p)
	}
	return out, nil
}

// TryAgain asks a paused program to check again now. id names the pause the
// person was looking at, so a press on an old page never reaches a newer one.
// The rule and the write are one query: of two presses, one is taken.
func (b *Board) TryAgain(actor, id string) error {
	res, err := b.system.Query(`
		MATCH (p:ProgramPause {actor: $actor})
		WITH p, p.id AS id, p.try_at AS asked
		SET p.try_at = CASE WHEN id <> '' AND id = $id AND asked = '' THEN $now ELSE asked END
		RETURN id, asked`,
		map[string]any{"actor": actor, "id": id, "now": now()}, nil)
	if err != nil {
		return fmt.Errorf("ask %s to try again: %w", actor, err)
	}
	current, asked := "", ""
	if res.Next() {
		current, asked = str(res.Record(), "id"), str(res.Record(), "asked")
	}
	switch {
	case current == "":
		return refuse(Conflict, "%s is not paused any more: it has carried on", actor)
	case current != id:
		return refuse(Conflict, "%s has paused again since: read what is wrong now", actor)
	case asked != "":
		return refuse(Conflict, "%s is already checking again", actor)
	}
	b.announcePause(actor)
	return nil
}

// tryAgainAsked says whether a person's request waits for the program.
func (b *Board) tryAgainAsked(actor string) (bool, error) {
	res, err := b.system.ROQuery(`MATCH (p:ProgramPause {actor: $actor}) WHERE p.id <> '' AND p.try_at <> '' RETURN p.id`,
		map[string]any{"actor": actor}, nil)
	if err != nil {
		return false, fmt.Errorf("look up pause of %s: %w", actor, err)
	}
	return res.Next(), nil
}
