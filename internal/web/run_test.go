package web

import (
	"context"
	"encoding/json"
	"html"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
	filestore "github.com/lioneljmorrison/backpack/internal/files"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// Everything here is invented: the agents, the models, the stories and the
// lines, which are worded the way a program's engine words them.

type runSiteFixture struct {
	h        http.Handler
	b        *board.Board
	programs *live.Programs
	dir      string
	// setRun overwrites the tries kept with a finished story.
	setRun func(t *testing.T, id string, run any)
	// gone ends the program's jobs connection.
	gone func()
}

// runSite is a floor whose one program, "prog", is connected, with workspace
// "demo" and a roster of a planner, a checker and a builder.
func runSite(t *testing.T) runSiteFixture {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	hub := live.New()
	b.OnChange(hub.Publish)
	b.OnAgents(hub.PublishAgent)
	b.OnPause(hub.PublishPause)
	b.OnWorkLines(hub.PublishLines)
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}))
	dir := t.TempDir()
	s, err := filestore.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	b.SetFiles(s)
	if err := b.SetStaff("prog", []board.Agent{
		{ID: "planner", Name: "Planner", Role: "agent"},
		{ID: "checker", Name: "Test Checker", Role: "agent"},
		{ID: "builder", Name: "Builder", Role: "agent"},
	}); err != nil {
		t.Fatal(err)
	}
	programs := live.NewPrograms(func(string, string) error { return nil }, time.Hour)
	t.Cleanup(programs.Close)
	programs.OnChange(hub.PublishPause)
	gone := programs.Connect("demo", "prog")
	setRun := func(t *testing.T, id string, run any) {
		t.Helper()
		if _, err := db.SelectGraph(prefix+"ws:demo").Query("MATCH (s:Story {id: $id}) SET s.run = $run",
			map[string]any{"id": id, "run": run}, nil); err != nil {
			t.Fatal(err)
		}
	}
	return runSiteFixture{h: New(known, b, nil, hub, nil, nil, nil, programs), b: b, programs: programs, dir: dir, setRun: setRun, gone: gone}
}

// post keeps lines "agent|kind|text" on a story; a stage line's text starts
// with its stage, "plan ".
func (f runSiteFixture) post(t *testing.T, id string, specs ...string) {
	t.Helper()
	var body strings.Builder
	for _, s := range specs {
		p := strings.SplitN(s, "|", 3)
		l := map[string]any{"agent_id": p[0], "kind": p[1], "text": p[2]}
		if p[1] == "stage" {
			stage, text, _ := strings.Cut(p[2], " ")
			l["stage"], l["try"], l["text"] = stage, 1, text
		}
		data, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		body.Write(append(data, '\n'))
	}
	if err := f.b.PostWorkLines("demo", "prog", id, []byte(body.String())); err != nil {
		t.Fatal(err)
	}
}

// page is path as it reads after the last line kept on story id.
func (f runSiteFixture) page(t *testing.T, path, id string, after time.Duration) string {
	t.Helper()
	at := time.Now()
	if id != "" {
		ls, err := f.b.ReadWorkLines("demo", id)
		if err != nil {
			t.Fatal(err)
		}
		if len(ls) > 0 {
			if at, err = time.Parse(time.RFC3339, ls[len(ls)-1].At); err != nil {
				t.Fatal(err)
			}
		}
	}
	w := getAt(f.h, path, at.Add(after))
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
	}
	return w.Body.String()
}

var tags = regexp.MustCompile(`<[^>]*>`)

// seen is what a piece of a page says, its markup taken out.
func seen(page string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tags.ReplaceAllString(page, " "))), " ")
}

// panel is the HTML of one story's run panel.
func panel(t *testing.T, page, id string) string {
	t.Helper()
	i := strings.Index(page, `data-run="demo/`+id+`"`)
	if i < 0 {
		t.Fatalf("no panel for %s; page says %s", id, seen(page))
	}
	start := strings.LastIndex(page[:i], "<section")
	end := strings.Index(page[i:], "</section>")
	return page[start : i+end]
}

