package web

import (
	"cmp"
	"errors"
	"log"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The Services page is a short list of the sources a program reports (S-143's
// readings, read board-side), with one of them, the one ?service= names, beside
// it (S-248). That one's card has its health, reason, the time of the program's last report,
// whether it is free, the agents that use it, and one bar per window — the
// share used, the stop and the pace marks. Where the program says which stop
// it uses for a window (S-208), a person can ask for another. Pace is the share of the window
// already gone, from the window's reset time and length against the clock at
// render; a window already reset by then is stale, and the card shows the
// reading's age instead of a bar a capped pace would mislead. Nothing here
// watches: the readings change only when a program sends them, and a reload
// shows the latest.
//
// The page shows one runner's (runner.go, S-246). Above the list a person asks
// it to add a service (S-241): a form where it said it can, and a line for each
// of its requests still waiting or refused. An added one has no line, as its own
// card says the rest. A card ends with its service's models and their switches
// (S-245).

// serviceCard is one source of one program, as its card shows it.
type serviceCard struct {
	Name, Actor string
	// Health is the mark, and Tone its colour.
	Health, Tone string
	Reason       string
	// ReadAt is when the board received the program's list, and ReadAgo how
	// long ago that was; Connected whether the program is there now.
	ReadAt, ReadAgo string
	Connected       bool
	Free            bool
	Agents          []string
	Windows         []payrollWindow
	// Refused offers Try again, and Asked says a person's request already
	// waits for the program.
	Refused, Asked bool
	// Paused is what the program says, and Choice what a person last chose
	// here, nil for a source nobody has paused or started. Leaves names what
	// pausing it would leave with no unpaused service.
	Paused bool
	Choice *board.SourceChoice
	Leaves string
	// Models is the service's models, nil when the program has said of none.
	Models *offerService
	listPlace
}

// listPlace is a service's place in the list: where its row leads, and whether it
// is the one shown.
type listPlace struct {
	Href    string
	Current bool
}

// Legend says the card paints a bar, whose marks the legend explains.
func (c serviceCard) Legend() bool {
	return slices.ContainsFunc(c.Windows, func(w payrollWindow) bool { return w.Read && !w.Stale })
}

// Handles says a window's limit can be set, which its handle does.
func (c serviceCard) Handles() bool {
	return slices.ContainsFunc(c.Windows, func(w payrollWindow) bool { return w.Limit != nil })
}

// BareLine says a bar's red line has no handle: a window read, not reset,
// with no limit to set.
func (c serviceCard) BareLine() bool {
	return slices.ContainsFunc(c.Windows, func(w payrollWindow) bool { return w.Read && !w.Stale && w.Limit == nil })
}

// Fullest is how much of the fullest limit is used, in percent, counting the
// windows read that have not reset, and empty when there is none.
func (c serviceCard) Fullest() string {
	fullest := -1.0
	for _, w := range c.Windows {
		if w.Read && !w.Stale {
			fullest = max(fullest, w.Share)
		}
	}
	if fullest < 0 {
		return ""
	}
	return strconv.FormatFloat(fullest, 'f', 1, 64)
}

// healthOrder is the order the cards come in: those that need the person
// first. A source last read by a program now away stands where Working would.
var healthOrder = []string{"Needs you", "Not reachable", "Allowance used up", "Closed", "Paused", "Working", lastRead, "On standby", "Not checked yet"}

const lastRead = "Last read"

// serviceHealth is a card's mark: the one the Models page shows where there is
// one, or else what is left to say of a source that can be asked. Working is
// only said of an open source whose program is connected now. The engine sends
// standby both for a source it has not read and for a paid source kept for
// emergencies, and only its reason tells them apart.
func serviceHealth(src board.Source, connected bool, readAgo string, now time.Time) (health, tone string) {
	if mark, tone := awayMark(src, now); mark != "" {
		return mark, tone
	}
	switch {
	case src.State == "open" && connected:
		return "Working", "good"
	case src.State == "open" && readAgo != "":
		return lastRead + " " + readAgo, ""
	case src.State == "standby" && src.Reason != "no reading yet":
		return "On standby", ""
	}
	return "Not checked yet", ""
}

// healthRank is where a mark comes in healthOrder.
func healthRank(health string) int {
	if strings.HasPrefix(health, lastRead) {
		health = lastRead
	}
	return slices.Index(healthOrder, health)
}

// Removed says a person took the service off the cards in use: it is listed
// apart, to be added back.
func (c serviceCard) Removed() bool { return c.Choice != nil && c.Choice.Removed }

// needsAttention says a card is one the floor counts. A removed service has no
// card to see, whether or not the program has confirmed its pause.
func (c serviceCard) needsAttention() bool {
	if c.Removed() {
		return false
	}
	return c.Health == "Needs you" || c.Health == "Not reachable"
}

// payrollWindow is one window's row. Its bar is the share used, the stop and the pace
// marks, 0 to 100. Stale is whether the window has already reset by render
// time, so the reading is old and its bar would mislead; HasPace is false
// when the window's reset time or length cannot be read, and no pace mark is
// drawn. Read is false for a window the program names only a limit for, which
// has no bar. Limit is nil where the program takes none.
type payrollWindow struct {
	Name    string
	Read    bool
	Limit   *windowLimit
	ResetAt string
	Share   float64
	Stop    float64
	Pace    float64
	HasPace bool
	Stale   bool
}

// windowLimit is one window's stop as a person may change it: the one the
// program says it uses, the one last chosen here, nil where nobody chose, and
// how the two stand. Value is what the box and the handle show: the one
// chosen, or the one in use with no choice or a refused one. State is "set"
// once the program uses the choice,
// "refused" where it would not take that value, "asked" until it says either,
// and empty with no choice. Only the program confirms.
type windowLimit struct {
	InUse, Value  string
	Choice        *board.LimitChoice
	State, Reason string
}

func limitFor(reported board.ReportedLimit, choice board.LimitChoice, chosen bool) *windowLimit {
	percent := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	l := &windowLimit{InUse: percent(reported.Stop)}
	l.Value = l.InUse
	if !chosen {
		return l
	}
	l.Choice, l.Value = &choice, strconv.Itoa(choice.Stop)
	switch want := float64(choice.Stop); {
	case reported.Stop == want:
		l.State = "set"
	case reported.RefusedStop != nil && *reported.RefusedStop == want:
		l.State, l.Reason, l.Value = "refused", reported.RefusedReason, l.InUse
	default:
		l.State = "asked"
	}
	return l
}

// windowRows is a row for every window read, and then for every window the
// program names a limit for but has not read.
func windowRows(src board.Source, choices map[string]board.LimitChoice, now time.Time) []payrollWindow {
	rows := make([]payrollWindow, 0, len(src.Windows))
	for _, win := range src.Windows {
		row := payrollWindow{Name: win.Name, Read: true, Share: win.Share, Stop: win.Stop, ResetAt: win.ResetAt}
		row.Pace, row.HasPace, row.Stale = windowPace(win, now)
		rows = append(rows, row)
	}
	for _, reported := range src.Limits {
		at := slices.IndexFunc(rows, func(r payrollWindow) bool { return r.Name == reported.Window })
		if at < 0 {
			at = len(rows)
			rows = append(rows, payrollWindow{Name: reported.Window})
		}
		choice, chosen := choices[reported.Window]
		rows[at].Limit = limitFor(reported, choice, chosen)
	}
	return rows
}

// looseService is a service with no card that a person has switched a model
// of: the choice is shown until the program reports the service.
type looseService struct {
	Actor string
	offerService
	listPlace
}

// cardModels puts each card's models on it, a long list already unfolded when
// open says so, and answers the services left over that hold a choice. A
// removed service's models are not shown.
func (s *site) cardModels(cards []serviceCard, open bool, now time.Time) ([]looseService, error) {
	paused, err := s.board.SourceChoices()
	if err != nil {
		return nil, err
	}
	offers, err := s.modelOffers(now, paused)
	if err != nil {
		return nil, err
	}
	for i := range cards {
		key := [2]string{cards[i].Actor, cards[i].Name}
		if o, ok := offers[key]; ok {
			delete(offers, key)
			o.arrange()
			o.Open = open
			cards[i].Models = &o
		}
	}
	var loose []looseService
	for key, o := range offers {
		if paused[key[0]][key[1]].Removed {
			continue
		}
		o.Rows = slices.DeleteFunc(o.Rows, func(r offerRow) bool { return r.Switch.Choice == nil })
		for i := range o.Rows {
			o.Rows[i].Switch.Gone = "" // the block says it once, for them all
		}
		if len(o.Rows) > 0 {
			loose = append(loose, looseService{Actor: key[0], offerService: o})
		}
	}
	slices.SortFunc(loose, func(a, b looseService) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Actor, b.Actor))
	})
	return loose, nil
}

