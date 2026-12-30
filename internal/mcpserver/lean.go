package mcpserver

import "github.com/lioneljmorrison/backpack/internal/board"

// leanStory is a story as an agent reads it: only the fields that say
// something. Who made or moved it, and when, stay in the log (read_log), and
// nothing empty is sent. The HTTP routes keep answering with the full
// board.Story.
type leanStory struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Goal        string `json:"goal,omitempty"`
	Plan        string `json:"plan,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Effort      int    `json:"effort,omitempty"`
	AutoBuild   bool   `json:"auto_build,omitempty"`
	TakenBy     string `json:"taken_by,omitempty"`
	FoundIn     string `json:"found_in,omitempty"`
	StraightIn  bool   `json:"straight_in,omitempty"`
	Phase       int    `json:"phase,omitempty"`
	// Repo is sent only when the workspace has several repositories.
	Repo   string `json:"repo,omitempty"`
	Status string `json:"status"`
	// Blocked is sent only when true.
	Blocked         bool                  `json:"blocked,omitempty"`
	BlockedBy       []string              `json:"blocked_by,omitempty"`
	Blocks          []string              `json:"blocks,omitempty"`
	Found           []string              `json:"found,omitempty"`
	HeldFrom        string                `json:"held_from,omitempty"`
	HoldReason      string                `json:"hold_reason,omitempty"`
	Activity        string                `json:"activity,omitempty"`
	WaitingOn       string                `json:"waiting_on,omitempty"`
	WaitingUntil    string                `json:"waiting_until,omitempty"`
	Branch          string                `json:"branch,omitempty"`
	Into            string                `json:"into,omitempty"`
	PRURL           string                `json:"pr_url,omitempty"`
	Workaround      string                `json:"workaround,omitempty"`
	Release         *board.ReleaseRef     `json:"release,omitempty"`
	UpstreamChanged *board.UpstreamRef    `json:"upstream_changed,omitempty"`
	Attachments     []board.AttachmentRef `json:"attachments,omitempty"`
	Question        *leanQuestion         `json:"question,omitempty"`
}

// leanQuestion is a story's question without who asked and answered, when,
// and anything of Telegram's. It is read-only here: questions are asked and
// answered over HTTP.
type leanQuestion struct {
	Text    string   `json:"text"`
	Options []string `json:"options"`
	State   string   `json:"state"`
	Answer  string   `json:"answer,omitempty"`
}

// lean is the agent's view of s.
func lean(s board.Story) leanStory {
	var q *leanQuestion
	if s.Question != nil {
		q = &leanQuestion{Text: s.Question.Text, Options: s.Question.Options, State: s.Question.State, Answer: s.Question.Answer}
	}
	return leanStory{Question: q,
		ID: s.ID, Title: s.Title, Description: s.Description, Goal: s.Goal, Plan: s.Plan, Kind: s.Kind, Effort: s.Effort, AutoBuild: s.AutoBuild, TakenBy: s.TakenBy, FoundIn: s.FoundIn, StraightIn: s.StraightIn, Found: s.Found,
		Phase: s.Phase, Status: s.Status, Blocked: s.Blocked, BlockedBy: s.BlockedBy, Blocks: s.Blocks,
		HeldFrom: s.HeldFrom, HoldReason: s.HoldReason, Activity: s.Activity, WaitingOn: s.WaitingOn, WaitingUntil: s.WaitingUntil,
		Branch: s.Branch, Into: s.Into, PRURL: s.PRURL, Workaround: s.Workaround,
		Release: s.Release, UpstreamChanged: s.UpstreamChanged, Attachments: s.Attachments,
	}
}

// inRepo labels the story with its repository, when the workspace has several.
func (l leanStory) inRepo(s board.Story, several bool) leanStory {
	if several {
		l.Repo = s.Repo
	}
	return l
}

// Lists answer summaries: an id, a name, the state and one useful detail.
// The single-item read (get_idea, get_release, get_story) has the rest, and
// the HTTP routes keep every field.

type ideaSummary struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"`
}

func ideaSummaries(is []board.Idea) []ideaSummary {
	out := make([]ideaSummary, 0, len(is))
	for _, i := range is {
		out = append(out, ideaSummary{ID: i.ID, Title: i.Title, State: i.State})
	}
	return out
}

type goalSummary struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Met  bool   `json:"met"`
}

// phaseSummary leaves out who and when. The description stays, when there is
// one: there is no single-phase read over MCP, and it carries decisions.
type phaseSummary struct {
	Number          int           `json:"number"`
	Title           string        `json:"title"`
	Description     string        `json:"description,omitempty"`
	Complete        bool          `json:"complete"`
	StoriesComplete int           `json:"stories_complete"`
	StoriesTotal    int           `json:"stories_total"`
	Goals           []goalSummary `json:"goals"`
	// GoalsMetEarly is sent only when true.
	GoalsMetEarly bool `json:"goals_met_early,omitempty"`
	// Closed is sent only when true.
	Closed      bool                  `json:"closed,omitempty"`
	Attachments []board.AttachmentRef `json:"attachments,omitempty"`
}

