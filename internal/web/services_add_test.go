package web

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// Adding a service from the Services page (S-241). Everything here is
// invented.

const (
	addAction  = `action="/programs/add-source#add-service"`
	cancelForm = `action="/programs/cancel-add#add-service"`
	addBack    = "/services#add-service"
)

// adder reports program's empty list, saying it can add services, with any
// answers given.
func adder(t *testing.T, b *board.Board, program string, adds ...board.AddAnswer) {
	t.Helper()
	if adds == nil {
		adds = []board.AddAnswer{}
	}
	setSources(t, b.SetProgramSources(program, nil, adds))
}

// filled is the form as a person fills it for one program.
func filled(program string) url.Values {
	return url.Values{"program": {program}, "name": {"acme"}, "url": {"https://api.example.com/v1"},
		"type": {"openai"}, "models": {"large-1\r\n\r\n  vendor/small:free  \r\n"}, "cost": {"paid"}, "emergency": {"on"}}
}

func sendAdd(h http.Handler, form url.Values) *httptest.ResponseRecorder {
	return post(h, "example.com", "/programs/add-source", "bp_good", form)
}

func requests(t *testing.T, b *board.Board, program string) []board.ServiceAdd {
	t.Helper()
	all, err := b.SourceAdds()
	if err != nil {
		t.Fatal(err)
	}
	return all[program]
}

func TestNoProgramThatCanAddServicesMeansNoForm(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	none := []string{addAction, "Add a service", "services.js"}
	const cannot = "No engine here can take a new service yet."
	wantNone(t, servicesBody(h), none...)
	wantAll(t, servicesBody(h), cannot)
	setSources(t, b.SetSources("prog", []board.Source{claude(false)}))
	wantNone(t, servicesBody(h), none...)
	wantAll(t, servicesBody(h), cannot)
}

// The button is at the top, with the requests beside it, above every card.
func TestAddAServiceIsAboveTheCards(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetProgramSources("prog", []board.Source{claude(false)}, []board.AddAnswer{}))
	wantRedirect(t, sendAdd(h, filled("prog")), addBack)
	page := servicesBody(h)
	wantOrder(t, page, "<summary>Add a service</summary>", "Asked prog to add", "<article")
	wantNone(t, page, "No engine here can take")
}

func TestOneProgramIsNamedAndNotChosen(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	adder(t, b, "prog")
	page := servicesBody(h)
	wantAll(t, page, addAction, "<summary>Add a service</summary>",
		`<input type="hidden" name="program" value="prog">`, "Adds to <strong>prog</strong>.",
		`name="name"`, `name="url"`, "Include the version part, such as /v1",
		"OpenAI style", "Anthropic style", `<textarea name="models"`,
		`value="paid" checked`, `name="emergency" checked`, "Untick it for everyday use.",
		"The key is never entered here.", `src="/static/services.js?v=`)
	wantNone(t, page, `<select name="program"`, `<details class="add-service" open>`, `type="password"`)
}

func TestSeveralProgramsAreAChoiceWithNoneGuessed(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	adder(t, b, "prog")
	adder(t, b, "other")
	page := servicesBody(h)
	wantAll(t, page, `<select name="program" required>`, `<option value="">Choose an engine</option>`,
		`<option value="other">other</option>`, `<option value="prog">prog</option>`)
	wantNone(t, page, `type="hidden" name="program"`, "selected>prog", "selected>other")
	if !before(page, `value="other"`, `value="prog"`) {
		t.Error("the programs are not in name order")
	}

	form := filled("")
	w := sendAdd(h, form)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Choose the engine to add it to.") {
		t.Fatalf("no program chosen: %d %s", w.Code, w.Body)
	}
}

func TestASentRequestIsSaidToBeAskedThenRefused(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	adder(t, b, "prog")
	wantRedirect(t, sendAdd(h, filled("prog")), addBack)

	got := requests(t, b, "prog")
	if len(got) != 1 || got[0].By != "tester" || got[0].Name != "acme" || got[0].Free || !got[0].Emergency ||
		strings.Join(got[0].Models, " ") != "large-1 vendor/small:free" {
		t.Fatalf("kept %+v", got)
	}
	page := servicesBody(h)
	wantAll(t, page, "Asked prog to add <strong>acme</strong> at https://api.example.com/v1 (by tester, ",
		"It will be sent when it connects.", cancelForm, `aria-label="Cancel adding acme to prog"`, ">Cancel</button>")
	wantNone(t, page, "did not add", ">Dismiss</button>")

	adder(t, b, "prog", board.AddAnswer{ID: got[0].ID, State: "refused", Reason: "there is already a service called acme"})
	page = servicesBody(h)
	wantAll(t, page, "prog did not add <strong>acme</strong>: there is already a service called acme",
		cancelForm, `aria-label="Dismiss the refusal to add acme to prog"`, ">Dismiss</button>")
	wantNone(t, page, "Asked prog", ">Cancel</button>")

	wantRedirect(t, post(h, "example.com", "/programs/cancel-add", "bp_good",
		url.Values{"program": {"prog"}, "id": {got[0].ID}}), addBack)
	wantNone(t, servicesBody(h), `class="add-line"`, "<strong>acme</strong>")
}

// A reason that was only a secret shape is cut away whole.
func TestARefusalWithNoReasonStillReads(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	adder(t, b, "prog")
	wantRedirect(t, sendAdd(h, filled("prog")), addBack)
	id := requests(t, b, "prog")[0].ID
	adder(t, b, "prog", board.AddAnswer{ID: id, State: "refused", Reason: "sk-" + strings.Repeat("a", 40)})
	if got := requests(t, b, "prog")[0].Reason; got != "" {
		t.Fatalf("the fixture's reason was kept as %q", got)
	}
	wantAll(t, servicesBody(h), "prog did not add <strong>acme</strong>, and gave no reason to show.")
}

