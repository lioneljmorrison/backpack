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
// they are asked, and the rest are folded away. Under it comes each service's
// whole list of models (S-192). Like the Services page it watches nothing: a
// reload shows the latest lists.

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

// modelsProgram is one program's scorecard, when the board received it, and
// the models its services offer.
type modelsProgram struct {
	Actor    string
	SentAt   string
	SentAgo  string
	Jobs     []modelsJob
	Services []offerService
}

// offerService is one service's list: the models that show, and those folded
// away as not used.
type offerService struct {
	board.CatalogueService
	CheckedAgo    string
	Shown, Unused []offerRow
}

// offerRow is one model a service offers, its mark and the mark's colour.
type offerRow struct{ ID, Mark, Tone string }

// newFor is how long before a service was checked a model first listed still
// counts as new.
const newFor = 7 * 24 * time.Hour

// offerServices marks each model of a program's lists: in use when the program
// offers it a job or its scorecard has it in use from that service, new when
// it was first listed lately, and otherwise not used.
func offerServices(services []board.CatalogueService, scores []board.Score, now time.Time) []offerService {
	used := map[[2]string]bool{}
	for _, s := range scores {
		if s.InUse {
			used[[2]string{s.Source, s.Model}] = true
		}
	}
	out := make([]offerService, 0, len(services))
	for _, s := range services {
		o := offerService{CatalogueService: s}
		// A time that is empty leaves the zero time, and no model new.
		checked, err := time.Parse(time.RFC3339, s.CheckedAt)
		if err == nil {
			// The program's clock may run ahead of the board's.
			o.CheckedAgo = heardAgo(max(0, now.Sub(checked)))
		}
		for _, m := range s.Models {
			first, firstErr := time.Parse(time.RFC3339, m.FirstListed)
			switch {
			case len(m.Jobs) > 0 || used[[2]string{s.Name, m.ID}]:
				o.Shown = append(o.Shown, offerRow{m.ID, "In use", "good"})
			case err == nil && firstErr == nil && checked.Sub(first) <= newFor:
				o.Shown = append(o.Shown, offerRow{m.ID, "New", "new"})
			default:
				o.Unused = append(o.Unused, offerRow{ID: m.ID, Mark: "Not used"})
			}
		}
		out = append(out, o)
	}
	return out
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
	// The program's own order wins over the group's tag, which could
	// contradict it. A placed model's number says when it is asked, so only a
	// failing one keeps its tag: an unproven one may get an early turn or go
	// after the proven ones, which its note says. A row in use with no place
	// and a note says in the note why.
	if s.InUse && (s.Place != nil && s.Group != "unreliable" || s.Place == nil && s.Note != "") {
		r.When, r.Tone = "", ""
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

// awayMark says why a source can't be asked now, and the colour of saying so:
// the program says it is paused, which wins over the rest, its service refused the program and a person is needed, it can't be reached,
// a window that is still running is at its stop, or it is closed for another
// cause. It is empty when nothing says so. The Models and Services pages both
// mark a source by it, so they cannot disagree.
func awayMark(src board.Source, now time.Time) (mark, tone string) {
	atStop := func(w board.SourceWindow) bool {
		_, _, reset := windowPace(w, now)
		return !reset && w.Share >= w.Stop
	}
	switch {
	case src.Paused:
		return "Paused", ""
	case src.Refused:
		return "Needs you", "warn"
	case src.Unreachable:
		return "Not reachable", "warn"
	case slices.ContainsFunc(src.Windows, atStop):
		return "Allowance used up", ""
	case src.State == "closed":
		return "Closed", ""
	}
	return "", ""
}

// markAway says on a row why its model can't be asked, with the source's own
// words unless its allowance says it all. A marked row with no place also
// stops saying when it is asked, which would contradict it.
func (r *modelsRow) markAway(src board.Source, now time.Time) {
	r.Away, r.AwayTone = awayMark(src, now)
	if r.Away != "" && r.Away != "Allowance used up" {
		r.AwayReason = src.Reason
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

// modelsData is the models page: the programs' scorecards, and whether any of
// them says where a model comes.
type modelsData struct {
	Placed   bool
	Programs []modelsProgram
}

// models renders the models page: each program's scorecard, with what its
// sources say of the models in use, and its services' lists.
func (s *site) models(w http.ResponseWriter, r *http.Request) {
	scorecards, err := s.board.ProgramScorecards()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	catalogues, err := s.board.ProgramCatalogues()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	reported, err := s.board.ProgramSources()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sources := make(map[string][]board.Source, len(reported))
	for _, p := range reported {
		sources[p.Actor] = p.Sources
	}
	// A program is on the page for either list, so both are gathered by actor.
	scored := make(map[string]board.ProgramScorecard, len(scorecards))
	offered := make(map[string][]board.CatalogueService, len(catalogues))
	var actors []string
	for _, p := range scorecards {
		if len(p.Scores) > 0 {
			scored[p.Actor], actors = p, append(actors, p.Actor)
		}
	}
	for _, p := range catalogues {
		if len(p.Services) > 0 {
			offered[p.Actor], actors = p.Services, append(actors, p.Actor)
		}
	}
	// The board's order is unspecified; the actor keeps the page stable.
	slices.Sort(actors)
	actors = slices.Compact(actors)
	now := deskNow(r)
	data := modelsData{Programs: make([]modelsProgram, 0, len(actors))}
	for _, actor := range actors {
		p := scored[actor]
		m := modelsProgram{Actor: actor, SentAt: p.SentAt, Jobs: modelJobBlocks(p.Scores),
			Services: offerServices(offered[actor], p.Scores, now)}
		markAway(m.Jobs, sources[actor], now)
		if t, err := time.Parse(time.RFC3339, p.SentAt); err == nil {
			m.SentAgo = heardAgo(now.Sub(t))
		}
		data.Programs = append(data.Programs, m)
		data.Placed = data.Placed || slices.ContainsFunc(p.Scores, func(s board.Score) bool { return s.Place != nil })
	}
	s.render(w, r, http.StatusOK, "models", page{Title: "Models", Data: data})
}