func says(t *testing.T, what, piece string, wants ...string) {
	t.Helper()
	got := seen(piece)
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Fatalf("%s does not say %q; it says: %s", what, w, got)
		}
	}
}

func neverSays(t *testing.T, what, piece string, never ...string) {
	t.Helper()
	got := seen(piece)
	for _, w := range never {
		if strings.Contains(got, w) {
			t.Fatalf("%s says %q; it says: %s", what, w, got)
		}
	}
}

var checking = []string{
	"planner|stage|plan Planning the story, try 1",
	"planner|step|claude is running the write_tests job on claude-opus-5-5",
	"planner|result|Wrote the tests in 3 min with claude-opus-5-5",
	"checker|step|opencode is running the check_tests job on vendor/nemotron-3.5",
	"checker|failure|Checked the tests in 17 min with nemotron-3.5: the answer could not be used (not JSON)",
	"checker|step|Trying another model: gpt-6.2-sol, second attempt",
	"checker|step|codex is running the check_tests job on gpt-6.2-sol",
	"checker|still_running|Still working: checking the tests, about 4,000 tokens so far",
}

// A running story has one panel: what it is doing, for how long, that it
// needs nothing, how far it has got, and every attempt, newest first.
func TestARunningStoryShowsItsWholeRun(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, checking...)
	page := f.page(t, "/", id, time.Minute)
	says(t, "the heading", page, "1 story running, nothing needs you")
	p := panel(t, page, id)
	says(t, "the panel", p, id+" Export a board", "Checking the tests, second attempt, 1 min", "Nothing needs you",
		"The first attempt failed, so another model is trying.", "About 4,000 tokens so far", "Started 1 min ago",
		"Plan Check tests Build Review Pull request Merged",
		"Checking the tests, second attempt Test Checker, gpt-6.2-sol", "Working",
		"Checked the tests, first attempt Test Checker, nemotron-3.5", "Failed: the answer could not be used (not JSON). Trying another model.",
		"Wrote the tests Planner, claude-opus-5-5", "Done")
	got := seen(p)
	if !(strings.Index(got, "Checking the tests, second attempt Test") < strings.Index(got, "Checked the tests, first attempt") &&
		strings.Index(got, "Checked the tests, first attempt") < strings.Index(got, "Wrote the tests Planner")) {
		t.Fatalf("the attempts are not newest first: %s", got)
	}
	if !regexp.MustCompile(`<li class="done">\s*Plan\s*</li>\s*<li class="now" aria-current="step">\s*Check tests\s*</li>\s*<li class="">\s*Build`).MatchString(p) {
		t.Fatalf("the bar does not stand at Check tests: %s", p)
	}
}

// Several stories running have a panel each.
func TestTwoRunningStoriesHaveAPanelEach(t *testing.T) {
	f := runSite(t)
	a := heldStoryIn(t, f.b, "demo", "Export a board")
	b := heldStoryIn(t, f.b, "demo", "Remember the filter")
	f.post(t, a, "builder|stage|build Building the change, try 1")
	f.post(t, b, "planner|stage|plan Planning the story, try 1")
	page := f.page(t, "/", a, 0)
	says(t, "the heading", page, "2 stories running, nothing needs you")
	says(t, "the first", panel(t, page, a), "Building the change")
	says(t, "the second", panel(t, page, b), "Planning the story")
}

// Silence is never shown as work still going on.
func TestASilentRunSaysSo(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, checking[:4]...)
	p := panel(t, f.page(t, "/", id, 3*time.Minute), id)
	says(t, "the panel", p, "Nothing heard for 3 min", "Gone quiet", "Last heard: checking the tests")
	neverSays(t, "the panel", p, "Working", "Checking the tests, 3 min")
	barStopped(t, p)
	silenceTicks(t, p)
}

// A silence between two jobs counts on the open page too.
func TestASilenceBetweenJobsTicks(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, checking[:3]...)
	p := panel(t, f.page(t, "/", id, 3*time.Minute), id)
	says(t, "the panel", p, "Nothing heard for 3 min")
	silenceTicks(t, p)
}

