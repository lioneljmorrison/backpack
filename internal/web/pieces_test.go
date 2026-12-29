package web

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Everything here is invented: the agents, the stories and the lines.

func (f runSiteFixture) lines(t *testing.T, id string, lines ...string) {
	t.Helper()
	if err := f.b.PostWorkLines("demo", "prog", id, []byte(strings.Join(lines, "\n")+"\n")); err != nil {
		t.Fatal(err)
	}
}

func stageLine(agent, stage, extra string) string {
	if extra != "" {
		extra = "," + extra
	}
	return `{"agent_id":"` + agent + `","kind":"stage","stage":"` + stage + `","try":1,"text":"Working, try 1"` + extra + `}`
}

var segment = regexp.MustCompile(`<i class="([a-z]*)"></i>`)

// segments is the classes of a panel's pieces, "-" for one not begun.
func segments(panel string) string {
	var out []string
	for _, m := range segment.FindAllStringSubmatch(panel, -1) {
		if m[1] == "" {
			m[1] = "-"
		}
		out = append(out, m[1])
	}
	return strings.Join(out, " ")
}

var heart = regexp.MustCompile(`<svg class="heart( lost)?"`)

// hearts is a panel's hearts, "o" kept and "x" lost.
func hearts(panel string) string {
	var out strings.Builder
	for _, m := range heart.FindAllStringSubmatch(panel, -1) {
		if m[1] == "" {
			out.WriteString("o")
		} else {
			out.WriteString("x")
		}
	}
	return out.String()
}

func built(t *testing.T, extra string) (runSiteFixture, string) {
	t.Helper()
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.lines(t, id, stageLine("builder", "build", extra))
	return f, id
}

func (f runSiteFixture) panelOf(t *testing.T, id string) string {
	t.Helper()
	return panel(t, f.page(t, "/", id, 0), id)
}

// The build step is one segment a piece, the status line names the piece, and
// the hearts are the tries left.
func TestTheBuildFillsPieceByPieceAndShowsHearts(t *testing.T) {
	f, id := built(t, `"pieces":4,"pieces_done":1,"tries_allowed":5,"tries_left":4`)
	p := f.panelOf(t, id)
	says(t, "the panel", p, "Building task 2 of 3,", "2 of 4", "Nothing needs you")
	if got := segments(p); got != "done now - -" {
		t.Fatalf("segments %q: %s", got, p)
	}
	if got := hearts(p); got != "oooox" {
		t.Fatalf("hearts %q: %s", got, p)
	}
	for _, label := range []string{`aria-label="4 of 5 tries left"`, `aria-label="1 of 4 pieces done, 1 being worked"`} {
		if !strings.Contains(p, label) {
			t.Fatalf("no %s: %s", label, p)
		}
	}
	says(t, "the story page", panel(t, f.page(t, "/w/demo/stories/"+id, id, 0), id), "Building task 2 of 3,", "2 of 4")
}

// Several pieces at once are each highlighted, and the last is the check of
// everything together.
func TestSeveralPiecesAtOnceAndTheLastOne(t *testing.T) {
	f, id := built(t, `"pieces":5,"pieces_done":1,"pieces_working":2`)
	p := f.panelOf(t, id)
	says(t, "two at once", p, "Building 2 tasks at once", "2–3 of 5")
	if got := segments(p); got != "done now now - -" {
		t.Fatalf("segments %q", got)
	}
	f.lines(t, id, stageLine("builder", "check", `"pieces":5,"pieces_done":4`))
	p = f.panelOf(t, id)
	says(t, "the last piece", p, "Checking everything together", "5 of 5")
	if got := segments(p); got != "done done done done now" {
		t.Fatalf("segments %q", got)
	}
}

// A program that sends neither gets the panel it had.
func TestNoPiecesOrTriesIsThePanelAsBefore(t *testing.T) {
	f, id := built(t, "")
	p := f.panelOf(t, id)
	if segments(p) != "" || hearts(p) != "" || strings.Contains(p, "split") || strings.Contains(p, "tries") {
		t.Fatalf("the panel made something up: %s", p)
	}
	says(t, "the panel", p, "Building the change,")
	if !regexp.MustCompile(`<li class="now" aria-current="step">\s*Build\s*</li>`).MatchString(p) {
		t.Fatalf("the build step changed: %s", p)
	}
}

// With no tries left a story still going is not said to need the person; one
// that stopped to ask is, as before.
func TestNoTriesLeft(t *testing.T) {
	f, id := built(t, `"pieces":3,"pieces_done":1,"tries_allowed":3,"tries_left":0`)
	p := f.panelOf(t, id)
	says(t, "the panel", p, "No tries left", "Nothing needs you")
	neverSays(t, "the panel", p, "Needs you")
	if got := hearts(p); got != "xxx" {
		t.Fatalf("hearts %q", got)
	}
	if _, err := f.b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Which way?", Options: []string{"Left", "Right"}}); err != nil {
		t.Fatal(err)
	}
	p = f.panelOf(t, id)
	says(t, "the asking panel", p, "Needs your answer", "No tries left")
	if got := segments(p); got != "done ask -" {
		t.Fatalf("segments %q of a stopped run", got)
	}
}