func phaseSummaries(ps []board.Phase) []phaseSummary {
	out := make([]phaseSummary, 0, len(ps))
	for _, p := range ps {
		gs := make([]goalSummary, 0, len(p.Goals))
		for _, g := range p.Goals {
			gs = append(gs, goalSummary{ID: g.ID, Text: g.Text, Met: g.Met})
		}
		out = append(out, phaseSummary{Number: p.Number, Title: p.Title, Description: p.Description, Complete: p.Complete,
			StoriesComplete: p.StoriesComplete, StoriesTotal: p.StoriesTotal, Goals: gs, GoalsMetEarly: p.GoalsMetEarly, Closed: p.Closed, Attachments: p.Attachments})
	}
	return out
}

// releaseSummary carries how many stories shipped, not which.
type releaseSummary struct {
	ID string `json:"id"`
	// Repo labels the release, only when the workspace has several repositories.
	Repo    string `json:"repo,omitempty"`
	Version string `json:"version"`
	Tag     string `json:"tag"`
	Stories int    `json:"stories"`
}

func releaseSummaries(rs []board.Release, several bool) []releaseSummary {
	out := make([]releaseSummary, 0, len(rs))
	for _, r := range rs {
		x := releaseSummary{ID: r.ID, Version: r.Version, Tag: r.Tag, Stories: len(r.Stories)}
		if several {
			x.Repo = r.Repo
		}
		out = append(out, x)
	}
	return out
}

// leanRelease is a release read as a changelog: its stories in the lean form
// and no who-and-when, like the story itself.
type leanRelease struct {
	ID string `json:"id"`
	// Repo labels the release, only when the workspace has several repositories.
	Repo    string      `json:"repo,omitempty"`
	Version string      `json:"version"`
	Tag     string      `json:"tag"`
	Commit  string      `json:"commit,omitempty"`
	Notes   string      `json:"notes,omitempty"`
	Stories []leanStory `json:"stories"`
}

func leanReleaseOf(d board.ReleaseDetail, several bool) leanRelease {
	ss := make([]leanStory, 0, len(d.Entries))
	for _, s := range d.Entries {
		ss = append(ss, lean(s).inRepo(s, several))
	}
	l := leanRelease{ID: d.ID, Version: d.Version, Tag: d.Tag, Commit: d.Commit, Notes: d.Notes, Stories: ss}
	if several {
		l.Repo = d.Repo
	}
	return l
}

type workspaceSummary struct {
	Slug            string       `json:"slug"`
	Name            string       `json:"name"`
	Repos           []board.Repo `json:"repos"`
	HasReleaseStage bool         `json:"has_release_stage"`
}

func workspaceSummaries(ws []board.Workspace) []workspaceSummary {
	out := make([]workspaceSummary, 0, len(ws))
	for _, w := range ws {
		out = append(out, workspaceSummary{Slug: w.Slug, Name: w.Name, Repos: w.Repos, HasReleaseStage: w.HasReleaseStage})
	}
	return out
}

type branchSummary struct {
	Name string `json:"name"`
	// Repo labels the branch, only when the list spans several repositories.
	Repo    string `json:"repo,omitempty"`
	Into    string `json:"into,omitempty"`
	Alias   string `json:"alias,omitempty"`
	Release bool   `json:"release"`
}

func branchSummaries(bs []board.Branch) []branchSummary {
	out := make([]branchSummary, 0, len(bs))
	several := false
	for _, b := range bs {
		several = several || b.Repo != bs[0].Repo
	}
	for _, b := range bs {
		s := branchSummary{Name: b.Name, Into: b.Into, Alias: b.Alias, Release: b.Release}
		if several {
			s.Repo = b.Repo
		}
		out = append(out, s)
	}
	return out
}

// leanContext is a story's neighbourhood as an agent reads it: the board's
// summaries with every empty section left out.
type leanContext struct {
	ID           string                `json:"id"`
	Title        string                `json:"title"`
	Status       string                `json:"status"`
	Phase        *board.ContextPhase   `json:"phase,omitempty"`
	Idea         *board.ContextIdea    `json:"idea,omitempty"`
	DependsOn    []leanLink            `json:"depends_on,omitempty"`
	DependedOnBy []leanLink            `json:"depended_on_by,omitempty"`
	FoundIn      *board.ContextStory   `json:"found_in,omitempty"`
	Found        []board.ContextStory  `json:"found,omitempty"`
	Bugs         []board.ContextBug    `json:"bugs,omitempty"`
	Attachments  []board.AttachmentRef `json:"attachments,omitempty"`
}

type leanLink struct {
	ID        string                  `json:"id"`
	Title     string                  `json:"title"`
	Status    string                  `json:"status"`
	Decisions []board.ContextDecision `json:"decisions,omitempty"`
}

func leanContextOf(c board.StoryContext) leanContext {
	return leanContext{ID: c.ID, Title: c.Title, Status: c.Status, Phase: c.Phase, Idea: c.Idea,
		DependsOn: leanLinks(c.DependsOn), DependedOnBy: leanLinks(c.DependedOnBy),
		FoundIn: c.FoundIn, Found: c.Found, Bugs: c.Bugs, Attachments: c.Attachments}
}

func leanLinks(ls []board.ContextLink) []leanLink {
	var out []leanLink
	for _, l := range ls {
		out = append(out, leanLink{ID: l.ID, Title: l.Title, Status: l.Status, Decisions: l.Decisions})
	}
	return out
}
