package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// Pause and Start on a service's card (S-207). Everything here is invented.

const (
	pauseForm = `action="/programs/pause-source"`
	startForm = `action="/programs/start-source"`
	pausedTag = `<span class="tag">Paused</span>`
)

func pressChoice(t *testing.T, h http.Handler, path, source string) string {
	t.Helper()
	w := post(h, "example.com", path, "bp_good", url.Values{"program": {"prog"}, "source": {source}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/services?runner=prog&service="+source {
		t.Fatalf("status %d to %q", w.Code, w.Header().Get("Location"))
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == flashName {
			msg, _ := url.QueryUnescape(c.Value)
			return msg
		}
	}
	return ""
}

func servicesBody(h http.Handler) string { return get(h, "/services", "bp_good").Body.String() }

func claude(paused bool) board.Source {
	return board.Source{Name: "claude", State: "open", Reason: "In use.", Paused: paused}
}

// Asked until the engine confirms, then Paused; asked to start until it says
// it has.
func TestPauseAndStartAreAskedUntilTheEngineConfirms(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{claude(false)}))
	page := servicesBody(h)
	wantAll(t, page, pauseForm, `name="source" value="claude"`)
	wantNone(t, page, startForm, "Asked the engine", "Paused")

	if msg := pressChoice(t, h, "/programs/pause-source", "claude"); msg != "" {
		t.Fatalf("the press was not taken: %q", msg)
	}
	page = servicesBody(h)
	wantAll(t, page, startForm, "Asked the engine to pause this (by tester, ", "It will when it connects.")
	wantNone(t, page, pauseForm, "Paused")

	// An older engine resends without the flag: still only asked.
	setSources(t, b.SetSources("prog", []board.Source{claude(false)}))
	wantNone(t, servicesBody(h), "Paused")

	setSources(t, b.SetSources("prog", []board.Source{claude(true)}))
	page = servicesBody(h)
	wantAll(t, page, pausedTag, "Paused by tester on ", "In use.", startForm)
	wantNone(t, page, pauseForm, "Asked the engine")

	pressChoice(t, h, "/programs/start-source", "claude")
	page = servicesBody(h)
	wantAll(t, page, pausedTag, "Asked the engine to start this again: it will when it connects.", pauseForm)
	wantNone(t, page, startForm, "Paused by")

	setSources(t, b.SetSources("prog", []board.Source{claude(false)}))
	page = servicesBody(h)
	wantAll(t, page, pauseForm)
	wantNone(t, page, "Paused", "Asked the engine")
}

// What the engine says it paused without anyone here asking is shown, and no
// request is claimed.
func TestAPauseNobodyChoseHereIsNotSaidToBeAsked(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{claude(true)}))
	page := servicesBody(h)
	wantAll(t, page, pausedTag, pauseForm)
	wantNone(t, page, startForm, "Asked the engine", "Paused by")
}

func TestAConnectedEngineIsNotSaidToBeAwayAfterAPress(t *testing.T) {
	_, b, _, _ := payrollSite(t)
	programs := live.NewPrograms(func(string, string) error { return nil }, time.Hour)
	t.Cleanup(programs.Close)
	gone := programs.Connect("demo", "prog")
	defer gone()
	h := New(known, b, nil, nil, nil, nil, nil, programs)
	setSources(t, b.SetSources("prog", []board.Source{claude(false)}))
	pressChoice(t, h, "/programs/pause-source", "claude")
	page := servicesBody(h)
	wantAll(t, page, "Asked the engine to pause this")
	wantNone(t, page, "when it connects")
}

// A bearer token presses neither.
func TestAnAgentsTokenCannotPauseOrStart(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{claude(false)}))
	for _, path := range []string{"/programs/pause-source", "/programs/start-source"} {
		r := httptest.NewRequest("POST", "http://example.com"+path, strings.NewReader("program=prog&source=claude"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer bp_good")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/sign-in") {
			t.Fatalf("%s: status %d to %q", path, w.Code, w.Header().Get("Location"))
		}
	}
	if all, err := b.SourceChoices(); err != nil || len(all) != 0 {
		t.Fatalf("choices %+v, %v", all, err)
	}
}

// Paused wins over the other marks on both pages, the engine's reason still
// shows, and a paused service needs no attention.
func TestPausedWinsOverOtherMarksAndNeedsNoAttention(t *testing.T) {
	refused := board.Source{Name: "a", State: "closed", Reason: "Signed out.", Refused: true, Paused: true}
	cut := cutOff("b", "Not answering.")
	cut.Paused = true
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{refused, cut}))
	page := everyService(t, h, "/services", time.Now())
	wantAll(t, page, pausedTag, "Signed out.", "Not answering.", tryForm)
	wantNone(t, page, needsYou, notReachable)
	cards, err := (&site{board: b}).serviceCards(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cards {
		if c.needsAttention() {
			t.Errorf("%s is counted", c.Name)
		}
	}
	models := modelsPageWith(t, []board.Source{refused, cut}, tried("decide", "a", "m"), tried("rescue", "b", "n"))
	wantAll(t, models, pausedTag+` <span class="muted">Signed out.</span>`, pausedTag+` <span class="muted">Not answering.</span>`)
	wantNone(t, models, needsYou, notReachable)
}

// The warning names the jobs and agents pausing would leave with no unpaused
// service.
func TestPausingTheLastServiceForAJobOrAgentWarns(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetStaff("prog", []board.Agent{
		{ID: "a1", Name: "Ada", Role: "coder", Colour: "#112233"},
		{ID: "a2", Name: "Bo", Role: "coder", Colour: "#112233"},
	}))
	with := func(name string, agents ...string) board.Source {
		return board.Source{Name: name, State: "open", Agents: agents}
	}
	setSources(t, b.SetSources("prog", []board.Source{with("one", "a1", "a2"), with("two", "a2"), with("three")}))
	unused := tried("rescue", "three", "m")
	unused.InUse, unused.Group = false, ""
	setSources(t, b.SetScorecard("prog", []board.Score{
		tried("decide", "one", "m"), tried("write_tests", "one", "m"), tried("decide", "two", "m"),
		tried("rescue", "one", "m"), unused,
	}))
	card := func(name string) string {
		t.Helper()
		_, c, _ := strings.Cut(get(h, "/services?service="+name, "bp_good").Body.String(), "<article")
		if !strings.Contains(c, "<h2>"+name+"</h2>") {
			t.Fatalf("no card for %s", name)
		}
		return c
	}
	const lead = "Pausing this leaves no unpaused service for "
	wantAll(t, card("one"), lead+"the Write tests job, the Rescue job or Ada.")
	wantNone(t, card("two"), lead)
	wantNone(t, card("three"), lead)

	// With the other service chosen as paused, more is left without one.
	pressChoice(t, h, "/programs/pause-source", "two")
	wantAll(t, card("one"), lead+"the Write tests job, the Decide job, the Rescue job, Ada or Bo.")
	// A card that offers Start has nothing to warn about.
	wantNone(t, card("two"), lead)
}
