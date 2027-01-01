package board

import "fmt"

// SourceTry is a person's request that a program check a refused source
// again. The program answers by sending ID back as the source's `tried`.
type SourceTry struct {
	Source string `json:"source"`
	ID     string `json:"id"`
}

// A request is kept on the program's sources node as its id, a space and the
// source's name. tryAt is where the name starts, counting from nought.
const tryAt = 17 // newQuestionID is 16 characters

func tryEntry(source, id string) string { return id + " " + source }

// TrySource asks a program to check a refused source again. The rule and the
// write are one query: of two presses, one is taken.
func (b *Board) TrySource(actor, source string) error {
	res, err := b.system.Query(`
		MATCH (p:ProgramSources {actor: $actor})
		WITH p, coalesce(p.tries, []) AS tries, $source IN coalesce(p.refused, []) AS refused
		WITH p, tries, refused, size([t IN tries WHERE substring(t, $at) = $source]) > 0 AS asked
		SET p.tries = CASE WHEN refused AND NOT asked THEN tries + [$entry] ELSE tries END
		RETURN refused, asked`,
		map[string]any{"actor": actor, "source": source, "at": tryAt, "entry": tryEntry(source, newQuestionID())}, nil)
	if err != nil {
		return fmt.Errorf("ask %s to try %s again: %w", actor, source, err)
	}
	refused, asked := false, false
	if res.Next() {
		r, _ := res.Record().Get("refused")
		a, _ := res.Record().Get("asked")
		refused, asked = r == true, a == true
	}
	switch {
	case !refused:
		return refuse(Conflict, "%s is not refused for %s: there is nothing to try", source, actor)
	case asked:
		return refuse(Conflict, "%s was already asked to try %s again", actor, source)
	}
	b.announcePause(actor) // wakes the program's job stream
	return nil
}

// sourceTries is the requests waiting for the program, oldest first.
func (b *Board) sourceTries(actor string) ([]SourceTry, error) {
	out, err := b.requests(`MATCH (p:ProgramSources {actor: $actor}) RETURN p.tries AS asks`, actor)
	if err != nil {
		return nil, fmt.Errorf("list the sources %s is asked to try: %w", actor, err)
	}
	return out, nil
}

// modelRefreshes is the services the program is still to ask again, oldest
// request first.
func (b *Board) modelRefreshes(actor string) ([]SourceTry, error) {
	out, err := b.requests(`MATCH (p:ProgramCatalogue {actor: $actor}) RETURN p.refreshes AS asks`, actor)
	if err != nil {
		return nil, fmt.Errorf("list the models %s is asked for again: %w", actor, err)
	}
	return out, nil
}

// requests reads the entries query answers as asks, nil when there are none.
func (b *Board) requests(query, actor string) ([]SourceTry, error) {
	res, err := b.system.ROQuery(query, map[string]any{"actor": actor}, nil)
	if err != nil {
		return nil, err
	}
	var out []SourceTry
	if res.Next() {
		for _, t := range strs(res.Record(), "asks") {
			out = append(out, SourceTry{Source: t[tryAt:], ID: t[:tryAt-1]})
		}
	}
	return out, nil
}
