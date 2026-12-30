package web

import (
	"cmp"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The Services page is a card per source a program reports (S-143's readings,
// read board-side): its health, reason, the time of the program's last report,
// whether it is free, the agents that use it, and one bar per window — the
// share used, the stop and the pace marks. Pace is the share of the window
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

// needsAttention says a card is one the floor counts.
func (c serviceCard) needsAttention() bool {
	return c.Health == "Needs you" || c.Health == "Not reachable"
}

// payrollWindow is one window's bar: the share used, the stop and the pace
// marks, 0 to 100. Stale is whether the window has already reset by render
// time, so the reading is old and its bar would mislead; HasPace is false
// when the window's reset time or length cannot be read, and no pace mark is
// drawn.
type payrollWindow struct {
	Name    string
	ResetAt string
	Share   float64
	Stop    float64
	Pace    float64
	HasPace bool
	Stale   bool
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
				Windows: make([]payrollWindow, 0, len(src.Windows)),
				Refused: src.Refused, Asked: slices.Contains(p.Asked, src.Name),
				Paused: src.Paused, Leaves: leaves(p.Actor, src.Name),
			}
			if c, ok := choices[p.Actor][src.Name]; ok {
				card.Choice = &c
			}
			card.Health, card.Tone = serviceHealth(src, connected, readAgo, now)
			for _, win := range src.Windows {
				pw := payrollWindow{Name: win.Name, Share: win.Share, Stop: win.Stop, ResetAt: win.ResetAt}
				pw.Pace, pw.HasPace, pw.Stale = windowPace(win, now)
				card.Windows = append(card.Windows, pw)
			}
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
	s.render(w, r, http.StatusOK, "services", page{Title: "Services", Data: cards})
}
