package web

import (
	"cmp"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The Services page is a card per source a program reports (S-143's readings,
// read board-side): its health, reason, the time of the program's last report,
// whether it is free, the agents that use it, and one bar per window — the
// share used, the stop and the pace marks. Where the program says which stop
// it uses for a window (S-208), a person can ask for another. Pace is the share of the window
// already gone, from the window's reset time and length against the clock at
// render; a window already reset by then is stale, and the card shows the
// reading's age instead of a bar a capped pace would mislead. Nothing here
// watches: the readings change only when a program sends them, and a reload
// shows the latest.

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
}

// healthOrder is the order the cards come in: those that need the person
// first. A source last read by a program now away stands where Working would.
var healthOrder = []string{"Needs you", "Not reachable", "Allowance used up", "Closed", "Paused", "Working", lastRead, "On standby", "Not checked yet"}

const lastRead = "Last read"

// serviceHealth is a card's mark: the one the Models page shows where there is
// one, or else what is left to say of a source that can be asked. Working is
// only said of an open source whose program is connected now. The engine sends
// standby both for a source it has not read and for a paid emergency source
// that is off, and only its reason tells them apart.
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
// how the two stand. State is "set" once the program uses the choice,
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
		l.State, l.Reason = "refused", reported.RefusedReason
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

// servicesData is the Services page: the cards in use, the services a person
// removed, and whether any bar is painted for the legend to explain.
type servicesData struct {
	Cards, Removed []serviceCard
	Legend         bool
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
	cards, err := s.serviceCards(deskNow(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	data := servicesData{}
	for _, c := range cards {
		if c.Removed() {
			data.Removed = append(data.Removed, c)
			continue
		}
		data.Cards = append(data.Cards, c)
		data.Legend = data.Legend || slices.ContainsFunc(c.Windows, func(w payrollWindow) bool { return w.Read && !w.Stale })
	}
	s.render(w, r, http.StatusOK, "services", page{Title: "Services", Data: data})
}
