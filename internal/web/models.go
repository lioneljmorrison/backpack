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

// The models page (S-190) is one grid for the runner picked (runner.go,
// S-246, S-247): a row per model that is on, grouped by service, and a column
// per job, with each model's record at its jobs folded under it. Like the
// Services page it watches nothing: a reload shows the latest lists. Each cell
// is a switch for that model at that job (S-199). Each service's own models,
// from its whole list (S-192) and the scorecard, are on its card on the
// Services page, with the switch that turns each on or off altogether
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

// offerService is one service's models, as its card shows them: Rows in sight
// and Rest folded away, Open when the person is to find the fold open. On of
// Total are switched on, models that are gone left out. Listless is a service
// with no list from the program, and Scored one with models on the scorecard.
type offerService struct {
	board.CatalogueService
	Listless, Scored bool
	CheckedAgo       string
	Rows, Rest       []offerRow
	On, Total        int
	Open             bool
	// Program and Connected are whose list it is and whether it is there now.
	// Refreshable offers Refresh models, and Asking says a request already
	// waits for the program. Anchor is where a press comes back to.
	Program                        string
	Connected, Refreshable, Asking bool
	Anchor                         string
}

// Count is how many models the card holds, in sight and folded.
func (o offerService) Count() int { return len(o.Rows) + len(o.Rest) }

// offerRow is one model of a service, whether it is new, its switch, and the
// switches of the jobs the scorecard has it at.
type offerRow struct {
	ID     string
	New    bool
	Switch modelSwitch
	Jobs   map[string]modelSwitch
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
	// jobChoices is what a person chose of models at jobs.
	jobChoices map[board.ModelJobRef]board.ModelChoice
	// askable is the services that can be asked again, and asked those with a
	// request waiting.
	askable, asked []string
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
	// held is a model a person has chosen for at a job of its scorecard, and
	// notAllOff one with a job of it they have not turned off.
	held, notAllOff := map[board.ModelRef]bool{}, map[board.ModelRef]bool{}
	for _, s := range o.scores {
		ref := board.ModelRef{Source: s.Source, Model: s.Model}
		scored[ref] = true
		used[ref] = used[ref] || s.InUse
		c, chosen := o.jobChoices[board.ModelJobRef{Job: s.Job, Source: s.Source, Model: s.Model}]
		held[ref] = held[ref] || chosen
		notAllOff[ref] = notAllOff[ref] || !chosen || c.On
	}
	var out []offerService
	for i, s := range o.services() {
		listless := i >= len(o.lists)
		var own []board.CatalogueModel // as the program listed them
		if !listless {
			own = o.lists[i].Models
		}
		view := offerService{CatalogueService: s, Listless: listless}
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
			// With every job off there is no use to wait for: a scorecard
			// received since the model was chosen is the answer.
			answered := scored[ref] && !notAllOff[ref] &&
				confirmed(board.ModelChoice{At: choice.At}, false, false, o.sentAt)
			asked := chosen && !confirmed(choice, inUse || choice.On && answered, used[ref], o.sentAt)
			// A confirmed off is not in use, whatever jobs an older list gives it.
			inUse = inUse && (!chosen || choice.On || asked)
			var gone string
			if j >= len(own) && !inUse {
				switch {
				case whole:
					gone = s.Name + " no longer lists it"
				case !unknown && !scored[ref]:
					gone = "the engine no longer reports it"
				}
			}
			// A model chosen for at a job stays on though it is used for none,
			// gone from its list or not, so its switches stay in sight.
			on := inUse || held[ref] && (!chosen || choice.On)
			row := offerRow{ID: m.ID, Switch: modelSwitch{Source: s.Name, Model: m.ID, On: on, used: inUse, Gone: gone}}
			first, firstErr := time.Parse(time.RFC3339, m.FirstListed)
			row.New = !on && err == nil && firstErr == nil && checked.Sub(first) <= newFor
			if chosen {
				row.Switch.Choice, row.Switch.On, row.Switch.Asked = &choice, choice.On, asked
			}
			view.Rows = append(view.Rows, row)
		}
		out = append(out, view)
	}
	return out
}

// modelsJob is one job's models: those in use now, and those tried before.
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
}

// askedTag is what a row in use says of when its group is asked.
var askedTag = map[string]struct{ when, tone string }{
	"ok": {"Asked first", "good"}, "unproven": {"Asked next", ""}, "unreliable": {"Asked last", "bad"},
}

