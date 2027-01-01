package board

import (
	"fmt"
	"slices"
	"time"
)

// Job is a story a program may take and build.
type Job struct {
	Story string `json:"story"`
	Repo  string `json:"repo"`
}

// ReviewJob is a story the program sent to review, with its current checks
// failure when one has been reported.
type ReviewJob struct {
	Story        string `json:"story"`
	ChecksFailed string `json:"checks_failed,omitempty"`
}

// ChatJob is one waiting question of the company conversation, carrying the
// conversation up to and including it.
type ChatJob struct {
	Seq          int         `json:"seq"`
	Conversation []ChatEntry `json:"conversation"`
}

// JobList is the build jobs waiting for the program, the stories it holds,
// the stories it sent to review, the instructions those held stories carry,
// and the waiting questions of the company conversation. The lists are
// worked out from the board; the instructions and chat lists are always
// present, empty when none are open.
type JobList struct {
	Build        []Job         `json:"build"`
	Taken        []string      `json:"taken"`
	Review       []ReviewJob   `json:"review"`
	Instructions []Instruction `json:"instructions"`
	Chat         []ChatJob     `json:"chat"`
	// TryAgain says a person asked this program, which said it is paused, to
	// check again now. It stands until the program next reports.
	TryAgain bool `json:"try_again,omitempty"`
	// TrySources is the refused sources a person asked this program to check
	// again. Each stands until the program's sources list settles it.
	TrySources []SourceTry `json:"try_sources,omitempty"`
	// RefreshModels is the services a person asked this program to ask for
	// their models again, oldest request first. Always present, empty when
	// none.
	RefreshModels []SourceTry `json:"refresh_models"`
	// PausedSources is every source of this program a person has paused, by
	// name. None paused leaves it out.
	PausedSources []string `json:"paused_sources,omitempty"`
	// SourceLimits is every stop a person has chosen for this program's
	// services. Always present, empty when none is set.
	SourceLimits []SourceLimit `json:"source_limits"`
	// AddSources is every service a person has asked this program to add and
	// it has not answered for. Always present, empty when nothing waits.
	AddSources []SourceAdd `json:"add_sources"`
	// ModelsOff and ModelsOn are the models a person turned off or on for this
	// program, by service and then model. Always present, empty when none: a
	// program reads their absence as a Backpack that cannot switch models.
	ModelsOff []ModelRef `json:"models_off"`
	ModelsOn  []ModelRef `json:"models_on"`
	// ModelsOffJobs is the jobs a person turned a model off for, by service,
	// model and job. Always present, empty when none.
	ModelsOffJobs []ModelJobRef `json:"models_off_jobs"`
}

// queuedStories is the backlog stories marked for automatic building: those a
// program may take, in the order it takes them (current phase first, then
// rank, the order Next uses), then the blocked ones. The job list and the
// floor both read it, so they cannot disagree.
func queuedStories(ss []Story, cur *Phase) []Story {
	turn := func(s Story) int {
		switch {
		case s.Blocked:
			return 2
		case cur != nil && s.Phase == cur.Number:
			return 0
		}
		return 1
	}
	var out []Story
	for _, s := range ss {
		if s.AutoBuild && s.Status == Backlog {
			out = append(out, s)
		}
	}
	// A stable sort keeps rank inside each.
	slices.SortStableFunc(out, func(a, b Story) int { return turn(a) - turn(b) })
	return out
}

// Jobs lists the build jobs waiting in workspace ws (backlog stories marked
// for automatic building and not blocked, in queuedStories' order), the stories program holds, the stories it sent to review
// in rank order, and — when program answers chat — the company conversation's
// waiting questions.
func (b *Board) Jobs(ws, program string) (JobList, error) {
	g, err := b.workspace(ws)
	if err != nil {
		return JobList{}, err
	}
	ss, err := stories(g, "")
	if err != nil {
		return JobList{}, err
	}
	ps, err := phases(g, 0)
	if err != nil {
		return JobList{}, err
	}
	out := JobList{Build: []Job{}, Taken: []string{}, Review: []ReviewJob{}, Instructions: []Instruction{}, Chat: []ChatJob{}}
	for _, s := range ss {
		if s.Status == InProgress && s.TakenBy == program {
			out.Taken = append(out.Taken, s.ID)
		}
		if s.Status == InReview && s.MovedBy == program {
			out.Review = append(out.Review, ReviewJob{Story: s.ID, ChecksFailed: s.ChecksFailed})
		}
	}
	for _, s := range queuedStories(ss, currentPhase(ps)) {
		if isReady(s, "") {
			out.Build = append(out.Build, Job{Story: s.ID, Repo: s.Repo})
		}
	}
	// The instructions of the stories this program holds, in post order.
	res, err := g.ROQuery(`
		MATCH (s:Story)-[:INSTRUCTION]->(i:Instruction)
		WHERE s.status = 'in_progress' AND s.taken_by = $program
		RETURN s.id AS story, i.id AS id, i.kind AS kind, i.text AS text, i.agent AS agent,
			i.by AS by, i.at AS at
		ORDER BY i.seq`, map[string]any{"program": program}, nil)
	if err != nil {
		return JobList{}, fmt.Errorf("list instructions: %w", err)
	}
	for res.Next() {
		r := res.Record()
		out.Instructions = append(out.Instructions, Instruction{
			Story: str(r, "story"), ID: str(r, "id"), Kind: str(r, "kind"), Text: str(r, "text"),
			Agent: str(r, "agent"), By: str(r, "by"), At: str(r, "at"),
		})
	}
	if out.TryAgain, err = b.tryAgainAsked(program); err != nil {
		return JobList{}, err
	}
	if out.TrySources, err = b.sourceTries(program); err != nil {
		return JobList{}, err
	}
	refreshes, err := b.modelRefreshes(program)
	if err != nil {
		return JobList{}, err
	}
	out.RefreshModels = append([]SourceTry{}, refreshes...)
	if out.PausedSources, err = b.pausedSources(program); err != nil {
		return JobList{}, err
	}
	if out.SourceLimits, err = b.sourceLimits(program); err != nil {
		return JobList{}, err
	}
	if out.AddSources, err = b.sourceAdds(program); err != nil {
		return JobList{}, err
	}
	if out.ModelsOff, out.ModelsOn, err = b.switchedModels(program); err != nil {
		return JobList{}, err
	}
	if out.ModelsOffJobs, err = b.offModelJobs(program); err != nil {
		return JobList{}, err
	}
	// The waiting questions of the company conversation, for programs that
	// answer chat. A question waits while it is unanswered and either no one
	// holds it or its claim has gone stale; every waiting question carries the
	// conversation up to and including it.
	roster, err := b.roster(program)
	if err != nil {
		return JobList{}, err
	}
	answersChat := false
	for _, a := range roster {
		if a.AnswersChat {
			answersChat = true
			break
		}
	}
	if answersChat {
		es, claims, err := b.chatConversation()
		if err != nil {
			return JobList{}, err
		}
		cutoff := time.Now().UTC().Add(-chatClaimAfter).Format(time.RFC3339)
		var seen []ChatEntry
		for _, e := range es {
			if !e.Answered {
				if c := claims[e.Seq]; c.by == "" || c.at < cutoff {
					out.Chat = append(out.Chat, ChatJob{Seq: e.Seq, Conversation: append(slices.Clone(seen), e)})
				}
			}
			seen = append(seen, e)
		}
	}
	return out, nil
}
