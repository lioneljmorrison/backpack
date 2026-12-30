package web

import (
	"cmp"
	"fmt"
	"math"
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
	// Points is the total of risk, time and cost and each of them, empty when
	// the row has none.
	Points string
	// Away is why a model in use can't be asked now, empty when nothing says
	// so; AwayTone is that tag's colour and AwayReason the source's own words.
	Away, AwayTone, AwayReason string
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
	// A placed model's number says when it is asked, so it is tagged only
	// when its group is worth saying beside it.
	if s.Place != nil {
		switch s.Group {
		case "unproven":
			r.When = "Gets a turn"
		case "ok":
			r.When, r.Tone = "", ""
		}
	}
	if s.Risk != nil && s.Time != nil && s.Cost != nil {
		// The total for a small story: a hard one counts the risk twice.
		total := *s.Risk + *s.Time + *s.Cost
		word := "points"
		if total == 1 {
			word = "point"
		}
		r.Points = fmt.Sprintf("%d %s: risk %d, time %d, cost %d", total, word, *s.Risk, *s.Time, *s.Cost)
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

// markAway says on a row why its model can't be asked: its service refused
// the program and a person is needed, its source can't be reached, a window that is still running is at its stop, or the source is
// closed for another reason, in its own words. A marked row with no place also
// stops saying when it is asked, which would contradict it.
func (r *modelsRow) markAway(src board.Source, now time.Time) {
	atStop := func(w board.SourceWindow) bool {
		_, _, reset := windowPace(w, now)
		return !reset && w.Share >= w.Stop
	}
	switch {
	case src.Refused:
		r.Away, r.AwayTone, r.AwayReason = "Needs you", "warn", src.Reason
	case src.Unreachable:
		r.Away, r.AwayTone, r.AwayReason = "Not reachable", "warn", src.Reason
	case slices.ContainsFunc(src.Windows, atStop):
		r.Away = "Allowance used up"
	case src.State == "closed":
		r.Away, r.AwayReason = "Closed", src.Reason
	}
	if r.Away != "" && r.Place == nil {
		r.When, r.Tone = "", ""
	}
}

// markAway marks each row in use from the source of its name among those the
// same program reports. A source nobody reported marks nothing.
func markAway(jobs []modelsJob, sources []board.Source, now time.Time) {
	for i := range jobs {
		for j := range jobs[i].Used {
			row := &jobs[i].Used[j]
			if at := slices.IndexFunc(sources, func(s board.Source) bool { return s.Name == row.Source }); at >= 0 {
				row.markAway(sources[at], now)
			}
		}
	}
}

// shortModel is a model id's last part, without a "free" ending; the whole id
// when that would leave nothing.
func shortModel(id string) string {
	short := id[strings.LastIndex(id, "/")+1:]
	short = strings.TrimSuffix(strings.TrimSuffix(short, ":free"), "-free")
	return cmp.Or(short, id)
}

// modelJobBlocks sorts a program's rows into its job blocks. Rows with a place
// come in that order, ahead of any without; rows that tie keep the order they
// were sent in.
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
	place := func(r modelsRow) int {
		if r.Place == nil {
			return math.MaxInt
		}
		return *r.Place
	}
	for i := range jobs {
		if n := rank(jobs[i]); n < len(modelJobNames) {
			jobs[i].Name = modelJobNames[n].name
		}
		slices.SortStableFunc(jobs[i].Used, func(a, b modelsRow) int {
			return cmp.Or(cmp.Compare(place(a), place(b)),
				cmp.Compare(askedRank[a.Group], askedRank[b.Group]), cmp.Compare(untried(a), untried(b)))
		})
	}
	return jobs
}

// modelsData is the models page: the sources that need a person, the
// programs' scorecards, and whether any of them says where a model comes.
type modelsData struct {
	Refused  []refusedSource
	Placed   bool
	Programs []modelsProgram
}

// refusedSource is a source whose service turned its program away: one Try
// again, however many jobs its models do.
type refusedSource struct {
	Actor, Source, Reason string
	// Asked says a person's request waits for the program, and Connected
	// whether the program is there to hear it.
	Asked, Connected bool
}

// models renders the models page: each program's scorecard, with what its
// sources say of the models in use.
func (s *site) models(w http.ResponseWriter, r *http.Request) {
	list, err := s.board.ProgramScorecards()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reported, err := s.board.ProgramSources()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The board's order is unspecified; the actor keeps the page stable.
	slices.SortFunc(reported, func(a, b board.ProgramSources) int { return cmp.Compare(a.Actor, b.Actor) })
	var refused []refusedSource
	sources := make(map[string][]board.Source, len(reported))
	for _, p := range reported {
		sources[p.Actor] = p.Sources
		for _, src := range p.Sources {
			if src.Refused {
				refused = append(refused, refusedSource{Actor: p.Actor, Source: src.Name, Reason: src.Reason,
					Asked: slices.Contains(p.Asked, src.Name), Connected: s.programs != nil && s.programs.Connected(p.Actor)})
			}
		}
	}
	// The board's order is unspecified; the actor keeps the page stable.
	slices.SortFunc(list, func(a, b board.ProgramScorecard) int { return cmp.Compare(a.Actor, b.Actor) })
	now := deskNow(r)
	data := modelsData{Refused: refused, Programs: make([]modelsProgram, 0, len(list))}
	for _, p := range list {
		if len(p.Scores) == 0 {
			continue
		}
		m := modelsProgram{Actor: p.Actor, SentAt: p.SentAt, Jobs: modelJobBlocks(p.Scores)}
		markAway(m.Jobs, sources[p.Actor], now)
		if t, err := time.Parse(time.RFC3339, p.SentAt); err == nil {
			m.SentAgo = heardAgo(now.Sub(t))
		}
		data.Programs = append(data.Programs, m)
		data.Placed = data.Placed || slices.ContainsFunc(p.Scores, func(s board.Score) bool { return s.Place != nil })
	}
	s.render(w, r, http.StatusOK, "models", page{Title: "Models", Data: data})
}