func modelRow(s board.Score) modelsRow {
	r := modelsRow{Score: s, When: "Not used"}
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

// shortModel is a model id's last part, without a "free" ending; the whole id
// when that would leave nothing.
func shortModel(id string) string {
	short := id[strings.LastIndex(id, "/")+1:]
	short = strings.TrimSuffix(strings.TrimSuffix(short, ":free"), "-free")
	return cmp.Or(short, id)
}

// modelJobBlocks sorts a program's rows into its jobs, each with the models in
// use and the rest.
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
	for i := range jobs {
		if n := rank(jobs[i]); n < len(modelJobNames) {
			jobs[i].Name = modelJobNames[n].name
		}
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
	jobChoices, err := s.board.ModelJobChoices()
	if err != nil {
		return nil, err
	}
	programs := map[string]*programModels{}
	of := func(actor string) *programModels {
		if programs[actor] == nil {
			programs[actor] = &programModels{program: actor, choices: choices[actor], jobChoices: jobChoices[actor]}
		}
		return programs[actor]
	}
	for _, p := range scorecards {
		o := of(p.Actor)
		o.scores, o.sentAt = p.Scores, p.SentAt // an empty one still says what isn't in use
	}
	for _, p := range catalogues {
		o := of(p.Actor)
		o.lists, o.askable, o.asked = p.Services, p.Askable, p.Asked
	}
	for actor := range choices {
		of(actor)
	}
	out := map[[2]string]offerService{}
	for actor, o := range programs {
		services := offerServices(*o, now)
		// All of a program's services at once: a switch's notes look across them.
		connected := s.programs != nil && s.programs.Connected(actor)
		setSwitches(services, switching{
			program: actor, jobs: modelJobBlocks(o.scores), paused: paused[actor],
			connected:  connected,
			jobChoices: o.jobChoices, sentAt: o.sentAt,
		})
		for _, svc := range services {
			svc.Program, svc.Connected = actor, connected
			svc.Refreshable = slices.Contains(o.askable, svc.Name)
			svc.Asking = slices.Contains(o.asked, svc.Name)
			svc.Anchor = anchor("l", actor, svc.Name)
			out[[2]string{actor, svc.Name}] = svc
		}
	}
	return out, nil
}

// modelsData is the models page: the picker and the picked runner's grid.
// Placed says its scorecard says where a model comes, Builds that it has build
// rows, Offered that it has models at all, and Reported that some runner has
// sent a scorecard.
type modelsData struct {
	Bar                               runnerBar
	Placed, Builds, Offered, Reported bool
	SentAt, SentAgo                   string
	Columns                           []gridColumn
	Services                          []gridService
	Tried                             []gridModel
}

// Span is how many columns the grid has, the models' own included.
func (d modelsData) Span() int { return len(d.Columns) + 1 }

type gridColumn struct{ id, Name string }

// gridService is one service's models that are on.
type gridService struct {
	Name, Href string
	Models     []gridModel
}

// gridModel is one model from one service.
type gridModel struct {
	Source, Model, Short string
	// Href is the model's service on the Services page.
	Href string
	// Waiting is a choice the engine has not confirmed, nil when there is none.
	Waiting *modelSwitch
	// Cells is one per column, and Results the jobs the scorecard has a row
	// for, in the columns' order. A model with none has no results yet.
	Cells   []gridCell
	Results []gridResult
	// Away is why the model can't be asked now, empty when nothing says so;
	// AwayTone is that tag's colour and AwayReason the source's own words.
	Away, AwayTone, AwayReason string
}

// gridCell is a model at one job: a nil Switch is a job its service can't do.
type gridCell struct {
	Job    string
	Switch *modelSwitch
}

// gridResult is a model's record at one job.
type gridResult struct {
	Job string
	modelsRow
}

// Digest is the line of the results while they are folded: the record at the
// first job in use that has recent tries, or else at the first that has.
func (m gridModel) Digest() string {
	var pick *gridResult
	tried := false
	for i, r := range m.Results {
		tried = tried || r.Tries > 0
		if r.RecentTries > 0 && (pick == nil || r.InUse && !pick.InUse) {
			pick = &m.Results[i]
		}
	}
	switch {
	case len(m.Results) == 0:
		return "none yet"
	case pick == nil && tried:
		return "no recent tries"
	case pick == nil:
		return "no tries yet"
	}
	place := ""
	if pick.Place != nil {
		place = fmt.Sprintf(", #%d", *pick.Place)
	}
	return fmt.Sprintf("%d of last %d usable%s for %s", pick.RecentUsable, pick.RecentTries, place, pick.Job)
}

// fill works out a runner's grid from its services' models, its scorecard, its
// sources and what a person chose of them.
func (d *modelsData) fill(offers map[[2]string]offerService, scores []board.Score, sources []board.Source,
	choices map[string]board.SourceChoice, now time.Time) {
	program := d.Bar.Picked.Name
	jobs := modelJobBlocks(scores)
	for _, known := range modelJobNames {
		d.Columns = append(d.Columns, gridColumn{known.id, known.name})
	}
	rows := map[board.ModelRef]map[string]modelsRow{}
	for _, job := range jobs {
		if !slices.ContainsFunc(d.Columns, func(c gridColumn) bool { return c.id == job.id }) {
			d.Columns = append(d.Columns, gridColumn{job.id, job.Name})
		}
		d.Builds = d.Builds || job.Builds
		for _, r := range slices.Concat(job.Used, job.Unused) {
			ref := board.ModelRef{Source: r.Source, Model: r.Model}
			if rows[ref] == nil {
				rows[ref] = map[string]modelsRow{}
			}
			rows[ref][job.id] = r
		}
	}
	var names []string
	for key := range offers {
		if key[0] == program {
			names = append(names, key[1])
		}
	}
	slices.Sort(names)
	for _, name := range names {
		service := gridService{Name: name, Href: serviceURL(program, name)}
		var src board.Source
		if at := slices.IndexFunc(sources, func(s board.Source) bool { return s.Name == name }); at >= 0 {
			src = sources[at]
		}
		away, tone := awayMark(src, now)
		d.Offered = d.Offered || len(offers[[2]string{program, name}].Rows) > 0
		// A removed service is on neither page (S-232).
		if choices[name].Removed {
			continue
		}
		for _, offered := range offers[[2]string{program, name}].Rows {
			w := offered.Switch
			// A model turned off stays until the engine agrees.
			on := w.On || w.Asked
			record := rows[board.ModelRef{Source: name, Model: offered.ID}]
			if !on && record == nil {
				continue
			}
			m := gridModel{Source: name, Model: offered.ID, Short: shortModel(offered.ID), Href: service.Href}
			if on && away != "" {
				m.Away, m.AwayTone = away, tone
				if away != "Allowance used up" {
					m.AwayReason = src.Reason
				}
			}
			for _, column := range d.Columns {
				cell := gridCell{Job: column.Name}
				if r, ok := record[column.id]; ok {
					// A row with no place that can't be asked does not also say when
					// it is asked, which would contradict the mark.
					if m.Away != "" && r.InUse && r.Place == nil {
						r.When, r.Tone = "", ""
					}
					sw := offered.Jobs[column.id]
					cell.Switch = &sw
					m.Results = append(m.Results, gridResult{column.Name, r})
				}
				m.Cells = append(m.Cells, cell)
			}
			if !on {
				d.Tried = append(d.Tried, m)
				continue
			}
			if w.Asked {
				m.Waiting = &w
			}
			service.Models = append(service.Models, m)
		}
		if len(service.Models) > 0 {
			d.Services = append(d.Services, service)
		}
	}
}

// models renders the models page: the picked runner's grid.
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
	paused, err := s.board.SourceChoices()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	now := deskNow(r)
	offers, err := s.modelOffers(now, paused)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	bar, err := s.runnerBar("/models", r.URL.Query().Get("runner"), now)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	data := modelsData{Bar: bar}
	var scores []board.Score
	for _, p := range scorecards {
		data.Reported = data.Reported || len(p.Scores) > 0
		if p.Actor != bar.Picked.Name || len(p.Scores) == 0 {
			continue
		}
		scores, data.SentAt = p.Scores, p.SentAt
		if t, err := time.Parse(time.RFC3339, p.SentAt); err == nil {
			data.SentAgo = heardAgo(now.Sub(t))
		}
		data.Placed = slices.ContainsFunc(p.Scores, func(s board.Score) bool { return s.Place != nil })
	}
	var sources []board.Source
	for _, p := range reported {
		if p.Actor == bar.Picked.Name {
			sources = p.Sources
		}
	}
	data.fill(offers, scores, sources, paused[bar.Picked.Name], now)
	s.render(w, r, http.StatusOK, "models", page{Title: "Models", Data: data})
}