// servicesData is the Services page: the picker, and then of the runner picked
// the cards in use and the services it does not report, which make the list,
// the one of them shown, whether the address named it, the services a person
// removed, whether it can add a service, the requests not yet
// added and the form. Reported is whether any runner has a service to show.
type servicesData struct {
	Bar            runnerBar
	Cards, Removed []serviceCard
	Loose          []looseService
	Card           *serviceCard
	Other          *looseService
	Named          bool
	Back           string
	Reported       bool
	CanAdd         bool
	Requests       []addLine
	Add            addForm
}

// Script says the page has a control the script works: the form for adding a
// service, or a limit of the service shown.
func (d servicesData) Script() bool { return d.CanAdd || d.Card != nil && d.Card.Handles() }

// choose picks the service shown: the one asked for where the list has it, and
// otherwise the first of the list.
func (d *servicesData) choose(program, asked string) {
	card := slices.IndexFunc(d.Cards, func(c serviceCard) bool { return c.Name == asked })
	other := slices.IndexFunc(d.Loose, func(l looseService) bool { return l.Name == asked })
	d.Named = card >= 0 || other >= 0
	if !d.Named && len(d.Cards) > 0 {
		card = 0
	} else if !d.Named && len(d.Loose) > 0 {
		other = 0
	}
	for i := range d.Cards {
		d.Cards[i].Href = serviceURL(program, d.Cards[i].Name)
	}
	for i := range d.Loose {
		d.Loose[i].Href = serviceURL(program, d.Loose[i].Name)
	}
	switch {
	case card >= 0:
		d.Cards[card].Current, d.Card = true, &d.Cards[card]
	case other >= 0:
		d.Loose[other].Current, d.Other = true, &d.Loose[other]
	}
}

