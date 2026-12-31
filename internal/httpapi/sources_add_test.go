package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A request to add a service (S-240). Everything here is invented.

// addsIn is the add_sources part of a jobs event, as sent.
func addsIn(t *testing.T, s *stream) string {
	t.Helper()
	_, raw, ok, ended := s.nextList(3 * time.Second)
	if !ok {
		t.Fatalf("no jobs list arrived (stream ended: %v)", ended)
	}
	var l struct {
		Adds json.RawMessage `json:"add_sources"`
	}
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		t.Fatal(err)
	}
	return string(l.Adds)
}

// putBody sends a body to the sources route, and answers the status and body.
func putBody(t *testing.T, r *jobsRig, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("PUT", r.srv.URL+"/v1/programs/sources", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer bp_a")
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, string(got)
}

func askAcme(r *jobsRig) error {
	return r.b.AddSource("ann", "prog-a", board.AddRequest{Name: "acme", URL: "https://api.example.com/v1",
		Type: "openai", Models: []string{"large-1"}, Emergency: true})
}

func keptAdd(t *testing.T, r *jobsRig) board.ServiceAdd {
	t.Helper()
	all, err := r.b.SourceAdds()
	if err != nil || len(all["prog-a"]) != 1 {
		t.Fatalf("requests %+v, %v", all, err)
	}
	return all["prog-a"][0]
}

func TestARequestIsPushedToTheProgramAndItsAnswerTaken(t *testing.T) {
	r := newJobsRig(t)
	if code, got := putBody(t, r, `{"sources":[],"adds":[]}`); code != http.StatusNoContent {
		t.Fatalf("status %d, %s", code, got)
	}
	a, b := r.open(t, "bp_a"), r.open(t, "bp_b")
	if addsIn(t, a) != `[]` || addsIn(t, b) != `[]` {
		t.Fatal("a request before anyone asked")
	}
	if err := askAcme(r); err != nil {
		t.Fatal(err)
	}
	id := keptAdd(t, r).ID
	want := `[{"id":"` + id + `","name":"acme","url":"https://api.example.com/v1","type":"openai","models":["large-1"],"free":false,"emergency":true}]`
	if got := addsIn(t, a); got != want {
		t.Fatalf("add_sources %s, want %s", got, want)
	}
	b.wantNothing(t)
	body := `{"sources":[],"adds":[{"id":"` + id + `","state":"refused","reason":"there is already a service called acme"}]}`
	if code, got := putBody(t, r, body); code != http.StatusNoContent {
		t.Fatalf("status %d, %s", code, got)
	}
	if got := addsIn(t, a); got != `[]` {
		t.Fatalf("add_sources after the answer: %s", got)
	}
	if kept := keptAdd(t, r); kept.State != "refused" || kept.Reason != "there is already a service called acme" {
		t.Fatalf("kept %+v", kept)
	}
	if code, got := putBody(t, r, body); code != http.StatusNoContent {
		t.Fatalf("status %d, %s", code, got)
	}
	a.wantNothing(t)
}

func TestOnlyAListWithAddsSaysTheProgramCanAddServices(t *testing.T) {
	r := newJobsRig(t)
	for _, c := range []struct {
		body  string
		takes bool
	}{{`{"sources":[]}`, false}, {`{"sources":[],"adds":[]}`, true}, {`{"sources":[]}`, false}} {
		if code, got := putBody(t, r, c.body); code != http.StatusNoContent {
			t.Fatalf("status %d, %s", code, got)
		}
		err := askAcme(r)
		if (err == nil) != c.takes {
			t.Fatalf("after %s: %v", c.body, err)
		}
		if err == nil {
			if err := r.b.CancelAdd("prog-a", keptAdd(t, r).ID); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestBadAddsAreRefusedNamingTheField(t *testing.T) {
	r := newJobsRig(t)
	for _, c := range []struct{ adds, names string }{
		{`null`, "adds"},
		{`{}`, "adds"},
		{`[null]`, "adds[0]"},
		{`[{"state":"added"}]`, "id"},
		{`[{"id":"a1"}]`, "state"},
		{`[{"id":null,"state":"added"}]`, "id"},
		{`[{"id":7,"state":"added"}]`, "id"},
		{`[{"id":"","state":"added"}]`, "id"},
		{`[{"id":"a1","id":"a2","state":"added"}]`, "id"},
		{`[{"id":"a1","state":"added","colour":"red"}]`, "colour"},
		{`[{"id":"a1","state":"added"},{"id":"a1","state":"added"}]`, "repeated"},
		{`[{"id":"a1","state":"maybe"}]`, "state"},
		{`[{"id":"a1","state":"refused"}]`, "reason"},
		{`[{"id":"a1","state":"refused","reason":""}]`, "reason"},
		{`[{"id":"a1","state":"refused","reason":null}]`, "reason"},
		{`[{"id":"a1","state":"added","reason":""}]`, "reason"},
		{`[{"id":"a1","state":"refused","reason":"a\nb"}]`, "reason"},
		{`[{"id":"a1","state":"refused","reason":"\ud800"}]`, "reason"},
		{`[{"id":"a1","state":"refused","reason":"` + strings.Repeat("a", 301) + `"}]`, "reason"},
	} {
		if code, got := putBody(t, r, `{"sources":[],"adds":`+c.adds+`}`); code != http.StatusBadRequest || !strings.Contains(got, c.names) {
			t.Errorf("%s: status %d, %s, want a 400 naming %s", c.adds, code, got, c.names)
		}
	}
	if code, got := putBody(t, r, `{"adds":[]}`); code != http.StatusBadRequest || !strings.Contains(got, "sources") {
		t.Errorf("adds alone: status %d, %s", code, got)
	}
	if code, got := putBody(t, r, `{"sources":[],"adds":[],"adds":[]}`); code != http.StatusBadRequest || !strings.Contains(got, "adds") {
		t.Errorf("adds twice: status %d, %s", code, got)
	}
}

func TestARefusedSourceListLeavesRequestsWaiting(t *testing.T) {
	r := newJobsRig(t)
	putBody(t, r, `{"sources":[],"adds":[]}`)
	if err := askAcme(r); err != nil {
		t.Fatal(err)
	}
	answer := `"adds":[{"id":"` + keptAdd(t, r).ID + `","state":"added"}]`
	bad := `{"sources":[{"name":"codex","state":"shut","reason":"","free":false,"agents":[],"windows":[]}],` + answer + `}`
	if code, got := putBody(t, r, bad); code != http.StatusBadRequest {
		t.Fatalf("status %d, %s", code, got)
	}
	if kept := keptAdd(t, r); kept.State != "waiting" {
		t.Fatalf("kept %+v", kept)
	}
}
