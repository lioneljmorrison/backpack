package web

import (
	"fmt"
	"hash/fnv"
	"net/http"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A person turns a model on or off for the whole engine (S-243). The switch
// shows what was chosen, or, for a model nobody has switched, whether the
// engine uses it. A choice is "asked" until the program's own report agrees.

// modelSwitch is one model's switch and what is said beside it.
type modelSwitch struct {
	Program, Source, Model, Anchor string
	On                             bool
	// Word is what the switch says: it claims a choice only once confirmed.
	Word   string
	Choice *board.ModelChoice
	// Asked is a choice the program has not confirmed, and Connected whether
	// the program is there to hear it.
	Asked, Connected bool
	// Gone says why the model is no longer there, empty while it is.
	// Elsewhere names the other services where it is still on, and Leaves the
	// jobs that turning it off would leave with no model.
	Gone, Elsewhere, Leaves string
	// used is whether the program's own report has it in use.
	used bool
}

// switching is what a program's switches are worked out from, beside their
// own rows.
type switching struct {
	program   string
	jobs      []modelsJob
	paused    map[string]board.SourceChoice
	connected bool
}

// confirmed says the program's report agrees with a choice: on, once its
// scorecard or list uses the model; off, once a scorecard received not before
// the choice uses it for no job. The times are whole seconds, and
// the program may answer a choice within its second with the only scorecard it
// sends for hours, so that second counts: an older scorecard of it still shows
// a model that was in use as in use.
func confirmed(c board.ModelChoice, inUse, scored bool, sentAt string) bool {
	if c.On {
		return inUse
	}
	chosen, chosenErr := time.Parse(time.RFC3339, c.At)
	sent, sentErr := time.Parse(time.RFC3339, sentAt)
	return !scored && chosenErr == nil && sentErr == nil && !sent.Before(chosen)
}

// setSwitches fills in each row's switch.
func setSwitches(services []offerService, in switching) {
	var rows []*offerRow
	for i := range services {
		for _, list := range [][]offerRow{services[i].Shown, services[i].Unused} {
			for j := range list {
				rows = append(rows, &list[j])
			}
		}
	}
	// The services each model is still on at, in the order shown, and the
	// models turned off.
	onAt := map[string][]string{}
	off := map[board.ModelRef]bool{}
	for _, row := range rows {
		w := &row.Switch
		if w.Gone == "" && (w.used || w.Choice != nil && w.Choice.On) {
			onAt[w.Model] = append(onAt[w.Model], w.Source)
		}
		if w.Choice != nil && !w.Choice.On {
			off[board.ModelRef{Source: w.Source, Model: w.Model}] = true
		}
	}
	for _, row := range rows {
		w := &row.Switch
		w.Program, w.Connected = in.program, in.connected
		w.Anchor = anchor("m", in.program, w.Source, w.Model)
		w.Word = "Off"
		if w.On {
			w.Word = "On"
		}
		if w.Asked {
			w.Word = map[bool]string{true: "Asked on", false: "Asked off"}[w.On]
		}
		var others []string
		for _, source := range onAt[w.Model] {
			if source != w.Source {
				others = append(others, source)
			}
		}
		w.Elsewhere = joined(others, "and")
		if w.On {
			w.Leaves = leftWithout(board.ModelRef{Source: w.Source, Model: w.Model}, in, off)
		}
	}
}

// leftWithout names the jobs a model is in use for where no other model in use
// could take its place: not one turned off, nor one of a paused service.
func leftWithout(model board.ModelRef, in switching, off map[board.ModelRef]bool) string {
	var left []string
	for _, job := range in.jobs {
		has, other := false, false
		for _, row := range job.Used {
			ref := board.ModelRef{Source: row.Source, Model: row.Model}
			switch {
			case ref == model:
				has = true
			case !off[ref] && !in.paused[ref.Source].Paused:
				other = true
			}
		}
		if has && !other {
			left = append(left, "the "+job.Name+" job")
		}
	}
	return joined(left, "or")
}

// anchor is a place on the models page, safe whatever the names hold.
func anchor(kind string, names ...string) string {
	h := fnv.New64a()
	for _, name := range names {
		_, _ = h.Write([]byte(name + "\x00")) // a hash never fails to write
	}
	return fmt.Sprintf("%s-%x", kind, h.Sum64())
}

// modelSections is where the Models page has each program's service, by
// program and service.
func (s *site) modelSections() (map[[2]string]string, error) {
	catalogues, err := s.board.ProgramCatalogues()
	if err != nil {
		return nil, err
	}
	scorecards, err := s.board.ProgramScorecards()
	if err != nil {
		return nil, err
	}
	choices, err := s.board.ModelChoices()
	if err != nil {
		return nil, err
	}
	out := map[[2]string]string{}
	add := func(program, source string) { out[[2]string{program, source}] = anchor("svc", program, source) }
	for _, p := range catalogues {
		for _, svc := range p.Services {
			add(p.Actor, svc.Name)
		}
	}
	for _, p := range scorecards {
		for _, score := range p.Scores {
			add(p.Actor, score.Source)
		}
	}
	for program, chosen := range choices {
		for ref := range chosen {
			add(program, ref.Source)
		}
	}
	return out, nil
}

// switchModel keeps the choice of the person signed in. The form says which
// way the model is to be, so a second press changes nothing.
func (s *site) switchModel(w http.ResponseWriter, r *http.Request) {
	if !s.formRead(w, r, "/models") {
		return
	}
	on := r.PostFormValue("on")
	if on != "true" && on != "false" {
		s.done(w, r, "/models", &board.Error{Kind: board.Invalid, Msg: "Say whether the model is to be on or off."})
		return
	}
	s.done(w, r, "/models", s.board.SwitchModel(actor(r),
		r.PostFormValue("program"), r.PostFormValue("source"), r.PostFormValue("model"), on == "true"))
}
