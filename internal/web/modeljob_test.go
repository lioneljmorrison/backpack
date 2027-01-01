package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A person switches a model on or off for each job, in the Models grid
// (S-199). Everything here is invented.

var jobCell = regexp.MustCompile(`(?s)<td><span class="mg-job">(.*?)</span>(.*?)</td>`)

// cellOf is what the grid paints for a model at a job.
func cellOf(t *testing.T, page, model, job string) string {
	t.Helper()
	for _, m := range jobCell.FindAllStringSubmatch(gridRowOf(t, page, model), -1) {
		if m[1] == job {
			return m[2]
		}
	}
	t.Fatalf("no %s cell for %s", job, model)
	return ""
}

func jobForm(job, source, model, allowed string) url.Values {
	return url.Values{"program": {"prog"}, "job": {job}, "source": {source}, "model": {model}, "allowed": {allowed}}
}

// cellPress presses a cell's switch and comes back to it.
func (s *switchSite) cellPress(job, source, model, allowed string) *httptest.ResponseRecorder {
	s.t.Helper()
	w := post(s.h, "example.com", "/models/job", "bp_good", jobForm(job, source, model, allowed))
	to := "/models?runner=prog#" + anchor("mj", "prog", job, source, model)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != to {
		s.t.Fatalf("status %d to %q: %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	return w
}

func (s *switchSite) jobChoices() map[board.ModelJobRef]board.ModelChoice {
	s.t.Helper()
	return must[map[string]map[board.ModelJobRef]board.ModelChoice](s.t)(s.b.ModelJobChoices())["prog"]
}

// stampJobs sets when every job choice was made and the scorecard received.
func (s *switchSite) stampJobs(chosen, sent string) {
	s.t.Helper()
	g := s.db.SelectGraph(s.prefix + "system")
	if _, err := g.Query("MATCH (c:ModelJobOff) SET c.at = $at", map[string]any{"at": chosen}, nil); err != nil {
		s.t.Fatal(err)
	}
	s.stamp(chosen, sent)
}

const chosenAt, sentBefore, sentAfter = "2026-12-29T11:00:00Z", "2026-12-29T10:59:59Z", "2026-12-29T11:00:01Z"

func TestACellIsASwitchNamingItsModelAndJob(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-a", "model-a"), idle("rescue", "service-a", "model-a"))
	page := s.models()
	cell := cellOf(t, page, "model-a", "Decide")
	wantSwitch(t, cellBody(cell), true, "On")
	wantAll(t, cell, `method="post" action="/models/job"`, `id="mj-`, `name="program" value="prog"`,
		`name="job" value="decide"`, `name="source" value="service-a"`, `name="model" value="model-a"`,
		`name="allowed" value="false"`, `aria-label="Use model-a from service-a for Decide"`)
	// Allowed until someone says not, though the engine doesn't use it there.
	cell = cellOf(t, page, "model-a", "Rescue")
	wantAll(t, cell, `role="switch" aria-checked="true"`, `name="allowed" value="false"`,
		`<span class="switch-word">Not used</span>`)
	// A job its service can't do has a dash and nothing to press.
	wantNone(t, cellOf(t, page, "model-a", "Build"), `role="switch"`, "<form")
}

// cellBody is a cell with its field renamed to the whole-model switch's, so
// that one check reads both.
func cellBody(cell string) string { return strings.ReplaceAll(cell, `name="allowed"`, `name="on"`) }

func TestACellSwitchedOffSaysAskedUntilTheScorecardAgreesAndStaysInTheGrid(t *testing.T) {
	for _, tc := range []struct {
		name, sent string
		inUse      bool
		word       string
	}{
		{"an older scorecard", sentBefore, false, "Asked off"},
		{"one in the same second", chosenAt, false, "Off"},
		{"a later one", sentAfter, false, "Off"},
		{"an older engine still using it", sentAfter, true, "Asked off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSwitchSite(t)
			s.scores(tried("decide", "service-a", "model-a"))
			s.cellPress("decide", "service-a", "model-a", "false")
			if c := s.jobChoices()[board.ModelJobRef{Job: "decide", Source: "service-a", Model: "model-a"}]; c.On || c.By != "tester" {
				t.Fatalf("choice %+v", c)
			}
			row := idle("decide", "service-a", "model-a")
			row.InUse = tc.inUse
			s.scores(row)
			s.stampJobs(chosenAt, tc.sent)
			cell := cellOf(t, s.models(), "model-a", "Decide")
			wantAll(t, cell, `role="switch" aria-checked="false"`, `name="allowed" value="true"`,
				`<span class="switch-word">`+tc.word+`</span>`)
			if tc.word == "Off" {
				wantNone(t, cell, "Asked")
			} else {
				wantAll(t, cell, "by tester, <time")
			}
		})
	}
}

func TestACellSwitchedBackOnSaysAskedUntilTheScorecardUsesIt(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-a", "model-a"))
	s.cellPress("decide", "service-a", "model-a", "false")
	s.scores(idle("decide", "service-a", "model-a"))
	s.cellPress("decide", "service-a", "model-a", "true")
	page := s.models()
	wantAll(t, cellOf(t, page, "model-a", "Decide"), `aria-checked="true"`, `<span class="switch-word">Asked on</span>`)
	// The model is still on, so its card says so.
	wantSwitch(t, rowOf(t, s.page(), "service-a", "model-a"), true, "On")
	s.scores(tried("decide", "service-a", "model-a"))
	wantSwitch(t, cellBody(cellOf(t, s.models(), "model-a", "Decide")), true, "On")
}

func TestAModelOffForEveryJobIsStillOnAndStaysInTheGrid(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-a", "model-a"), tried("rescue", "service-a", "model-a"))
	s.cellPress("decide", "service-a", "model-a", "false")
	s.cellPress("rescue", "service-a", "model-a", "false")
	s.scores(idle("decide", "service-a", "model-a"), idle("rescue", "service-a", "model-a"))
	s.stampJobs(chosenAt, sentAfter)
	page := s.models()
	for _, job := range []string{"Decide", "Rescue"} {
		wantAll(t, cellOf(t, page, "model-a", job), `aria-checked="false"`, `<span class="switch-word">Off</span>`)
	}
	wantNone(t, page, "Tried before", "No model is on")
	wantSwitch(t, rowOf(t, s.page(), "service-a", "model-a"), true, "On")
}

// Turned off altogether and on again: the job choices are kept, and with every
// job off the card does not wait for a use that can't come.
func TestAModelTurnedOffAndOnAgainKeepsItsJobChoices(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-a", "model-a"), tried("rescue", "service-a", "model-a"))
	s.cellPress("decide", "service-a", "model-a", "false")
	s.press("service-a", "model-a", "false")
	s.scores(idle("decide", "service-a", "model-a"), idle("rescue", "service-a", "model-a"))
	s.stampJobs(chosenAt, sentAfter)
	if page := s.models(); inGrid(page, "model-a") {
		t.Errorf("turned off, still in the grid: %s", page)
	}
	s.press("service-a", "model-a", "true")
	s.stampJobs(chosenAt, sentAfter)
	// One job off of two: the other is still to be used.
	wantSwitch(t, rowOf(t, s.page(), "service-a", "model-a"), true, "Asked on")
	wantAll(t, cellOf(t, s.models(), "model-a", "Decide"), `aria-checked="false"`)
	s.cellPress("rescue", "service-a", "model-a", "false")
	s.stampJobs(chosenAt, sentBefore)
	wantSwitch(t, rowOf(t, s.page(), "service-a", "model-a"), true, "Asked on")
	s.stampJobs(chosenAt, sentAfter)
	wantSwitch(t, rowOf(t, s.page(), "service-a", "model-a"), true, "On")
	if c := s.jobChoices(); len(c) != 2 {
		t.Errorf("choices %+v", c)
	}
}

func TestTheLastModelOfAJobWarnsInItsCellAndOnItsCard(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(
		tried("write_tests", "service-a", "only"),
		tried("decide", "service-a", "only"), tried("decide", "service-b", "other"),
		tried("rescue", "service-a", "only"), tried("rescue", "service-b", "other"),
	)
	page := s.models()
	cell := cellOf(t, page, "only", "Write tests")
	wantAll(t, cell, "Only model for Write tests", `aria-describedby="mj-`)
	for _, job := range []string{"Decide", "Rescue"} {
		wantNone(t, cellOf(t, page, "only", job), "Only model", "aria-describedby")
	}
	// A model off for a job no longer counts for it, in the grid or on a card.
	s.cellPress("decide", "service-b", "other", "false")
	page = s.models()
	wantAll(t, cellOf(t, page, "only", "Decide"), "Only model for Decide")
	wantNone(t, cellOf(t, page, "only", "Rescue"), "Only model")
	wantNone(t, cellOf(t, page, "other", "Decide"), "Only model")
	services := s.page()
	wantAll(t, rowOf(t, services, "service-a", "only"),
		"Turning this off leaves no model for the Write tests job or the Decide job.")
	wantNone(t, rowOf(t, services, "service-b", "other"), "Turning this off")
	// The same for a model turned off altogether.
	s.press("service-b", "other", "false")
	wantAll(t, cellOf(t, s.models(), "only", "Rescue"), "Only model for Rescue")
}

func TestACellThePageNeverOfferedIsRefusedAndStoresNothing(t *testing.T) {
	s := newSwitchSite(t)
	s.scores(tried("decide", "service-a", "model-a"))
	for _, form := range []url.Values{
		jobForm("rescue", "service-a", "model-a", "false"),
		jobForm("decide", "service-z", "model-a", "false"),
		jobForm("decide", "service-a", "made-up", "false"),
		jobForm("decide", "service-a", "model-a", ""),
		jobForm("decide", "service-a", "model-a", "off"),
		{},
	} {
		w := post(s.h, "example.com", "/models/job", "bp_good", form)
		if w.Code != http.StatusSeeOther || flashOf(w) == "" || !strings.HasPrefix(w.Header().Get("Location"), "/models") {
			t.Errorf("%v: status %d, flash %q", form, w.Code, flashOf(w))
		}
	}
	if w := post(s.h, "example.com", "/models/job", "", jobForm("decide", "service-a", "model-a", "false")); !strings.HasPrefix(w.Header().Get("Location"), "/sign-in") {
		t.Errorf("signed out: status %d to %q", w.Code, w.Header().Get("Location"))
	}
	if c := s.jobChoices(); len(c) != 0 {
		t.Fatalf("stored %v", c)
	}
}

// A scorecard may name a model its service's list does not. With its job off
// it is used for nothing, and it must still be there to switch back.
func TestAnUnlistedModelOffForItsOnlyJobCanStillBeSwitchedBackOn(t *testing.T) {
	s := newSwitchSite(t)
	s.lists(listed("service-a", offeredModel("another", "")))
	s.scores(tried("decide", "service-a", "model-a"))
	s.cellPress("decide", "service-a", "model-a", "false")
	s.scores(idle("decide", "service-a", "model-a"))
	s.stampJobs(chosenAt, sentAfter)
	page := s.models()
	if !inGrid(page, "model-a") {
		t.Fatalf("no row to switch it back on: %s", page)
	}
	wantAll(t, cellOf(t, page, "model-a", "Decide"), `aria-checked="false"`, `<span class="switch-word">Off</span>`)
	wantAll(t, rowOf(t, s.page(), "service-a", "model-a"), "Gone: service-a no longer lists it.")
	s.cellPress("decide", "service-a", "model-a", "true")
	wantAll(t, cellOf(t, s.models(), "model-a", "Decide"), `<span class="switch-word">Asked on</span>`)
}
