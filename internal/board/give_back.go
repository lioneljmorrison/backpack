package board

import (
	"errors"
	"fmt"
)

// BackpackActor is the name in the log when Backpack itself, not a person or
// a program, changes a story: it returns a vanished program's story to the
// backlog, and records what GitHub's webhook reports (a merged pull request,
// a failed run). These are the changes with no caller to name
// (docs/ENGINEERING-STANDARD.md, "Every change names its actor"). The owner
// has agreed to the name.
const BackpackActor = "backpack"

// GiveBack returns every story program holds in workspace ws to the backlog,
// for a program that has been gone for 15 minutes (live.GiveBackAfter), and
// answers their ids. The stories stay marked for automatic building and keep
// their branch and pull request, so the work is carried on by whichever
// program takes them next; the rest of the move is SetStatus's move to the
// backlog (activity, waiting-on and workaround cleared, the holder cleared),
// and ranks are not touched. Each story gets one status entry by
// BackpackActor naming the program. It is one query, so every story goes
// back or none does; with none held nothing is written. Whether a story is
// blocked does not matter for going back. Each is announced as a change.
func (b *Board) GiveBack(ws, program string) (ids []string, err error) {
	if err := plainText(program); err != nil {
		return nil, err
	}
	g, err := b.workspace(ws)
	if err != nil {
		return nil, err
	}
	res, err := g.Query(`
		MATCH (w:Workspace)
		OPTIONAL MATCH (s:Story {status: 'in_progress', taken_by: $program})
		WITH w, s ORDER BY s.rank, s.id
		WITH w, collect(s) AS ss, coalesce(w.next_log, 1) AS n
		FOREACH (_ IN CASE WHEN size(ss) > 0 THEN [1] ELSE [] END |
			SET w.next_log = n + size(ss))
		FOREACH (i IN range(0, size(ss) - 1) | FOREACH (s IN [ss[i]] |
			SET s.status = 'backlog', s.held_from = null, s.hold_reason = null, s.activity = null,
				s.waiting_on = null, s.waiting_until = null, s.workaround = null, s.taken_by = null, s.instr_paused = null, s.instr_paused_by = null
			CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n + i), at: $now, actor: $actor, kind: 'status',
				from: 'in_progress', to: 'backlog', reason: $reason})))
		RETURN [s IN ss | s.id] AS ids`,
		map[string]any{
			"program": program, "actor": BackpackActor, "now": now(),
			"reason": program + " has been gone for 15 minutes",
		}, nil)
	if err != nil {
		return nil, fmt.Errorf("give back: %w", err)
	}
	if !res.Next() {
		return nil, refuse(NotFound, "no workspace %q", ws)
	}
	ids = strs(res.Record(), "ids")
	for _, id := range ids {
		b.changed(nil, Change{ws, KindStory, id})
	}
	return ids, nil
}

// Holder is a program that holds a story in a workspace.
type Holder struct {
	Workspace string
	Program   string
}

// Holders lists every program holding an in-progress story, in every
// workspace, so a restarted Backpack can start each one's 15 minutes. A
// workspace that was joined, or is being joined, is skipped.
func (b *Board) Holders() ([]Holder, error) {
	all, err := b.entries()
	if err != nil {
		return nil, err
	}
	var out []Holder
	for _, e := range all {
		g, err := b.workspace(e.Slug)
		var be *Error
		if errors.As(err, &be) && (be.Kind == NotFound || be.Kind == Conflict) {
			continue
		}
		if err != nil {
			return nil, err
		}
		res, err := g.ROQuery(`MATCH (s:Story {status: 'in_progress'}) WHERE s.taken_by IS NOT NULL
			RETURN DISTINCT s.taken_by AS program ORDER BY program`, nil, nil)
		if err != nil {
			return nil, fmt.Errorf("list holders: %w", err)
		}
		for res.Next() {
			out = append(out, Holder{Workspace: e.Slug, Program: str(res.Record(), "program")})
		}
	}
	return out, nil
}
