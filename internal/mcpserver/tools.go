package mcpserver

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lioneljmorrison/backpack/internal/auth"
	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/search"
)

type tools struct {
	b *board.Board
	x *search.Index
}

// in is what every tool needs: the workspace it acts on.
type in struct {
	Workspace string `json:"workspace"`
}

// storyIn names a story.
type storyIn struct {
	in
	ID string `json:"id"`
}

// position places a story directly before or after another; with neither,
// at the bottom of the backlog.
// listReleasesIn narrows the list to one repository when it names one.
type listReleasesIn struct {
	in
	repoIn
}

type releaseIn struct {
	in
	ID string `json:"id"`
}

type position struct {
	Before string `json:"before,omitempty" jsonschema:"before this story"`
	After  string `json:"after,omitempty" jsonschema:"after this story"`
}

type addStoryIn struct {
	in
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Goal        string `json:"goal,omitempty"`
	Plan        string `json:"plan,omitempty"`
	Kind        string `json:"kind,omitempty" jsonschema:"bug"`
	Effort      int    `json:"effort,omitempty" jsonschema:"1, 2, 3, 5, 8 or 13"`
	FoundIn     string `json:"found_in,omitempty" jsonschema:"story it was found in"`
	Phase       int    `json:"phase,omitempty" jsonschema:"phase number; move it later with update_story"`
	Repo        string `json:"repo,omitempty" jsonschema:"repository, fixed; needed when there are several"`
	Reasoning   string `json:"reasoning" jsonschema:"why this spot"`
	position
}

// addBugFixIn is add_story's fields plus the fix and the three claims. The
// claims are required, so one left out is refused by the schema; a false one
// is refused by the board.
type addBugFixIn struct {
	addStoryIn
	Fix              string `json:"fix" jsonschema:"the fix, in a sentence"`
	NoDesignChoice   bool   `json:"no_design_choice" jsonschema:"claim: the fix needs no design choice"`
	NoContractChange bool   `json:"no_contract_change" jsonschema:"claim: it changes no API or tool contract"`
	NothingElse      bool   `json:"nothing_else" jsonschema:"claim: it changes nothing else"`
}

type updateStoryIn struct {
	storyIn
	Title        *string `json:"title,omitempty"`
	Description  *string `json:"description,omitempty"`
	Goal         *string `json:"goal,omitempty"`
	Plan         *string `json:"plan,omitempty"`
	Activity     *string `json:"activity,omitempty" jsonschema:"planning, building, testing or waiting"`
	WaitingOn    *string `json:"waiting_on,omitempty" jsonschema:"what it waits on"`
	WaitingUntil *string `json:"waiting_until,omitempty" jsonschema:"when the wait ends, RFC 3339"`
	Branch       *string `json:"branch,omitempty"`
	PRURL        *string `json:"pr_url,omitempty"`
	Kind         *string `json:"kind,omitempty" jsonschema:"bug; empty clears"`
	Effort       *int    `json:"effort,omitempty" jsonschema:"1, 2, 3, 5, 8 or 13; 0 clears"`
	Phase        *int    `json:"phase,omitempty" jsonschema:"phase number; 0 removes it"`
}

type markReviewedIn struct {
	storyIn
	Reason string `json:"reason" jsonschema:"what was checked or changed"`
}

type moveStoryIn struct {
	storyIn
	position
}

// repoIn names the repository a branch tool is for. It can be left out when
// the workspace has one.
type repoIn struct {
	Repo string `json:"repo,omitempty" jsonschema:"repository; needed when the workspace has several"`
}

// whatsNextIn narrows the answer to one repository when it names one.
type whatsNextIn struct {
	in
	Repo string `json:"repo,omitempty" jsonschema:"only this repository's"`
}

// whereIn narrows only the next stories to one repository when it names one.
type whereIn struct {
	in
	Repo string `json:"repo,omitempty" jsonschema:"only this repository's next stories"`
}

