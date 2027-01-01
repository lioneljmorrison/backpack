package board

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ModelJobRef names one model of one service at one job.
type ModelJobRef struct {
	Job    string `json:"job"`
	Source string `json:"source"`
	Model  string `json:"model"`
}

// SwitchModelJob says whether one of a program's models may do one job. The
// program's scorecard must have a row for it, unless it is already chosen for.
// The rule and the write are one query: the last choice stands, and repeating
// it keeps the first who and when. The record of a job allowed again is kept,
// so the page can say who asked and that the program has not agreed yet.
func (b *Board) SwitchModelJob(by, actor, job, source, model string, allowed bool) error {
	for _, f := range []struct {
		name, value string
		max         int
	}{{"job", job, scoreNameMax}, {"source", source, scoreNameMax}, {"model", model, scoreModelMax}} {
		if err := validateStaffText(f.name, f.value, f.max); err != nil {
			return err
		}
	}
	// A scorecard row is kept as JSON text that starts with these three, and a
	// quote inside a value is always escaped (see SwitchModel).
	text, _ := json.Marshal(ModelJobRef{job, source, model}) // strings always encode
	res, err := b.system.Query(`
		OPTIONAL MATCH (s:ProgramScorecard {actor: $actor})
		OPTIONAL MATCH (k:ModelJobOff {actor: $actor, job: $job, source: $source, model: $model})
		WITH s, k
		WHERE k IS NOT NULL OR s.scores CONTAINS $row
		MERGE (c:ModelJobOff {actor: $actor, job: $job, source: $source, model: $model})
		WITH c, c.off AS was
		SET c.off = $off,
			c.by = CASE WHEN was = $off THEN c.by ELSE $by END,
			c.at = CASE WHEN was = $off THEN c.at ELSE $at END
		RETURN was IS NULL OR was <> $off AS changed`,
		map[string]any{"actor": actor, "job": job, "source": source, "model": model, "off": !allowed,
			"by": by, "at": now(), "row": strings.TrimSuffix(string(text), "}") + ","}, nil)
	if err != nil {
		return fmt.Errorf("switch %s from %s of %s for %s: %w", model, source, actor, job, err)
	}
	if !res.Next() {
		return refuse(Conflict, "%s has not reported %s from %s for the %s job", actor, model, source, job)
	}
	if changed, _ := res.Record().Get("changed"); changed == true {
		b.announcePause(actor) // wakes the program's job stream
	}
	return nil
}

// ModelJobChoices is every choice made of a model at a job, by program: On
// says the model may do the job.
func (b *Board) ModelJobChoices() (map[string]map[ModelJobRef]ModelChoice, error) {
	res, err := b.system.ROQuery(`MATCH (c:ModelJobOff)
		RETURN c.actor AS actor, c.job AS job, c.source AS source, c.model AS model, c.off AS off,
			c.by AS by, c.at AS at`, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("list model job choices: %w", err)
	}
	out := map[string]map[ModelJobRef]ModelChoice{}
	for res.Next() {
		r := res.Record()
		actor := str(r, "actor")
		if out[actor] == nil {
			out[actor] = map[ModelJobRef]ModelChoice{}
		}
		off, _ := r.Get("off")
		out[actor][ModelJobRef{str(r, "job"), str(r, "source"), str(r, "model")}] =
			ModelChoice{On: off != true, By: str(r, "by"), At: str(r, "at")}
	}
	return out, nil
}

// offModelJobs is the jobs a person has turned models off for, for the
// program, in order: the job stream compares lists byte for byte.
func (b *Board) offModelJobs(actor string) ([]ModelJobRef, error) {
	res, err := b.system.ROQuery(`MATCH (c:ModelJobOff {actor: $actor}) WHERE c.off
		RETURN c.job AS job, c.source AS source, c.model AS model ORDER BY c.source, c.model, c.job`,
		map[string]any{"actor": actor}, nil)
	if err != nil {
		return nil, fmt.Errorf("list the jobs switched off of %s: %w", actor, err)
	}
	out := []ModelJobRef{}
	for res.Next() {
		r := res.Record()
		out = append(out, ModelJobRef{str(r, "job"), str(r, "source"), str(r, "model")})
	}
	return out, nil
}
