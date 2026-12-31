package board

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ModelRef names one service's model.
type ModelRef struct {
	Source string `json:"source"`
	Model  string `json:"model"`
}

// ModelChoice is what a person last chose for one model: on or off for every
// job, who chose it and when. It is kept apart from the program's lists, so
// resending them never changes it.
type ModelChoice struct {
	On     bool
	By, At string
}

// SwitchModel turns one of a program's models on or off. The model must be one
// the program reported, on its scorecard or in its lists, or one already
// chosen for. The rule and the write are one query: the last choice stands,
// and repeating it keeps the first who and when.
func (b *Board) SwitchModel(by, actor, source, model string, on bool) error {
	if err := validateStaffText("source", source, scoreNameMax); err != nil {
		return err
	}
	if err := validateStaffText("model", model, scoreModelMax); err != nil {
		return err
	}
	// Both reports are kept as JSON text, so each is searched for the text the
	// name would be written as: a field of an object, up to the comma that
	// follows it. A quote inside a value is always escaped, so none of these
	// can match inside one.
	fields := func(object any) string {
		text, _ := json.Marshal(object) // strings always encode
		return strings.TrimSuffix(string(text), "}") + ","
	}
	scored := strings.TrimPrefix(fields(ModelRef{source, model}), "{")
	service := fields(struct {
		Name string `json:"name"`
	}{source})
	listed := fields(struct {
		ID string `json:"id"`
	}{model})
	res, err := b.system.Query(`
		OPTIONAL MATCH (s:ProgramScorecard {actor: $actor})
		OPTIONAL MATCH (l:ProgramCatalogue {actor: $actor})
		OPTIONAL MATCH (k:ModelChoice {actor: $actor, source: $source, model: $model})
		WITH s, k, split(coalesce(l.services, ''), $service) AS parts
		WHERE k IS NOT NULL OR s.scores CONTAINS $scored
			OR (size(parts) > 1 AND split(parts[1], '{"name":')[0] CONTAINS $listed)
		MERGE (c:ModelChoice {actor: $actor, source: $source, model: $model})
		WITH c, c.on AS was
		SET c.on = $on,
			c.by = CASE WHEN was = $on THEN c.by ELSE $by END,
			c.at = CASE WHEN was = $on THEN c.at ELSE $at END
		RETURN was IS NULL OR was <> $on AS changed`,
		map[string]any{"actor": actor, "source": source, "model": model, "on": on, "by": by, "at": now(),
			"scored": scored, "service": service, "listed": listed}, nil)
	if err != nil {
		return fmt.Errorf("switch %s from %s of %s: %w", model, source, actor, err)
	}
	if !res.Next() {
		return refuse(Conflict, "%s has not reported %s from %s", actor, model, source)
	}
	if changed, _ := res.Record().Get("changed"); changed == true {
		b.announcePause(actor) // wakes the program's job stream
	}
	return nil
}

// ModelChoices is every choice made, by program and then model.
func (b *Board) ModelChoices() (map[string]map[ModelRef]ModelChoice, error) {
	res, err := b.system.ROQuery(`MATCH (c:ModelChoice)
		RETURN c.actor AS actor, c.source AS source, c.model AS model, c.on AS on, c.by AS by, c.at AS at`, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("list model choices: %w", err)
	}
	out := map[string]map[ModelRef]ModelChoice{}
	for res.Next() {
		r := res.Record()
		actor := str(r, "actor")
		if out[actor] == nil {
			out[actor] = map[ModelRef]ModelChoice{}
		}
		on, _ := r.Get("on")
		out[actor][ModelRef{str(r, "source"), str(r, "model")}] = ModelChoice{On: on == true, By: str(r, "by"), At: str(r, "at")}
	}
	return out, nil
}

// switchedModels is the models a person has turned off and on for the program,
// in order: the job stream compares lists byte for byte.
func (b *Board) switchedModels(actor string) (off, on []ModelRef, err error) {
	res, err := b.system.ROQuery(`MATCH (c:ModelChoice {actor: $actor})
		RETURN c.source AS source, c.model AS model, c.on AS on ORDER BY c.source, c.model`,
		map[string]any{"actor": actor}, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("list the switched models of %s: %w", actor, err)
	}
	off, on = []ModelRef{}, []ModelRef{}
	for res.Next() {
		r := res.Record()
		ref := ModelRef{str(r, "source"), str(r, "model")}
		if v, _ := r.Get("on"); v == true {
			on = append(on, ref)
		} else {
			off = append(off, ref)
		}
	}
	return off, on, nil
}
