package web

// The people, stories and lines here are invented.

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// tell posts an instruction on a held story, as by.
func (f runSiteFixture) tell(t *testing.T, id, by, kind string) *board.Instruction {
	t.Helper()
	i, err := f.b.Instruct("demo", by, id, board.NewInstruction{Kind: kind})
	if err != nil {
		t.Fatal(err)
	}
	return i
}

// pause asks for a pause as by and has the program take it.
func (f runSiteFixture) pause(t *testing.T, id, by string) {
	t.Helper()
	i := f.tell(t, id, by, board.Pause)
	if err := f.b.AckInstruction("demo", "prog", id, board.Ack{ID: i.ID, Done: true}); err != nil {
		t.Fatal(err)
	}
}

// pausedStory is a story whose run the test reads with lines posted.
func pausedStory(t *testing.T, lines ...string) (runSiteFixture, string) {
	t.Helper()
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	if len(lines) > 0 {
		f.post(t, id, lines...)
	}
	return f, id
}

// heading is the sentence above the floor's panels.
func heading(t *testing.T, page string) string {
	t.Helper()
	_, rest, ok := strings.Cut(page, "data-run-sentence>")
	if !ok {
		t.Fatalf("the floor has no sentence: %s", seen(page))
	}
	words, _, _ := strings.Cut(rest, "<")
	return words
}

func resumeForm(t *testing.T, piece, id string) {
	t.Helper()
	for _, want := range []string{`class="run-resume"`, `action="/w/demo/stories/` + id + `/instruction"`, `name="kind" value="resume"`, ">Resume</button>"} {
		if !strings.Contains(piece, want) {
			t.Fatalf("no Resume: lacks %q in %s", want, piece)
		}
	}
}

func noResume(t *testing.T, piece string) {
	t.Helper()
	if strings.Contains(piece, `value="resume"`) {
		t.Fatalf("a Resume is offered: %s", piece)
	}
}

// A story held between steps says who paused it and offers Resume, on the
// floor and on its own page, however long it is held.
func TestAPausedRunSaysWhoAndOffersResume(t *testing.T) {
	for _, tc := range []struct{ name, by, words, heading string }{
		{"by the reader", "tester", "Paused by you", "1 story running, 1 paused by you"},
		{"by someone else", "sam", "Paused by sam", "1 story running, 1 paused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, id := pausedStory(t, checking[:3]...)
			f.pause(t, id, tc.by)
			for _, after := range []time.Duration{10 * time.Second, 3 * time.Hour} {
				page := f.page(t, "/", id, after)
				p := panel(t, page, id)
				says(t, "the panel", p, tc.words, "The next step waits")
				neverSays(t, "the panel", p, "Waiting for the next step", "Nothing needs you", "Gone quiet", "Nothing heard", "Working", "confirmed")
				says(t, "the heading", heading(t, page), tc.heading)
				neverSays(t, "the heading", heading(t, page), "nothing needs you", "your answer")
				resumeForm(t, p, id)
				if strings.Contains(p, `value="story"`) {
					t.Fatalf("the floor's Resume goes to the story: %s", p)
				}
				p = panel(t, f.page(t, "/w/demo/stories/"+id, id, after), id)
				says(t, "the story's panel", p, tc.words)
				resumeForm(t, p, id)
				if !strings.Contains(p, `name="from" value="story"`) {
					t.Fatalf("the story page's Resume does not come back to it: %s", p)
				}
			}
		})
	}
}

// Paused before it sent a line, a story says so too.
func TestAStoryPausedBeforeAnyWorkSaysSo(t *testing.T) {
	f, id := pausedStory(t)
	f.pause(t, id, "tester")
	p := panel(t, f.page(t, "/", id, 0), id)
	says(t, "the panel", p, "Paused by you")
	neverSays(t, "the panel", p, "no work reported yet")
	resumeForm(t, p, id)
}

