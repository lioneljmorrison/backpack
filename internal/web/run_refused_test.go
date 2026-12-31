package web

import (
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// --- S-237: a refused test check says Refused, with the reason ---

// The lines are invented.
var refusedChecks = []string{
	"planner|step|claude is running the write_tests job on m1",
	"planner|result|Wrote the tests in 3 min with m1",
	"checker|step|claude is running the check_tests job on m2",
	"checker|result|Refused the tests in 2 min with m2: no test covers an empty board.",
}

// The row says the tests were checked and refused, in the warning colour, and
// nothing asks for the person. The desk says it too, and the finished story's
// kept list.
func TestARefusedCheckSaysRefusedAndWhy(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, refusedChecks...)
	page := f.page(t, "/", id, 0)
	p := panel(t, page, id)
	says(t, "the panel", p, "Checked the tests Test Checker, m2",
		"Refused: no test covers an empty board.", "Waiting for the next step", "Nothing needs you")
	neverSays(t, "the panel", p, "Failed", "failed", "Needs you", "attempt", "board..")
	if !strings.Contains(p, `<span class="run-result ask">Refused:`) {
		t.Fatalf("the refusal is not in the warning colour: %s", p)
	}
	says(t, "the desk", page, "Last: refused the tests for "+id)

	f.post(t, id,
		"planner|step|claude is running the write_tests job on m1",
		"planner|result|Wrote the tests in 3 min with m1",
		"checker|step|claude is running the check_tests job on m2")
	p = panel(t, f.page(t, "/", id, 0), id)
	neverSays(t, "the panel", p, "attempt")

	f.finish(t, id, board.Merged)
	p = panel(t, f.page(t, "/w/demo/stories/"+id, "", 24*time.Hour), id)
	says(t, "the story's panel", p, "Refused: no test covers an empty board.")
	neverSays(t, "the story's panel", p, "Failed")
}

// With no reason the row says only that, and a later line from the same agent
// leaves the desk's words alone.
func TestARefusedCheckWithNoReason(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id,
		"checker|step|claude is running the check_tests job on m2",
		"checker|result|Refused the tests in 40 s with m2",
		"checker|result|Checking the tests, try 1 finished")
	page := f.page(t, "/", id, 0)
	p := panel(t, page, id)
	says(t, "the panel", p, "Refused")
	neverSays(t, "the panel", p, "Refused:", "Refused.", "Done")
	says(t, "the desk", page, "Last: refused the tests for "+id)

	// The next job is its own.
	f.post(t, id,
		"checker|step|claude is running the check_tests job on m2",
		"checker|result|Checked the tests in 40 s with m2")
	says(t, "the desk", f.page(t, "/", id, 0), "Last: checked the tests for "+id)
}

// The stage then failing, even on the checker's line, is not the check
// failing: its desk still says it refused.
func TestAStageFailingAfterARefusalLeavesTheDeskRefused(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, refusedChecks...)
	f.post(t, id, "checker|failure|Planning the story, try 1 failed: no tests passed the check")
	page := f.page(t, "/", id, 0)
	says(t, "the desk", page, "Last: refused the tests for "+id)
	neverSays(t, "the desk", page, "failed while")
}
