package web

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The models page (S-190) is the scorecard each program sends: a block per
// job, a row per service and model. The ones in use come first, in the order
// they are asked, and the rest are folded away. Like the payroll page it
// watches nothing: a reload shows the latest list.

// modelJobNames is each job the page knows, in the order it shows them. A job
// it doesn't know follows them under its own name.
var modelJobNames = []struct{ id, name string }{
	{"write_tests", "Write tests"},
	{"check_tests", "Check tests"},
	{buildJob, "Build"},
	{"find_defects", "Find defects"},
	{"decide", "Decide"},
	{"rescue", "Rescue"},
	{"write_question", "Write a question"},
}

// buildJob is the job whose models the scorecard records but does not choose.
const buildJob = "build"

// modelsProgram is one program's scorecard and when the board received it.
type modelsProgram struct {
	Actor   string
	SentAt  string
	SentAgo string
	Jobs    []modelsJob
}

// modelsJob is one job's block: the models in use now, and those tried before.
type modelsJob struct {
	id     string
	Name   string
	Builds bool
	Used   []modelsRow
	Unused []modelsRow
}

// modelsRow is one model from one service at one job.
type modelsRow struct {
	board.Score
	// Short is the model's name without its service's prefix or "free" ending.
	Short string
	// When is when the model is asked, empty when the scorecard doesn't say,
	// and Tone is that tag's colour.
	When, Tone string
	// Poor is a model in use that is asked last: its bar is red.
	Poor bool
	// Percent is the share of the recent tries that were usable.
	Percent float64
	// Average is how long a try takes, empty when none was timed.
	Average string
}

// askedRank is where each group comes among the models in use, and askedTag
// what its row says.
var (
	askedRank = map[string]int{"ok": 0, "": 1, "unproven": 2, "unreliable": 3}
	askedTag  = map[string]struct{ when, tone string }{
		"ok": {"Asked first", "good"}, "unproven": {"Asked next", ""}, "unreliable": {"Asked last", "bad"},
	}
)

func modelRow(s board.Score) modelsRow {
	r := modelsRow{Score: s, Short: shortModel(s.Model), When: "Not used"}
	if s.InUse {
		tag := askedTag[s.Group]
		r.When, r.Tone, r.Poor = tag.when, tag.tone, s.Group == "unreliable"
	}
	if s.RecentTries > 0 {
		r.Percent = float64(s.RecentUsable) / float64(s.RecentTries) * 100
	}
	switch {
	case s.AverageSeconds == 0:
	case s.AverageSeconds < 90:
		r.Average = fmt.Sprintf("%.0f s", s.AverageSeconds)
	default:
		r.Average = fmt.Sprintf("%.0f min", s.AverageSeconds/60)
	}
	return r
}

// shortModel is a model id's last part, without a "free" ending; the whole id
// when that would leave nothing.
func shortModel(id string) string {
	short := id[strings.LastIndex(id, "/")+1:]
	short = strings.TrimSuffix(strings.TrimSuffix(short, ":free"), "-free")
	return cmp.Or(short, id)
}

// modelJobBlocks sorts a program's rows into its job blocks. Rows that tie keep
// the order they were sent in.
func modelJobBlocks(scores []board.Score) []modelsJob {
	var jobs []modelsJob
	at := map[string]int{}
	for _, s := range scores {
		i, ok := at[s.Job]
		if !ok {
			i = len(jobs)
			at[s.Job] = i
			jobs = append(jobs, modelsJob{id: s.Job, Name: s.Job, Builds: s.Job == buildJob})
		}
		if s.InUse {
			jobs[i].Used = append(jobs[i].Used, modelRow(s))
		} else {
			jobs[i].Unused = append(jobs[i].Unused, modelRow(s))
		}
	}
	rank := func(j modelsJob) int {
		for i, known := range modelJobNames {
			if known.id == j.id {
				return i
			}
		}
		return len(modelJobNames)
	}
	slices.SortStableFunc(jobs, func(a, b modelsJob) int { return cmp.Compare(rank(a), rank(b)) })
	untried := func(r modelsRow) int {
		if r.Tries == 0 {
			return 1
		}
		return 0
	}
	for i := range jobs {
		if n := rank(jobs[i]); n < len(modelJobNames) {
			jobs[i].Name = modelJobNames[n].name
		}
		slices.SortStableFunc(jobs[i].Used, func(a, b modelsRow) int {
			return cmp.Or(cmp.Compare(askedRank[a.Group], askedRank[b.Group]), cmp.Compare(untried(a), untried(b)))
		})
	}
	return jobs
}

// models renders the models page: each program's scorecard.
func (s *site) models(w http.ResponseWriter, r *http.Request) {
	list, err := s.board.ProgramScorecards()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The board's order is unspecified; the actor keeps the page stable.
	slices.SortFunc(list, func(a, b board.ProgramScorecard) int { return cmp.Compare(a.Actor, b.Actor) })
	now := deskNow(r)
	programs := make([]modelsProgram, 0, len(list))
	for _, p := range list {
		if len(p.Scores) == 0 {
			continue
		}
		m := modelsProgram{Actor: p.Actor, SentAt: p.SentAt, Jobs: modelJobBlocks(p.Scores)}
		if t, err := time.Parse(time.RFC3339, p.SentAt); err == nil {
			m.SentAgo = heardAgo(now.Sub(t))
		}
		programs = append(programs, m)
	}
	s.render(w, r, http.StatusOK, "models", page{Title: "Models", Data: programs})
}