// While a step still runs, or the engine has not confirmed, the story is
// pausing: the step is shown running, and Resume is offered already.
func TestARunPausingAfterItsStep(t *testing.T) {
	for _, tc := range []struct {
		name    string
		lines   []string
		confirm bool
		also    string
	}{
		{"asked while a step runs", checking[:4], false, "is still running"},
		{"confirmed while a step runs", checking[:4], true, "is still running"},
		{"asked between steps", checking[:3], false, "prog has not confirmed it yet"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, id := pausedStory(t, tc.lines...)
			if tc.confirm {
				f.pause(t, id, "tester")
			} else {
				f.tell(t, id, "tester", board.Pause)
			}
			page := f.page(t, "/", id, 10*time.Second)
			p := panel(t, page, id)
			says(t, "the panel", p, "Pausing after this step", "Paused by you", tc.also)
			neverSays(t, "the panel", p, "Nothing needs you")
			says(t, "the heading", heading(t, page), "1 story running, 1 paused by you")
			resumeForm(t, p, id)
			if len(tc.lines) == 4 && !strings.Contains(p, `class="now"`) {
				t.Fatalf("the running step is not shown running: %s", p)
			}
		})
	}
}

// A step that goes quiet while pausing is still said to be quiet.
func TestAQuietStepBeingPausedStillSaysQuiet(t *testing.T) {
	f, id := pausedStory(t, checking[:4]...)
	f.pause(t, id, "tester")
	p := panel(t, f.page(t, "/", id, 3*time.Minute), id)
	says(t, "the panel", p, "Nothing heard for 3 min", "Gone quiet", "Paused by you", "Nothing heard since")
	neverSays(t, "the panel", p, "No end reported")
	resumeForm(t, p, id)
}

// A step that failed stays said once the story is held.
func TestAPausedRunKeepsThatItsLastStepFailed(t *testing.T) {
	f, id := pausedStory(t, checking[:5]...)
	f.pause(t, id, "tester")
	p := panel(t, f.page(t, "/", id, 10*time.Second), id)
	says(t, "the panel", p, "Paused by you", "Checking the tests failed")
}

// A question asked while the pause was still unconfirmed stays first, the
// pause said beside it; there is nothing to resume yet.
func TestAPausedRunWithAQuestionAsksFirst(t *testing.T) {
	f, id := pausedStory(t, checking[:4]...)
	f.tell(t, id, "tester", board.Pause)
	if _, err := f.b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Include closed stories?", Options: []string{"No", "Yes"}}); err != nil {
		t.Fatal(err)
	}
	page := f.page(t, "/", id, time.Minute)
	p := panel(t, page, id)
	says(t, "the panel", p, "Waiting for your answer", "Include closed stories?", "You also asked to pause it")
	says(t, "the heading", heading(t, page), "1 story running, 1 needs your answer")
	neverSays(t, "the heading", heading(t, page), "paused")
	noResume(t, p)
}

// When the engine cannot go on for another reason that keeps the lead, the
// pause is said beside it and can still be undone.
func TestAPausedRunOfAProgramInTroubleSaysBoth(t *testing.T) {
	for _, tc := range []struct {
		name  string
		upset func(t *testing.T, f runSiteFixture)
		words string
	}{
		{"cannot work", func(t *testing.T, f runSiteFixture) {
			if err := f.b.SetPause("prog", []board.PauseProblem{{Text: "No disk left", Fix: "Free some space"}}); err != nil {
				t.Fatal(err)
			}
		}, "Paused: prog cannot work"},
		{"gone", func(t *testing.T, f runSiteFixture) { f.gone() }, "Lost contact with prog"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, id := pausedStory(t, checking[:3]...)
			f.pause(t, id, "tester")
			tc.upset(t, f)
			page := f.page(t, "/", id, 10*time.Second)
			p := panel(t, page, id)
			says(t, "the panel", p, tc.words, "Also paused by you", "Needs you")
			says(t, "the heading", heading(t, page), "1 story running, 1 needs you")
			neverSays(t, "the heading", heading(t, page), "paused by you")
			resumeForm(t, p, id)
		})
	}
}

