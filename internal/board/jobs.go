package board

import "slices"

// Job is a story a program may take and build.
type Job struct {
	Story string `json:"story"`
	Repo  string `json:"repo"`
}

// JobList is what a program needs to know: the build jobs waiting for it, in
// delivery order, and the stories it already holds. Both are worked out from
// the board each time; nothing is stored.
type JobList struct {
	Build []Job    `json:"build"`
	Taken []string `json:"taken"`
}

// Jobs lists the build jobs waiting in workspace ws (backlog stories marked
// for automatic building and not blocked, current phase first, then rank, the
// order Next uses) and the stories program holds. A story is read from the
// board when the list is asked for, so every way a story becomes ready shows
// up without being tracked.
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
	out := JobList{Build: []Job{}, Taken: []string{}}
	cur := currentPhase(ps)
	waiting := func(s Story) bool { return s.AutoBuild && isReady(s, "") }
	for _, s := range ss {
		if s.Status == InProgress && s.TakenBy == program {
			out.Taken = append(out.Taken, s.ID)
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
