package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A request to ask a service for its models again, on the job stream, and the
// answer to it (S-198). Everything here is invented.

// putModels sends one service, with extra members over the usual ones, and
// answers the status and body.
func (r *jobsRig) putModels(t *testing.T, extra string) (int, string) {
	t.Helper()
	body := `{"services":[{"name":"service-a","state":"listed","reason":"","checked_at":"2026-12-29T08:00:00Z","models":[]` + extra + `}]}`
	req, _ := http.NewRequest("PUT", r.srv.URL+"/v1/programs/models", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer bp_a")
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(got)
}

// refreshList is the refresh part of the next jobs event, as sent.
func refreshList(t *testing.T, s *stream) string {
	t.Helper()
	_, raw, ok, ended := s.nextList(3 * time.Second)
	if !ok {
		t.Fatalf("no jobs list arrived (stream ended: %v)", ended)
	}
	var l map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		t.Fatal(err)
	}
	return string(l["refresh_models"])
}

func TestARefreshReachesOnlyItsProgramAndItsAnswerSettlesIt(t *testing.T) {
	r := newJobsRig(t)
	if status, body := r.putModels(t, ""); status != http.StatusNoContent {
		t.Fatalf("status %d, %s", status, body)
	}
	a, b := r.open(t, "bp_a"), r.open(t, "bp_b")
	if first, other := refreshList(t, a), refreshList(t, b); first != "[]" || other != "[]" {
		t.Fatalf("asked before anyone pressed: %q, %q", first, other)
	}
	if err := r.b.RefreshModels("prog-a", "service-a"); err != nil {
		t.Fatal(err)
	}
	var got []board.SourceTry
	raw := refreshList(t, a)
	if err := json.Unmarshal([]byte(raw), &got); err != nil || len(got) != 1 {
		t.Fatalf("requests %s, %v", raw, err)
	}
	if want := `[{"source":"service-a","id":"` + got[0].ID + `"}]`; raw != want {
		t.Fatalf("sent %s, want %s", raw, want)
	}
	b.wantNothing(t)

	// A press made while the program is away is there when it comes back.
	a.close()
	time.Sleep(50 * time.Millisecond)
	a = r.open(t, "bp_a")
	if again := refreshList(t, a); again != raw {
		t.Fatalf("requests %s, want %s", again, raw)
	}
	if status, body := r.putModels(t, `,"refreshed":"`+got[0].ID+`"`); status != http.StatusNoContent {
		t.Fatalf("status %d, %s", status, body)
	}
	if left := refreshList(t, a); left != "[]" {
		t.Fatalf("still waiting: %s", left)
	}
}

// The id goes into a query, so it is held to the rules a name is.
func TestABadRefreshedIsRefusedAndTheListIsKept(t *testing.T) {
	r := newJobsRig(t)
	r.putModels(t, "")
	before, err := r.b.ProgramCatalogues()
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`"a\u0001b"`, `"a\nb"`, `null`, `7`, `"` + strings.Repeat("a", 41) + `"`} {
		status, body := r.putModels(t, `,"refreshed":`+bad)
		if status != http.StatusBadRequest || !strings.Contains(body, "refreshed") {
			t.Errorf("refreshed %.20s: status %d, %s, want a 400 naming refreshed", bad, status, body)
		}
	}
	after, err := r.b.ProgramCatalogues()
	if err != nil || len(after) != 1 || !reflect.DeepEqual(after, before) {
		t.Errorf("a refused list changed what was kept: %+v, %v", after, err)
	}
}
