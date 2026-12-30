package board

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"
)

// Story is one deliverable piece of work.
type Story struct {
	ID string `json:"id"`
	// Repo is the repository that holds the story, by name.
	Repo        string `json:"repo,omitempty"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Goal        string `json:"goal"`
	Plan        string `json:"plan"`
	// Kind is "bug" for a bug; none for any other story.
	Kind string `json:"kind,omitempty"`
	// Effort is the story's Planning Poker number; 0 means none.
	Effort int `json:"effort,omitempty"`
	// AutoBuild marks a story a program may take and build by itself; set by
	// a person, never by adding a story.
	AutoBuild bool `json:"auto_build,omitempty"`
	// TakenBy is the program that took the story to build it, while it is in
	// progress; none when a person started it, and cleared on any move out.
	TakenBy string `json:"taken_by,omitempty"`
	// FoundIn is the story this one turned up while building; none if it
	// was not found that way. Found is the reverse: the stories found
	// while building this one.
	FoundIn string   `json:"found_in,omitempty"`
	Found   []string `json:"found"`
	// Attachments are the files kept on the story; none, none listed.
	Attachments []AttachmentRef `json:"attachments,omitempty"`
	// StraightIn is set on a bug that skipped approval: it was filed with a
	// clear fix and went straight into the backlog.
	StraightIn bool   `json:"straight_in,omitempty"`
	Phase      int    `json:"phase,omitempty"`
	Status     string `json:"status"`
	// Blocked is worked out, never set: a dependency is not yet complete.
	// BlockedBy lists only those dependencies, and Blocks only the open
	// stories waiting on this one while it is not complete.
	Blocked    bool     `json:"blocked"`
	BlockedBy  []string `json:"blocked_by"`
	Blocks     []string `json:"blocks"`
	HeldFrom   string   `json:"held_from,omitempty"`
	HoldReason string   `json:"hold_reason,omitempty"`
	Activity   string   `json:"activity,omitempty"`
	WaitingOn  string   `json:"waiting_on,omitempty"`
	// WaitingUntil is when the wait is to end, RFC 3339 in UTC; empty when unknown.
	WaitingUntil string `json:"waiting_until,omitempty"`
	Branch       string `json:"branch,omitempty"`
	// Into is the furthest branch a merged story reached, by name; none
	// before it is merged. Branch is the task branch it is built on.
	Into         string `json:"into,omitempty"`
	PRURL        string `json:"pr_url,omitempty"`
	ChecksFailed string `json:"checks_failed,omitempty"`
	Workaround   string `json:"workaround,omitempty"`
	// Question is the last question asked on the story, open, answered or
	// withdrawn; none when none was asked.
	Question *Question `json:"question,omitempty"`
	// Release is the release a released story shipped in; none before that,
	// and none for a story released before releases were recorded.
	Release   *ReleaseRef `json:"release,omitempty"`
	CreatedBy string      `json:"created_by"`
	CreatedAt string      `json:"created_at"`
	MovedBy   string      `json:"moved_by,omitempty"`
	MovedAt   string      `json:"moved_at,omitempty"`
	UpdatedBy string      `json:"updated_by,omitempty"`
	UpdatedAt string      `json:"updated_at,omitempty"`

	// UpstreamChanged is set when a story this one depends on, directly or
	// further down, had its goal or plan changed since this story was last
	// reviewed; none otherwise. It records the most recent such change.
	UpstreamChanged *UpstreamRef `json:"upstream_changed,omitempty"`

	// linked is set when the story has any dependency link either way,
	// complete or closed or not. StraightFlag reads it.
	linked bool
}

// ReleaseRef names a release from a story: enough to show and to link.
type ReleaseRef struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// UpstreamRef says which story's goal or plan changed, and when.
type UpstreamRef struct {
	Story string `json:"story"`
	At    string `json:"at"`
}

// Position places a story directly before or directly after another one.
// With neither set, the story goes to the bottom of the backlog.
type Position struct {
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// NewStory is what AddStory needs. Phase 0 means the story has no phase. A
// proposed story waits in Proposed, with the reasoning for its spot logged as
// a decision, until a person moves it to the backlog.
type NewStory struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Goal        string `json:"goal"`
	Plan        string `json:"plan"`
	Kind        string `json:"kind"`
	// Effort is a number on the scale, or 0 for none.
	Effort int `json:"effort"`
	// FoundIn names the story this one was found while building.
	FoundIn string `json:"found_in"`
	// Repo names the repository that holds the story, fixed from then on. It
	// can be left out when the workspace has one.
	Repo  string `json:"repo"`
	Phase int    `json:"phase"`
	// FollowUp is a short text saying why this story, found while building
	// FoundIn, may go ahead without a person. When FoundIn is in an approved
	// phase with follow-ups left, the story goes into that phase straight into
	// the backlog, marked for automatic building; otherwise it is proposed.
	// Either way the text is logged as the story's decision. Over MCP it is
	// never offered.
	FollowUp  string `json:"follow_up_reason"`
	Proposed  bool   `json:"-"`
	Reasoning string `json:"-"`
	// StraightIn asks to skip approval for a bug with a clear fix. Every
	// check must hold or the story is refused, not proposed instead.
	StraightIn *StraightIn `json:"-"`
	Position
}

// StraightIn is an agent's request for a bug to go straight into the
// backlog: the fix in a sentence and three claims, each of which must be
// true. It also needs a found-in story, a bug mark, a place (before or
// after a story) and reasoning on the NewStory.
type StraightIn struct {
	Fix              string
	NoDesignChoice   bool
	NoContractChange bool
	NothingElse      bool
}

// straightClaims are the claims as logged, word for word.
const straightClaims = "needs no design choice; changes no API or tool contract; changes nothing else"

// checkStraightIn refuses a straight-in request that fails a check that
// needs no board data. The checks that do (the found-in story and its
// phase) run in the same query as the write.
func checkStraightIn(s NewStory) error {
	x := s.StraightIn
	switch {
	case s.Proposed:
		return refuse(Invalid, "a straight-in bug is not proposed; it goes into the backlog or is refused")
	case s.Kind != kindBug:
		return refuse(Invalid, "only a bug can go straight in")
	case s.FoundIn == "":
		return refuse(Invalid, "found_in is required: the story the bug was found in")
	case strings.TrimSpace(x.Fix) == "":
		return refuse(Invalid, "the fix is required, in a sentence")
	case !x.NoDesignChoice:
		return refuse(Invalid, "a bug that needs a design choice cannot go straight in")
	case !x.NoContractChange:
		return refuse(Invalid, "a bug whose fix changes an API or tool contract cannot go straight in")
	case !x.NothingElse:
		return refuse(Invalid, "a bug whose fix changes anything else cannot go straight in")
	case s.Before == "" && s.After == "":
		return refuse(Invalid, "give before or after: where it ranks in delivery order")
	case s.Reasoning == "":
		return refuse(Invalid, "reasoning is required for a straight-in bug")
	}
	return plainText(x.Fix)
}

// StraightFlag says why a straight-in bug needs a person's eye: it has
// gained a dependency, either way, or lost its bug mark. It is worked out
// on read. It is empty for a story that is not straight-in or has no problem.
func (s Story) StraightFlag() string {
	switch {
	case !s.StraightIn:
		return ""
	case s.linked:
		return "now has a dependency"
	case s.Kind != kindBug:
		return "no longer marked as a bug"
	}
	return ""
}

// StoryPatch changes the fields that are set and leaves the rest. Activity
// and WaitingOn apply only while the story is in progress, and WaitingOn and
// WaitingUntil only while it is waiting. A different WaitingOn given without a
// WaitingUntil clears the old time.
type StoryPatch struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Goal        *string `json:"goal"`
	Plan        *string `json:"plan"`
	Activity    *string `json:"activity"`
	WaitingOn   *string `json:"waiting_on"`
	// WaitingUntil is an RFC 3339 time, set only while the activity is waiting.
	WaitingUntil *string `json:"waiting_until"`
	Branch       *string `json:"branch"`
	PRURL        *string `json:"pr_url"`
	// Kind "bug" marks the story as a bug; "" clears the mark.
	Kind *string `json:"kind"`
	// Effort sets the number; 0 clears it.
	Effort *int `json:"effort"`
	// AutoBuild marks the story for automatic building, or clears the mark.
	AutoBuild *bool `json:"auto_build"`
	// Phase is the number of the phase to move the story into; 0 takes it out of
	// its phase.
	Phase *int `json:"phase"`
}

// kindBug is the one story kind there is. A story of no kind is just a story.
const kindBug = "bug"

// checkKind refuses any kind but bug, or none ("").
func checkKind(k string) error {
	if k != "" && k != kindBug {
		return refuse(Invalid, "kind is %q, or empty for none", kindBug)
	}
	return nil
}

// efforts is the Planning Poker scale; 0 is no number.
var efforts = []int{0, 1, 2, 3, 5, 8, 13}

// checkEffort refuses a number off the scale. A big one is never refused.
func checkEffort(n int) error {
	if !slices.Contains(efforts, n) {
		return refuse(Invalid, "effort is 1, 2, 3, 5, 8 or 13, or 0 for none")
	}
	return nil
}

// activities are what an in-progress story can be doing.
var activities = []string{"planning", "building", "testing", "waiting"}

// placeAttempts bounds the retries when another write takes the same gap.
const placeAttempts = 3

// AddStory creates a story in the backlog at the given position.
func (b *Board) AddStory(ws, actor string, s NewStory) (out Story, err error) {
	defer func() { b.changed(err, Change{ws, KindStory, out.ID}) }()
	if s.Title == "" {
		return Story{}, refuse(Invalid, "title is required")
	}
	if s.Before != "" && s.After != "" {
		return Story{}, refuse(Invalid, "give before or after, not both")
	}
	if s.FollowUp != "" {
		switch {
		case s.FoundIn == "":
			return Story{}, refuse(Invalid, "follow_up_reason needs found_in: the story it was found in")
		case s.Proposed || s.StraightIn != nil || s.Reasoning != "":
			return Story{}, refuse(Invalid, "follow_up_reason is not given with proposing or a straight-in bug")
		}
		// Ranked right after the story it was found in unless told otherwise.
		if s.Before == "" && s.After == "" {
			s.After = s.FoundIn
		}
		s.Reasoning = s.FollowUp
	}
	if s.Proposed && s.Reasoning == "" {
		return Story{}, refuse(Invalid, "reasoning is required to propose a story")
	}
	if !s.Proposed && s.StraightIn == nil && s.FollowUp == "" && s.Reasoning != "" {
		return Story{}, refuse(Invalid, "reasoning is given only when proposing a story")
	}
	if err := checkKind(s.Kind); err != nil {
		return Story{}, err
	}
	if err := checkEffort(s.Effort); err != nil {
		return Story{}, err
	}
	if s.StraightIn != nil {
		if err := checkStraightIn(s); err != nil {
			return Story{}, err
		}
	}
	if err := plainText(s.Title, s.Description, s.Goal, s.Plan, s.Reasoning); err != nil {
		return Story{}, err
	}
	status, placed := Backlog, "Proposed at the bottom of the backlog"
	switch {
	case s.After != "":
		placed = "Proposed after " + s.After
	case s.Before != "":
		placed = "Proposed before " + s.Before
	}
	if s.Proposed {
		status = Proposed
	}
	// A follow-up's placement text is decided in the query, by whether it went
	// ahead; this is the text when it did.
	aheadText := "Straight into the backlog" + strings.TrimPrefix(placed, "Proposed") + ", a follow-up inside the approved phase"
	var effort any
	if s.Effort != 0 {
		effort = s.Effort
	}
	var straight any
	if x := s.StraightIn; x != nil {
		straight = true
		placed = "Straight into the backlog" + strings.TrimPrefix(placed, "Proposed") +
			". Fix: " + strings.TrimRight(strings.TrimSpace(x.Fix), ".") + ". Claims, all true: " + straightClaims + "."
	}
	g, err := b.workspace(ws)
	if err != nil {
		return Story{}, err
	}
	for range placeAttempts {
		at, err := findGap(g, rankedStory, s.Position, "")
		if err != nil {
			return Story{}, err
		}
		res, err := g.Query(`
			`+resolveRepo+`
			MATCH (w:Workspace)
			OPTIONAL MATCH (p:Phase {number: $phase})
			OPTIONAL MATCH (anchor:Story {id: $anchor})
			OPTIONAL MATCH (f:Story {id: $found})
			OPTIONAL MATCH (fp:Phase)-[:CONTAINS]->(f)
			OPTIONAL MATCH (o:Story) WHERE ($lo = '' OR o.rank > $lo) AND ($hi = '' OR o.rank < $hi)
			WITH w, rps, rp, p, anchor, f, fp, count(o) AS between
			OPTIONAL MATCH (p)-[:CONTAINS]->(x:Story) WHERE x.status <> 'closed'
			WITH w, rps, rp, p, anchor, f, fp, between, count(x) AS total,
				toInteger(sum(CASE WHEN x.status IN $complete THEN 1 ELSE 0 END)) AS done
			WITH w, rps, rp, p, anchor, f, fp, between, total, done, 'S-' + toString(w.next_story) AS id,
				coalesce(w.next_log, 1) AS n,
				coalesce($follow AND fp.approved_at IS NOT NULL AND fp.closed_at IS NULL
					AND coalesce(fp.follow_ups, 0) < coalesce(fp.follow_up_limit, 0), false) AS ahead
			WITH w, rps, rp, p, f, fp, ahead, id, n, CASE
				WHEN size(rps) = 0 THEN 'no repo'
				WHEN size(rps) > 1 THEN 'several repos'
				WHEN $phase <> 0 AND p IS NULL THEN 'phase'
				WHEN $phase <> 0 AND p.closed_at IS NOT NULL THEN 'phase_closed'
				WHEN $found <> '' AND f IS NULL THEN 'found_in'
				WHEN f.status = 'closed' THEN 'found_closed'
				WHEN $straight AND $phase <> 0 AND coalesce(fp.number, 0) <> $phase THEN 'straight_phase'
				WHEN $straight AND $phase <> 0 AND total > 0 AND done = total THEN 'straight_complete'
				WHEN ahead AND $phase <> 0 AND $phase <> fp.number THEN 'follow_phase'
				WHEN between > 0 OR ($anchor <> '' AND (anchor IS NULL OR anchor.rank <> $anchorRank)) THEN 'gap'
			END AS violation
			FOREACH (_ IN CASE WHEN violation IS NULL THEN [1] ELSE [] END |
				SET w.next_story = w.next_story + 1
				CREATE (s:Story {id: id, title: $title, description: $description, goal: $goal,
					plan: $plan, kind: $kind, effort: $effort, straight_in: $straightIn, rank: $rank, created_by: $actor, created_at: $now,
					status: CASE WHEN NOT $follow THEN $status WHEN ahead THEN 'backlog' ELSE 'proposed' END,
					auto_build: CASE WHEN ahead THEN true END})
				CREATE (rp)-[:HOLDS]->(s)
				FOREACH (q IN CASE WHEN ahead OR p IS NULL THEN [] ELSE [p] END | CREATE (q)-[:CONTAINS]->(s))
				FOREACH (q IN CASE WHEN ahead OR ($follow AND $phase = 0 AND fp IS NOT NULL AND fp.closed_at IS NULL) THEN [fp] ELSE [] END |
					CREATE (q)-[:CONTAINS]->(s)
					FOREACH (_a IN CASE WHEN ahead THEN [1] ELSE [] END |
						SET q.follow_ups = coalesce(q.follow_ups, 0) + 1))
				FOREACH (q IN CASE WHEN f IS NULL THEN [] ELSE [f] END | CREATE (s)-[:FOUND_IN]->(q))
				FOREACH (__ IN CASE WHEN $reasoning IS NULL THEN [] ELSE [1] END |
					SET w.next_log = n + 1
					CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n), at: $now, actor: $actor,
						kind: 'decision', text: CASE WHEN ahead THEN $ahead ELSE $placed END, reason: $reasoning})))
			RETURN violation, id, `+repoNames+``,
			map[string]any{
				"repo": s.Repo, "phase": s.Phase, "anchor": at.anchor, "anchorRank": at.anchorRank, "lo": at.lo, "hi": at.hi,
				"rank": Between(at.lo, at.hi), "title": s.Title, "description": s.Description,
				"goal": s.Goal, "plan": s.Plan, "kind": orNull(s.Kind), "effort": effort, "found": s.FoundIn, "status": status, "placed": placed, "ahead": aheadText, "follow": s.FollowUp != "", "reasoning": orNull(s.Reasoning),
				"actor": actor, "now": now(), "straight": s.StraightIn != nil, "straightIn": straight, "complete": complete,
			}, nil)
		if err != nil {
			return Story{}, fmt.Errorf("add story: %w", err)
		}
		res.Next()
		r := res.Record()
		if err := repoRefusal(ws, s.Repo, str(r, "violation"), strs(r, "repos")); err != nil {
			return Story{}, err
		}
		switch str(r, "violation") {
		case "":
			return story(g, str(r, "id"))
		case "phase":
			return Story{}, refuse(NotFound, "no phase %d", s.Phase)
		case "phase_closed":
			return Story{}, refuse(Conflict, "phase %d is closed; a story cannot be added to it", s.Phase)
		case "found_in":
			return Story{}, refuse(NotFound, "no story %q to have been found in", s.FoundIn)
		case "found_closed":
			return Story{}, refuse(Conflict, "%s is closed; a story cannot be found in a closed story", s.FoundIn)
		case "straight_phase":
			return Story{}, refuse(Conflict, "a straight-in bug takes no phase or the phase of %s, not phase %d", s.FoundIn, s.Phase)
		case "follow_phase":
			return Story{}, refuse(Conflict, "a follow-up goes into the phase of %s, not phase %d", s.FoundIn, s.Phase)
		case "straight_complete":
			return Story{}, refuse(Conflict, "phase %d is complete; a straight-in bug cannot be added to it", s.Phase)
		}
	}
	return Story{}, refuse(Conflict, "the backlog kept changing while the story was being placed; try again")
}

// MoveStory moves a story to a new position, keeping it below everything it
// depends on and above everything that depends on it.
func (b *Board) MoveStory(ws, actor, id string, to Position) (_ Story, err error) {
	defer func() { b.changed(err, Change{ws, KindStory, id}) }()
	if to.Before != "" && to.After != "" {
		return Story{}, refuse(Invalid, "give before or after, not both")
	}
	if to.Before == id || to.After == id {
		return Story{}, refuse(Invalid, "a story cannot be placed relative to itself")
	}
	g, err := b.workspace(ws)
	if err != nil {
		return Story{}, err
	}
	if _, err := story(g, id); err != nil {
		return Story{}, err
	}
	for range placeAttempts {
		at, err := findGap(g, rankedStory, to, id)
		if err != nil {
			return Story{}, err
		}
		res, err := g.Query(`
			MATCH (s:Story {id: $id})
			OPTIONAL MATCH (anchor:Story {id: $anchor})
			OPTIONAL MATCH (o:Story) WHERE o.id <> $id AND ($lo = '' OR o.rank > $lo) AND ($hi = '' OR o.rank < $hi)
			WITH s, anchor, count(o) AS between
			OPTIONAL MATCH (s)-[:DEPENDS_ON]->(t:Story) WHERE t.rank >= $rank
			WITH s, anchor, between, collect(t.id) AS above
			OPTIONAL MATCH (d:Story)-[:DEPENDS_ON]->(s) WHERE d.rank <= $rank
			WITH s, anchor, between, above, collect(d.id) AS below
			WITH s, above, below, CASE
				WHEN between > 0 OR ($anchor <> '' AND (anchor IS NULL OR anchor.rank <> $anchorRank)) THEN 'gap'
				WHEN size(above) > 0 THEN 'above'
				WHEN size(below) > 0 THEN 'below'
			END AS violation
			FOREACH (_ IN CASE WHEN violation IS NULL THEN [1] ELSE [] END |
				SET s.rank = $rank,
					s.moved_by = CASE WHEN s.status = 'in_review' THEN s.moved_by ELSE $actor END,
					s.moved_at = CASE WHEN s.status = 'in_review' THEN s.moved_at ELSE $now END)
			RETURN violation, above, below`,
			map[string]any{
				"id": id, "anchor": at.anchor, "anchorRank": at.anchorRank, "lo": at.lo, "hi": at.hi,
				"rank": Between(at.lo, at.hi), "actor": actor, "now": now(),
			}, nil)
		if err != nil {
			return Story{}, fmt.Errorf("move story: %w", err)
		}
		if !res.Next() {
			return Story{}, refuse(NotFound, "no story %q", id)
		}
		r := res.Record()
		switch str(r, "violation") {
		case "":
			return story(g, id)
		case "above":
			return Story{}, refuse(Conflict, "%s must stay below %s, which it depends on", id, list(strs(r, "above")))
		case "below":
			return Story{}, refuse(Conflict, "%s must stay above %s, which depends on it", id, list(strs(r, "below")))
		}
	}
	return Story{}, refuse(Conflict, "the backlog kept changing while %s was being moved; try again", id)
}

// gap is where a story or idea is about to go: strictly between the ranks lo and hi
// ("" is an open end), next to the anchor story when one was named.
type gap struct {
	lo, hi, anchor, anchorRank string
}

// ranked is a kind of node kept in its own order: stories in the backlog,
// ideas in the ideas list. Its label goes into the query text, so it is only
// ever one of these two, never caller input.
type ranked struct{ label, noun string }

var (
	rankedStory = ranked{"Story", "story"}
	rankedIdea  = ranked{"Idea", "idea"}
)

// findGap reads the ranks around a position. moving is the node being
// moved, which is not its own neighbour; "" for a new one.
func findGap(g *falkordb.Graph, k ranked, to Position, moving string) (gap, error) {
	var q string
	at := gap{anchor: to.Before + to.After}
	switch {
	case to.After != "":
		q = `MATCH (a:` + k.label + ` {id: $anchor})
			OPTIONAL MATCH (n:` + k.label + `) WHERE n.rank > a.rank AND n.id <> $moving
			RETURN a.rank AS anchor, a.rank AS lo, min(n.rank) AS hi`
	case to.Before != "":
		q = `MATCH (a:` + k.label + ` {id: $anchor})
			OPTIONAL MATCH (n:` + k.label + `) WHERE n.rank < a.rank AND n.id <> $moving
			RETURN a.rank AS anchor, max(n.rank) AS lo, a.rank AS hi`
	default:
		q = `OPTIONAL MATCH (n:` + k.label + `) WHERE n.id <> $moving RETURN max(n.rank) AS lo`
	}
	res, err := g.ROQuery(q, map[string]any{"anchor": at.anchor, "moving": moving}, nil)
	if err != nil {
		return gap{}, fmt.Errorf("read %s order: %w", k.noun, err)
	}
	if !res.Next() {
		return gap{}, refuse(NotFound, "no %s %q", k.noun, at.anchor)
	}
	r := res.Record()
	at.lo, at.hi, at.anchorRank = str(r, "lo"), str(r, "hi"), str(r, "anchor")
	return at, nil
}

// Story reads one story with its dependencies in both directions.
func (b *Board) Story(ws, id string) (Story, error) {
	g, err := b.workspace(ws)
	if err != nil {
		return Story{}, err
	}
	return story(g, id)
}

// Stories lists the backlog in delivery order, top first.
func (b *Board) Stories(ws string) ([]Story, error) {
	g, err := b.workspace(ws)
	if err != nil {
		return nil, err
	}
	return stories(g, "")
}

// UpdateStory edits a story's text, branch and pull request, and what it
// is doing while in progress.
func (b *Board) UpdateStory(ws, actor, id string, patch StoryPatch) (Story, error) {
	r, err := b.UpdateStoryDetail(ws, actor, id, patch)
	return r.Story, err
}

// StoryUpdate is what an update did: the story, the names of the fields
// whose value actually changed, and the dependents it marked as upstream
// changed.
type StoryUpdate struct {
	Story   Story
	Changed []string
	Marked  []string
}

// UpdateStoryDetail is UpdateStory, also answering which fields changed and
// which stories were marked, from the same single query.
func (b *Board) UpdateStoryDetail(ws, actor, id string, patch StoryPatch) (_ StoryUpdate, err error) {
	defer func() { b.changed(err, Change{ws, KindStory, id}) }()
	if patch.Title != nil && *patch.Title == "" {
		return StoryUpdate{}, refuse(Invalid, "title cannot be empty")
	}
	if patch.Activity != nil && !slices.Contains(activities, *patch.Activity) {
		return StoryUpdate{}, refuse(Invalid, "activity is one of %s", strings.Join(activities, ", "))
	}
	if err := checkKind(deref(patch.Kind)); err != nil {
		return StoryUpdate{}, err
	}
	if patch.Effort != nil {
		if err := checkEffort(*patch.Effort); err != nil {
			return StoryUpdate{}, err
		}
	}
	if patch.Phase != nil && *patch.Phase < 0 {
		return StoryUpdate{}, refuse(Invalid, "phase is a phase number, or 0 for none")
	}
	if err := plainText(deref(patch.Title), deref(patch.Description), deref(patch.Goal), deref(patch.Plan),
		deref(patch.WaitingOn), deref(patch.Branch), deref(patch.PRURL)); err != nil {
		return StoryUpdate{}, err
	}
	var until *string
	if patch.WaitingUntil != nil {
		t, err := time.Parse(time.RFC3339, *patch.WaitingUntil)
		if err != nil {
			return StoryUpdate{}, refuse(Invalid, "waiting_until is a time such as 2027-01-05T14:05:00Z")
		}
		u := t.UTC().Format(time.RFC3339)
		until = &u
	}
	g, err := b.workspace(ws)
	if err != nil {
		return StoryUpdate{}, err
	}
	var phase any
	if patch.Phase != nil {
		phase = *patch.Phase
	}
	// old and given compare as text, so the number does too.
	var effort any
	var effortText *string
	if patch.Effort != nil {
		effort = *patch.Effort
		t := strconv.Itoa(*patch.Effort)
		effortText = &t
	}
	res, err := g.Query(`
		MATCH (w:Workspace), (s:Story {id: $id})
		WITH w, s, coalesce($activity, s.activity) AS activity, coalesce(w.next_log, 1) AS n,
			[coalesce(s.title, ''), coalesce(s.description, ''), coalesce(s.goal, ''), coalesce(s.plan, ''),
				coalesce(s.activity, ''), coalesce(s.waiting_on, ''), coalesce(s.branch, ''), coalesce(s.pr_url, ''), coalesce(s.kind, ''),
				toString(coalesce(s.effort, 0)), coalesce(s.waiting_until, '')] AS old,
			$waiting IS NOT NULL AND $waiting <> coalesce(s.waiting_on, '') AS waitChanged
		OPTIONAL MATCH (sp:Phase)-[ce:CONTAINS]->(s)
		OPTIONAL MATCH (tp:Phase {number: $phase})
		WITH w, s, activity, n, old, waitChanged, sp, ce, tp,
			$phase IS NOT NULL AND $phase <> coalesce(sp.number, 0) AS moves
		OPTIONAL MATCH (s)-[:DEPENDS_ON]->(up:Story)<-[:CONTAINS]-(upp:Phase)
			WHERE moves AND $phase > 0 AND upp.number > $phase
		WITH w, s, activity, n, old, waitChanged, sp, ce, tp, moves, collect(up.id)[0] AS lateOn, collect(upp.number)[0] AS lateOnPhase
		OPTIONAL MATCH (dn:Story)-[:DEPENDS_ON]->(s), (dn)<-[:CONTAINS]-(dnp:Phase)
			WHERE moves AND $phase > 0 AND dnp.number < $phase
		WITH w, s, activity, n, old, waitChanged, sp, ce, tp, moves, lateOn, lateOnPhase,
			collect(dn.id)[0] AS earlyDep, collect(dnp.number)[0] AS earlyDepPhase
		WITH w, s, activity, n, old, waitChanged, sp, ce, tp, moves, lateOn, lateOnPhase, earlyDep, earlyDepPhase, CASE
			WHEN $activity IS NOT NULL AND s.status <> 'in_progress' THEN 'not started'
			WHEN $waiting IS NOT NULL AND coalesce(activity, '') <> 'waiting' THEN 'not waiting'
			WHEN $until IS NOT NULL AND coalesce(activity, '') <> 'waiting' THEN 'no wait to end'
			WHEN moves AND $phase > 0 AND tp IS NULL THEN 'no phase'
			WHEN moves AND $phase > 0 AND tp.closed_at IS NOT NULL THEN 'phase closed'
			WHEN lateOn IS NOT NULL THEN 'depends later'
			WHEN earlyDep IS NOT NULL THEN 'depended on earlier'
		END AS violation,
			$goal IS NOT NULL AND $goal <> coalesce(s.goal, '') AS goalChanged,
			$plan IS NOT NULL AND $plan <> coalesce(s.plan, '') AS planChanged
		OPTIONAL MATCH p = (d:Story)-[:DEPENDS_ON*1..]->(s)
			WHERE violation IS NULL AND (goalChanged OR planChanged)
				AND all(x IN nodes(p) WHERE x = s OR NOT x.status IN $done)
		WITH w, s, activity, n, old, waitChanged, sp, ce, tp, moves, lateOn, lateOnPhase, earlyDep, earlyDepPhase, violation, goalChanged, planChanged,
			collect(DISTINCT d) AS ds,
			CASE WHEN goalChanged AND planChanged THEN 'goal and plan' WHEN goalChanged THEN 'goal' ELSE 'plan' END AS what
		FOREACH (_ IN CASE WHEN violation IS NULL THEN [1] ELSE [] END |
			SET s.title = coalesce($title, s.title),
				s.description = coalesce($description, s.description),
				s.goal = coalesce($goal, s.goal),
				s.plan = coalesce($plan, s.plan),
				s.activity = activity,
				s.waiting_on = CASE WHEN activity = 'waiting' THEN coalesce($waiting, s.waiting_on) END,
				s.waiting_until = CASE WHEN activity <> 'waiting' THEN null WHEN $until IS NOT NULL THEN $until
					WHEN waitChanged THEN null ELSE s.waiting_until END,
				s.branch = coalesce($branch, s.branch),
				s.pr_url = coalesce($pr, s.pr_url),
				s.kind = CASE WHEN $kind IS NULL THEN s.kind WHEN $kind = '' THEN null ELSE $kind END,
				s.effort = CASE WHEN $effort IS NULL THEN s.effort WHEN $effort = 0 THEN null ELSE $effort END,
				s.auto_build = CASE WHEN $auto IS NULL THEN s.auto_build WHEN $auto THEN true END,
				s.updated_by = $actor, s.updated_at = $now
			FOREACH (__ IN CASE WHEN goalChanged OR planChanged THEN [1] ELSE [] END |
				SET s.upstream_id = null, s.upstream_at = null, w.next_log = n + size(ds))
			FOREACH (i IN range(0, size(ds) - 1) | FOREACH (d IN [ds[i]] |
				SET d.upstream_id = $id, d.upstream_at = $now
				CREATE (d)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n + i), at: $now, actor: $actor, kind: 'note',
					text: 'The ' + what + ' of ' + $id + ' changed; review this story'})))
			FOREACH (__ IN CASE WHEN moves THEN [1] ELSE [] END |
				FOREACH (e IN CASE WHEN ce IS NULL THEN [] ELSE [ce] END | DELETE e)
				FOREACH (q IN CASE WHEN tp IS NULL THEN [] ELSE [tp] END | CREATE (q)-[:CONTAINS]->(s))
				SET w.next_log = n + size(ds) + 1
				CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n + size(ds)), at: $now, actor: $actor, kind: 'note',
					text: CASE
						WHEN sp IS NULL THEN 'Moved into phase ' + toString($phase)
						WHEN tp IS NULL THEN 'Removed from phase ' + toString(sp.number)
						ELSE 'Moved from phase ' + toString(sp.number) + ' to phase ' + toString($phase) END})))
		RETURN violation, s.status AS status, [d IN ds | d.id] AS marked, old,
			moves, sp.number AS fromPhase, lateOn, lateOnPhase, earlyDep, earlyDepPhase`,
		map[string]any{"id": id, "title": opt(patch.Title), "description": opt(patch.Description),
			"goal": opt(patch.Goal), "plan": opt(patch.Plan), "activity": opt(patch.Activity),
			"waiting": opt(patch.WaitingOn), "until": opt(until), "branch": opt(patch.Branch), "pr": opt(patch.PRURL), "kind": opt(patch.Kind), "effort": effort,
			"auto": optBool(patch.AutoBuild), "phase": phase,
			"done": append(slices.Clone(complete), Closed), "actor": actor, "now": now()}, nil)
	if err != nil {
		return StoryUpdate{}, fmt.Errorf("update story: %w", err)
	}
	if !res.Next() {
		return StoryUpdate{}, refuse(NotFound, "no story %q", id)
	}
	moved, from := false, 0
	var marked, old []string
	switch r := res.Record(); str(r, "violation") {
	case "not started":
		return StoryUpdate{}, refuse(Conflict, "%s is %s; activity is set only while a story is in progress", id, label(str(r, "status")))
	case "not waiting":
		return StoryUpdate{}, refuse(Invalid, "waiting_on is set only while a story's activity is waiting")
	case "no wait to end":
		return StoryUpdate{}, refuse(Invalid, "waiting_until is set only while a story's activity is waiting")
	case "no phase":
		return StoryUpdate{}, refuse(NotFound, "no phase %d", *patch.Phase)
	case "phase closed":
		return StoryUpdate{}, refuse(Conflict, "phase %d is closed; %s cannot move into it", *patch.Phase, id)
	case "depends later":
		return StoryUpdate{}, refuse(Conflict, "%s cannot move to phase %d: it depends on %s in the later phase %d",
			id, *patch.Phase, str(r, "lateOn"), num(r, "lateOnPhase"))
	case "depended on earlier":
		return StoryUpdate{}, refuse(Conflict, "%s cannot move to phase %d: %s depends on it and is in the earlier phase %d",
			id, *patch.Phase, str(r, "earlyDep"), num(r, "earlyDepPhase"))
	default:
		moved, from = flag(r, "moves"), num(r, "fromPhase")
		marked = byNumber(strs(r, "marked"))
		for _, m := range marked {
			b.changed(nil, Change{ws, KindStory, m})
		}
		old = strs(r, "old")
	}
	s, err := story(g, id)
	if err != nil {
		return StoryUpdate{}, err
	}
	given := []struct {
		name string
		to   *string
	}{{"title", patch.Title}, {"description", patch.Description}, {"goal", patch.Goal}, {"plan", patch.Plan},
		{"activity", patch.Activity}, {"waiting_on", patch.WaitingOn}, {"branch", patch.Branch}, {"pr_url", patch.PRURL}, {"kind", patch.Kind},
		{"effort", effortText}, {"waiting_until", until}}
	changed := []string{}
	for i, f := range given {
		if f.to != nil && i < len(old) && *f.to != old[i] {
			changed = append(changed, f.name)
		}
	}
	if moved {
		changed = append(changed, "phase")
		b.changed(nil, Change{ws, KindPhase, phaseID(*patch.Phase)})
		if from != 0 {
			b.changed(nil, Change{ws, KindPhase, phaseID(from)})
		}
	}
	return StoryUpdate{Story: s, Changed: changed, Marked: marked}, nil
}

func story(g *falkordb.Graph, id string) (Story, error) {
	ss, err := stories(g, id)
	if err != nil {
		return Story{}, err
	}
	if len(ss) == 0 {
		return Story{}, refuse(NotFound, "no story %q", id)
	}
	return ss[0], nil
}

// stories reads every story in rank order, or only story id when id is set.
func stories(g *falkordb.Graph, id string) ([]Story, error) {
	res, err := g.ROQuery(`
		MATCH (s:Story) WHERE $id = '' OR s.id = $id
		OPTIONAL MATCH (rp:Repo)-[:HOLDS]->(s)
		OPTIONAL MATCH (p:Phase)-[:CONTAINS]->(s)
		OPTIONAL MATCH (rel:Release)<-[:IN_RELEASE]-(s)
		OPTIONAL MATCH (s)-[:DEPENDS_ON]->(t:Story)
		WITH s, rp, p, rel, collect(CASE WHEN NOT t.status IN $complete THEN t.id END) AS blocked_by, count(t) AS deps
		OPTIONAL MATCH (d:Story)-[:DEPENDS_ON]->(s)
		WITH s, rp, p, rel, blocked_by, deps,
			collect(CASE WHEN NOT s.status IN $complete AND d.status <> $closed THEN d.id END) AS blocks,
			deps + count(d) > 0 AS linked
		OPTIONAL MATCH (s)-[:FOUND_IN]->(fi:Story)
		WITH s, rp, p, rel, blocked_by, blocks, linked, fi
		OPTIONAL MATCH (fd:Story)-[:FOUND_IN]->(s)
		WITH s, rp, p, rel, blocked_by, blocks, linked, fi, collect(fd.id) AS found
		OPTIONAL MATCH (s)-[:HAS_ATTACHMENT]->(at:Attachment)
		WITH s, rp, p, rel, blocked_by, blocks, linked, fi, found, collect(CASE WHEN at IS NULL THEN null ELSE {id: at.id, name: at.name, type: at.type, size: at.size} END) AS attachments
		RETURN s.id AS id, rp.name AS repo, s.title AS title, s.description AS description, s.goal AS goal,
			s.plan AS plan, s.kind AS kind, s.effort AS effort, s.auto_build AS auto_build, s.taken_by AS taken_by, s.straight_in AS straight_in, fi.id AS found_in, found, attachments, s.status AS status, p.number AS phase, blocked_by, blocks, linked,
			rel.id AS release_id, rel.version AS release_version,
			s.held_from AS held_from, s.hold_reason AS hold_reason, s.activity AS activity,
			s.waiting_on AS waiting_on, s.waiting_until AS waiting_until, s.branch AS branch, s.into AS into, s.pr_url AS pr_url, s.workaround AS workaround,
			s.checks_failed AS checks_failed,
			s.created_by AS created_by, s.created_at AS created_at,
			s.moved_by AS moved_by, s.moved_at AS moved_at,
			s.updated_by AS updated_by, s.updated_at AS updated_at,
			s.upstream_id AS upstream_id, s.upstream_at AS upstream_at,
			s.q_id AS q_id, s.q_text AS q_text, s.q_options AS q_options, s.q_by AS q_by, s.q_at AS q_at,
			s.q_state AS q_state, s.q_answer AS q_answer, s.q_answered_by AS q_answered_by,
			s.q_answered_at AS q_answered_at, s.q_msg AS q_msg, s.q_shown AS q_shown
		ORDER BY s.rank`,
		map[string]any{"id": id, "complete": complete, "closed": Closed}, nil)
	if err != nil {
		return nil, fmt.Errorf("read stories: %w", err)
	}
	out := []Story{}
	for res.Next() {
		r := res.Record()
		blockedBy := byNumber(strs(r, "blocked_by"))
		var rel *ReleaseRef
		if id := str(r, "release_id"); id != "" {
			rel = &ReleaseRef{ID: id, Version: str(r, "release_version")}
		}
		var up *UpstreamRef
		if id := str(r, "upstream_id"); id != "" {
			up = &UpstreamRef{Story: id, At: str(r, "upstream_at")}
		}
		out = append(out, Story{
			ID: str(r, "id"), Repo: str(r, "repo"), Title: str(r, "title"), Description: str(r, "description"),
			Goal: str(r, "goal"), Plan: str(r, "plan"), Kind: str(r, "kind"), Effort: num(r, "effort"), AutoBuild: flag(r, "auto_build"), TakenBy: str(r, "taken_by"), StraightIn: flag(r, "straight_in"), FoundIn: str(r, "found_in"), Found: byNumber(strs(r, "found")), Status: str(r, "status"), Phase: num(r, "phase"),
			BlockedBy: blockedBy, Blocks: byNumber(strs(r, "blocks")),
			Blocked: len(blockedBy) > 0, linked: flag(r, "linked"),
			HeldFrom: str(r, "held_from"), HoldReason: str(r, "hold_reason"), Activity: str(r, "activity"),
			WaitingOn: str(r, "waiting_on"), WaitingUntil: str(r, "waiting_until"), Branch: str(r, "branch"), Into: str(r, "into"), PRURL: str(r, "pr_url"),
			ChecksFailed: str(r, "checks_failed"), Workaround: str(r, "workaround"), Release: rel,
			CreatedBy: str(r, "created_by"), CreatedAt: str(r, "created_at"),
			MovedBy: str(r, "moved_by"), MovedAt: str(r, "moved_at"),
			UpdatedBy: str(r, "updated_by"), UpdatedAt: str(r, "updated_at"), UpstreamChanged: up,
			Attachments: attachmentRefs(recordMaps(r, "attachments")), Question: questionOf(r),
		})
	}
	return out, nil
}

func byNumber(ids []string) []string {
	slices.SortFunc(ids, func(a, b string) int { return seq(a) - seq(b) })
	return ids
}

// WaitsFor is the stories blocking s, as a message names them.
func (s Story) WaitsFor() string { return list(slices.Clone(s.BlockedBy)) }

// list joins IDs for a message: "S-1", "S-1 and S-2", "S-1, S-2 and S-3".
func list(ids []string) string {
	ids = byNumber(ids)
	if len(ids) < 2 {
		return fmt.Sprint(ids[0])
	}
	out := ids[0]
	for _, id := range ids[1 : len(ids)-1] {
		out += ", " + id
	}
	return out + " and " + ids[len(ids)-1]
}

// MarkReviewed clears a story's upstream-changed mark, logging a note with the
// reason: the story was looked at and the changed plan or goal needs nothing
// from it. A story that is not marked is refused.
func (b *Board) MarkReviewed(ws, actor, id, reason string) (_ Story, err error) {
	defer func() { b.changed(err, Change{ws, KindStory, id}) }()
	if reason == "" {
		return Story{}, refuse(Invalid, "a reason is required: say what was checked or changed")
	}
	if err := plainText(reason); err != nil {
		return Story{}, err
	}
	g, err := b.workspace(ws)
	if err != nil {
		return Story{}, err
	}
	res, err := g.Query(`
		MATCH (w:Workspace), (s:Story {id: $id})
		WITH w, s, coalesce(w.next_log, 1) AS n, s.upstream_id AS up,
			CASE WHEN s.upstream_id IS NULL THEN 'unmarked' END AS violation
		FOREACH (_ IN CASE WHEN violation IS NULL THEN [1] ELSE [] END |
			SET w.next_log = n + 1, s.upstream_id = null, s.upstream_at = null
			CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n), at: $now, actor: $actor, kind: 'note',
				text: 'Reviewed after ' + up + ' changed: ' + $reason}))
		RETURN violation`,
		map[string]any{"id": id, "reason": reason, "actor": actor, "now": now()}, nil)
	if err != nil {
		return Story{}, fmt.Errorf("mark reviewed: %w", err)
	}
	if !res.Next() {
		return Story{}, refuse(NotFound, "no story %q", id)
	}
	if str(res.Record(), "violation") != "" {
		return Story{}, refuse(Conflict, "%s is not marked as upstream changed; there is nothing to review", id)
	}
	return story(g, id)
}

// optBool is a Cypher null for a value not given.
func optBool(b *bool) any {
	if b == nil {
		return nil
	}
	return *b
}
