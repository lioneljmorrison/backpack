package board

import "fmt"

// RefreshModels asks a program to ask a service for its models again. A
// request is a SourceTry, kept as one is (sourcetry.go), but on the program's
// catalogue node: the answer is the service sent with its id. The rule and the
// write are one query: of two presses, one is taken.
func (b *Board) RefreshModels(actor, source string) error {
	res, err := b.system.Query(`
		MATCH (p:ProgramCatalogue {actor: $actor})
		WITH p, coalesce(p.refreshes, []) AS asks, $source IN coalesce(p.askable, []) AS askable
		WITH p, asks, askable, size([t IN asks WHERE substring(t, $at) = $source]) > 0 AS asked
		SET p.refreshes = CASE WHEN askable AND NOT asked THEN asks + [$entry] ELSE asks END
		RETURN askable, asked`,
		map[string]any{"actor": actor, "source": source, "at": tryAt, "entry": tryEntry(source, newQuestionID())}, nil)
	if err != nil {
		return fmt.Errorf("ask %s for %s's models: %w", actor, source, err)
	}
	askable, asked := false, false
	if res.Next() {
		r, _ := res.Record().Get("askable")
		a, _ := res.Record().Get("asked")
		askable, asked = r == true, a == true
	}
	switch {
	case !askable:
		return refuse(Conflict, "%s has no list of %s's models to ask for again", actor, source)
	case asked:
		return refuse(Conflict, "%s was already asked for %s's models", actor, source)
	}
	b.announcePause(actor) // wakes the program's job stream
	return nil
}
