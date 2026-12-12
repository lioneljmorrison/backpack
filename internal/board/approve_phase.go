package board

import (
	"fmt"
	"slices"
)

// Follow-up limits: what a person gets when none is given, and the most a
// phase may be given.
const (
	defaultFollowUpLimit = 10
	maxFollowUpLimit     = 100
)

// ApprovePhase approves a phase once: each story named (the ones the person
// was shown) goes to the backlog if it was proposed and is marked for
// automatic building, and the phase records the approval with how many
// follow-up stories may go ahead inside it (limit; nil is 10). Every story
// named must belong to the phase and be proposed or in the backlog, or the
// whole request is refused and nothing changes. Approving again starts the
// follow-up count afresh. One query.
func (b *Board) ApprovePhase(ws, actor string, number int, stories []string, limit *int) (_ Phase, err error) {
	defer func() { b.changed(err, Change{ws, KindPhase, phaseID(number)}) }()
	max := defaultFollowUpLimit
	if limit != nil {
		max = *limit
	}
	if max < 0 || max > maxFollowUpLimit {
		return Phase{}, refuse(Invalid, "follow_up_limit is from 0 to %d", maxFollowUpLimit)
	}
	ids := slices.Compact(slices.Sorted(slices.Values(stories)))
	g, err := b.workspace(ws)
	if err != nil {
		return Phase{}, err
	}
	text := fmt.Sprintf("Approved the phase with %d stories; up to %d follow-up stories may go ahead", len(ids), max)
	res, err := g.Query(`
		MATCH (w:Workspace), (p:Phase {number: $n})
		OPTIONAL MATCH (p)-[:CONTAINS]->(x:Story) WHERE x.status <> 'closed'
		WITH w, p, count(x) AS total, toInteger(sum(CASE WHEN x.status IN $complete THEN 1 ELSE 0 END)) AS done
		OPTIONAL MATCH (p)-[:HAS_GOAL]->(goal:Goal)
		WITH w, p, total, done, count(goal) AS goals, toInteger(sum(CASE WHEN goal.met_at IS NOT NULL THEN 1 ELSE 0 END)) AS met
		OPTIONAL MATCH (p)-[:CONTAINS]->(s:Story) WHERE s.id IN $ids AND s.status IN ['proposed', 'backlog']
		WITH w, p, total, done, goals, met, collect(s) AS ok, coalesce(w.next_log, 1) AS n
		WITH w, p, total, done, goals, met, ok, n, [x IN $ids WHERE NOT x IN [o IN ok | o.id]] AS bad,
			[o IN ok WHERE o.status = 'proposed'] AS moved
		WITH w, p, ok, n, bad, moved, CASE
			WHEN p.closed_at IS NOT NULL THEN 'closed'
			WHEN total > 0 AND done = total OR total = 0 AND goals > 0 AND met = goals THEN 'complete'
			WHEN size(bad) > 0 THEN 'stories'
		END AS violation
		FOREACH (_ IN CASE WHEN violation IS NULL THEN [1] ELSE [] END |
			SET w.next_log = n + size(moved) + 1,
				p.approved_by = $actor, p.approved_at = $now, p.follow_up_limit = $limit, p.follow_ups = 0
			CREATE (p)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n + size(moved)), at: $now, actor: $actor,
				kind: 'note', text: $text})
			FOREACH (i IN range(0, size(moved) - 1) | FOREACH (s IN [moved[i]] |
				SET s.status = 'backlog'
				CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n + i), at: $now, actor: $actor, kind: 'status',
					from: 'proposed', to: 'backlog'})))
			FOREACH (s IN ok | SET s.auto_build = true, s.updated_by = $actor, s.updated_at = $now))
		RETURN violation, bad`,
		map[string]any{"n": number, "ids": ids, "limit": max, "text": text, "complete": complete,
			"actor": actor, "now": now()}, nil)
	if err != nil {
		return Phase{}, fmt.Errorf("approve phase: %w", err)
	}
	if !res.Next() {
		return Phase{}, refuse(NotFound, "no phase %d", number)
	}
	r := res.Record()
	switch str(r, "violation") {
	case "closed":
		return Phase{}, refuse(Conflict, "phase %d is closed; it cannot be approved", number)
	case "complete":
		return Phase{}, refuse(Conflict, "phase %d is complete; it cannot be approved", number)
	case "stories":
		return Phase{}, refuse(Conflict, "nothing was approved: %s %s not in phase %d, or not proposed or in the backlog any more",
			list(strs(r, "bad")), isOrAre(len(strs(r, "bad"))), number)
	}
	for _, id := range ids {
		b.changed(nil, Change{ws, KindStory, id})
	}
	return b.Phase(ws, number)
}

func isOrAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// WithdrawPhase withdraws a phase's approval: no more follow-ups go ahead
// inside it. Stories already marked keep their mark. A phase that is not
// approved is refused.
func (b *Board) WithdrawPhase(ws, actor string, number int) (_ Phase, err error) {
	defer func() { b.changed(err, Change{ws, KindPhase, phaseID(number)}) }()
	g, err := b.workspace(ws)
	if err != nil {
		return Phase{}, err
	}
	res, err := g.Query(`
		MATCH (w:Workspace), (p:Phase {number: $n})
		WITH w, p, coalesce(w.next_log, 1) AS n, p.approved_at IS NULL AS not_approved
		FOREACH (_ IN CASE WHEN not_approved THEN [] ELSE [1] END |
			SET w.next_log = n + 1,
				p.approved_by = null, p.approved_at = null, p.follow_up_limit = null, p.follow_ups = null
			CREATE (p)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n), at: $now, actor: $actor, kind: 'note',
				text: 'Withdrew the approval of the phase; no more follow-up stories go ahead'}))
		RETURN not_approved`,
		map[string]any{"n": number, "actor": actor, "now": now()}, nil)
	if err != nil {
		return Phase{}, fmt.Errorf("withdraw phase: %w", err)
	}
	if !res.Next() {
		return Phase{}, refuse(NotFound, "no phase %d", number)
	}
	if flag(res.Record(), "not_approved") {
		return Phase{}, refuse(Conflict, "phase %d is not approved", number)
	}
	return b.Phase(ws, number)
}
