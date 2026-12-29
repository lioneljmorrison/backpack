package board

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/FalkorDB/falkordb-go/v2"
)

// Phase is a numbered body of work with its own goals.
type Phase struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Goals       []Goal `json:"goals"`
	// Attachments are the files kept on the phase; none, none listed.
	Attachments []AttachmentRef `json:"attachments,omitempty"`
	// StoriesTotal leaves out closed stories.
	StoriesTotal    int `json:"stories_total"`
	StoriesComplete int `json:"stories_complete"`
	// Complete: every story left is complete, or, with nothing left, every
	// goal is met.
	Complete bool `json:"complete"`
	// GoalsMetEarly flags a phase whose goals are all met while some of its
	// stories are still open: something may have gone sideways.
	GoalsMetEarly bool `json:"goals_met_early"`
	// Closed phases are skipped when choosing the current phase and take no
	// new stories. Closing does not make a phase complete.
	Closed   bool   `json:"closed"`
	ClosedBy string `json:"closed_by,omitempty"`
	ClosedAt string `json:"closed_at,omitempty"`
	// Approval is set while a person's approval of the whole phase stands;
	// none before it, and none once withdrawn.
	Approval  *Approval `json:"approval,omitempty"`
	CreatedBy string    `json:"created_by"`
	CreatedAt string    `json:"created_at"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt string    `json:"updated_at,omitempty"`
}

// Approval records who approved a phase and when, how many follow-up stories
// may go ahead inside it without a person (Limit), and how many have since
// this approval (FollowUps).
type Approval struct {
	By        string `json:"by"`
	At        string `json:"at"`
	Limit     int    `json:"follow_up_limit"`
	FollowUps int    `json:"follow_ups"`
}

// Goal is one outcome a phase commits to.
type Goal struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	CreatedBy string `json:"created_by"`
	CreatedAt string `json:"created_at"`
	Met       bool   `json:"met"`
	MetBy     string `json:"met_by,omitempty"`
	MetAt     string `json:"met_at,omitempty"`
}

// PhasePatch changes the fields that are set and leaves the rest.
type PhasePatch struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	// Closed true closes the phase and false reopens it.
	Closed *bool `json:"closed"`
}

// AddPhase appends a phase, numbered after the last one.
func (b *Board) AddPhase(ws, actor, title, description string) (out Phase, err error) {
	defer func() { b.changed(err, Change{ws, KindPhase, phaseID(out.Number)}) }()
	if title == "" {
		return Phase{}, refuse(Invalid, "title is required")
	}
	if err := plainText(title, description); err != nil {
		return Phase{}, err
	}
	g, err := b.workspace(ws)
	if err != nil {
		return Phase{}, err
	}
	p := Phase{Title: title, Description: description, Goals: []Goal{}, CreatedBy: actor, CreatedAt: now()}
	res, err := g.Query(`
		OPTIONAL MATCH (last:Phase)
		WITH coalesce(max(last.number), 0) + 1 AS n
		CREATE (:Phase {number: n, title: $title, description: $description,
			created_by: $actor, created_at: $now})
		RETURN n`,
		map[string]any{"title": title, "description": description, "actor": actor, "now": p.CreatedAt}, nil)
	if err != nil {
		return Phase{}, fmt.Errorf("add phase: %w", err)
	}
	res.Next()
	p.Number = num(res.Record(), "n")
	return p, nil
}

// Phases lists a workspace's phases in order, each with its goals.
func (b *Board) Phases(ws string) ([]Phase, error) {
	g, err := b.workspace(ws)
	if err != nil {
		return nil, err
	}
	return phases(g, 0)
}

// Phase reads one phase by number.
func (b *Board) Phase(ws string, number int) (Phase, error) {
	g, err := b.workspace(ws)
	if err != nil {
		return Phase{}, err
	}
	ps, err := phases(g, number)
	if err != nil {
		return Phase{}, err
	}
	if len(ps) == 0 {
		return Phase{}, refuse(NotFound, "no phase %d", number)
	}
	return ps[0], nil
}

// UpdatePhase edits a phase's title or description, or closes or reopens it.
// Each field that changes
// is logged on the phase with its old and new value.
func (b *Board) UpdatePhase(ws, actor string, number int, patch PhasePatch) (_ Phase, err error) {
	defer func() { b.changed(err, Change{ws, KindPhase, phaseID(number)}) }()
	if patch.Title != nil && *patch.Title == "" {
		return Phase{}, refuse(Invalid, "title cannot be empty")
	}
	if err := plainText(deref(patch.Title), deref(patch.Description)); err != nil {
		return Phase{}, err
	}
	g, err := b.workspace(ws)
	if err != nil {
		return Phase{}, err
	}
	// One query: the edits are what differs from the stored values, the log
	// entries take a block of ids from next_log, and the phase changes with
	// them. A phase that does not exist matches nothing.
	var closed any
	if patch.Closed != nil {
		closed = *patch.Closed
	}
	res, err := g.Query(`
		MATCH (w:Workspace), (p:Phase {number: $n})
		WITH w, p, coalesce(w.next_log, 1) AS first,
			[x IN [{field: 'title', before: p.title, after: $title},
				{field: 'description', before: coalesce(p.description, ''), after: $description},
				{field: 'closed', before: CASE WHEN p.closed_at IS NULL THEN 'open' ELSE 'closed' END,
					after: CASE WHEN $closed IS NULL THEN null WHEN $closed THEN 'closed' ELSE 'open' END}]
				WHERE x.after IS NOT NULL AND x.after <> x.before] AS edits
		WITH w, p, first, edits, size([x IN edits WHERE x.field = 'closed']) > 0 AS flips
		SET w.next_log = first + size(edits),
			p.title = coalesce($title, p.title),
			p.description = coalesce($description, p.description),
			p.closed_by = CASE WHEN NOT flips THEN p.closed_by WHEN $closed THEN $actor END,
			p.closed_at = CASE WHEN NOT flips THEN p.closed_at WHEN $closed THEN $now END,
			p.updated_by = $actor, p.updated_at = $now
		FOREACH (i IN range(0, size(edits) - 1) |
			CREATE (p)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(first + i), at: $now, actor: $actor, kind: 'edit',
				field: edits[i].field, from: edits[i].before, to: edits[i].after}))
		RETURN p.number`,
		map[string]any{"n": number, "title": opt(patch.Title), "description": opt(patch.Description),
			"closed": closed, "actor": actor, "now": now()}, nil)
	if err != nil {
		return Phase{}, fmt.Errorf("update phase: %w", err)
	}
	if !res.Next() {
		return Phase{}, refuse(NotFound, "no phase %d", number)
	}
	ps, err := phases(g, number)
	if err != nil {
		return Phase{}, err
	}
	return ps[0], nil
}

// AddGoal adds a goal to a phase. Goals are numbered across the workspace.
func (b *Board) AddGoal(ws, actor string, phase int, text string) (_ Goal, err error) {
	defer func() { b.changed(err, Change{ws, KindPhase, phaseID(phase)}) }()
	if text == "" {
		return Goal{}, refuse(Invalid, "text is required")
	}
	if err := plainText(text); err != nil {
		return Goal{}, err
	}
	g, err := b.workspace(ws)
	if err != nil {
		return Goal{}, err
	}
	goal := Goal{Text: text, CreatedBy: actor, CreatedAt: now()}
	res, err := g.Query(`
		MATCH (w:Workspace), (p:Phase {number: $n})
		WITH w, p, 'G-' + toString(w.next_goal) AS id
		SET w.next_goal = w.next_goal + 1
		CREATE (p)-[:HAS_GOAL]->(:Goal {id: id, text: $text, created_by: $actor, created_at: $now})
		RETURN id`,
		map[string]any{"n": phase, "text": text, "actor": actor, "now": goal.CreatedAt}, nil)
	if err != nil {
		return Goal{}, fmt.Errorf("add goal: %w", err)
	}
	if !res.Next() {
		return Goal{}, refuse(NotFound, "no phase %d", phase)
	}
	goal.ID = str(res.Record(), "id")
	return goal, nil
}

// UpdateGoal changes a goal's text. The change is logged on the goal with the
// old and new text; setting the text it already has changes and logs nothing.
func (b *Board) UpdateGoal(ws, actor, id, text string) (_ Goal, err error) {
	var phase int
	defer func() { b.changed(err, Change{ws, KindPhase, phaseID(phase)}) }()
	if text == "" {
		return Goal{}, refuse(Invalid, "text cannot be empty")
	}
	if err := plainText(text); err != nil {
		return Goal{}, err
	}
	g, err := b.workspace(ws)
	if err != nil {
		return Goal{}, err
	}
	res, err := g.Query(`
		MATCH (w:Workspace), (p:Phase)-[:HAS_GOAL]->(goal:Goal {id: $id})
		WITH w, p, goal, coalesce(w.next_log, 1) AS first, goal.text AS before,
			CASE WHEN goal.text <> $text THEN [1] ELSE [] END AS edits
		SET w.next_log = first + size(edits), goal.text = $text
		FOREACH (_ IN edits |
			CREATE (goal)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(first), at: $now, actor: $actor, kind: 'edit',
				field: 'text', from: before, to: $text}))
		RETURN p.number AS phase, goal.id AS id, goal.text AS text, goal.created_by AS by, goal.created_at AS at,
			goal.met_by AS met_by, goal.met_at AS met_at`,
		map[string]any{"id": id, "text": text, "actor": actor, "now": now()}, nil)
	if err != nil {
		return Goal{}, fmt.Errorf("update goal: %w", err)
	}
	if !res.Next() {
		return Goal{}, refuse(NotFound, "no goal %q", id)
	}
	r := res.Record()
	phase = num(r, "phase")
	return Goal{ID: str(r, "id"), Text: str(r, "text"), CreatedBy: str(r, "by"), CreatedAt: str(r, "at"),
		Met: str(r, "met_at") != "", MetBy: str(r, "met_by"), MetAt: str(r, "met_at")}, nil
}

// SetGoalMet marks a goal met, recording who marked it, or unmarks it. A
// change is logged on the goal; setting what it already is changes and logs
// nothing.
func (b *Board) SetGoalMet(ws, actor, id string, met bool) (_ Goal, err error) {
	var phase int
	defer func() { b.changed(err, Change{ws, KindPhase, phaseID(phase)}) }()
	g, err := b.workspace(ws)
	if err != nil {
		return Goal{}, err
	}
	res, err := g.Query(`
		MATCH (w:Workspace), (p:Phase)-[:HAS_GOAL]->(goal:Goal {id: $id})
		WITH w, p, goal, coalesce(w.next_log, 1) AS first, goal.met_at IS NOT NULL AS was,
			CASE WHEN (goal.met_at IS NOT NULL) <> $met THEN [1] ELSE [] END AS edits
		SET w.next_log = first + size(edits),
			goal.met_by = CASE WHEN size(edits) = 0 THEN goal.met_by WHEN $met THEN $actor END,
			goal.met_at = CASE WHEN size(edits) = 0 THEN goal.met_at WHEN $met THEN $now END
		FOREACH (_ IN edits |
			CREATE (goal)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(first), at: $now, actor: $actor, kind: 'edit',
				field: 'met', from: CASE WHEN was THEN 'met' ELSE 'not met' END,
				to: CASE WHEN $met THEN 'met' ELSE 'not met' END}))
		RETURN p.number AS phase, goal.id AS id, goal.text AS text, goal.created_by AS by, goal.created_at AS at,
			goal.met_by AS met_by, goal.met_at AS met_at`,
		map[string]any{"id": id, "met": met, "actor": actor, "now": now()}, nil)
	if err != nil {
		return Goal{}, fmt.Errorf("set goal met: %w", err)
	}
	if !res.Next() {
		return Goal{}, refuse(NotFound, "no goal %q", id)
	}
	r := res.Record()
	phase = num(r, "phase")
	return Goal{ID: str(r, "id"), Text: str(r, "text"), CreatedBy: str(r, "by"), CreatedAt: str(r, "at"),
		Met: met, MetBy: str(r, "met_by"), MetAt: str(r, "met_at")}, nil
}

// phases reads every phase, or only phase n when n is not 0.
func phases(g *falkordb.Graph, n int) ([]Phase, error) {
	res, err := g.ROQuery(`
		MATCH (p:Phase) WHERE $n = 0 OR p.number = $n
		OPTIONAL MATCH (p)-[:CONTAINS]->(s:Story) WHERE s.status <> 'closed'
		WITH p, count(s) AS total,
			toInteger(sum(CASE WHEN s.status IN $complete THEN 1 ELSE 0 END)) AS done
		OPTIONAL MATCH (p)-[:HAS_GOAL]->(goal:Goal)
		WITH p, total, done, collect({id: goal.id, text: goal.text, by: goal.created_by, at: goal.created_at,
			met_by: goal.met_by, met_at: goal.met_at}) AS goals
		OPTIONAL MATCH (p)-[:HAS_ATTACHMENT]->(at:Attachment)
		WITH p, total, done, goals, collect(CASE WHEN at IS NULL THEN null ELSE {id: at.id, name: at.name, type: at.type, size: at.size} END) AS attachments
		RETURN p.number AS number, p.title AS title, p.description AS description,
			p.created_by AS by, p.created_at AS at,
			p.updated_by AS updated_by, p.updated_at AS updated_at,
			p.closed_by AS closed_by, p.closed_at AS closed_at,
			p.approved_by AS approved_by, p.approved_at AS approved_at,
			p.follow_up_limit AS follow_up_limit, p.follow_ups AS follow_ups, goals, attachments, total, done
		ORDER BY p.number`,
		map[string]any{"n": n, "complete": complete}, nil)
	if err != nil {
		return nil, fmt.Errorf("read phases: %w", err)
	}
	out := []Phase{}
	for res.Next() {
		r := res.Record()
		p := Phase{Number: num(r, "number"), Title: str(r, "title"), Description: str(r, "description"),
			CreatedBy: str(r, "by"), CreatedAt: str(r, "at"),
			UpdatedBy: str(r, "updated_by"), UpdatedAt: str(r, "updated_at"), Goals: []Goal{},
			StoriesTotal: num(r, "total"), StoriesComplete: num(r, "done"),
			Closed: str(r, "closed_at") != "", ClosedBy: str(r, "closed_by"), ClosedAt: str(r, "closed_at"),
			Attachments: attachmentRefs(recordMaps(r, "attachments"))}
		if str(r, "approved_at") != "" {
			p.Approval = &Approval{By: str(r, "approved_by"), At: str(r, "approved_at"),
				Limit: num(r, "follow_up_limit"), FollowUps: num(r, "follow_ups")}
		}
		raw, _ := r.Get("goals")
		list, _ := raw.([]any)
		for _, x := range list {
			m, _ := x.(map[string]any)
			if id, _ := m["id"].(string); id != "" {
				text, _ := m["text"].(string)
				by, _ := m["by"].(string)
				at, _ := m["at"].(string)
				metBy, _ := m["met_by"].(string)
				metAt, _ := m["met_at"].(string)
				p.Goals = append(p.Goals, Goal{ID: id, Text: text, CreatedBy: by, CreatedAt: at,
					Met: metAt != "", MetBy: metBy, MetAt: metAt})
			}
		}
		slices.SortFunc(p.Goals, func(a, b Goal) int { return seq(a.ID) - seq(b.ID) })
		goalsMet := len(p.Goals) > 0 && !slices.ContainsFunc(p.Goals, func(g Goal) bool { return !g.Met })
		// With stories left, it is complete when they all are. With nothing
		// left in it, it is complete once its goals are met.
		p.Complete = p.StoriesTotal > 0 && p.StoriesComplete == p.StoriesTotal || p.StoriesTotal == 0 && goalsMet
		p.GoalsMetEarly = goalsMet && p.StoriesComplete < p.StoriesTotal
		out = append(out, p)
	}
	return out, nil
}

// seq is the number in an ID such as S-12 or G-3.
func seq(id string) int {
	_, n, _ := strings.Cut(id, "-")
	i, _ := strconv.Atoi(n)
	return i
}

// deref reads an optional field; unset reads as "".
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// opt turns an unset optional field into a Cypher null.
func opt(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}