// The next step, a story in review and one taken back show no old hearts.
func TestHeartsDoNotFollowTheStoryToItsNextStep(t *testing.T) {
	f, id := built(t, `"pieces":3,"pieces_done":2,"tries_allowed":3,"tries_left":1`)
	f.lines(t, id, stageLine("checker", "review", ""))
	if p := f.panelOf(t, id); hearts(p) != "" || segments(p) != "" {
		t.Fatalf("the build's hearts followed to the review: %s", p)
	}
	f.lines(t, id, stageLine("builder", "build", `"tries_allowed":3,"tries_left":3`))
	if p := f.panelOf(t, id); hearts(p) != "ooo" || segments(p) != "" {
		t.Fatalf("the build entered again: %s", p)
	}
	// The build ends before the story goes to review: a build still going
	// would still be running there, hearts and all.
	f.lines(t, id, `{"agent_id":"builder","kind":"result","text":"Building the change, try 1 finished"}`)
	if _, err := f.b.SetStatus("demo", "prog", id, board.StatusChange{To: board.InReview}); err != nil {
		t.Fatal(err)
	}
	if p := panel(t, f.page(t, "/w/demo/stories/"+id, id, 0), id); hearts(p) != "" {
		t.Fatalf("a story waiting on GitHub shows the build's hearts: %s", p)
	}
}

// The desk names the piece in place of the job, adds the try only from the
// second, and the pushed panel is the page's.
func TestTheDeskSaysThePieceAndPushesMatchThePage(t *testing.T) {
	shortRuns(t)
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	ch := watch(t, srv, "/events?runs=1", "bp_good")
	await(t, ch, "runs", "no work reported yet")
	f.lines(t, id, stageLine("builder", "build", `"pieces":4,"pieces_done":1,"tries_allowed":5,"tries_left":5`))
	await(t, ch, "runs", "Building task 2 of 3")
	f.lines(t, id, `{"agent_id":"builder","kind":"failure","text":"It failed","tries_allowed":5,"tries_left":4}`)
	e := await(t, ch, "runs", "Building task 2 of 3 failed")
	if got := hearts(e.HTML); got != "oooox" {
		t.Fatalf("the failure did not take a heart live: %q", got)
	}
	page := f.page(t, "/", id, 0)
	same := regexp.MustCompile(`data-since="[^"]*">[^<]*<`)
	if !strings.Contains(same.ReplaceAllString(page, ""), strings.TrimSpace(same.ReplaceAllString(e.HTML, ""))) {
		t.Fatalf("the pushed panels differ from the page's:\n%s", e.HTML)
	}
	f.lines(t, id, stageLine("builder", "build", `"pieces":4,"pieces_done":1`))
	page = f.page(t, "/", id, 0)
	if !strings.Contains(page, `<span class="job">Building task 2 of 3</span>`) {
		t.Fatalf("the desk does not name the piece: %s", seen(page))
	}
	if !regexp.MustCompile(`"piece":\s*"Building task 2 of 3"`).MatchString(page) {
		t.Fatalf("the desk data carries no piece: %s", page)
	}
}

func TestTheDesksJobWords(t *testing.T) {
	for _, c := range []struct {
		st   board.AgentState
		want string
	}{
		{board.AgentState{Job: "building the change", Try: 1, Piece: "Building task 2 of 3"}, "Building task 2 of 3"},
		{board.AgentState{Job: "running the checks", Try: 2, Piece: "Checking everything together"}, "Checking everything together · try 2"},
		{board.AgentState{Job: "building the change", Try: 1}, "Building the change"},
	} {
		if got := jobText(c.st); got != c.want {
			t.Errorf("%+v says %q, want %q", c.st, got, c.want)
		}
	}
}

// engineBuild posts the lines of a build the way a program's engine sends
// them: a stage line, a still-working line and the stage's end.
func (f runSiteFixture) engineBuild(t *testing.T, id, pieces string) {
	t.Helper()
	f.lines(t, id, stageLine("builder", "build", pieces),
		`{"agent_id":"builder","kind":"still_running","text":"Still working: Building the change, try 1"}`,
		`{"agent_id":"builder","kind":"result","text":"Building the change, try 1 finished"}`)
}

// Once the review runs, each finished build is still listed, named by its
// piece, and none is called a second attempt when nothing failed.
func TestTheRowsNameEachPieceBuilt(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	for _, done := range []string{"0", "1", "2"} {
		f.engineBuild(t, id, `"pieces":4,"pieces_done":`+done)
	}
	f.engineBuild(t, id, `"pieces":4,"pieces_done":3`)
	f.lines(t, id, stageLine("checker", "review", ""))
	p := f.panelOf(t, id)
	says(t, "the rows", p, "Built task 1 of 3", "Built task 2 of 3", "Built task 3 of 3", "Checked everything together")
	neverSays(t, "the rows", p, "attempt", "Built the change")
}

// Without pieces each build is named as before and numbered only after a go
// that did not succeed.
func TestTheRowsWithoutPiecesAreNumberedOnlyAfterAFailure(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	for range 3 {
		f.engineBuild(t, id, "")
	}
	p := f.panelOf(t, id)
	if n := strings.Count(seen(p), "Built the change Builder"); n != 3 {
		t.Fatalf("%d builds listed, want 3: %s", n, seen(p))
	}
	neverSays(t, "the rows", p, "attempt")
	f.lines(t, id, stageLine("builder", "build", ""), `{"agent_id":"builder","kind":"failure","text":"the build did not pass"}`)
	f.engineBuild(t, id, "")
	says(t, "the rows", f.panelOf(t, id), "Built the change, first attempt", "Built the change, second attempt")
}