// silenceTicks fails unless the silence is a time the page counts up, as a
// reload would.
func silenceTicks(t *testing.T, panel string) {
	t.Helper()
	if !regexp.MustCompile(`Nothing heard for <span data-since="[^"]+">3 min</span>`).MatchString(panel) {
		t.Fatalf("the silence is frozen text: %s", panel)
	}
}

// With the program gone, the last step is not shown as running.
func TestAnEngineGoneIsNotShownAsRunning(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, checking[:4]...)
	f.gone()
	page := f.page(t, "/", id, 10*time.Second)
	p := panel(t, page, id)
	says(t, "the panel", p, "Lost contact with prog", "Needs you", "It was checking the tests when last heard")
	neverSays(t, "the panel", p, "Working", "Nothing needs you")
	says(t, "the heading", page, "1 story running, 1 needs you")
	barStopped(t, p)
}

// A paused program's story says so.
func TestAPausedProgramsRunSaysSo(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, checking[:4]...)
	if err := f.b.SetPause("prog", []board.PauseProblem{{Text: "No disk left", Fix: "Free some space"}}); err != nil {
		t.Fatal(err)
	}
	page := f.page(t, "/", id, 10*time.Second)
	p := panel(t, page, id)
	says(t, "the panel", p, "Paused: prog cannot work", "No disk left", "Needs you")
	neverSays(t, "the panel", p, "Working", "Nothing needs you")
	says(t, "the heading", page, "1 story running, 1 needs you")
	barStopped(t, p)
}

// An open question is answered from the panel, and the banner does not say it
// twice.
func TestARunWaitingForAnAnswerAsksInItsPanel(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, checking[:2]...)
	if _, err := f.b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Include closed stories?", Options: []string{"Leave them out", "Include them"}}); err != nil {
		t.Fatal(err)
	}
	page := f.page(t, "/", id, time.Minute)
	says(t, "the heading", page, "1 story running, 1 needs your answer")
	p := panel(t, page, id)
	says(t, "the panel", p, "Waiting for your answer", "Needs your answer", "Include closed stories?", "Leave them out", "Include them", "Answer in your own words")
	neverSays(t, "the panel", p, "Working", "Nothing needs you")
	for _, want := range []string{`action="/w/demo/stories/` + id + `/answer"`, `name="option" value="1"`, `name="question"`} {
		if !strings.Contains(p, want) {
			t.Fatalf("the panel lacks %q: %s", want, p)
		}
	}
	if !strings.Contains(page, `<section class="waiting-banner" hidden>`) || !strings.Contains(page, `id="waiting-data">null<`) {
		t.Fatalf("the banner repeats the panel's question: %s", page)
	}
}

// A story on hold for any other reason says why.
func TestARunOnHoldSaysWhy(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, checking[:4]...)
	if _, err := f.b.SetStatus("demo", "tester", id, board.StatusChange{To: board.OnHold, Reason: "waiting for a licence"}); err != nil {
		t.Fatal(err)
	}
	p := panel(t, f.page(t, "/", id, time.Minute), id)
	says(t, "the panel", p, "On hold", "waiting for a licence", "Needs you")
	neverSays(t, "the panel", p, "Working", "Nothing needs you")
	barStopped(t, p)
}

// An open pull request waits for GitHub with no agent at work, and failed
// checks need the person.
func TestARunInReviewWaitsForGitHub(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, "builder|stage|pr Publishing the pull request, try 1", "builder|step|Opening the pull request")
	if _, err := f.b.SetStatus("demo", "prog", id, board.StatusChange{To: board.InReview, PRURL: "https://example.invalid/pr/1"}); err != nil {
		t.Fatal(err)
	}
	f.post(t, id, "builder|result|Publishing the pull request, try 1 finished")
	p := panel(t, f.page(t, "/", id, 3*time.Minute), id)
	says(t, "the panel", p, "Pull request open, waiting for GitHub, 3 min", "Nothing needs you", "No agent is working on it")
	neverSays(t, "the panel", p, "Nothing heard")
	if !strings.Contains(p, `<li class="now" aria-current="step">Pull request</li>`) || !strings.Contains(p, `href="https://example.invalid/pr/1"`) {
		t.Fatalf("the bar or the link is missing: %s", p)
	}
}