type listBranchesIn struct {
	in
	repoIn
}

type mergeBranchIn struct {
	in
	repoIn
	Branch string `json:"branch" jsonschema:"the branch that was merged, such as dev"`
	Commit string `json:"commit" jsonschema:"the merge commit"`
}

type cutReleaseIn struct {
	in
	Version string `json:"version" jsonschema:"version, such as v1.0.0"`
	Tag     string `json:"tag" jsonschema:"git tag"`
	Repo    string `json:"repo,omitempty" jsonschema:"repository; needed when there are several"`
	Commit  string `json:"commit,omitempty" jsonschema:"commit the tag points at"`
	Notes   string `json:"notes,omitempty" jsonschema:"release notes"`
}

type addRepoIn struct {
	in
	Name string `json:"name" jsonschema:"1-64 lowercase letters, digits, single hyphens"`
	URL  string `json:"url,omitempty" jsonschema:"where it lives"`
}

type addBranchIn struct {
	in
	repoIn
	Name  string `json:"name" jsonschema:"no whitespace, max 100 characters"`
	Into  string `json:"into" jsonschema:"existing branch it merges into"`
	Alias string `json:"alias,omitempty" jsonschema:"web column heading, max 100 characters"`
}

type removeBranchIn struct {
	in
	repoIn
	Branch string `json:"branch" jsonschema:"branch name"`
}

type updateBranchIn struct {
	in
	repoIn
	Branch string  `json:"branch" jsonschema:"current branch name"`
	Name   *string `json:"name,omitempty" jsonschema:"new name: no whitespace, max 100 characters"`
	Alias  *string `json:"alias,omitempty" jsonschema:"column heading on the web board, max 100 characters; empty clears"`
	Into   *string `json:"into,omitempty" jsonschema:"existing branch it merges into from now on"`
}

type setStatusIn struct {
	storyIn
	To         string `json:"to" jsonschema:"proposed, backlog, in_progress, in_review, merged, on_hold or closed"`
	Branch     string `json:"branch,omitempty" jsonschema:"task branch, when starting"`
	PRURL      string `json:"pr_url,omitempty" jsonschema:"PR link, when opening review"`
	Commit     string `json:"commit,omitempty" jsonschema:"merge commit, when merging"`
	Into       string `json:"into,omitempty" jsonschema:"branch merged into, when merging; default: the first (such as dev)"`
	Reason     string `json:"reason,omitempty" jsonschema:"required for on_hold and closed"`
	Workaround string `json:"workaround,omitempty" jsonschema:"how a blocked story goes ahead"`
}

