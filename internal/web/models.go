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

// The models page (S-190) is the scorecard of the runner picked (runner.go,
// S-246): a block per job, a row per service and model. The ones in use come
// first, in the order they are asked, and the rest are folded away. Like the
// Services page it watches nothing: a reload shows the latest lists. Each
// service's own models, from its whole list (S-192) and the scorecard, are on
// its card on the Services page, with the switch that turns each on or off
// (modelswitch.go).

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

// offerService is one service's models, as its card shows them: Rows in sight
// and Rest folded away, Open when the person is to find the fold open. On of
// Total are switched on, models that are gone left out. Listless is a service
// with no list from the program, and Scored one with models on the scorecard.
type offerService struct {
	board.CatalogueService
	Anchor           string
	Listless, Scored bool
	CheckedAgo       string
	Rows, Rest       []offerRow
	On, Total        int
	Open             bool
}

// Count is how many models the card holds, in sight and folded.
func (o offerService) Count() int { return len(o.Rows) + len(o.Rest) }

// offerRow is one model of a service, whether it is new, and its switch.
type offerRow struct {
	ID     string
	New    bool
	Switch modelSwitch
}

// foldAt is how many models a card shows before it folds the rest away.
const foldAt = 12

// arrange puts the models that are on first and then those a person turned
// off, each group otherwise in the order listed, counts them and folds away
// what is past foldAt. Neither group is ever folded.
func (o *offerService) arrange() {
	rank := func(r offerRow) int {
		switch {
		case r.Switch.On:
			return 0
		case r.Switch.Choice != nil:
			return 1
		}
		return 2
	}
	// A model that has gone and nobody switched is no longer on offer.
	o.Rows = slices.DeleteFunc(o.Rows, func(r offerRow) bool { return r.Switch.Gone != "" && rank(r) == 2 })
	slices.SortStableFunc(o.Rows, func(a, b offerRow) int { return cmp.Compare(rank(a), rank(b)) })
	keep := foldAt
	for i, r := range o.Rows {
		if rank(r) < 2 {
			keep = max(keep, i+1)
		}
		if r.Switch.Gone == "" {
			o.Total++
			if r.Switch.On {
				o.On++
			}
		}
	}
	if len(o.Rows) > keep {
		o.Rows, o.Rest = o.Rows[:keep], o.Rows[keep:]
	}
}

// programModels is what is known of one program's models: its services'
// lists, its scorecard and what a person chose.
type programModels struct {
	program string
	lists   []board.CatalogueService
	scores  []board.Score
	sentAt  string // when the scorecard was received
	choices map[board.ModelRef]board.ModelChoice
}

// services is every service in the lists, in their order, and then those only
// the scorecard or a choice names, by name. Each has its listed models and
// then, by name, those only the scorecard or a choice names.
func (o programModels) services() []board.CatalogueService {
	have := map[string]map[string]bool{}
	for _, s := range o.lists {
		have[s.Name] = map[string]bool{}
		for _, m := range s.Models {
			have[s.Name][m.ID] = true
		}
	}
	var names []string
	extra := map[string][]string{}
	add := func(source, model string) {
		if have[source] == nil {
			have[source], names = map[string]bool{}, append(names, source)
		}
		if !have[source][model] {
			have[source][model], extra[source] = true, append(extra[source], model)
		}
	}
	for _, s := range o.scores {
		add(s.Source, s.Model)
	}
	for ref := range o.choices {
		add(ref.Source, ref.Model)
	}
	slices.Sort(names)
	out := slices.Clone(o.lists)
	for _, name := range names {
		out = append(out, board.CatalogueService{Name: name})
	}
	for i := range out {
		ids := extra[out[i].Name]
		slices.Sort(ids)
		out[i].Models = slices.Clone(out[i].Models)
		for _, id := range ids {
			out[i].Models = append(out[i].Models, board.CatalogueModel{ID: id})
		}
	}
	return out
}

// newFor is how long before a service was checked a model first listed still
// counts as new.
const newFor = 7 * 24 * time.Hour

