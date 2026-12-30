package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The waits here are invented, as are the lines they follow.

const behind = "another story that changes the same files: S-7 (Export a board as CSV)"

// built is an attempt that ended well, and failedCheck one that did not.
var (
	builtPlan   = checking[:3]
	failedCheck = checking[:5]
)

// wait says the story waits, until a time when one is given.
func (f runSiteFixture) wait(t *testing.T, id, on string, until time.Time) {
	t.Helper()
	activity := "waiting"
	p := board.StoryPatch{Activity: &activity, WaitingOn: &on}
	if !until.IsZero() {
		at := until.UTC().Format(time.RFC3339)
		p.WaitingUntil = &at
	}
	if _, err := f.b.UpdateStory("demo", "prog", id, p); err != nil {
		t.Fatal(err)
	}
}

func (f runSiteFixture) pageAt(t *testing.T, path string, at time.Time) string {
	t.Helper()
	w := getAt(f.h, path, at)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
	}
	return w.Body.String()
}

// later is a time on the minute some way ahead.
func later() time.Time { return time.Now().Add(time.Hour).Truncate(time.Minute).UTC() }

// A wait with no time stands however long nothing is heard, and no part of the
// floor calls the story quiet.
func TestAKnownWaitIsNeverCalledQuiet(t *testing.T) {
	for name, lines := range map[string][]string{"before any line": nil, "after a finished job": builtPlan} {
		t.Run(name, func(t *testing.T) {
			f := runSite(t)
			id := heldStoryIn(t, f.b, "demo", "Export a board")
			if lines != nil {
				f.post(t, id, lines...)
			}
			f.wait(t, id, behind, time.Time{})
			page := f.pageAt(t, "/", time.Now().Add(3*time.Hour))
			p := panel(t, page, id)
			says(t, "the panel", p, "Waiting for "+behind, "Nothing needs you")
			neverSays(t, "the page", page, "Nothing heard for", "Gone quiet", "until")
			if strings.Contains(p, "need-warn") {
				t.Fatalf("a plain wait is shown as a warning: %s", p)
			}
		})
	}
}

// With a time the panel says it, until silentAfter past it; then the quiet
// rule is back.
func TestAWaitWithATimeStandsUntilItIsLongPast(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, builtPlan...)
	until := later()
	f.wait(t, id, "the next model", until)

	// The date is said when the page is painted on another day than the wait
	// ends, so the words are asked for as of the paint.
	at := until.Add(silentAfter - time.Second)
	p := panel(t, f.pageAt(t, "/", at), id)
	says(t, "the panel", p, "Waiting for the next model, until "+clockText(until, at))
	neverSays(t, "the panel", p, "Nothing heard", "Gone quiet")

	p = panel(t, f.pageAt(t, "/", until.Add(silentAfter)), id)
	says(t, "the panel", p, "Nothing heard for", "Gone quiet")
	neverSays(t, "the panel", p, "Waiting for the next model")

}

// The open page is pushed again the moment a wait is long past.
func TestAWaitSetsWhenItsWordsNextChange(t *testing.T) {
	now := time.Now().Truncate(time.Second).UTC()
	until := now.Add(time.Hour)
	_, next := buildRun(runInput{now: now, connected: true, actor: "prog", story: board.Story{ID: "S-1",
		Status: board.InProgress, TakenBy: "prog", Activity: "waiting", WaitingOn: "the next model",
		WaitingUntil: until.Format(time.RFC3339)}})
	if !next.Equal(until.Add(silentAfter)) {
		t.Fatalf("the words next change at %v, want %v", next, until.Add(silentAfter))
	}
}

// A failed try that will be tried again says what failed, why and when, as a
// warning that asks nothing.
func TestAFailedTrySaysWhenItIsTriedAgain(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, failedCheck...)
	until := later()
	f.wait(t, id, "another model to be free", until)

	at := time.Now().Add(10 * time.Minute)
	page := f.pageAt(t, "/", at)
	p := panel(t, page, id)
	says(t, "the panel", p, "Checking the tests failed, trying again at "+clockText(until, at),
		"The answer could not be used (not JSON). Waiting for another model to be free.", "Trying again")
	neverSays(t, "the panel", p, "Gone quiet", "Nothing heard", "Needs you", "Nothing needs you")
	says(t, "the heading", page, "1 story running, nothing needs you")
	if !strings.Contains(p, `class="run-need need-warn"`) {
		t.Fatalf("no warning: %s", p)
	}
	barStopped(t, p)

	// An engine that sends no time still says what failed and what it waits for.
	f.wait(t, id, "a free model", time.Time{})
	p = panel(t, f.pageAt(t, "/", time.Now().Add(10*time.Minute)), id)
	says(t, "the panel", p, "Checking the tests failed", "Waiting for a free model.", "Trying again")
	neverSays(t, "the panel", p, "trying again", "Gone quiet")
}

// Work going again wins over the wait, and so does everything that did before.
func TestWhatElseIsSoWinsOverAWait(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.wait(t, id, "the next model", later())
	f.post(t, id, checking[:4]...)

	p := panel(t, f.page(t, "/", id, 10*time.Second), id)
	says(t, "a running job", p, "Checking the tests", "Working")
	neverSays(t, "a running job", p, "Waiting for the next model")
	// A job with no end that says nothing is not running, so the wait is said.
	silent := panel(t, f.page(t, "/", id, 3*time.Minute), id)
	says(t, "a silent job", silent, "Waiting for the next model")
	neverSays(t, "a silent job", silent, "Gone quiet", "Nothing heard")

	if err := f.b.SetPause("prog", []board.PauseProblem{{Text: "No disk left", Fix: "Free some space"}}); err != nil {
		t.Fatal(err)
	}
	f.post(t, id, checking[4])
	says(t, "a paused program", panel(t, f.page(t, "/", id, 10*time.Second), id), "Paused: prog cannot work")
	if err := f.b.SetPause("prog", nil); err != nil {
		t.Fatal(err)
	}
	says(t, "a wait", panel(t, f.page(t, "/", id, 10*time.Second), id), "Waiting for the next model")
	f.gone()
	says(t, "a program gone", panel(t, f.page(t, "/", id, 10*time.Second), id), "Lost contact with prog")
}

// A change to the wait alone repaints an open floor and story page.
func TestAWaitRepaintsAnOpenPage(t *testing.T) {
	shortRuns(t)
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Watched")
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	floor := watch(t, srv, "/events?runs=1", "bp_good")
	story := watch(t, srv, "/w/demo/stories/"+id+"/lines?run=1", "bp_good")
	await(t, floor, "runs", "no work reported yet")
	await(t, story, "run", "no work reported yet")
	f.wait(t, id, "the next model", time.Time{})
	await(t, floor, "runs", "Waiting for the next model")
	await(t, story, "run", "Waiting for the next model")
	until := later()
	at := until.Format(time.RFC3339)
	if _, err := f.b.UpdateStory("demo", "prog", id, board.StoryPatch{WaitingUntil: &at}); err != nil {
		t.Fatal(err)
	}
	await(t, floor, "runs", "until "+clockText(until, time.Now()))
	await(t, story, "run", "until "+clockText(until, time.Now()))
}