// Once added, the line goes: the service's own card says the rest.
func TestAnAddedRequestHasNoLine(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	adder(t, b, "prog")
	wantRedirect(t, sendAdd(h, filled("prog")), addBack)
	id := requests(t, b, "prog")[0].ID
	setSources(t, b.SetProgramSources("prog", []board.Source{{Name: "acme", State: "closed",
		Reason: "No key yet. Save it with: runner key acme", Unreachable: true}},
		[]board.AddAnswer{{ID: id, State: "added"}}))
	page := servicesBody(h)
	wantAll(t, page, "runner key acme", notReachable)
	wantNone(t, page, "Asked prog", "did not add", cancelForm)
}

func TestAConnectedProgramIsNotSaidToBeAwayForARequest(t *testing.T) {
	_, b, _, _ := payrollSite(t)
	programs := live.NewPrograms(func(string, string) error { return nil }, time.Hour)
	t.Cleanup(programs.Close)
	gone := programs.Connect("demo", "prog")
	defer gone()
	h := New(known, b, nil, nil, nil, nil, nil, programs)
	adder(t, b, "prog")
	wantRedirect(t, sendAdd(h, filled("prog")), addBack)
	page := servicesBody(h)
	wantAll(t, page, "Asked prog to add <strong>acme</strong>")
	wantNone(t, page, "when it connects")
}

// A waiting request can still be cancelled after its program stops adding.
func TestARequestOutlivesItsProgramsForm(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	adder(t, b, "prog")
	wantRedirect(t, sendAdd(h, filled("prog")), addBack)
	setSources(t, b.SetSources("prog", nil))
	page := servicesBody(h)
	wantAll(t, page, "Asked prog to add <strong>acme</strong>", cancelForm)
	wantNone(t, page, addAction)

	// A form sent from a page loaded before that says why at the top.
	form := filled("prog")
	form.Set("name", "acme-two")
	w := sendAdd(h, form)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `<p class="error" role="alert">prog cannot add services</p>`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestARefusedFormKeepsWhatWasTyped(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	adder(t, b, "prog")
	adder(t, b, "other")
	form := url.Values{"program": {"prog"}, "name": {"Acme Co"}, "url": {"https://api.example.com/v1"},
		"type": {"anthropic"}, "models": {"large-1\nsmall-1"}, "cost": {"free"}}
	w := sendAdd(h, form)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d; %s", w.Code, w.Body)
	}
	page := w.Body.String()
	wantAll(t, page, `<details class="add-service" open>`, `role="alert"`, "name must be at most",
		`<option value="prog" selected>prog</option>`, `value="Acme Co"`, `value="https://api.example.com/v1"`,
		`<option value="anthropic" selected>`, "large-1\nsmall-1</textarea>", `value="free" checked`)
	wantNone(t, page, `name="emergency" checked`, `value="paid" checked`)
	if got := requests(t, b, "prog"); len(got) != 0 {
		t.Fatalf("a refused form was kept: %+v", got)
	}
}

func TestEachWrongFieldIsNamed(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	adder(t, b, "prog")
	for field, c := range map[string]struct{ value, says string }{
		"name":   {"", "name must be"},
		"url":    {"https://api.example.com/v1?x=1", "url must be"},
		"type":   {"soap", "type must be"},
		"models": {" \n ", "models must list"},
		"cost":   {"", "Choose free or paid."},
	} {
		form := filled("prog")
		form.Set(field, c.value)
		w := sendAdd(h, form)
		if w.Code != http.StatusBadRequest || !strings.Contains(html.UnescapeString(w.Body.String()), c.says) {
			t.Errorf("%s: %d, want %q in %s", field, w.Code, c.says, w.Body)
		}
	}
	wantRedirect(t, sendAdd(h, filled("prog")), addBack)
	if w := sendAdd(h, filled("prog")); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "acme is already asked for") {
		t.Errorf("asked twice: %d %s", w.Code, w.Body)
	}
}

// A bearer token adds and cancels nothing.
func TestAnAgentsTokenCannotAddOrCancel(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	adder(t, b, "prog")
	wantRedirect(t, sendAdd(h, filled("prog")), addBack)
	id := requests(t, b, "prog")[0].ID
	other := filled("prog")
	other.Set("name", "acme-two")
	for path, form := range map[string]url.Values{
		"/programs/add-source": other,
		"/programs/cancel-add": {"program": {"prog"}, "id": {id}},
	} {
		r := httptest.NewRequest("POST", "http://example.com"+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer bp_good")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/sign-in") {
			t.Fatalf("%s: status %d to %q", path, w.Code, w.Header().Get("Location"))
		}
	}
	if got := requests(t, b, "prog"); len(got) != 1 || got[0].Name != "acme" {
		t.Fatalf("requests %+v", got)
	}
}

func TestProgramsAndTypedTextAreEscaped(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	adder(t, b, "<b>prog</b>")
	wantRedirect(t, sendAdd(h, filled("<b>prog</b>")), addBack)
	id := requests(t, b, "<b>prog</b>")[0].ID
	form := filled("<b>prog</b>")
	form.Set("name", `"><script>x`)
	form.Set("models", "</textarea><script>y")
	w := sendAdd(h, form)
	wantNone(t, w.Body.String(), "<b>prog", "<script>x", "<script>y")
	adder(t, b, "<b>prog</b>", board.AddAnswer{ID: id, State: "refused", Reason: "<script>z</script>"})
	page := servicesBody(h)
	wantAll(t, page, "&lt;script&gt;z", "&lt;b&gt;prog")
	wantNone(t, page, "<b>prog", "<script>z")
}