// addLine is one request still waiting or refused, and the program asked.
type addLine struct {
	Actor     string
	Connected bool
	board.ServiceAdd
}

// addForm is the form for adding a service, as last sent, so that a refusal
// loses nothing typed. Error is why it was refused.
type addForm struct {
	Program, Name, URL, Type, Models string
	Free, Emergency                  bool
	Error                            string
}

// adding is whether the runner can add a service, and its requests not yet
// added, oldest first.
func (s *site) adding(name string) (bool, []addLine, error) {
	list, err := s.board.ProgramSources()
	if err != nil {
		return false, nil, err
	}
	can := slices.ContainsFunc(list, func(p board.ProgramSources) bool { return p.Actor == name && p.TakesAdds })
	kept, err := s.board.SourceAdds()
	if err != nil {
		return false, nil, err
	}
	var lines []addLine
	connected := s.programs != nil && s.programs.Connected(name)
	for _, a := range kept[name] {
		if a.State != "added" {
			lines = append(lines, addLine{Actor: name, Connected: connected, ServiceAdd: a})
		}
	}
	slices.SortFunc(lines, func(a, b addLine) int { return cmp.Or(cmp.Compare(a.At, b.At), cmp.Compare(a.ID, b.ID)) })
	return can, lines, nil
}

// windowPace is how far into the window now is, as the share of it already
// gone, capped to 0 to 100. The window runs [reset−length, reset]; a window
// already reset by now is stale. A reset time or length that cannot be read
// carries no pace mark.
func windowPace(win board.SourceWindow, now time.Time) (pace float64, hasPace, stale bool) {
	reset, err := time.Parse(time.RFC3339, win.ResetAt)
	if err != nil {
		return 0, false, false
	}
	length, err := time.ParseDuration(win.Length)
	if err != nil || length <= 0 {
		return 0, false, false
	}
	stale = !now.Before(reset)
	pace = float64(now.Sub(reset.Add(-length))) / float64(length) * 100
	pace = math.Max(0, math.Min(100, pace))
	return pace, true, stale
}

// serviceCards is a card for every source every program reports, in the order
// the page shows them.
func (s *site) serviceCards(now time.Time) ([]serviceCard, error) {
	list, err := s.board.ProgramSources()
	if err != nil {
		return nil, err
	}
	choices, err := s.board.SourceChoices()
	if err != nil {
		return nil, err
	}
	limits, err := s.board.LimitChoices()
	if err != nil {
		return nil, err
	}
	leaves, err := s.pauseWarnings(list, choices)
	if err != nil {
		return nil, err
	}
	var cards []serviceCard
	for _, p := range list {
		connected := s.programs != nil && s.programs.Connected(p.Actor)
		readAgo := ""
		if t, err := time.Parse(time.RFC3339, p.ReadAt); err == nil {
			readAgo = heardAgo(now.Sub(t))
		}
		for _, src := range p.Sources {
			card := serviceCard{
				Name: src.Name, Actor: p.Actor, Reason: src.Reason,
				ReadAt: p.ReadAt, ReadAgo: readAgo, Connected: connected,
				Free: src.Free, Agents: src.Agents,
				Windows: windowRows(src, limits[p.Actor][src.Name], now),
				Refused: src.Refused, Asked: slices.Contains(p.Asked, src.Name),
				Paused: src.Paused, Leaves: leaves(p.Actor, src.Name),
			}
			if c, ok := choices[p.Actor][src.Name]; ok {
				card.Choice = &c
			}
			card.Health, card.Tone = serviceHealth(src, connected, readAgo, now)
			cards = append(cards, card)
		}
	}
	// The board's order is unspecified; the program settles two of one name.
	slices.SortFunc(cards, func(a, b serviceCard) int {
		return cmp.Or(cmp.Compare(healthRank(a.Health), healthRank(b.Health)),
			cmp.Compare(a.Name, b.Name), cmp.Compare(a.Actor, b.Actor))
	})
	return cards, nil
}