// Resume goes back to where it was pressed; pressed again, or after the story
// left the engine, it changes nothing and says why.
func TestResumeFromARun(t *testing.T) {
	f, id := pausedStory(t, checking[:3]...)
	f.pause(t, id, "tester")
	path, story := "/w/demo/stories/"+id+"/instruction", "/w/demo/stories/"+id
	onStory := url.Values{"kind": {"resume"}, "from": {"story"}}
	page := act(t, f.h, path, onStory, story)
	noResume(t, panel(t, page, id))
	neverSays(t, "the story page", page, "Nothing was resumed")
	for name, press := range map[string]struct {
		form url.Values
		back string
	}{
		"story page": {onStory, story},
		"floor":      {url.Values{"kind": {"resume"}}, "/"},
		"elsewhere":  {url.Values{"kind": {"resume"}, "from": {"https://example.com/"}}, "/"},
	} {
		says(t, name, act(t, f.h, path, press.form, press.back), "Nothing was resumed: "+id+" is not paused")
	}
	if v := must[board.InstructionView](t)(f.b.InstructionView("demo", id)); len(v.Open) != 1 {
		t.Fatalf("pressing again changed the instructions: %+v", v)
	}
	if _, err := f.b.SetStatus("demo", "tester", id, board.StatusChange{To: board.Backlog}); err != nil {
		t.Fatal(err)
	}
	says(t, "after it left", act(t, f.h, path, onStory, story), "Nothing was resumed: "+id+" is no longer in progress")
}

// The pushed panels say the pause as the page does, to the person reading, and
// lose it when someone else resumes.
func TestThePushedPanelsFollowAPauseAndAResume(t *testing.T) {
	shortRuns(t)
	f, id := pausedStory(t, checking[:3]...)
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	floor := watch(t, srv, "/events?runs=1", "bp_good")
	story := watch(t, srv, "/w/demo/stories/"+id+"/lines?run=1", "bp_good")
	await(t, floor, "runs", "Waiting for the next step")
	await(t, story, "run", "Waiting for the next step")
	f.pause(t, id, "tester")
	e := await(t, floor, "runs", "The next step waits")
	says(t, "the pushed floor", e.HTML, "Paused by you")
	resumeForm(t, e.HTML, id)
	if e.Sentence != "1 story running, 1 paused by you" {
		t.Fatalf("sentence %q", e.Sentence)
	}
	e = await(t, story, "run", "The next step waits")
	says(t, "the pushed story", e.HTML, "Paused by you")
	resumeForm(t, e.HTML, id)
	if !strings.Contains(e.HTML, `name="from" value="story"`) {
		t.Fatalf("the pushed story panel loses where it is: %s", e.HTML)
	}
	f.tell(t, id, "sam", board.Resume)
	noResume(t, await(t, floor, "runs", "Waiting for the next step").HTML)
	noResume(t, await(t, story, "run", "Waiting for the next step").HTML)
}

// The heading counts a paused story apart from what waits for an answer.
func TestTheHeadingCountsAPausedStoryBesideAnAnswer(t *testing.T) {
	f, id := pausedStory(t, checking[:3]...)
	f.pause(t, id, "tester")
	asked := heldStoryIn(t, f.b, "demo", "Import a board")
	f.post(t, asked, checking[:2]...)
	if _, err := f.b.AskQuestion("demo", "prog", asked, board.NewQuestion{Text: "Which file?", Options: []string{"One", "All"}}); err != nil {
		t.Fatal(err)
	}
	got := heading(t, f.page(t, "/", id, 10*time.Second))
	if want := "2 stories running, 1 needs your answer, 1 paused by you"; got != want {
		t.Fatalf("heading %q, want %q", got, want)
	}
}

// A pause taken before the story kept who asked names nobody.
func TestAPauseWithNobodyNamedSaysPaused(t *testing.T) {
	v, _ := buildRun(runInput{story: board.Story{ID: "S-1", Status: board.InProgress, TakenBy: "prog"},
		asked: board.InstructionView{Paused: true}, viewer: "tester", actor: "prog", connected: true, now: time.Now()})
	if v.Now != "Paused" || !v.Resume || !strings.Contains(v.Detail, "until it is resumed") {
		t.Fatalf("got %q, %q, resume %v", v.Now, v.Detail, v.Resume)
	}
}
