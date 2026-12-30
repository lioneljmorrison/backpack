package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// Pausing a service (S-207). Everything here is invented.

// pausedIn is the paused part of a jobs event.
func pausedIn(t *testing.T, s *stream) []string {
	t.Helper()
	_, raw, ok, ended := s.nextList(3 * time.Second)
	if !ok {
		t.Fatalf("no jobs list arrived (stream ended: %v)", ended)
	}
	var l struct {
		Paused []string `json:"paused_sources"`
	}
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		t.Fatal(err)
	}
	return l.Paused
}

func TestAPauseAndAStartArePushedToTheProgramAtOnce(t *testing.T) {
	r := newJobsRig(t)
	r.putSources(t, "bp_a", "")
	a, b := r.open(t, "bp_a"), r.open(t, "bp_b")
	if len(pausedIn(t, a)) != 0 || len(pausedIn(t, b)) != 0 {
		t.Fatal("paused before anyone pressed")
	}
	if err := r.b.PauseSource("ann", "prog-a", "codex"); err != nil {
		t.Fatal(err)
	}
	if got := pausedIn(t, a); !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("paused %q", got)
	}
	b.wantNothing(t)
	// The engine confirms; the standing choice stays on the list.
	r.putSources(t, "bp_a", `,"paused":true`)
	kept, err := r.b.ProgramSources()
	if err != nil || len(kept) != 1 || !kept[0].Sources[0].Paused {
		t.Fatalf("sources %+v, %v", kept, err)
	}
	if err := r.b.StartSource("ann", "prog-a", "codex"); err != nil {
		t.Fatal(err)
	}
	if got := pausedIn(t, a); len(got) != 0 {
		t.Fatalf("paused %q", got)
	}
}

func TestAPausedFlagThatIsNotABooleanIsRefused(t *testing.T) {
	r := newJobsRig(t)
	for _, bad := range []string{`"yes"`, "null", "1"} {
		body := `{"sources":[{"name":"codex","state":"open","reason":"","free":false,"agents":[],"windows":[],"paused":` + bad + `}]}`
		req, _ := http.NewRequest("PUT", r.srv.URL+"/v1/programs/sources", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer bp_a")
		resp, err := r.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(got), "paused") {
			t.Errorf("paused %s: status %d, %s, want a 400 naming paused", bad, resp.StatusCode, got)
		}
	}
}