// failedChecks is a story in review whose GitHub checks failed.
func failedChecks(t *testing.T) (runSiteFixture, string) {
	t.Helper()
	f := runSite(t)
	must[board.Branch](t)(f.b.AddBranch("demo", "tester", board.Branch{Name: "dev", Into: "main"}))
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, "builder|stage|pr Publishing the pull request, try 1", "builder|result|Publishing the pull request, try 1 finished")
	branch := "feature/invented"
	if _, err := f.b.UpdateStory("demo", "prog", id, board.StoryPatch{Branch: &branch}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.SetStatus("demo", "prog", id, board.StatusChange{To: board.InReview, PRURL: "https://example.invalid/acme/demo/pull/1"}); err != nil {
		t.Fatal(err)
	}
	ids, _, err := f.b.NoteFailedRun("demo", branch, "https://example.invalid/acme/demo", "GitHub's checks failed: unit tests")
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
	return f, id
}

// A connected program is told of failed checks and fixes them itself, so they
// ask nothing of the person, though the bar does not read as progress.
func TestFailedChecksTheProgramWasToldOfNeedNobody(t *testing.T) {
	f, id := failedChecks(t)
	page := f.page(t, "/", id, time.Minute)
	p := panel(t, page, id)
	says(t, "the panel", p, "GitHub's checks failed", "unit tests", "Nothing needs you", "prog has been told and can send it back for a fix.")
	neverSays(t, "the panel", p, "Needs you", "waiting for GitHub", "nobody is fixing it")
	says(t, "the heading", page, "1 story running, nothing needs you")
	barStopped(t, p)
}

// With the program gone or paused nobody is fixing failed checks.
func TestFailedChecksNobodyIsFixingNeedYou(t *testing.T) {
	for name, c := range map[string]struct {
		stop func(t *testing.T, f runSiteFixture)
		says string
	}{
		"disconnected": {func(_ *testing.T, f runSiteFixture) { f.gone() }, "prog is not connected, so nobody is fixing it."},
		"paused": {func(t *testing.T, f runSiteFixture) {
			if err := f.b.SetPause("prog", []board.PauseProblem{{Text: "No disk left", Fix: "Free some space"}}); err != nil {
				t.Fatal(err)
			}
		}, "prog is paused, so nobody is fixing it."},
	} {
		t.Run(name, func(t *testing.T) {
			f, id := failedChecks(t)
			c.stop(t, f)
			page := f.page(t, "/", id, time.Minute)
			p := panel(t, page, id)
			says(t, "the panel", p, "GitHub's checks failed", "unit tests", "Needs you", c.says)
			neverSays(t, "the panel", p, "Nothing needs you", "has been told")
			says(t, "the heading", page, "1 story running, 1 needs you")
			barStopped(t, p)
		})
	}
}

// A story taken back leaves the floor, and its page says where it is.
func TestATakenBackStoryLeavesTheFloor(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, checking[:4]...)
	if _, err := f.b.SetStatus("demo", "tester", id, board.StatusChange{To: board.Backlog}); err != nil {
		t.Fatal(err)
	}
	if page := f.page(t, "/", id, 0); strings.Contains(page, `data-run="demo/`) {
		t.Fatalf("a taken-back story keeps a panel: %s", seen(page))
	}
	p := panel(t, f.page(t, "/w/demo/stories/"+id, id, 0), id)
	says(t, "the story's panel", p, "In the backlog, no run going", "Checking the tests", "No end reported")
	neverSays(t, "the story's panel", p, "Working", "Started")
	if strings.Contains(p, `aria-current="step"`) {
		t.Fatalf("a story with no run marks a step as current: %s", p)
	}
}

// barStopped fails if the bar's current step reads as running: a run that has
// stopped marks it as waiting instead.
func barStopped(t *testing.T, panel string) {
	t.Helper()
	if strings.Contains(panel, `class="now"`) || !strings.Contains(panel, `<li class="ask" aria-current="step">`) {
		t.Fatalf("the bar reads as running: %s", panel)
	}
}

