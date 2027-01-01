package web

import (
	"cmp"
	"maps"
	"net/url"
	"slices"
	"time"
)

// A runner is a program as the Services and Models pages call it. Each has its
// own services, switches and limits, and the pages show one at a time (S-246),
// picked by ?runner= in the address. No script and no cookie: every link and
// form return carries it.

// runner is one program as the picker shows it.
type runner struct {
	Name, Href string
	Connected  bool
	// SeenAt is when the board last received something from it, and SeenAgo
	// how long ago that was; both empty for one known only by a kept choice.
	SeenAt, SeenAgo string
	// Attention is how many of its services need the person.
	Attention int
}

// runnerBar is what the top of both pages is given: every runner known, the
// one picked (the zero runner when none is known), and the address of the same
// runner on the other page.
type runnerBar struct {
	Runners []runner
	Picked  runner
	Other   string
}

// runnerURL is the address of a runner's view of a page.
func runnerURL(path, name string) string {
	if name == "" {
		return path
	}
	return path + "?" + url.Values{"runner": {name}}.Encode()
}

// serviceURL is the address of the Services page with one service of a runner
// chosen (S-248), and of the runner's page where none is named.
func serviceURL(program, source string) string {
	if source == "" {
		return runnerURL("/services", program)
	}
	return "/services?" + url.Values{"runner": {program}, "service": {source}}.Encode()
}

// preferRunner orders runners as the picker lists them, the first being the
// one picked when the address names none: those connected, by name, and then
// the rest, the latest heard from first.
func preferRunner(a, b runner) int {
	switch {
	case a.Connected != b.Connected:
		if a.Connected {
			return -1
		}
		return 1
	case a.Connected:
		return cmp.Compare(a.Name, b.Name)
	}
	return cmp.Or(cmp.Compare(b.SeenAt, a.SeenAt), cmp.Compare(a.Name, b.Name))
}

// runnerBar is every runner that has reported or has a choice kept for it, and
// which of them path shows: the one asked for where it is one of them.
func (s *site) runnerBar(path, asked string, now time.Time) (runnerBar, error) {
	var bar runnerBar
	seen, attention := map[string]string{}, map[string]int{}
	// Times are all the board's own, in one form, so the text orders them.
	saw := func(name, at string) { seen[name] = max(seen[name], at) }
	sources, err := s.board.ProgramSources()
	if err != nil {
		return bar, err
	}
	choices, err := s.board.SourceChoices()
	if err != nil {
		return bar, err
	}
	for _, p := range sources {
		saw(p.Actor, p.ReadAt)
		for _, src := range p.Sources {
			card := serviceCard{}
			card.Health, _ = serviceHealth(src, false, "", now)
			if c, ok := choices[p.Actor][src.Name]; ok {
				card.Choice = &c
			}
			if card.needsAttention() {
				attention[p.Actor]++
			}
		}
	}
	scorecards, err := s.board.ProgramScorecards()
	if err != nil {
		return bar, err
	}
	for _, p := range scorecards {
		saw(p.Actor, p.SentAt)
	}
	catalogues, err := s.board.ProgramCatalogues()
	if err != nil {
		return bar, err
	}
	for _, p := range catalogues {
		saw(p.Actor, p.SentAt)
	}
	models, err := s.board.ModelChoices()
	if err != nil {
		return bar, err
	}
	limits, err := s.board.LimitChoices()
	if err != nil {
		return bar, err
	}
	for _, chosen := range [][]string{
		slices.Collect(maps.Keys(choices)), slices.Collect(maps.Keys(models)), slices.Collect(maps.Keys(limits)),
	} {
		for _, name := range chosen {
			saw(name, "")
		}
	}
	for name, at := range seen {
		r := runner{Name: name, Href: runnerURL(path, name), SeenAt: at, Attention: attention[name],
			Connected: s.programs != nil && s.programs.Connected(name)}
		if t, err := time.Parse(time.RFC3339, at); err == nil {
			r.SeenAgo = heardAgo(max(0, now.Sub(t)))
		}
		bar.Runners = append(bar.Runners, r)
	}
	slices.SortFunc(bar.Runners, preferRunner)
	if len(bar.Runners) > 0 {
		at := slices.IndexFunc(bar.Runners, func(r runner) bool { return r.Name == asked })
		bar.Picked = bar.Runners[max(0, at)]
	}
	other := "/models"
	if path == other {
		other = "/services"
	}
	bar.Other = runnerURL(other, bar.Picked.Name)
	return bar, nil
}

// attentionURL is the Services page with a service that needs a person chosen,
// of the runner the picker would take first among those with one, and the page
// as it is when none has one.
func attentionURL(cards []serviceCard) string {
	var with []runner
	for _, c := range cards {
		if c.needsAttention() {
			with = append(with, runner{Name: c.Actor, Connected: c.Connected, SeenAt: c.ReadAt})
		}
	}
	if len(with) == 0 {
		return "/services"
	}
	name := slices.MinFunc(with, preferRunner).Name
	at := slices.IndexFunc(cards, func(c serviceCard) bool { return c.Actor == name && c.needsAttention() })
	return serviceURL(name, cards[at].Name)
}

// ofRunner keeps what belongs to the runner named.
func ofRunner[T any](list []T, name string, actor func(T) string) []T {
	return slices.DeleteFunc(list, func(v T) bool { return actor(v) != name })
}