type logIn struct {
	storyIn
	Kind     string `json:"kind" jsonschema:"note (text), decision (text, reason), commit (commit), pr (pr_url) or correction (text, corrects)"`
	Text     string `json:"text,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Commit   string `json:"commit,omitempty"`
	PRURL    string `json:"pr_url,omitempty"`
	Corrects string `json:"corrects,omitempty" jsonschema:"entry id corrected, such as L-3"`
}

type dependencyIn struct {
	storyIn
	On string `json:"on" jsonschema:"story it depends on"`
}

type addPhaseIn struct {
	in
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

type addGoalIn struct {
	in
	Phase int    `json:"phase"`
	Text  string `json:"text"`
}

type markGoalMetIn struct {
	in
	ID  string `json:"id"`
	Met bool   `json:"met" jsonschema:"true: met; false: not met"`
}

type updatePhaseIn struct {
	in
	Number      int     `json:"number"`
	Title       *string `json:"title,omitempty" jsonschema:"new title; not empty"`
	Description *string `json:"description,omitempty" jsonschema:"new description; empty clears"`
	Closed      *bool   `json:"closed,omitempty" jsonschema:"true closes, false reopens"`
}

type updateGoalIn struct {
	in
	ID   string `json:"id"`
	Text string `json:"text" jsonschema:"new text; not empty"`
}

// readLogIn names what to read the log of: a story or a goal by id, or a
// phase by number.
type readLogIn struct {
	in
	ID    string `json:"id,omitempty" jsonschema:"story id, or goal id such as G-2"`
	Phase int    `json:"phase,omitempty" jsonschema:"phase number; not with id"`
}

// eventsIn is what list_events takes: the workspace, and at most one of
// three ways to go beyond the latest page.
type eventsIn struct {
	in
	Before string `json:"before,omitempty" jsonschema:"position (L-41, S-3): the 20 before it"`
	After  string `json:"after,omitempty" jsonschema:"position: every event from its second on"`
	Since  string `json:"since,omitempty" jsonschema:"RFC 3339 time or date: every event from then"`
}

// ideaIn names an idea.
type ideaIn struct {
	in
	ID string `json:"id"`
}

// ideaPosition places an idea directly before or after another; with
// neither, at the bottom of the ideas list.
type ideaPosition struct {
	Before string `json:"before,omitempty" jsonschema:"before this idea"`
	After  string `json:"after,omitempty" jsonschema:"after this idea"`
}

type addIdeaIn struct {
	in
	Title   string `json:"title"`
	Context string `json:"context,omitempty" jsonschema:"notes, links, background"`
	ideaPosition
}

type updateIdeaIn struct {
	ideaIn
	Title   *string `json:"title,omitempty"`
	Context *string `json:"context,omitempty"`
}

type moveIdeaIn struct {
	ideaIn
	ideaPosition
}

type searchIn struct {
	in
	Query string `json:"query" jsonschema:"keywords or plain language"`
	Story string `json:"story,omitempty" jsonschema:"story id: look near it first"`
}

type refineIdeaIn struct {
	ideaIn
	Stories []string `json:"stories,omitempty" jsonschema:"story ids it became"`
	Phase   int      `json:"phase,omitempty" jsonschema:"phase number it became"`
}

type dropIdeaIn struct {
	ideaIn
	Reason string `json:"reason" jsonschema:"why it is dropped"`
}

func addTools(s *mcp.Server, t tools) {
	r := &registry{s: s, steps: map[string]stepFunc{}}
	tool(s, "list_workspaces", "Every workspace: slug, name, repositories (name and URL).", t.listWorkspaces)
	laterRead(r, "list_branches", "The branches in merge order. Each has the branch it merges into.", t.listBranches)
	tool(s, "whats_next", "The top ready backlog story of the current phase, else the highest-ranked one, in full. Null when none is ready.", t.whatsNext)
	tool(s, "where_are_we", "Where the project stands in brief: phase, questions awaiting a person, in progress, in review, on hold, awaiting release, next up (current phase first), proposals.", t.whereAreWe)
	mcp.AddTool(s, &mcp.Tool{Name: "get_attachment", Description: "A file kept on a story, idea or phase, by id (A-n). Markdown as text, an image as an image."}, t.getAttachment)
	tool(s, "get_story", "One story: status, what blocks it and what it blocks.", t.getStory)
	laterRead(r, "get_context", "A story's neighbourhood in summaries. Phase and goals, source idea, dependencies and dependents (finished too) with recent decisions, found-in, found, open bugs. Detail: get_story, read_log.", t.getContext)
	write(r, "add_story", "Propose a story, ranked before or after another (default: bottom). It stays proposed until a person approves it. Answers with id and status.", t.addStory)
	write(r, "update_story", "Change a story's fields, or move it between phases; others stay. A new goal or plan marks dependents upstream changed. Answers with id, fields changed and stories marked.", t.updateStory)
	later(r, "add_bug_fix", "Add a clear-fix bug, no approval. Needs kind bug, found_in, the fix, all three claims true, no phase or found_in's, and before or after with reasoning; else refused. Answers with id and status.", t.addBugFix)
	later(r, "mark_reviewed", "Clear a story's upstream-changed mark once checked. Needs a reason. Answers with id.", t.markReviewed)
	later(r, "move_story", "Move a story before or after another, or to the bottom. Answers with id.", t.moveStory)
	write(r, "set_status", "Move a story one column forward, or back before merged; or on_hold, or closed (final). Approve a proposal with backlog. Released comes only from cut_release. Answers with id and status.", t.setStatus)
	later(r, "merge_branch", "Record a branch merged into its target at a commit; its merged stories move on. Answers with the story ids moved.", t.mergeBranch)
	later(r, "cut_release", "Record a release (version, git tag, optional commit and notes). Stories the repository has merged into its release branch become Released. Answers with id, version and story count.", t.cutRelease)
	laterRead(r, "list_releases", "Every release, newest first: id, version, tag, story count. repo narrows it to one repository.", t.listReleases)
	laterRead(r, "get_release", "One release by id (R-n), with its stories in delivery order.", t.getRelease)
	later(r, "add_repo", "Add a repository, main alone to start. Shape it with add_branch. Answers with name.", t.addRepo)
	laterRead(r, "list_repos", "The repositories. Each has a name and URL.", t.listRepos)
	later(r, "add_branch", "Add a branch merging into an existing one. Such as staging into main. Answers with name and target.", t.addBranch)
	later(r, "update_branch", "Change a branch's name, alias (web column heading) or merge target. Others stay. Answers with name and fields changed.", t.updateBranch)
	write(r, "log", "Add an entry to a story's log. Entries are never edited; fix with a correction. Answers with entry id.", t.log)
	laterRead(r, "read_log", "The log of a story or goal (id) or a phase (phase), oldest first.", t.readLog)
	laterRead(r, "list_events", "The latest events, however old. One line each, oldest first: decisions, merges, holds, closes, releases, stories and ideas added. Each starts with its position: before pages back 20, after gives all since one, since all from an RFC 3339 date.", t.listEvents)
	write(r, "add_dependency", "Record that a story can't be done until another is complete. Answers with id and whether it is blocked.", t.addDependency)
	later(r, "remove_branch", "Remove a branch nothing refers to. The refusal names what still does.", t.removeBranch)
	later(r, "remove_dependency", "Remove a story's dependency on another.", t.removeDependency)
	laterRead(r, "list_phases", "Every phase in order: title, description, completion, closed, goals, attachments.", t.listPhases)
	later(r, "add_phase", "Add a phase after the last. Answers with its number.", t.addPhase)
	later(r, "add_goal", "Add a goal to a phase. Answers with id and whether met.", t.addGoal)
	later(r, "update_phase", "Edit a phase's title, description or closed; others stay. Answers with its number.", t.updatePhase)
	later(r, "update_goal", "Change a goal's text. Answers with id.", t.updateGoal)
	later(r, "mark_goal_met", "Mark a goal met, or not met. Answers with id and whether met.", t.markGoalMet)
	write(r, "add_idea", "Add an idea: a rough thought, not yet work, outside the backlog. Give it context. Then break it into proposed stories yourself and refine it. Answers with id and state.", t.addIdea)
	laterRead(r, "list_ideas", "The open ideas, top first: id, title, state.", t.listIdeas)
	laterRead(r, "get_idea", "One idea, with its context. Also what it became or why it was dropped.", t.getIdea)
	later(r, "update_idea", "Change an open idea's title or context; others stay. Answers with id and state.", t.updateIdea)
	later(r, "move_idea", "Move an open idea before or after another, or to the bottom. Answers with id and state.", t.moveIdea)
	later(r, "refine_idea", "Close an idea, linking the stories and phase it became (add them first). Propose the stories yourself, a phase and goals if needed, then refine. Answers with id and state.", t.refineIdea)
	later(r, "drop_idea", "Close an idea that became nothing, with a reason. Answers with id and state.", t.dropIdea)
	later(r, "attach_markdown", "Attach a markdown note to an item. Answers with the attachment.", t.attachMarkdown)
	later(r, "remove_attachment", "Remove a file for good. Answers with id.", t.removeAttachment)
	tool(s, "search", "Check whether a story, idea or phase already covers something, by keyword and meaning, closed included. Up to ten, best first. With story, looks near it first and says the scope.", t.search)
	tool(s, "actions", "Rarer actions: branches, releases, phases, goals, ideas, logs, attachments. No name lists them; a name gives its arguments. A name with args runs a read (list_*, get_*, read_log) here. A change runs through batch.", actions(r))
	tool(s, "batch", "Many board changes in one call: each action names a changing tool and its arguments. It also runs the rarer changes actions lists (branches, releases, phases, goals, ideas, attachments). In order; a failure doesn't stop the rest. Up to 100; no reads.", batch(r.steps))
}

func (t tools) search(ctx context.Context, a searchIn) (any, error) {
	if a.Story != "" {
		rs, scope, err := t.x.SearchNear(ctx, a.Workspace, a.Query, a.Story)
		return map[string]any{"results": rs, "scope": scope}, err
	}
	rs, err := t.x.Search(ctx, a.Workspace, a.Query)
	return map[string]any{"results": rs}, err
}

func actor(ctx context.Context) string {
	a, _ := auth.ActorFrom(ctx)
	return a
}

// listWorkspaces is the one tool that takes no workspace.
func (t tools) listWorkspaces(_ context.Context, _ struct{}) (any, error) {
	ws, err := t.b.Workspaces()
	return map[string]any{"workspaces": workspaceSummaries(ws)}, err
}

func (t tools) listBranches(_ context.Context, a listBranchesIn) (any, error) {
	bs, err := t.b.Branches(a.Workspace, a.Repo)
	return map[string]any{"branches": branchSummaries(bs)}, err
}

func (t tools) whatsNext(_ context.Context, a whatsNextIn) (any, error) {
	s, err := t.b.Next(a.Workspace, a.Repo)
	if err != nil || s == nil {
		return map[string]any{"story": nil}, err
	}
	several, err := t.severalRepos(a.Workspace)
	if err != nil {
		return nil, err
	}
	return map[string]any{"story": lean(*s).inRepo(*s, several)}, nil
}

func (t tools) whereAreWe(_ context.Context, a whereIn) (any, error) {
	w, err := t.b.WhereFor(a.Workspace, a.Repo)
	if err != nil {
		return nil, err
	}
	return plain(w.Text()), nil
}

// listEvents answers the lines as they are; a page with nothing says so.
func (t tools) listEvents(_ context.Context, a eventsIn) (any, error) {
	evs, err := t.b.Events(a.Workspace, board.EventsQuery{Before: a.Before, After: a.After, Since: a.Since})
	if err != nil {
		return nil, err
	}
	if len(evs) == 0 {
		switch {
		case a.Before != "":
			return plain("Nothing before " + a.Before + "."), nil
		case a.After != "":
			return plain("Nothing after " + a.After + "."), nil
		case a.Since != "":
			return plain("Nothing since " + a.Since + "."), nil
		}
		return plain("Nothing has happened yet."), nil
	}
	lines := make([]string, len(evs))
	for i, e := range evs {
		lines[i] = e.Line
	}
	return plain(strings.Join(lines, "\n")), nil
}

func (t tools) getStory(_ context.Context, a storyIn) (any, error) {
	s, err := t.b.Story(a.Workspace, a.ID)
	if err != nil {
		return nil, err
	}
	several, err := t.severalRepos(a.Workspace)
	if err != nil {
		return nil, err
	}
	return lean(s).inRepo(s, several), nil
}

func (t tools) getContext(_ context.Context, a storyIn) (any, error) {
	c, err := t.b.Context(a.Workspace, a.ID)
	if err != nil {
		return nil, err
	}
	return leanContextOf(c), nil
}

func (t tools) addStory(ctx context.Context, a addStoryIn) (any, error) {
	return t.add(ctx, a, nil)
}

// addBugFix is add_story for a bug with a clear fix: into the backlog, or
// refused.
func (t tools) addBugFix(ctx context.Context, a addBugFixIn) (any, error) {
	return t.add(ctx, a.addStoryIn, &board.StraightIn{Fix: a.Fix, NoDesignChoice: a.NoDesignChoice,
		NoContractChange: a.NoContractChange, NothingElse: a.NothingElse})
}

func (t tools) add(ctx context.Context, a addStoryIn, straight *board.StraightIn) (any, error) {
	s, err := t.b.AddStory(a.Workspace, actor(ctx), board.NewStory{Title: a.Title, Description: a.Description,
		Goal: a.Goal, Plan: a.Plan, Kind: a.Kind, Effort: a.Effort, FoundIn: a.FoundIn, Repo: a.Repo, Phase: a.Phase, Proposed: straight == nil,
		Reasoning: a.Reasoning, Position: board.Position(a.position), StraightIn: straight})
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": s.ID, "status": s.Status}, nil
}

func (t tools) updateStory(ctx context.Context, a updateStoryIn) (any, error) {
	u, err := t.b.UpdateStoryDetail(a.Workspace, actor(ctx), a.ID, board.StoryPatch{Title: a.Title,
		Description: a.Description, Goal: a.Goal, Plan: a.Plan, Activity: a.Activity, WaitingOn: a.WaitingOn, WaitingUntil: a.WaitingUntil,
		Branch: a.Branch, PRURL: a.PRURL, Kind: a.Kind, Effort: a.Effort, Phase: a.Phase})
	if err != nil {
		return nil, err
	}
	out := map[string]any{"id": u.Story.ID, "changed": u.Changed}
	if len(u.Marked) > 0 {
		out["marked"] = u.Marked
	}
	return out, nil
}

func (t tools) markReviewed(ctx context.Context, a markReviewedIn) (any, error) {
	s, err := t.b.MarkReviewed(a.Workspace, actor(ctx), a.ID, a.Reason)
	return map[string]any{"id": s.ID}, err
}

func (t tools) moveStory(ctx context.Context, a moveStoryIn) (any, error) {
	s, err := t.b.MoveStory(a.Workspace, actor(ctx), a.ID, board.Position(a.position))
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": s.ID}, nil
}

func (t tools) setStatus(ctx context.Context, a setStatusIn) (any, error) {
	s, err := t.b.SetStatus(a.Workspace, actor(ctx), a.ID, board.StatusChange{To: a.To, Branch: a.Branch,
		PRURL: a.PRURL, Commit: a.Commit, Into: a.Into, Reason: a.Reason, Workaround: a.Workaround})
	if err != nil {
		return nil, err
	}
	out := map[string]any{"id": s.ID, "status": s.Status}
	if a.To == board.Merged {
		out["into"] = s.Into
	}
	return out, nil
}

func (t tools) mergeBranch(ctx context.Context, a mergeBranchIn) (any, error) {
	moved, err := t.b.MergeBranch(a.Workspace, actor(ctx), a.Repo, a.Branch, a.Commit)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(moved))
	for i, s := range moved {
		ids[i] = s.ID
	}
	return map[string]any{"stories": ids}, nil
}

// severalRepos says whether the workspace has more than one repository, which
// is when release answers say which one a release belongs to.
func (t tools) severalRepos(ws string) (bool, error) {
	rs, err := t.b.Repos(ws)
	return len(rs) > 1, err
}

func (t tools) cutRelease(ctx context.Context, a cutReleaseIn) (any, error) {
	r, err := t.b.CutRelease(a.Workspace, actor(ctx), board.NewRelease{Repo: a.Repo, Version: a.Version, Tag: a.Tag, Commit: a.Commit, Notes: a.Notes})
	if err != nil {
		return nil, err
	}
	out := map[string]any{"id": r.ID, "version": r.Version, "stories": len(r.Stories)}
	if several, err := t.severalRepos(a.Workspace); err != nil {
		return nil, err
	} else if several {
		out["repo"] = r.Repo
	}
	return out, nil
}

func (t tools) listReleases(_ context.Context, a listReleasesIn) (any, error) {
	rs, err := t.b.ListReleases(a.Workspace, a.Repo)
	if err != nil {
		return nil, err
	}
	several, err := t.severalRepos(a.Workspace)
	if err != nil {
		return nil, err
	}
	return map[string]any{"releases": releaseSummaries(rs, several)}, nil
}

func (t tools) getRelease(_ context.Context, a releaseIn) (any, error) {
	d, err := t.b.GetRelease(a.Workspace, a.ID)
	if err != nil {
		return nil, err
	}
	several, err := t.severalRepos(a.Workspace)
	if err != nil {
		return nil, err
	}
	return leanReleaseOf(d, several), nil
}

func (t tools) addRepo(ctx context.Context, a addRepoIn) (any, error) {
	r, err := t.b.AddRepo(a.Workspace, actor(ctx), board.Repo{Name: a.Name, URL: a.URL})
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": r.Name}, nil
}

func (t tools) listRepos(_ context.Context, a in) (any, error) {
	rs, err := t.b.Repos(a.Workspace)
	return map[string]any{"repos": rs}, err
}

func (t tools) addBranch(ctx context.Context, a addBranchIn) (any, error) {
	br, err := t.b.AddBranch(a.Workspace, actor(ctx), board.Branch{Name: a.Name, Into: a.Into, Alias: a.Alias, Repo: a.Repo})
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": br.Name, "into": br.Into}, nil
}

func (t tools) removeBranch(ctx context.Context, a removeBranchIn) (any, error) {
	err := t.b.RemoveBranch(a.Workspace, actor(ctx), a.Repo, a.Branch)
	return map[string]any{"removed": true}, err
}

func (t tools) updateBranch(ctx context.Context, a updateBranchIn) (any, error) {
	br, changed, err := t.b.UpdateBranchDetail(a.Workspace, actor(ctx), a.Repo, a.Branch, board.BranchPatch{Name: a.Name, Alias: a.Alias, Into: a.Into})
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": br.Name, "changed": changed}, nil
}

func (t tools) log(ctx context.Context, a logIn) (any, error) {
	e, err := t.b.AddLogEntry(a.Workspace, actor(ctx), a.ID, board.NewLogEntry{Kind: a.Kind, Text: a.Text,
		Reason: a.Reason, Commit: a.Commit, PRURL: a.PRURL, Corrects: a.Corrects})
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": e.ID}, nil
}

func (t tools) readLog(_ context.Context, a readLogIn) (any, error) {
	var l []board.LogEntry
	var err error
	switch {
	case a.ID != "" && a.Phase != 0:
		return nil, &board.Error{Kind: board.Invalid, Msg: "give id or phase, not both"}
	case a.Phase != 0:
		l, err = t.b.PhaseLog(a.Workspace, a.Phase)
	case strings.HasPrefix(a.ID, "G-"):
		l, err = t.b.GoalLog(a.Workspace, a.ID)
	case a.ID != "":
		l, err = t.b.Log(a.Workspace, a.ID)
	default:
		return nil, &board.Error{Kind: board.Invalid, Msg: "give the id of a story or goal, or the number of a phase"}
	}
	return map[string]any{"entries": l}, err
}

func (t tools) addDependency(ctx context.Context, a dependencyIn) (any, error) {
	s, err := t.b.AddDependency(a.Workspace, actor(ctx), a.ID, a.On)
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": s.ID, "blocked": s.Blocked}, nil
}

func (t tools) removeDependency(ctx context.Context, a dependencyIn) (any, error) {
	err := t.b.RemoveDependency(a.Workspace, actor(ctx), a.ID, a.On)
	return map[string]any{"removed": true}, err
}

func (t tools) listPhases(_ context.Context, a in) (any, error) {
	ps, err := t.b.Phases(a.Workspace)
	return map[string]any{"phases": phaseSummaries(ps)}, err
}

func (t tools) addPhase(ctx context.Context, a addPhaseIn) (any, error) {
	p, err := t.b.AddPhase(a.Workspace, actor(ctx), a.Title, a.Description)
	if err != nil {
		return nil, err
	}
	return map[string]any{"number": p.Number}, nil
}

func (t tools) addGoal(ctx context.Context, a addGoalIn) (any, error) {
	g, err := t.b.AddGoal(a.Workspace, actor(ctx), a.Phase, a.Text)
	if err != nil {
		return nil, err
	}
	return goalAnswer(g), nil
}

func (t tools) updatePhase(ctx context.Context, a updatePhaseIn) (any, error) {
	p, err := t.b.UpdatePhase(a.Workspace, actor(ctx), a.Number, board.PhasePatch{Title: a.Title, Description: a.Description, Closed: a.Closed})
	return map[string]any{"number": p.Number}, err
}

func (t tools) updateGoal(ctx context.Context, a updateGoalIn) (any, error) {
	g, err := t.b.UpdateGoal(a.Workspace, actor(ctx), a.ID, a.Text)
	return map[string]any{"id": g.ID}, err
}

func (t tools) markGoalMet(ctx context.Context, a markGoalMetIn) (any, error) {
	g, err := t.b.SetGoalMet(a.Workspace, actor(ctx), a.ID, a.Met)
	if err != nil {
		return nil, err
	}
	return goalAnswer(g), nil
}

// goalAnswer is the short answer to a goal change: its id and whether it is met.
func goalAnswer(g board.Goal) map[string]any {
	return map[string]any{"id": g.ID, "met": g.Met}
}

// ideaAnswer is the short answer to an idea change: its id and state.
func ideaAnswer(i board.Idea, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": i.ID, "state": i.State}, nil
}

func (t tools) addIdea(ctx context.Context, a addIdeaIn) (any, error) {
	return ideaAnswer(t.b.AddIdea(a.Workspace, actor(ctx), board.NewIdea{Title: a.Title, Context: a.Context, Position: board.Position(a.ideaPosition)}))
}

func (t tools) listIdeas(_ context.Context, a in) (any, error) {
	is, err := t.b.Ideas(a.Workspace)
	return map[string]any{"ideas": ideaSummaries(is)}, err
}

func (t tools) getIdea(_ context.Context, a ideaIn) (any, error) {
	return t.b.Idea(a.Workspace, a.ID)
}

func (t tools) updateIdea(ctx context.Context, a updateIdeaIn) (any, error) {
	return ideaAnswer(t.b.UpdateIdea(a.Workspace, actor(ctx), a.ID, board.IdeaPatch{Title: a.Title, Context: a.Context}))
}

func (t tools) moveIdea(ctx context.Context, a moveIdeaIn) (any, error) {
	return ideaAnswer(t.b.MoveIdea(a.Workspace, actor(ctx), a.ID, board.Position(a.ideaPosition)))
}

func (t tools) refineIdea(ctx context.Context, a refineIdeaIn) (any, error) {
	return ideaAnswer(t.b.RefineIdea(a.Workspace, actor(ctx), a.ID, board.Refinement{Stories: a.Stories, Phase: a.Phase}))
}

func (t tools) dropIdea(ctx context.Context, a dropIdeaIn) (any, error) {
	return ideaAnswer(t.b.DropIdea(a.Workspace, actor(ctx), a.ID, a.Reason))
}
