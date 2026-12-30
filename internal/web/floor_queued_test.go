package web

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Everything here is invented: the workspaces and the stories.

// queuedStory is a backlog story in ws marked to build.
func queuedStory(t *testing.T, b *board.Board, ws, title string) string {
	t.Helper()
	s := must[board.Story](t)(b.AddStory(ws, "tester", board.NewStory{Title: title}))
	setAutoBuild(t, b, ws, s.ID, true)
	return s.ID
}

func setAutoBuild(t *testing.T, b *board.Board, ws, id string, on bool) {
	t.Helper()
	if _, err := b.UpdateStory(ws, "tester", id, board.StoryPatch{AutoBuild: &on}); err != nil {
		t.Fatal(err)
	}
}

// queue is the HTML of the floor's queued list, empty when the page has none.
func queue(page string) string {
	i := strings.Index(page, `<section class="queued"`)
	if i < 0 {
		return ""
	}
	end := strings.Index(page[i:], "</section>")
	return page[i : i+end]
}

func TestTheFloorListsWhatIsQueuedUnderTheRuns(t *testing.T) {
	f := runSite(t)
	running := heldStoryIn(t, f.b, "demo", "Add a Count helper")
	queuedStory(t, f.b, "demo", "Add a Stats helper")
	queuedStory(t, f.b, "demo", "Add a Sum helper")
	must[board.Story](t)(f.b.AddStory("demo", "tester", board.NewStory{Title: "Not marked"}))
	page := f.page(t, "/", "", 0)
	q := queue(page)
	says(t, "the queue", q, "Queued", "Demo · S-2 Add a Stats helper Next in line.", "Demo · S-3 Add a Sum helper After S-2.")
	if got := seen(q); strings.Contains(got, "Count helper") || strings.Contains(got, "Not marked") || strings.Contains(got, "engine") || strings.Contains(got, "more") {
		t.Fatalf("the queue says too much: %s", got)
	}
	if !strings.Contains(q, `href="/w/demo/stories/S-2"`) {
		t.Fatalf("the queued story has no link: %s", q)
	}
	if strings.Index(page, `data-run="demo/`+running+`"`) > strings.Index(page, `<section class="queued"`) {
		t.Fatal("the queue is above the runs")
	}
}

func TestTheFloorHasNoQueueWhenNothingIsQueued(t *testing.T) {
	f := runSite(t)
	heldStoryIn(t, f.b, "demo", "Add a Count helper")
	if q := queue(f.page(t, "/", "", 0)); q != "" {
		t.Fatalf("an empty queue is shown: %s", q)
	}
}

func TestABlockedQueuedStorySaysWhatItWaitsFor(t *testing.T) {
	f := runSite(t)
	one := must[board.Story](t)(f.b.AddStory("demo", "tester", board.NewStory{Title: "Shape the data"}))
	two := must[board.Story](t)(f.b.AddStory("demo", "tester", board.NewStory{Title: "Read the data"}))
	three := queuedStory(t, f.b, "demo", "Chart the data")
	for _, on := range []string{one.ID, two.ID} {
		if _, err := f.b.AddDependency("demo", "tester", three, on); err != nil {
			t.Fatal(err)
		}
	}
	q := queue(f.page(t, "/", "", 0))
	says(t, "the queue", q, "S-3 Chart the data Waits for S-1 and S-2.")
	if strings.Contains(seen(q), "Next in line") {
		t.Fatalf("a blocked story is said to be next: %s", seen(q))
	}
}

func TestAQueuedStorySaysWhenNoEngineIsConnected(t *testing.T) {
	f := runSite(t)
	queuedStory(t, f.b, "demo", "Add a Stats helper")
	f.gone()
	says(t, "the queue", queue(f.page(t, "/", "", 0)), "Add a Stats helper Next in line. No engine is connected.")
}

// Each project has its own line, so each has its own next, and every next is
// listed before any second.
func TestTheQueueNamesEachProjectAndItsOwnNext(t *testing.T) {
	f := runSite(t)
	must[board.Workspace](t)(f.b.CreateWorkspace("tester", board.Workspace{Slug: "other", Name: "Other"}))
	queuedStory(t, f.b, "demo", "First here")
	queuedStory(t, f.b, "demo", "Second here")
	queuedStory(t, f.b, "other", "First there")
	got := seen(queue(f.page(t, "/", "", 0)))
	wants := []string{"Demo · S-1 First here Next in line.", "Other · S-1 First there Next in line. No engine is connected.", "Demo · S-2 Second here After S-1."}
	at := -1
	for _, w := range wants {
		i := strings.Index(got, w)
		if i <= at {
			t.Fatalf("%q missing or out of order: %s", w, got)
		}
		at = i
	}
}

func TestALongQueueShowsTheFirstFiveAndCountsTheRest(t *testing.T) {
	f := runSite(t)
	for _, title := range []string{"one", "two", "three", "four", "five", "six", "seven"} {
		queuedStory(t, f.b, "demo", "Step "+title)
	}
	q := queue(f.page(t, "/", "", 0))
	says(t, "the queue", q, "Step five", "and 2 more queued")
	if n := strings.Count(q, "<li"); n != 5 {
		t.Fatalf("%d rows, want 5", n)
	}
}

func TestTheQueueKeepsAHostileTitleAsText(t *testing.T) {
	f := runSite(t)
	queuedStory(t, f.b, "demo", "Watched "+hostile)
	q := queue(f.page(t, "/", "", 0))
	if strings.Contains(q, hostile) || !strings.Contains(q, "&lt;img src=x") {
		t.Fatalf("hostile text is not escaped: %s", q)
	}
}

// The pushed panels carry the queue, so an open floor follows it: a taken
// story leaves it in the same push that brings its run.
func TestThePushedPanelsCarryTheQueue(t *testing.T) {
	shortRuns(t)
	f := runSite(t)
	one := queuedStory(t, f.b, "demo", "Add a Count helper")
	two := queuedStory(t, f.b, "demo", "Add a Stats helper")
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	lines := watch(t, srv, "/events?runs=1", "bp_good")
	await(t, lines, "runs", "Add a Stats helper After S-1.")
	if _, err := f.b.SetStatus("demo", "prog", one, board.StatusChange{To: board.InProgress, Take: true}); err != nil {
		t.Fatal(err)
	}
	e := await(t, lines, "runs", "no work reported yet")
	if q := seen(queue(e.HTML)); strings.Contains(q, "Count helper") || !strings.Contains(q, "Add a Stats helper Next in line.") {
		t.Fatalf("the queue after the take: %s", q)
	}
	f.gone()
	await(t, lines, "runs", "No engine is connected.")
	setAutoBuild(t, f.b, "demo", two, false)
	for range 20 {
		if e := decodeRun(t, pushed(t, lines, "runs")); queue(e.HTML) == "" {
			return
		}
	}
	t.Fatal("the unmarked story stayed queued")
}
