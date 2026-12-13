package board

import "slices"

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

// JobList is the build jobs waiting for the program, the stories it holds,
// and the stories it sent to review. The lists are worked out from the board.
type JobList struct {
	Build  []Job       `json:"build"`
	Taken  []string    `json:"taken"`
	Review []ReviewJob `json:"review"`
}

// Jobs lists the build jobs waiting in workspace ws (backlog stories marked
// for automatic building and not blocked, current phase first, then rank, the
// order Next uses), the stories program holds, and the stories it sent to
// review in rank order.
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
	out := JobList{Build: []Job{}, Taken: []string{}, Review: []ReviewJob{}}
	cur := currentPhase(ps)
	waiting := func(s Story) bool { return s.AutoBuild && isReady(s, "") }
	for _, s := range ss {
		if s.Status == InProgress && s.TakenBy == program {
			out.Taken = append(out.Taken, s.ID)
		}
		if s.Status == InReview && s.MovedBy == program {
			out.Review = append(out.Review, ReviewJob{Story: s.ID, ChecksFailed: s.ChecksFailed})
		}
	}
	// The current phase's jobs lead; slices.SortStableFunc keeps rank inside each.
	var jobs []Story
	for _, s := range ss {
		if waiting(s) {
			jobs = append(jobs, s)
		}
	}
	inCur := func(s Story) bool { return cur != nil && s.Phase == cur.Number }
	slices.SortStableFunc(jobs, func(a, b Story) int {
		switch {
		case inCur(a) == inCur(b):
			return 0
		case inCur(a):
			return -1
		}
		return 1
	})
	for _, s := range jobs {
		out.Build = append(out.Build, Job{Story: s.ID, Repo: s.Repo})
	}
	return out, nil
}