// finish merges or closes a story its program holds.
func (f runSiteFixture) finish(t *testing.T, id, to string) {
	t.Helper()
	changes := []board.StatusChange{{To: board.InReview}, {To: board.Merged}}
	if to == board.Closed {
		changes = []board.StatusChange{{To: board.Closed, Reason: "Not needed"}}
	}
	for _, c := range changes {
		if _, err := f.b.SetStatus("demo", "prog", id, c); err != nil {
			t.Fatal(err)
		}
	}
}

// A finished story's page still lists every try, and shows none as running.
func TestAFinishedStorysPageStillListsItsTries(t *testing.T) {
	for to, now := range map[string]string{board.Merged: "Merged", board.Closed: "Closed"} {
		t.Run(to, func(t *testing.T) {
			f := runSite(t)
			id := heldStoryIn(t, f.b, "demo", "Export a board")
			f.post(t, id, checking...)
			f.finish(t, id, to)
			p := panel(t, f.page(t, "/w/demo/stories/"+id, "", 24*time.Hour), id)
			says(t, "the story's panel", p, now,
				"Wrote the tests", "Planner, claude-opus-5-5", "Done",
				"Checked the tests, first attempt", "Test Checker, nemotron-3.5",
				"Failed: the answer could not be used (not JSON). Trying another model.",
				"Checking the tests, second attempt", "Test Checker, gpt-6.2-sol", "No end reported")
			neverSays(t, "the story's panel", p, "no longer kept", "Working", "Started", "tries left")
			if strings.Contains(p, "aria-current") || strings.Contains(p, "data-since") {
				t.Fatalf("a finished run reads as running: %s", p)
			}
		})
	}
}

// A page open while its story merges keeps the list.
func TestAnOpenPageKeepsTheTriesWhenItsStoryMerges(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, checking...)
	f.finish(t, id, board.Merged)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	r := httptest.NewRequest("GET", "/w/demo/stories/"+id+"/lines?run=1", nil).WithContext(ctx)
	r.AddCookie(&http.Cookie{Name: cookieName, Value: "bp_good"})
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	if body := w.Body.String(); !strings.Contains(body, "Wrote the tests") || !strings.Contains(body, "nemotron-3.5") {
		t.Fatalf("the pushed panel lost the tries: %s", body)
	}
}

// A story finished before the tries were kept has only the summary, and its
// page says where that is.
func TestAStoryFinishedBeforeTriesWereKeptPointsToItsLog(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, checking...)
	f.finish(t, id, board.Merged)
	f.setRun(t, id, nil)
	p := panel(t, f.page(t, "/w/demo/stories/"+id, "", 0), id)
	says(t, "the story's panel", p, "Merged", "Its list of tries was not kept. The log below has a summary of the work.")
	neverSays(t, "the story's panel", p, "Wrote the tests")
}

// A kept list that cannot be read never stops the page.
func TestAFinishedRunThatCannotBeReadSaysSo(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, checking...)
	f.finish(t, id, board.Merged)
	f.setRun(t, id, "{broken")
	p := panel(t, f.page(t, "/w/demo/stories/"+id, "", 0), id)
	says(t, "the story's panel", p, "Merged", "This run's history could not be read")
	neverSays(t, "the story's panel", p, "was not kept")
}

// A story a person is working has no run invented for it.
func TestAPersonsStoryHasNoRun(t *testing.T) {
	f := runSite(t)
	s := must[board.Story](t)(f.b.AddStory("demo", "tester", board.NewStory{Title: "By hand"}))
	if _, err := f.b.SetStatus("demo", "tester", s.ID, board.StatusChange{To: board.InProgress}); err != nil {
		t.Fatal(err)
	}
	page := f.page(t, "/", "", 0)
	says(t, "the floor", page, "Nothing running, nothing needs you", "All quiet", "Nothing is running.")
	if strings.Contains(page, `data-run=`) || strings.Contains(f.page(t, "/w/demo/stories/"+s.ID, "", 0), `data-run=`) {
		t.Fatal("a run was invented for a person's story")
	}
}

