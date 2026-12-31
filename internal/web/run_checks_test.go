package web

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// --- S-238: a run shows a checklist of what passed and where it struggles ---
//
// Everything here is invented: the agents, the checks and the lines.

// report posts the line that ends a build, with its checks.
func (f runSiteFixture) report(t *testing.T, id, checks string) {
	t.Helper()
	line := `{"agent_id":"builder","kind":"failure","text":"Building the change failed after 6 min with m: the checks did not pass","checks":` + checks + "}\n"
	if err := f.b.PostWorkLines("demo", "prog", id, []byte(line)); err != nil {
		t.Fatal(err)
	}
}

// reported is a run whose build has ended with a check in each state, the last
// one struggling.
func reported(t *testing.T) (runSiteFixture, string) {
	t.Helper()
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, "builder|stage|build Building the change, try 1")
	f.report(t, id, `[{"name":"gofmt","runs":["passed"]},{"name":"go vet","runs":["failed","passed"],"why":"a.go:1: unreachable"},`+
		`{"name":"error check","runs":["not_reached","failed"],"why":"a.go:2: ignored error"},{"name":"docs","runs":["skipped"]},`+
		`{"name":"go test","runs":["not_reached"]},{"name":"api lint","runs":["failed","failed","failed"],"why":"<b>openapi</b> has no summary"}]`)
	return f, id
}

// checkList is the panel's list of checks.
func checkList(t *testing.T, p string) string {
	t.Helper()
	i := strings.Index(p, `<ul aria-label="Checks">`)
	if i < 0 {
		t.Fatalf("no list of checks: %s", seen(p))
	}
	return p[i : i+strings.Index(p[i:], "</ul>")]
}

// Struggling first, then failing, then the rest as reported, between the bar
// and the attempts, each saying its state, its goes and why it fails.
func TestTheRunListsItsChecks(t *testing.T) {
	f, id := reported(t)
	for _, path := range []string{"/", "/w/demo/stories/" + id} {
		p := panel(t, f.page(t, path, id, 0), id)
		list := checkList(t, p)
		want := "✕ api lint Struggling Failing failed 3 times in a row <b>openapi</b> has no summary " +
			"✕ error check Failing failed once a.go:2: ignored error " +
			"✓ gofmt Passed passed first time " +
			"✓ go vet Passed failed once, then passed " +
			"– docs Skipped " +
			"○ go test Not reached"
		if got := seen(list); got != want {
			t.Fatalf("%s: the list says\n%s\nwant\n%s", path, got, want)
		}
		if strings.Contains(list, "<b>") {
			t.Fatalf("a reason is not escaped: %s", list)
		}
		steps, checks, rows := strings.Index(p, `class="run-steps`), strings.Index(p, `class="run-checks"`), strings.Index(p, `class="run-rows"`)
		if steps >= checks || checks >= rows {
			t.Fatalf("the list is not between the bar and the attempts: %d %d %d", steps, checks, rows)
		}
		neverSays(t, "the panel", p, "Needs you")
	}
}

// Under a new build no pass stands, and the failures are still counted.
func TestANewBuildShowsNoStalePass(t *testing.T) {
	f, id := reported(t)
	f.post(t, id, "builder|stage|build Building the change, try 2")
	list := checkList(t, panel(t, f.page(t, "/", id, 0), id))
	says(t, "the list", list, "✕ api lint Struggling Failing failed 3 times in a row",
		"? gofmt Not checked yet", "? go vet Not checked yet failed once before")
	neverSays(t, "the list", list, "Passed", "passed first time", "then passed")
}

// A struggling check keeps its mark and reason while the newest go has not
// reached it.
func TestAStrugglingCheckNotReachedKeepsItsReason(t *testing.T) {
	f, id := reported(t)
	f.report(t, id, `[{"name":"api lint","runs":["not_reached"]},{"name":"gofmt","runs":["passed","passed"]}]`)
	says(t, "the list", checkList(t, panel(t, f.page(t, "/", id, 0), id)),
		"✕ api lint Struggling Not reached failed 3 times in a row <b>openapi</b> has no summary",
		"✓ gofmt Passed passed all 3 times", "? go vet Not checked yet failed once before")
}

// With older lines dropped no count is claimed.
func TestAnIncompleteHistoryClaimsNoCounts(t *testing.T) {
	v, _ := buildRun(runInput{ws: "demo", actor: "prog", connected: true, now: time.Now(),
		story: board.Story{ID: "S-1", Status: board.InProgress, TakenBy: "prog"},
		history: board.RunHistory{Step: -1, Incomplete: true, Checks: []board.CheckStatus{
			{Name: "gofmt", State: board.CheckPassed, Tries: 1},
			{Name: "go vet", State: board.CheckPassed, Tries: 3, Failures: 2},
			{Name: "api lint", State: board.CheckFailing, Tries: 3, Failures: 3, InARow: 3},
			{Name: "docs", State: board.CheckNotChecked, Tries: 1, Failures: 1, InARow: 1},
		}}})
	got := []string{}
	for _, c := range v.Checks {
		got = append(got, c.Name+": "+c.Goes)
	}
	want := "api lint: failed more than once in a row|gofmt: |go vet: failed, then passed|docs: failed before"
	if s := strings.Join(got, "|"); s != want {
		t.Fatalf("goes %q, want %q", s, want)
	}
}

// No checks, no list; and a finished story has none.
func TestNoChecksAndAFinishedStoryShowNoList(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, "builder|stage|build Building the change, try 1", "builder|result|Building the change, try 1 finished")
	if p := panel(t, f.page(t, "/", id, 0), id); strings.Contains(p, "run-checks") || strings.Contains(p, "Checks") {
		t.Fatalf("a list from no checks: %s", p)
	}
	f.report(t, id, `[{"name":"gofmt","runs":["passed"]}]`)
	checkList(t, panel(t, f.page(t, "/", id, 0), id))
	f.finish(t, id, board.Merged)
	if p := panel(t, f.page(t, "/w/demo/stories/"+id, "", 24*time.Hour), id); strings.Contains(p, "run-checks") {
		t.Fatalf("a finished story lists checks: %s", p)
	}
}

// An open page is sent the list as the checks arrive, on the floor and on the
// story's page.
func TestThePushedPanelsCarryTheChecks(t *testing.T) {
	shortRuns(t)
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Watched")
	f.post(t, id, "builder|stage|build Building the change, try 1")
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	floor := watch(t, srv, "/events?runs=1", "bp_good")
	story := watch(t, srv, "/w/demo/stories/"+id+"/lines?run=1", "bp_good")
	await(t, floor, "runs", "Building the change")
	await(t, story, "run", "Building the change")
	f.report(t, id, `[{"name":"gofmt","runs":["passed"]}]`)
	await(t, floor, "runs", "gofmt Passed passed first time")
	await(t, story, "run", "gofmt Passed passed first time")
}
