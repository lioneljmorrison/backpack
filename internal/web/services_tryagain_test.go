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

// Try again for a refused source, on its card on the Services page (S-204,
// S-206). Everything here
// is invented.

const tryForm = `action="/programs/try-source"`

func refusedIn(t *testing.T, b *board.Board, name string) {
	t.Helper()
	setSources(t, b.SetSources("prog", []board.Source{{Name: name, State: "closed", Reason: "Signed <b>out</b>.", Refused: true}}))
}

func pressSource(t *testing.T, h http.Handler, source string) string {
	t.Helper()
	w := post(h, "example.com", "/programs/try-source", "bp_good", url.Values{"program": {"prog"}, "source": {source}})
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

// One button a source, however many jobs its models are in, and for a program
// with no scorecard too.
func TestTryAgainOnTheServicesPage(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	refusedIn(t, b, "claude")
	body := func() string { return get(h, "/services", "bp_good").Body.String() }
	wantAll(t, body(), tryForm, `name="source" value="claude"`, "Signed &lt;b&gt;out&lt;/b&gt;.")
	setSources(t, b.SetScorecard("prog", []board.Score{tried("decide", "claude", "m"), tried("rescue", "claude", "m")}))
	if n := strings.Count(body(), tryForm); n != 1 {
		t.Fatalf("%d buttons for one source", n)
	}

	if msg := pressSource(t, h, "claude"); msg != "" {
		t.Fatalf("the press was not taken: %q", msg)
	}
	page := body()
	// No engine is connected: the request waits for it.
	wantAll(t, page, "Asked the engine to try again", "when it connects", needsYou)
	wantNone(t, page, tryForm)
	if msg := pressSource(t, h, "claude"); !strings.Contains(msg, "already asked") {
		t.Errorf("a second press says %q", msg)
	}

	setSources(t, b.SetSources("prog", []board.Source{{Name: "claude", State: "open"}}))
	page = body()
	wantNone(t, page, tryForm, "Asked the engine", "Needs you")
	if msg := pressSource(t, h, "claude"); !strings.Contains(msg, "not refused") {
		t.Errorf("a press after it reopened says %q", msg)
	}
}

// A bearer token presses nothing: the route takes only a signed-in browser.
func TestAnAgentsTokenCannotPressTryAgain(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	refusedIn(t, b, "claude")
	r := httptest.NewRequest("POST", "http://example.com/programs/try-source", strings.NewReader("program=prog&source=claude"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer bp_good")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/sign-in") {
		t.Fatalf("status %d to %q", w.Code, w.Header().Get("Location"))
	}
	kept, err := b.ProgramSources()
	if err != nil || len(kept) != 1 || len(kept[0].Asked) != 0 {
		t.Fatalf("sources %+v, %v", kept, err)
	}
}

func TestAConnectedEngineIsNotSaidToBeAway(t *testing.T) {
	_, b, _, _ := payrollSite(t)
	programs := live.NewPrograms(func(string, string) error { return nil }, time.Hour)
	t.Cleanup(programs.Close)
	gone := programs.Connect("demo", "prog")
	defer gone()
	h := New(known, b, nil, nil, nil, nil, nil, programs)
	refusedIn(t, b, "claude")
	setSources(t, b.TrySource("prog", "claude"))
	page := get(h, "/services", "bp_good").Body.String()
	wantAll(t, page, "Asked the engine to try again.")
	wantNone(t, page, "when it connects", tryForm)
}
