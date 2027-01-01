package web

import (
	"fmt"
	"hash/fnv"
	"net/http"
	"net/url"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A person turns a model on or off for the whole engine (S-243), on its
// service's card (S-245). The switch shows what was chosen, or, for a model
// nobody has switched, whether the engine uses it. A choice is "asked" until
// the program's own report agrees.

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
		for j := range services[i].Rows {
			rows = append(rows, &services[i].Rows[j])
		}
	}
	// The services each model is still on at, in the order shown, and the
	// models turned off.
	onAt := map[string][]string{}
	off := map[board.ModelRef]bool{}
	for _, row := range rows {
		w := &row.Switch
		// A removed service's models are not shown, so none is said to be on there.
		if w.Gone == "" && !in.paused[w.Source].Removed && (w.used || w.Choice != nil && w.Choice.On) {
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

// anchor is a place on a page, safe whatever the names hold.
func anchor(kind string, names ...string) string {
	h := fnv.New64a()
	for _, name := range names {
		_, _ = h.Write([]byte(name + "\x00")) // a hash never fails to write
	}
	return fmt.Sprintf("%s-%x", kind, h.Sum64())
}

// switchModel keeps the choice of the person signed in. The form says which
// way the model is to be, so a second press changes nothing. The browser comes
// back to the switch, on its runner's page with its card's whole list open; a
// refusal comes back to the top of that page, where it is said.
func (s *site) switchModel(w http.ResponseWriter, r *http.Request) {
	if !s.formRead(w, r, "/services") {
		return
	}
	program, source, model := r.PostFormValue("program"), r.PostFormValue("source"), r.PostFormValue("model")
	on := r.PostFormValue("on")
	var err error
	if on != "true" && on != "false" {
		err = &board.Error{Kind: board.Invalid, Msg: "Say whether the model is to be on or off."}
	} else {
		err = s.board.SwitchModel(actor(r), program, source, model, on == "true")
	}
	back := runnerURL("/services", program)
	if err == nil {
		back = "/services?" + url.Values{"runner": {program}, "open": {anchor("svc", program, source)}}.Encode() +
			"#" + anchor("m", program, source, model)
	}
	s.done(w, r, back, err)
}
