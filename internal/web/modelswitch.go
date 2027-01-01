package web

import (
	"fmt"
	"hash/fnv"
	"net/http"
	"slices"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A person turns a model on or off for the whole engine (S-243), on its
// service's card (S-245), and for one job (S-199), in its cell of the Models
// grid. The card's switch shows what was chosen, or, for a model nobody has
// switched, whether the engine uses it. A cell's shows whether the model may
// do the job, which it may until someone says not. A choice is "asked" until
// the program's own report agrees.

// modelSwitch is one model's switch and what is said beside it.
type modelSwitch struct {
	Program, Source, Model, Anchor string
	// Job and JobName are a cell's job, empty on a card's switch.
	Job, JobName string
	On           bool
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
	// jobChoices is what a person chose of models at jobs, and sentAt when
	// the scorecard was received.
	jobChoices map[board.ModelJobRef]board.ModelChoice
	sentAt     string
}

// jobOff says a person turned the model off for the job.
func (in switching) jobOff(job string, model board.ModelRef) bool {
	c, chosen := in.jobChoices[board.ModelJobRef{Job: job, Source: model.Source, Model: model.Model}]
	return chosen && !c.On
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
		ref := board.ModelRef{Source: w.Source, Model: w.Model}
		if w.On {
			w.Leaves = leftWithout(ref, in, off)
		}
		row.Jobs = cellSwitches(ref, in, off)
	}
}

// cellSwitches is a switch for each job the scorecard has the model at.
func cellSwitches(model board.ModelRef, in switching, off map[board.ModelRef]bool) map[string]modelSwitch {
	out := map[string]modelSwitch{}
	for _, job := range in.jobs {
		for _, row := range slices.Concat(job.Used, job.Unused) {
			if row.Source != model.Source || row.Model != model.Model {
				continue
			}
			w := modelSwitch{
				Program: in.program, Source: model.Source, Model: model.Model, Job: job.id, JobName: job.Name,
				Anchor: anchor("mj", in.program, job.id, model.Source, model.Model),
				On:     true, Word: "On", Connected: in.connected,
			}
			if !row.InUse {
				w.Word = "Not used"
			}
			if c, chosen := in.jobChoices[board.ModelJobRef{Job: job.id, Source: model.Source, Model: model.Model}]; chosen {
				w.Choice, w.On = &c, c.On
				w.Asked = !confirmed(c, row.InUse, row.InUse, in.sentAt)
				w.Word = map[bool]string{true: "On", false: "Off"}[c.On]
				if w.Asked {
					w.Word = map[bool]string{true: "Asked on", false: "Asked off"}[c.On]
				}
			}
			if w.On && leftAt(job, model, in, off) {
				w.Leaves = job.Name
			}
			out[job.id] = w
		}
	}
	return out
}

// leftAt says the model is in use for the job and no other model in use could
// take its place: not one turned off, altogether or for the job, nor one of a
// paused service.
func leftAt(job modelsJob, model board.ModelRef, in switching, off map[board.ModelRef]bool) bool {
	has, other := false, false
	for _, row := range job.Used {
		ref := board.ModelRef{Source: row.Source, Model: row.Model}
		switch {
		case ref == model:
			has = !in.jobOff(job.id, ref)
		case !off[ref] && !in.jobOff(job.id, ref) && !in.paused[ref.Source].Paused:
			other = true
		}
	}
	return has && !other
}

// leftWithout names the jobs that turning the model off would leave with no
// model.
func leftWithout(model board.ModelRef, in switching, off map[board.ModelRef]bool) string {
	var left []string
	for _, job := range in.jobs {
		if leftAt(job, model, in, off) {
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
// way the model is to be, so a second press changes nothing. Refused or not,
// the browser comes back to the switch, on its service with the whole list
// open; a refusal stays in sight there (style.css).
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
	back := serviceURL(program, source)
	if source != "" {
		back += "&open=1#" + anchor("m", program, source, model)
	}
	s.done(w, r, back, err)
}

// switchModelJob keeps the signed-in person's choice of one cell, and comes
// back to it, refused or not.
func (s *site) switchModelJob(w http.ResponseWriter, r *http.Request) {
	if !s.formRead(w, r, "/models") {
		return
	}
	program, job := r.PostFormValue("program"), r.PostFormValue("job")
	source, model := r.PostFormValue("source"), r.PostFormValue("model")
	allowed := r.PostFormValue("allowed")
	var err error
	if allowed != "true" && allowed != "false" {
		err = &board.Error{Kind: board.Invalid, Msg: "Say whether the model may do the job."}
	} else {
		err = s.board.SwitchModelJob(actor(r), program, job, source, model, allowed == "true")
	}
	back := runnerURL("/models", program)
	if job != "" {
		back += "#" + anchor("mj", program, job, source, model)
	}
	s.done(w, r, back, err)
}
