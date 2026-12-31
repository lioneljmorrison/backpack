package board_test

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A person asks a program to add a service (S-240). Everything here is
// invented.

func addReq(name string) board.AddRequest {
	return board.AddRequest{Name: name, URL: "https://api.example.com/v1", Type: "openai", Models: []string{"large-1"}, Emergency: true}
}

// engine reports an empty source list, saying it can add services, with any
// answers given.
func engine(t *testing.T, b *board.Board, adds ...board.AddAnswer) {
	t.Helper()
	if adds == nil {
		adds = []board.AddAnswer{}
	}
	if err := b.SetProgramSources("prog", nil, adds); err != nil {
		t.Fatal(err)
	}
}

func askAdd(t *testing.T, b *board.Board, by string, req board.AddRequest) {
	t.Helper()
	if err := b.AddSource(by, "prog", req); err != nil {
		t.Fatal(err)
	}
}

// jobsAdds is the add_sources part of a program's job list, as sent.
func jobsAdds(t *testing.T, b *board.Board, actor string) string {
	t.Helper()
	b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}) // refused the second time
	l, err := b.Jobs("demo", actor)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Adds json.RawMessage `json:"add_sources"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	return string(got.Adds)
}

// kept is the requests kept for prog, as the page reads them.
func kept(t *testing.T, b *board.Board) []board.ServiceAdd {
	t.Helper()
	all, err := b.SourceAdds()
	if err != nil {
		t.Fatal(err)
	}
	return all["prog"]
}

// only is prog's one kept request.
func only(t *testing.T, b *board.Board) board.ServiceAdd {
	t.Helper()
	got := kept(t, b)
	if len(got) != 1 {
		t.Fatalf("requests %+v, want one", got)
	}
	return got[0]
}

func wantAddRefused(t *testing.T, err error, k board.Kind, words string) {
	t.Helper()
	var e *board.Error
	if !errors.As(err, &e) || e.Kind != k || !strings.Contains(e.Msg, words) {
		t.Fatalf("got %v, want a refusal of kind %v saying %q", err, k, words)
	}
}

func TestARequestIsOnItsProgramsJobListOnly(t *testing.T) {
	b := newBoard(t)
	told := 0
	b.OnPause(func(string) { told++ })
	if got := jobsAdds(t, b, "prog"); got != `[]` {
		t.Fatalf("add_sources before anything: %s", got)
	}
	engine(t, b)
	req := addReq("acme")
	req.URL, req.Models, req.Free = "https://api.example.com/v1/", []string{"large-1", "vendor/small:free"}, true
	askAdd(t, b, "ann", req)
	a := only(t, b)
	want := `[{"id":"` + a.ID + `","name":"acme","url":"https://api.example.com/v1","type":"openai","models":["large-1","vendor/small:free"],"free":true,"emergency":true}]`
	if got := jobsAdds(t, b, "prog"); got != want {
		t.Fatalf("add_sources %s, want %s", got, want)
	}
	if got := jobsAdds(t, b, "other"); got != `[]` {
		t.Fatalf("another program is told %s", got)
	}
	if a.State != "waiting" || a.By != "ann" || a.At == "" || a.Reason != "" || len(a.ID) != 16 {
		t.Fatalf("kept %+v", a)
	}
	if told != 1 {
		t.Fatalf("announced %d times, want 1", told)
	}
}

func TestRequestsAreListedOldestFirstThenById(t *testing.T) {
	b := newBoard(t)
	engine(t, b)
	for _, n := range []string{"acme", "bolt", "crux"} {
		askAdd(t, b, "ann", addReq(n))
	}
	var sent []board.SourceAdd
	if err := json.Unmarshal([]byte(jobsAdds(t, b, "prog")), &sent); err != nil {
		t.Fatal(err)
	}
	got := kept(t, b)
	if len(sent) != 3 || len(got) != 3 {
		t.Fatalf("sent %+v, kept %+v", sent, got)
	}
	for i := 1; i < 3; i++ {
		if got[i-1].At > got[i].At || got[i-1].At == got[i].At && got[i-1].ID > got[i].ID {
			t.Fatalf("out of order: %+v", got)
		}
	}
	for i := range sent {
		if sent[i].ID != got[i].ID {
			t.Fatalf("the job list and the page disagree: %+v, %+v", sent, got)
		}
	}
}

func TestAProgramThatCannotAddServicesTakesNoRequest(t *testing.T) {
	b := newBoard(t)
	wantAddRefused(t, b.AddSource("ann", "prog", addReq("acme")), board.Conflict, "prog cannot add services")
	send(t, b, openSource("claude"))
	wantAddRefused(t, b.AddSource("ann", "prog", addReq("acme")), board.Conflict, "prog cannot add services")
	engine(t, b)
	askAdd(t, b, "ann", addReq("bolt"))
	send(t, b, openSource("claude")) // a list without the field
	wantAddRefused(t, b.AddSource("ann", "prog", addReq("acme")), board.Conflict, "prog cannot add services")
	if a := only(t, b); a.Name != "bolt" || a.State != "waiting" { // what waited, waits
		t.Fatalf("kept %+v", a)
	}
}

func TestBadRequestsAreRefused(t *testing.T) {
	b := newBoard(t)
	engine(t, b)
	for _, c := range []struct {
		why    string
		change func(*board.AddRequest)
		names  string
	}{
		{"no name", func(r *board.AddRequest) { r.Name = "" }, "name"},
		{"capitals", func(r *board.AddRequest) { r.Name = "Acme" }, "name"},
		{"underscore", func(r *board.AddRequest) { r.Name = "ac_me" }, "name"},
		{"starts with a digit", func(r *board.AddRequest) { r.Name = "1acme" }, "name"},
		{"double hyphen", func(r *board.AddRequest) { r.Name = "ac--me" }, "name"},
		{"long name", func(r *board.AddRequest) { r.Name = strings.Repeat("a", 31) }, "name"},
		{"no address", func(r *board.AddRequest) { r.URL = "" }, "url"},
		{"not a web address", func(r *board.AddRequest) { r.URL = "ftp://api.example.com" }, "url"},
		{"no host", func(r *board.AddRequest) { r.URL = "https:///v1" }, "url"},
		{"a port alone", func(r *board.AddRequest) { r.URL = "https://:443/v1" }, "url"},
		{"user name", func(r *board.AddRequest) { r.URL = "https://pasted-secret@api.example.com/v1" }, "url"},
		{"password", func(r *board.AddRequest) { r.URL = "https://u:pasted-secret@api.example.com/v1" }, "url"},
		{"query", func(r *board.AddRequest) { r.URL = "https://api.example.com/v1?key=pasted-secret" }, "url"},
		{"empty query", func(r *board.AddRequest) { r.URL = "https://api.example.com/v1?" }, "url"},
		{"fragment", func(r *board.AddRequest) { r.URL = "https://api.example.com/v1#pasted-secret" }, "url"},
		{"empty fragment", func(r *board.AddRequest) { r.URL = "https://api.example.com/v1#" }, "url"},
		{"space", func(r *board.AddRequest) { r.URL = "https://api.example.com/v1 pasted-secret" }, "url"},
		{"line break", func(r *board.AddRequest) { r.URL = "https://api.example.com/v1\npasted-secret" }, "url"},
		{"unreadable", func(r *board.AddRequest) { r.URL = "https://api.example.com/%zz-pasted-secret" }, "url"},
		{"long address", func(r *board.AddRequest) { r.URL = "https://api.example.com/" + strings.Repeat("a", 177) }, "url"},
		{"type", func(r *board.AddRequest) { r.Type = "other" }, "type"},
		{"no models", func(r *board.AddRequest) { r.Models = nil }, "models"},
		{"21 models", func(r *board.AddRequest) { r.Models = slices.Repeat([]string{"m"}, 21) }, "models"},
		{"empty model", func(r *board.AddRequest) { r.Models = []string{""} }, "models"},
		{"model with a space", func(r *board.AddRequest) { r.Models = []string{"large 1"} }, "models"},
		{"model starting with a sign", func(r *board.AddRequest) { r.Models = []string{"-large"} }, "models"},
		{"long model", func(r *board.AddRequest) { r.Models = []string{strings.Repeat("m", 151)} }, "models"},
	} {
		req := addReq("acme")
		c.change(&req)
		var e *board.Error
		err := b.AddSource("ann", "prog", req)
		if !errors.As(err, &e) || e.Kind != board.Invalid || !strings.Contains(e.Msg, c.names) {
			t.Errorf("%s: got %v, want an invalid refusal naming %s", c.why, err, c.names)
			continue
		}
		if strings.Contains(e.Msg, "pasted-secret") {
			t.Errorf("%s: the refusal repeats the address: %s", c.why, e.Msg)
		}
	}
	if got := kept(t, b); len(got) != 0 {
		t.Fatalf("something was kept: %+v", got)
	}
	// The limits themselves are taken.
	req := addReq("a" + strings.Repeat("b", 29))
	req.URL, req.Type = "http://localhost:8080/"+strings.Repeat("a", 178), "anthropic"
	req.Models = slices.Repeat([]string{strings.Repeat("m", 150)}, 20)
	askAdd(t, b, "ann", req)
}

func TestANameAlreadyAskedForIsRefused(t *testing.T) {
	b := newBoard(t)
	engine(t, b)
	askAdd(t, b, "ann", addReq("acme"))
	first := only(t, b)
	again := addReq("acme")
	again.URL = "https://other.example.com/v1"
	wantAddRefused(t, b.AddSource("bob", "prog", again), board.Conflict, "acme is already asked for")
	if a := only(t, b); a.ID != first.ID || a.URL != first.URL || a.By != "ann" {
		t.Fatalf("the waiting request changed: %+v", a)
	}
}

func TestANewRequestTakesTheSettledOnesPlace(t *testing.T) {
	for _, settled := range []board.AddAnswer{{State: "refused", Reason: "there is already a service called acme"}, {State: "added"}} {
		b := newBoard(t)
		engine(t, b)
		askAdd(t, b, "ann", addReq("acme"))
		settled.ID = only(t, b).ID
		engine(t, b, settled)
		again := addReq("acme")
		again.URL = "https://other.example.com/v1"
		askAdd(t, b, "bob", again)
		if a := only(t, b); a.ID == settled.ID || a.State != "waiting" || a.Reason != "" || a.By != "bob" || a.URL != again.URL {
			t.Fatalf("after %s: %+v", settled.State, a)
		}
	}
}

func TestCancellingARequest(t *testing.T) {
	b := newBoard(t)
	engine(t, b)
	askAdd(t, b, "ann", addReq("acme"))
	askAdd(t, b, "ann", addReq("bolt"))
	ids := map[string]string{}
	for _, a := range kept(t, b) {
		ids[a.Name] = a.ID
	}
	told := 0
	b.OnPause(func(string) { told++ })
	cancel := func(actor, id string) {
		t.Helper()
		if err := b.CancelAdd(actor, id); err != nil {
			t.Fatal(err)
		}
	}
	cancel("other", ids["acme"]) // another program's
	cancel("prog", "nothing")
	if len(kept(t, b)) != 2 || told != 0 {
		t.Fatalf("kept %+v, announced %d", kept(t, b), told)
	}
	cancel("prog", ids["acme"])
	if a := only(t, b); a.Name != "bolt" || told != 1 {
		t.Fatalf("kept %+v, announced %d", a, told)
	}
	// An answer to a cancelled request is ignored.
	engine(t, b, board.AddAnswer{ID: ids["acme"], State: "added"})
	if a := only(t, b); a.State != "waiting" || told != 1 {
		t.Fatalf("kept %+v, announced %d", a, told)
	}
	// An added one is never cancelled; a refused one is dismissed.
	engine(t, b, board.AddAnswer{ID: ids["bolt"], State: "added"})
	cancel("prog", ids["bolt"])
	if a := only(t, b); a.State != "added" {
		t.Fatalf("kept %+v", a)
	}
	askAdd(t, b, "ann", addReq("crux"))
	for _, a := range kept(t, b) {
		ids[a.Name] = a.ID
	}
	engine(t, b, board.AddAnswer{ID: ids["crux"], State: "refused", Reason: "no"})
	cancel("prog", ids["crux"])
	if a := only(t, b); a.Name != "bolt" {
		t.Fatalf("kept %+v", a)
	}
}

func TestAnAnswerSettlesItsRequestOnce(t *testing.T) {
	b := newBoard(t)
	engine(t, b)
	askAdd(t, b, "ann", addReq("acme"))
	askAdd(t, b, "ann", addReq("bolt"))
	askAdd(t, b, "ann", addReq("crux"))
	ids := map[string]string{}
	for _, a := range kept(t, b) {
		ids[a.Name] = a.ID
	}
	told := 0
	b.OnPause(func(string) { told++ })
	// An id that only starts like a real one is unknown.
	engine(t, b, board.AddAnswer{ID: ids["acme"] + " x", State: "refused", Reason: "no"}, board.AddAnswer{ID: "unknown", State: "added"})
	if told != 0 {
		t.Fatalf("an unknown id announced %d times", told)
	}
	answers := []board.AddAnswer{
		{ID: ids["acme"], State: "added"},
		{ID: ids["bolt"], State: "refused", Reason: "there is already a service called bolt"},
	}
	engine(t, b, answers...)
	if told != 1 {
		t.Fatalf("announced %d times, want 1", told)
	}
	var sent []board.SourceAdd
	if err := json.Unmarshal([]byte(jobsAdds(t, b, "prog")), &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].Name != "crux" {
		t.Fatalf("still asked: %+v", sent)
	}
	state := func() map[string]string {
		got := map[string]string{}
		for _, a := range kept(t, b) {
			got[a.Name] = a.State + ":" + a.Reason
		}
		return got
	}
	want := map[string]string{"acme": "added:", "bolt": "refused:there is already a service called bolt", "crux": "waiting:"}
	if got := state(); !maps.Equal(got, want) {
		t.Fatalf("states %v", got)
	}
	// Repeated, even changed: a settled request stays as it is.
	engine(t, b, answers...)
	engine(t, b, board.AddAnswer{ID: ids["bolt"], State: "added"})
	if got := state(); !maps.Equal(got, want) || told != 1 {
		t.Fatalf("states %v, announced %d", got, told)
	}
}

// An answer names only its own program's requests.
func TestAnotherProgramCannotAnswer(t *testing.T) {
	b := newBoard(t)
	engine(t, b)
	askAdd(t, b, "ann", addReq("acme"))
	if err := b.SetProgramSources("other", nil, []board.AddAnswer{{ID: only(t, b).ID, State: "added"}}); err != nil {
		t.Fatal(err)
	}
	if a := only(t, b); a.State != "waiting" {
		t.Fatalf("kept %+v", a)
	}
}

func TestASecretInAReasonIsCut(t *testing.T) {
	b := newBoard(t)
	engine(t, b)
	askAdd(t, b, "ann", addReq("acme"))
	secret := "sk-" + strings.Repeat("x", 20) // invented
	engine(t, b, board.AddAnswer{ID: only(t, b).ID, State: "refused", Reason: "the service said " + secret + " is wrong"})
	if a := only(t, b); a.Reason != "the service said  is wrong" {
		t.Fatalf("reason %q", a.Reason)
	}
}

func TestBadAnswersAreRefusedAndNothingIsWritten(t *testing.T) {
	b := newBoard(t)
	engine(t, b)
	askAdd(t, b, "ann", addReq("acme"))
	id := only(t, b).ID
	ok := board.AddAnswer{ID: id, State: "added"}
	for _, c := range []struct {
		adds  []board.AddAnswer
		names string
	}{
		{[]board.AddAnswer{{State: "added"}}, "id"},
		{[]board.AddAnswer{{ID: strings.Repeat("a", 41), State: "added"}}, "id"},
		{[]board.AddAnswer{ok, ok}, "repeated"},
		{[]board.AddAnswer{{ID: id, State: "waiting"}}, "state"},
		{[]board.AddAnswer{{ID: id, State: "refused"}}, "reason"},
		{[]board.AddAnswer{{ID: id, State: "added", Reason: "why"}}, "reason"},
		{[]board.AddAnswer{{ID: id, State: "refused", Reason: "a\nb"}}, "reason"},
		{[]board.AddAnswer{{ID: id, State: "refused", Reason: "a\x07b"}}, "reason"},
		{[]board.AddAnswer{{ID: id, State: "refused", Reason: strings.Repeat("é", 301)}}, "reason"},
	} {
		wantAddRefused(t, b.SetProgramSources("prog", []board.Source{openSource("claude")}, c.adds), board.Invalid, c.names)
	}
	if a := only(t, b); a.State != "waiting" {
		t.Fatalf("kept %+v", a)
	}
	list, err := b.ProgramSources()
	if err != nil || len(list) != 1 || len(list[0].Sources) != 0 {
		t.Fatalf("a refused answer let the list be written: %+v, %v", list, err)
	}
	engine(t, b, board.AddAnswer{ID: id, State: "refused", Reason: strings.Repeat("é", 300)})
}

// The Services page asks only a program that said it can add services, so the
// list of programs says which did.
func TestTheProgramListSaysWhichCanAddServices(t *testing.T) {
	b := newBoard(t)
	takes := func() bool {
		t.Helper()
		list, err := b.ProgramSources()
		if err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
		return list[0].TakesAdds
	}
	engine(t, b)
	if !takes() {
		t.Error("a program that speaks of adds is not listed as taking them")
	}
	if err := b.SetSources("prog", nil); err != nil {
		t.Fatal(err)
	}
	if takes() {
		t.Error("a list without adds still says the program takes them")
	}
}