// services renders the Services page.
func (s *site) services(w http.ResponseWriter, r *http.Request) {
	// A service is paid and kept for emergencies unless a person says not.
	s.renderServices(w, r, http.StatusOK, addForm{Type: "openai", Emergency: true}, r.URL.Query().Get("runner"))
}

// renderServices renders the Services page of the runner asked for, with the
// form as given.
func (s *site) renderServices(w http.ResponseWriter, r *http.Request, status int, form addForm, asked string) {
	bar, err := s.runnerBar("/services", asked, deskNow(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cards, err := s.serviceCards(deskNow(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name := bar.Picked.Name
	data := servicesData{Bar: bar, Add: form, Reported: len(cards) > 0, Back: runnerURL("/services", name)}
	cards = ofRunner(cards, name, func(c serviceCard) string { return c.Actor })
	if data.Loose, err = s.cardModels(cards, r.URL.Query().Get("open") != "", deskNow(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	data.Loose = ofRunner(data.Loose, name, func(l looseService) string { return l.Actor })
	if data.CanAdd, data.Requests, err = s.adding(name); err != nil {
		s.fail(w, r, err)
		return
	}
	for _, c := range cards {
		if c.Removed() {
			data.Removed = append(data.Removed, c)
			continue
		}
		data.Cards = append(data.Cards, c)
	}
	data.choose(name, r.URL.Query().Get("service"))
	p := page{Title: "Services", Data: data}
	if !data.CanAdd {
		p.Error = form.Error // no form to show it in
	}
	s.render(w, r, status, "services", p)
}

// addSource asks a program to add the service a person described. A refusal
// renders the page again with what was typed, rather than sending the browser
// back to an empty form.
func (s *site) addSource(w http.ResponseWriter, r *http.Request) {
	if !s.formRead(w, r, "/services") {
		return
	}
	field := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	cost := field("cost")
	form := addForm{
		Program: r.PostFormValue("program"), Name: field("name"), URL: field("url"), Type: field("type"),
		Models: r.PostFormValue("models"), Free: cost == "free", Emergency: field("emergency") != "",
	}
	var models []string
	for line := range strings.SplitSeq(form.Models, "\n") {
		if m := strings.TrimSpace(line); m != "" {
			models = append(models, m)
		}
	}
	var err error
	switch {
	case form.Program == "":
		err = &board.Error{Kind: board.Invalid, Msg: "Choose the runner to add it to."}
	case cost != "paid" && cost != "free":
		err = &board.Error{Kind: board.Invalid, Msg: "Choose free or paid."}
	default:
		err = s.board.AddSource(actor(r), form.Program, board.AddRequest{
			Name: form.Name, URL: form.URL, Type: form.Type, Models: models,
			Free: form.Free, Emergency: form.Emergency,
		})
	}
	if err == nil {
		s.done(w, r, addedAt(form.Program), nil)
		return
	}
	status := http.StatusServiceUnavailable
	form.Error = "The board is unavailable. Try again shortly."
	if e := (*board.Error)(nil); errors.As(err, &e) {
		status, form.Error = http.StatusBadRequest, e.Msg
		if e.Kind == board.Conflict {
			status = http.StatusConflict
		}
	} else {
		log.Printf("web: %s %s: %v", r.Method, r.URL.Path, err)
	}
	s.renderServices(w, r, status, form, form.Program)
}

// addedAt is where the browser lands after a request is sent or taken back:
// at its runner's lines and the form, at the top of the page.
func addedAt(program string) string { return runnerURL("/services", program) + "#add-service" }

// cancelAdd withdraws a waiting request, or dismisses a refused one.
func (s *site) cancelAdd(w http.ResponseWriter, r *http.Request) {
	if !s.formRead(w, r, "/services") {
		return
	}
	program := r.PostFormValue("program")
	s.done(w, r, addedAt(program), s.board.CancelAdd(program, r.PostFormValue("id")))
}
