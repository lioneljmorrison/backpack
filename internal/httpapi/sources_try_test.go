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

// Everything here is invented.

func (r *jobsRig) putSources(t *testing.T, token, source string) {
	t.Helper()
	body := `{"sources":[{"name":"codex","state":"closed","reason":"signed out","free":false,"agents":[],"windows":[]` + source + `}]}`
	req, _ := http.NewRequest("PUT", r.srv.URL+"/v1/programs/sources", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if got, _ := io.ReadAll(resp.Body); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d, %s", resp.StatusCode, got)
	}
}

// tryList is the request part of a jobs event.
func tryList(t *testing.T, s *stream) []board.SourceTry {
	t.Helper()
	_, raw, ok, ended := s.nextList(3 * time.Second)
	if !ok {
		t.Fatalf("no jobs list arrived (stream ended: %v)", ended)
	}
	var l struct {
		TrySources []board.SourceTry `json:"try_sources"`
	}
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		t.Fatal(err)
	}
	return l.TrySources
}

func TestARequestToTryASourceReachesOnlyItsProgramAndItsAnswerIsAccepted(t *testing.T) {
	r := newJobsRig(t)
	r.putSources(t, "bp_a", `,"refused":true`)
	a, b := r.open(t, "bp_a"), r.open(t, "bp_b")
	if len(tryList(t, a)) != 0 || len(tryList(t, b)) != 0 {
		t.Fatal("asked before anyone pressed")
	}
	if err := r.b.TrySource("prog-a", "codex"); err != nil {
		t.Fatal(err)
	}
	got := tryList(t, a)
	if len(got) != 1 || got[0].Source != "codex" {
		t.Fatalf("requests %+v", got)
	}
	b.wantNothing(t)

	// A press made while the program is away is there when it comes back.
	a.close()
	time.Sleep(50 * time.Millisecond)
	a = r.open(t, "bp_a")
	if again := tryList(t, a); len(again) != 1 || again[0] != got[0] {
		t.Fatalf("requests %+v, want %+v", again, got)
	}
	r.putSources(t, "bp_a", `,"refused":true,"tried":"`+got[0].ID+`"`) // checked: still refused
	if left := tryList(t, a); len(left) != 0 {
		t.Fatalf("still waiting: %+v", left)
	}
}

// The id goes into a query, so it is held to the rules a name is.
func TestABadTriedIsRefusedAndTheListIsKept(t *testing.T) {
	r := newJobsRig(t)
	r.putSources(t, "bp_a", `,"refused":true`)
	for _, tried := range []string{`"a\u0001b"`, `"a\nb"`, `null`, `7`, `"` + strings.Repeat("a", 41) + `"`} {
		body := `{"sources":[{"name":"other","state":"closed","reason":"","free":false,"agents":[],"windows":[],"refused":true,"tried":` + tried + `}]}`
		req, _ := http.NewRequest("PUT", r.srv.URL+"/v1/programs/sources", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer bp_a")
		resp, err := r.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(got), "tried") {
			t.Errorf("tried %.20s: status %d, %s, want a 400 naming tried", tried, resp.StatusCode, got)
		}
	}
	kept, err := r.b.ProgramSources()
	if err != nil || len(kept) != 1 || kept[0].Sources[0].Name != "codex" {
		t.Errorf("a refused list changed what was kept: %+v, %v", kept, err)
	}
}