// offerServices works out each service's models. One is on, where nobody has
// switched it, when the program offers it a job or its scorecard has it in use
// from that service; an unused one first listed lately is new.
func offerServices(o programModels, now time.Time) []offerService {
	used, scored := map[board.ModelRef]bool{}, map[board.ModelRef]bool{}
	for _, s := range o.scores {
		ref := board.ModelRef{Source: s.Source, Model: s.Model}
		scored[ref] = true
		used[ref] = used[ref] || s.InUse
	}
	var out []offerService
	for i, s := range o.services() {
		listless := i >= len(o.lists)
		var own []board.CatalogueModel // as the program listed them
		if !listless {
			own = o.lists[i].Models
		}
		view := offerService{CatalogueService: s, Anchor: anchor("svc", o.program, s.Name), Listless: listless}
		view.CatalogueService.Models = own
		// A time that is empty leaves the zero time, and no model new.
		checked, err := time.Parse(time.RFC3339, s.CheckedAt)
		if err == nil {
			// The program's clock may run ahead of the board's.
			view.CheckedAgo = heardAgo(max(0, now.Sub(checked)))
		}
		// A list that answers for every model the service has, and one that
		// may be missing because it never answered.
		whole := s.State == "listed" || s.State == "failed" && len(own) > 0
		unknown := s.State == "failed" && len(own) == 0
		for j, m := range s.Models {
			ref := board.ModelRef{Source: s.Name, Model: m.ID}
			view.Scored = view.Scored || scored[ref]
			inUse := len(m.Jobs) > 0 || used[ref]
			choice, chosen := o.choices[ref]
			asked := chosen && !confirmed(choice, inUse, used[ref], o.sentAt)
			// A confirmed off is not in use, whatever jobs an older list gives it.
			inUse = inUse && (!chosen || choice.On || asked)
			row := offerRow{ID: m.ID, Switch: modelSwitch{Source: s.Name, Model: m.ID, On: inUse, used: inUse}}
			first, firstErr := time.Parse(time.RFC3339, m.FirstListed)
			row.New = !inUse && err == nil && firstErr == nil && checked.Sub(first) <= newFor
			if j >= len(own) && !inUse {
				switch {
				case whole:
					row.Switch.Gone = s.Name + " no longer lists it"
				case !unknown && !scored[ref]:
					row.Switch.Gone = "the engine no longer reports it"
				}
			}
			if chosen {
				row.Switch.Choice, row.Switch.On, row.Switch.Asked = &choice, choice.On, asked
			}
			view.Rows = append(view.Rows, row)
		}
		out = append(out, view)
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
	// Services is the Services page of the row's runner.
	Services string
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
func markAway(jobs []modelsJob, services string, sources []board.Source, now time.Time) {
	for i := range jobs {
		for j := range jobs[i].Used {
			row := &jobs[i].Used[j]
			row.Services = services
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

// modelOffers is every program's services' models, by program and service,
// from their lists, their scorecards and the choices made.
func (s *site) modelOffers(now time.Time, paused map[string]map[string]board.SourceChoice) (map[[2]string]offerService, error) {
	scorecards, err := s.board.ProgramScorecards()
	if err != nil {
		return nil, err
	}
	catalogues, err := s.board.ProgramCatalogues()
	if err != nil {
		return nil, err
	}
	choices, err := s.board.ModelChoices()
	if err != nil {
		return nil, err
	}
	programs := map[string]*programModels{}
	of := func(actor string) *programModels {
		if programs[actor] == nil {
			programs[actor] = &programModels{program: actor, choices: choices[actor]}
		}
		return programs[actor]
	}
	for _, p := range scorecards {
		o := of(p.Actor)
		o.scores, o.sentAt = p.Scores, p.SentAt // an empty one still says what isn't in use
	}
	for _, p := range catalogues {
		of(p.Actor).lists = p.Services
	}
	for actor := range choices {
		of(actor)
	}
	out := map[[2]string]offerService{}
	for actor, o := range programs {
		services := offerServices(*o, now)
		// All of a program's services at once: a switch's notes look across them.
		setSwitches(services, switching{
			program: actor, jobs: modelJobBlocks(o.scores), paused: paused[actor],
			connected: s.programs != nil && s.programs.Connected(actor),
		})
		for _, svc := range services {
			out[[2]string{actor, svc.Name}] = svc
		}
	}
	return out, nil
}

// modelsData is the models page: the picker, the picked runner's scorecard,
// whether it says where a model comes, and whether any runner has sent one.
type modelsData struct {
	Bar              runnerBar
	Placed, Reported bool
	Programs         []modelsProgram
}

// models renders the models page: the picked runner's scorecard, with what its
// sources say of the models in use.
func (s *site) models(w http.ResponseWriter, r *http.Request) {
	scorecards, err := s.board.ProgramScorecards()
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
	now := deskNow(r)
	bar, err := s.runnerBar("/models", r.URL.Query().Get("runner"), now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	data := modelsData{Bar: bar}
	for _, p := range scorecards {
		data.Reported = data.Reported || len(p.Scores) > 0
		if p.Actor != bar.Picked.Name || len(p.Scores) == 0 {
			continue
		}
		m := modelsProgram{Actor: p.Actor, SentAt: p.SentAt, Jobs: modelJobBlocks(p.Scores)}
		markAway(m.Jobs, runnerURL("/services", p.Actor), sources[p.Actor], now)
		if t, err := time.Parse(time.RFC3339, p.SentAt); err == nil {
			m.SentAgo = heardAgo(now.Sub(t))
		}
		data.Programs = append(data.Programs, m)
		data.Placed = data.Placed || slices.ContainsFunc(p.Scores, func(s board.Score) bool { return s.Place != nil })
	}
	s.render(w, r, http.StatusOK, "models", page{Title: "Models", Data: data})
}
