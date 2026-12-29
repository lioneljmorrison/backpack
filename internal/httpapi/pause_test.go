package httpapi

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// putPause sends body as the program whose token it is.
func (r *jobsRig) putPause(t *testing.T, token, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("PUT", r.srv.URL+"/v1/programs/pause", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(got)
}

func (r *jobsRig) pauses(t *testing.T) []board.ProgramPause {
	t.Helper()
	ps, err := r.b.Pauses()
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

const hostOff = `{"problems":[{"text":"the build host is off","fix":"Turn it on"}]}`

func TestAProgramSaysItIsPausedAndCarriesOn(t *testing.T) {
	r := newJobsRig(t)
	if code, body := r.putPause(t, "bp_a", hostOff); code != http.StatusNoContent || body != "" {
		t.Fatalf("status %d, body %q", code, body)
	}
	ps := r.pauses(t)
	if len(ps) != 1 || ps[0].Actor != "prog-a" || ps[0].Problems[0].Fix != "Turn it on" {
		t.Fatalf("pauses %+v", ps)
	}
	if code, _ := r.putPause(t, "bp_b", `{"problems":[]}`); code != http.StatusNoContent || len(r.pauses(t)) != 1 {
		t.Fatal("another program's report touched the pause")
	}
	if code, _ := r.putPause(t, "bp_a", `{"problems":[]}`); code != http.StatusNoContent || len(r.pauses(t)) != 0 {
		t.Fatal("the pause did not end")
	}
}

func TestARefusedPauseReportChangesNothing(t *testing.T) {
	r := newJobsRig(t)
	r.putPause(t, "bp_a", hostOff)
	for body, want := range map[string]string{
		``:                                       "problems",
		`{}`:                                     "missing field problems",
		`{"problems":null}`:                      "problems must be an array",
		`{"problems":[],"problems":[]}`:          "repeated field",
		`{"problems":[],"actor":"x"}`:            "unknown field",
		`{"problems":[]} {}`:                     "after",
		`{"problems":[{"text":"x"}]}`:            "missing field fix",
		`{"problems":[{"text":"x","fix":null}]}`: "fix",
		`{"problems":[{"text":"x","fix":7}]}`:    "fix must be a string",
		`{"problems":[{"text":"x","text":"y","fix":"z"}]}`:                     "repeated field",
		`{"problems":[{"text":"x","fix":"y","since":"now"}]}`:                  "unknown field",
		`{"problems":[{"text":"","fix":"y"}]}`:                                 "text",
		`{"problems":[{"text":"` + strings.Repeat("x", 501) + `","fix":"y"}]}`: "500",
	} {
		code, got := r.putPause(t, "bp_a", body)
		if code != http.StatusBadRequest || !strings.Contains(got, want) {
			t.Errorf("%.60s: status %d, %q, want a 400 naming %q", body, code, got, want)
		}
	}
	if code, _ := r.putPause(t, "", hostOff); code != http.StatusUnauthorized {
		t.Errorf("no token: status %d", code)
	}
	if ps := r.pauses(t); len(ps) != 1 || ps[0].Problems[0].Text != "the build host is off" {
		t.Errorf("a refused report changed the pause: %+v", ps)
	}
}

func TestTryAgainReachesOnlyThePausedProgram(t *testing.T) {
	r := newJobsRig(t)
	r.putPause(t, "bp_a", hostOff)
	a, b := r.open(t, "bp_a"), r.open(t, "bp_b")
	if a.mustList(t).TryAgain || b.mustList(t).TryAgain {
		t.Fatal("asked before anyone pressed")
	}
	press := func() {
		t.Helper()
		if err := r.b.TryAgain("prog-a", r.pauses(t)[0].ID); err != nil {
			t.Fatal(err)
		}
	}
	press()
	if !a.mustList(t).TryAgain {
		t.Fatal("the press did not reach the program")
	}
	b.wantNothing(t)
	r.putPause(t, "bp_a", hostOff) // it checked: still paused
	if a.mustList(t).TryAgain {
		t.Fatal("the press stands after the program's answer")
	}
	// A press while the program is away is there when it comes back.
	a.close()
	time.Sleep(50 * time.Millisecond)
	press()
	if !r.open(t, "bp_a").mustList(t).TryAgain {
		t.Fatal("a press made while it was away is lost")
	}
}
