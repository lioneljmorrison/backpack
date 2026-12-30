package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A service's stop limits (S-208). Everything here is invented.

// limitsIn is the source_limits part of a jobs event, as sent.
func limitsIn(t *testing.T, s *stream) string {
	t.Helper()
	_, raw, ok, ended := s.nextList(3 * time.Second)
	if !ok {
		t.Fatalf("no jobs list arrived (stream ended: %v)", ended)
	}
	var l struct {
		Limits json.RawMessage `json:"source_limits"`
	}
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		t.Fatal(err)
	}
	return string(l.Limits)
}

func TestALimitIsPushedToTheProgramAtOnce(t *testing.T) {
	r := newJobsRig(t)
	r.putSources(t, "bp_a", "")
	a, b := r.open(t, "bp_a"), r.open(t, "bp_b")
	if limitsIn(t, a) != `[]` || limitsIn(t, b) != `[]` {
		t.Fatal("limits before anyone saved one")
	}
	if err := r.b.LimitSource("ann", "prog-a", "codex", "week", "85"); err != nil {
		t.Fatal(err)
	}
	if got := limitsIn(t, a); got != `[{"source":"codex","window":"week","stop":85}]` {
		t.Fatalf("source_limits %s", got)
	}
	b.wantNothing(t)
}

// putLimits sends one source carrying limits, and answers the status and body.
func putLimits(t *testing.T, r *jobsRig, limits string) (int, string) {
	t.Helper()
	body := `{"sources":[{"name":"codex","state":"open","reason":"","free":false,"agents":[],"windows":[],"limits":` + limits + `}]}`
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

func TestTheEnginesLimitsAreKept(t *testing.T) {
	r := newJobsRig(t)
	if code, got := putLimits(t, r, `[{"window":"week","stop":90,"refused_stop":85,"refused_reason":"Too low for this plan."},{"window":"5h","stop":87.5}]`); code != http.StatusNoContent {
		t.Fatalf("status %d, %s", code, got)
	}
	kept, err := r.b.ProgramSources()
	if err != nil || len(kept) != 1 {
		t.Fatalf("sources %+v, %v", kept, err)
	}
	data, err := json.Marshal(kept[0].Sources[0].Limits)
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"window":"week","stop":90,"refused_stop":85,"refused_reason":"Too low for this plan."},{"window":"5h","stop":87.5}]`; string(data) != want {
		t.Fatalf("limits %s, want %s", data, want)
	}
}

func TestBadLimitsAreRefusedNamingTheField(t *testing.T) {
	r := newJobsRig(t)
	for _, c := range []struct{ limits, names string }{
		{`null`, "limits"},
		{`{}`, "limits"},
		{`[null]`, "limits[0]"},
		{`[{"stop":90}]`, "window"},
		{`[{"window":"week"}]`, "stop"},
		{`[{"window":"","stop":90}]`, "window"},
		{`[{"window":"a\nb","stop":90}]`, "window"},
		{`[{"window":"week","stop":"90"}]`, "stop"},
		{`[{"window":"week","stop":101}]`, "stop"},
		{`[{"window":"week","stop":-1}]`, "stop"},
		{`[{"window":"week","stop":null}]`, "stop"},
		{`[{"window":"week","stop":90,"stop":80}]`, "stop"},
		{`[{"window":"week","stop":90,"colour":"red"}]`, "colour"},
		{`[{"window":"week","stop":90},{"window":"week","stop":80}]`, "repeated"},
		{`[{"window":"week","stop":90,"refused_stop":85}]`, "refused_reason"},
		{`[{"window":"week","stop":90,"refused_reason":"No."}]`, "refused_stop"},
		{`[{"window":"week","stop":90,"refused_stop":85,"refused_reason":""}]`, "refused_reason"},
		{`[{"window":"week","stop":90,"refused_stop":85,"refused_reason":"a\nb"}]`, "refused_reason"},
		{`[{"window":"week","stop":90,"refused_stop":101,"refused_reason":"No."}]`, "refused_stop"},
	} {
		if code, got := putLimits(t, r, c.limits); code != http.StatusBadRequest || !strings.Contains(got, c.names) {
			t.Errorf("%s: status %d, %s, want a 400 naming %s", c.limits, code, got, c.names)
		}
	}
}
