package web

import (
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The payroll page is a card per source a program reports (S-143's readings,
// read board-side): its state and reason, whether it is free, the agents
// that use it, and one bar per window — the share used, the stop and the
// pace marks. The cards are grouped per program, with the time its readings
// were read on the group. Pace is the share of the window already gone, from
// the window's reset time and length against the clock at render; a window
// already reset by then is stale, and the card shows the reading's age
// instead of a bar a capped pace would mislead. Nothing here watches: the
// readings change only when a program sends them, and a reload shows the
// latest.

// payrollGroup is one program's cards: the readings under its actor and the
// time the board read them, with how long ago that was.
type payrollGroup struct {
	Actor   string
	ReadAt  string
	ReadAgo string
	Sources []payrollSource
}

// payrollSource is one source's card.
type payrollSource struct {
	Name    string
	State   string
	Reason  string
	Free    bool
	Agents  []string
	Windows []payrollWindow
}

// payrollWindow is one window's bar: the share used, the stop and the pace
// marks, 0 to 100. Stale is whether the window has already reset by render
// time, so the reading is old and its bar would mislead; HasPace is false
// when the window's reset time or length cannot be read, and no pace mark is
// drawn.
type payrollWindow struct {
	Name    string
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

// payroll renders the payroll page: a card per source, grouped per program.
func (s *site) payroll(w http.ResponseWriter, r *http.Request) {
	list, err := s.board.ProgramSources()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The board's order is unspecified; the actor keeps the page stable.
	slices.SortStableFunc(list, func(a, b board.ProgramSources) int {
		return strings.Compare(a.Actor, b.Actor)
	})
	now := deskNow(r)
	groups := make([]payrollGroup, 0, len(list))
	for _, p := range list {
		// A program that reported nothing has nothing to show, and the
		// page's empty note covers it.
		if len(p.Sources) == 0 {
			continue
		}
		g := payrollGroup{Actor: p.Actor, ReadAt: p.ReadAt}
		if t, err := time.Parse(time.RFC3339, p.ReadAt); err == nil {
			g.ReadAgo = heardAgo(now.Sub(t))
		}
		for _, src := range p.Sources {
			card := payrollSource{
				Name: src.Name, State: src.State, Reason: src.Reason,
				Free: src.Free, Agents: src.Agents,
				Windows: make([]payrollWindow, 0, len(src.Windows)),
			}
			for _, win := range src.Windows {
				pw := payrollWindow{Name: win.Name, Share: win.Share, Stop: win.Stop}
				pw.Pace, pw.HasPace, pw.Stale = windowPace(win, now)
				card.Windows = append(card.Windows, pw)
			}
			g.Sources = append(g.Sources, card)
		}
		groups = append(groups, g)
	}
	s.render(w, r, http.StatusOK, "payroll", page{Title: "Payroll", Data: groups})
}