// A quiet floor names the last story that merged.
func TestAQuietFloorNamesTheLastMergedStory(t *testing.T) {
	f := runSite(t)
	must[board.Branch](t)(f.b.AddBranch("demo", "tester", board.Branch{Name: "dev", Into: "main"}))
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	for _, c := range []board.StatusChange{{To: board.InReview, PRURL: "https://example.invalid/pr/1"}, {To: board.Merged}} {
		if _, err := f.b.SetStatus("demo", "prog", id, c); err != nil {
			t.Fatal(err)
		}
	}
	says(t, "the floor", f.page(t, "/", "", 0), "All quiet", "Last finished: "+id+" Export a board", "merged at ")
}

// Dropped lines leave the history marked incomplete.
func TestARunWithDroppedLinesSaysItIsIncomplete(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	long := "builder|output|" + strings.Repeat("x", 1900)
	batch := make([]string, 100)
	for i := range batch {
		batch[i] = long
	}
	for range 6 {
		f.post(t, id, batch...)
	}
	p := panel(t, f.page(t, "/", id, 0), id)
	says(t, "the panel", p, "Older lines were dropped to keep within the size limit")
	neverSays(t, "the panel", p, "Started")
}

// A story whose lines cannot be read says so, and the page still loads.
func TestARunThatCannotBeReadSaysSo(t *testing.T) {
	f := runSite(t)
	broken := heldStoryIn(t, f.b, "demo", "Export a board")
	fine := heldStoryIn(t, f.b, "demo", "Remember the filter")
	f.post(t, broken, checking[:2]...)
	f.post(t, fine, "builder|stage|build Building the change, try 1")
	// The broken story's lines file becomes a directory.
	var path string
	if err := filepath.WalkDir(f.dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "stream-demo-"+broken {
			path = p
		}
		return err
	}); err != nil || path == "" {
		t.Fatal("no lines file found", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	w := getAt(f.h, "/", time.Now())
	if w.Code != http.StatusOK {
		t.Fatalf("the page failed: %d %s", w.Code, w.Body)
	}
	says(t, "the broken panel", panel(t, w.Body.String(), broken), "This run's history could not be read")
	neverSays(t, "the broken panel", panel(t, w.Body.String(), broken), "Working")
	says(t, "the other panel", panel(t, w.Body.String(), fine), "Building the change")
}

const hostile = `<img src=x onerror=alert(1)>`

// pushed reads events until one of name arrives.
func pushed(t *testing.T, lines <-chan string, name string) string {
	t.Helper()
	for {
		if got, data := nextEvent(t, lines); got == name {
			return data
		}
	}
}

// runEvent is the pushed panels: the heading sentence and their HTML.
type runEvent struct{ Sentence, HTML string }

func decodeRun(t *testing.T, data string) runEvent {
	t.Helper()
	var e runEvent
	if err := json.Unmarshal([]byte(data), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

// shortRuns makes the pushes come at once.
func shortRuns(t *testing.T) {
	t.Helper()
	was := runsEvery
	runsEvery = 10 * time.Millisecond
	t.Cleanup(func() { runsEvery = was })
}

// await reads pushed panels until one says want.
func await(t *testing.T, lines <-chan string, name, want string) runEvent {
	t.Helper()
	for range 20 {
		if e := decodeRun(t, pushed(t, lines, name)); strings.Contains(seen(e.HTML), want) {
			return e
		}
	}
	t.Fatalf("no pushed panel says %q", want)
	return runEvent{}
}

// The floor is told the panels as the server renders them, as lines arrive,
// as the program goes and as the story moves; hostile text stays text.
func TestTheFeedPushesTheRunPanels(t *testing.T) {
	shortRuns(t)
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Watched "+hostile)
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	lines := watch(t, srv, "/events?runs=1", "bp_good")
	await(t, lines, "runs", "no work reported yet")
	f.post(t, id, "checker|step|claude is running the check_tests job on "+hostile,
		"checker|failure|Checking the tests failed after 2 s with m: "+hostile)
	e := await(t, lines, "runs", "Failed: ")
	if e.Sentence != "1 story running, nothing needs you" {
		t.Fatalf("sentence %q", e.Sentence)
	}
	if strings.Contains(e.HTML, hostile) || !strings.Contains(e.HTML, "&lt;img src=x") {
		t.Fatalf("hostile text is not escaped: %s", e.HTML)
	}
	page := f.page(t, "/", "", 0)
	if strings.Contains(page[:strings.Index(page, `id="desks-data"`)], hostile) {
		t.Fatalf("hostile text is not escaped on the page: %s", page)
	}
	same := regexp.MustCompile(`data-since="[^"]*">[^<]*<`)
	if !strings.Contains(same.ReplaceAllString(page, ""), strings.TrimSpace(same.ReplaceAllString(e.HTML, ""))) {
		t.Fatalf("the pushed panels differ from the page's:\n%s", e.HTML)
	}
	f.gone()
	await(t, lines, "runs", "Lost contact with prog")
	if _, err := f.b.SetStatus("demo", "tester", id, board.StatusChange{To: board.Backlog}); err != nil {
		t.Fatal(err)
	}
	await(t, lines, "runs", "All quiet")
}

// Without asking for them, a watcher of the feed is sent no panels.
func TestTheFeedSendsPanelsOnlyWhenAsked(t *testing.T) {
	shortRuns(t)
	f := runSite(t)
	heldStoryIn(t, f.b, "demo", "Watched")
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	lines := watch(t, srv, "/events", "bp_good")
	for {
		select {
		case l := <-lines:
			if l == "event: runs" {
				t.Fatal("panels were sent unasked")
			}
		case <-time.After(200 * time.Millisecond):
			return
		}
	}
}

// The story's page is told its own panel as lines arrive, and no question box:
// the page has one.
func TestAStorysStreamPushesItsPanel(t *testing.T) {
	shortRuns(t)
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Watched")
	page := f.page(t, "/w/demo/stories/"+id, "", 0)
	if !strings.Contains(page, `data-run-stream="/w/demo/stories/`+id+`/lines?run=1"`) {
		t.Fatalf("the story page watches no run: %s", page)
	}
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	lines := watch(t, srv, "/w/demo/stories/"+id+"/lines?run=1", "bp_good")
	await(t, lines, "run", "no work reported yet")
	f.post(t, id, "builder|stage|build Building the change, try 1")
	await(t, lines, "run", "Building the change")
	if _, err := f.b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Which way?", Options: []string{"Left", "Right"}}); err != nil {
		t.Fatal(err)
	}
	if e := await(t, lines, "run", "Waiting for your answer"); strings.Contains(e.HTML, "<form") {
		t.Fatalf("the story's panel repeats the question form: %s", e.HTML)
	}
}

// A program started again part-way through a job sends the job's start again.
// Nothing failed then, even when an attempt at an earlier job did.
func TestAProgramStartedAgainIsNotAFailedAttempt(t *testing.T) {
	building := []string{
		"checker|result|Checked the tests in 2 min with gpt-6.2-sol",
		"builder|stage|build Building the change, try 1",
		"builder|step|Writing it",
		"builder|stage|build Building the change, try 1",
	}
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, append(checking[:len(checking):len(checking)], building...)...)
	p := panel(t, f.page(t, "/", id, time.Minute), id)
	says(t, "the panel", p, "Building the change, second attempt, 1 min", "The engine started again during this step.", "Nothing needs you",
		"Building the change, first attempt Builder", "No end reported",
		"Failed: the answer could not be used (not JSON). Trying another model.")
	neverSays(t, "the panel", p, "so another model is trying")

	// The same after a real failure of this very job: its row keeps it.
	id = heldStoryIn(t, f.b, "demo", "Remember the filter")
	f.post(t, id, append(checking[:len(checking):len(checking)], "checker|stage|tests Checking the tests, try 1",
		"checker|step|codex is running the check_tests job on gpt-6.2-sol")...)
	p = panel(t, f.page(t, "/", id, time.Minute), id)
	says(t, "the panel", p, "The engine started again during this step.", "Failed: the answer could not be used (not JSON). Trying another model.")
	neverSays(t, "the panel", p, "so another model is trying")
}
