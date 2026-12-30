package web

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Everything here is invented: the agents, the stories and the lines.

// working posts a1's lines on a story "prog" holds and answers the floor, the
// board, the story's id and the time of the last line.
func postedAt(t *testing.T, lines ...string) (func(time.Duration) string, *board.Board, string) {
	t.Helper()
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(strings.Join(lines, "\n")+"\n")); err != nil {
		t.Fatal(err)
	}
	kept := heartbeatAt(t, b)
	return func(after time.Duration) string { return getAt(h, "/", kept.Add(after)).Body.String() }, b, id
}

func wantIn(t *testing.T, what, html string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(html, w) {
			t.Fatalf("%s lacks %q; %s", what, w, html)
		}
	}
}

func wantNotIn(t *testing.T, what, html string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if strings.Contains(html, w) {
			t.Fatalf("%s carries %q; %s", what, w, html)
		}
	}
}

const (
	buildStage = `{"agent_id":"a1","kind":"stage","stage":"build","try":2,"text":"Building the change, try 2"}`
	buildEnd   = `{"agent_id":"a1","kind":"result","text":"Building the change, try 2 finished"}`
)

// A working desk shows its own job: the story, the job in plain words with
// the try, the time on it and the last line — no bar and no "last heard".
func TestAWorkingDeskShowsItsOwnJob(t *testing.T) {
	page, _, id := postedAt(t, buildStage, workLine)
	p := page(90 * time.Second)
	desk := deskOf(t, p, "a1")
	wantIn(t, "the working desk", desk, `class="chip live"`, ">Working<", id+" Watched", "Demo",
		`<span class="job">Building the change · try 2</span>`, ">1 min<", "data-since=", "Read the plan")
	wantNotIn(t, "the working desk", desk, "last heard", "Nothing heard", `class="segs"`, `class="stage`)
	wantIn(t, "the header", p, `<strong class="n-at">1</strong>`)
}

// A job whose start the board cannot know is shown without a time.
func TestAJobWithNoKnownStartShowsNoTime(t *testing.T) {
	page, _, _ := postedAt(t, workLine)
	desk := deskOf(t, page(time.Second), "a1")
	wantIn(t, "the desk", desk, `<span class="job">Working on the story</span>`)
	wantNotIn(t, "the desk", desk, "elapsed", "data-since")
}

// Only once a job has gone quiet does the desk say for how long.
func TestAQuietJobSaysHowLongItHasBeenQuiet(t *testing.T) {
	page, _, _ := postedAt(t, buildStage)
	p := page(3*time.Minute + time.Second)
	wantIn(t, "the silent desk", deskOf(t, p, "a1"), `class="chip silent"`, ">Silent<", "Nothing heard for 3 min", ">3 min<")
	wantIn(t, "the header", p, `<strong class="n-at">0</strong>`)
}

// An agent whose job has ended lets go of the story at once, rests with a
// small line of what it did, and never turns silent.
func TestAFinishedAgentLetsGoAndRests(t *testing.T) {
	page, _, id := postedAt(t, buildStage, buildEnd)
	for _, after := range []time.Duration{0, time.Hour} {
		p := page(after)
		desk := deskOf(t, p, "a1")
		wantIn(t, "the resting desk", desk, `class="dot resting"`, `class="chip resting"`, ">Free<")
		if !regexp.MustCompile(`<p class="last-job">Last: built ` + id + `, 0 s, at <time datetime="[^"]+Z" data-time="hm">\d\d:\d\d</time></p>`).MatchString(desk) {
			t.Fatalf("the desk does not say what it did last; desk %s", desk)
		}
		wantNotIn(t, "the resting desk", desk, "Watched", "desk-story", "linebox", "heard", "segs", "Building the change")
		wantIn(t, "the header", p, `<strong class="n-at">0</strong>`)
		panel := shoulderOf(t, p, "a1")
		wantIn(t, "the resting panel", panel, "Not working a story.", "Last lines from its open stories:",
			"Building the change, try 2 finished", `data-story=""`)
		wantNotIn(t, "the resting panel", panel, "shoulder-story", "Take back", "last heard", "Nothing heard")
	}
}

// A job that ended in a failure says so, and where the reason is.
func TestAFailedJobSaysWhereTheReasonIs(t *testing.T) {
	page, _, id := postedAt(t, buildStage, `{"agent_id":"a1","kind":"failure","text":"The job was interrupted"}`)
	desk := deskOf(t, page(time.Second), "a1")
	wantIn(t, "the failed desk", desk, "Last: failed while building the change on "+id, "The reason is on the story", ">Free<")
}

// The planner's second end leaves it at rest while the checker works.
func TestThePlannerRestsWhileTheCheckerWorks(t *testing.T) {
	page, _, id := postedAt(t,
		`{"agent_id":"a1","kind":"stage","stage":"plan","try":1,"text":"Planning the story, try 1"}`,
		`{"agent_id":"a1","kind":"result","text":"Claude finished the job"}`,
		`{"agent_id":"a2","kind":"step","text":"claude is running the check_tests job on some-model"}`,
		`{"agent_id":"a1","kind":"result","text":"Planning the story, try 1 finished"}`)
	p := page(time.Second)
	wantIn(t, "the planner", deskOf(t, p, "a1"), ">Free<", "Last: planned "+id)
	wantIn(t, "the checker", deskOf(t, p, "a2"), ">Working<", `<span class="job">Checking the tests</span>`)
	wantIn(t, "the header", p, `<strong class="n-at">1</strong>`)
}

// The agent that asked a question still says it waits, although its job has
// ended; the agent that finished before it rests.
func TestOnlyTheAskersDeskWaitsForTheAnswer(t *testing.T) {
	page, b, id := postedAt(t,
		`{"agent_id":"a2","kind":"result","text":"Planned"}`,
		buildStage, buildEnd)
	if _, err := b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Which way?", Options: []string{"Left", "Right"}}); err != nil {
		t.Fatal(err)
	}
	p := page(time.Hour)
	wantIn(t, "the asker", deskOf(t, p, "a1"), `class="dot silent"`, ">Waiting for your answer<", id+" Watched")
	wantNotIn(t, "the asker", deskOf(t, p, "a1"), "Nothing heard", "data-since")
	wantIn(t, "the other", deskOf(t, p, "a2"), ">Free<")
}

// A story that goes back to the backlog has no job running on it: nothing
// can be posted for it, so its desk rests rather than turning silent.
func TestADeskWhoseStoryWentBackRests(t *testing.T) {
	page, b, id := postedAt(t, buildStage)
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.Backlog}); err != nil {
		t.Fatal(err)
	}
	desk := deskOf(t, page(time.Hour), "a1")
	wantIn(t, "the desk", desk, ">Free<")
	wantNotIn(t, "the desk", desk, "Watched", "Last:")
}
