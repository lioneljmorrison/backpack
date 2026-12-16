package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// A story's newly accepted lines arrive on its lines stream, each as its own
// event, with the program and the time the board added.
func TestAStrorysNewLinesArriveOnItsLinesStream(t *testing.T) {
	h, b, _ := feedSite(t)
	feedStaff(t, b)
	id := heldStoryIn(t, b, "demo", "Watched")
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/w/demo/stories/"+id+"/lines", "bp_good")

	body := workLine + "\n" + `{"agent_id":"a2","kind":"step","text":"Wrote the tests"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ agent, text string }{
		{"a1", "Read the plan"},
		{"a2", "Wrote the tests"},
	} {
		ev, data := nextEvent(t, lines)
		if ev != "line" {
			t.Fatalf("event %q, want line", ev)
		}
		var l board.WorkLine
		if err := json.Unmarshal([]byte(data), &l); err != nil {
			t.Fatal(err)
		}
		if l.AgentID != want.agent || l.Text != want.text || l.Actor != "prog" || l.At == "" {
			t.Fatalf("got %+v, want %s's %q", l, want.agent, want.text)
		}
	}
}

// A line of another story never arrives on this story's stream.
func TestAnotherStorysLinesNeverArrive(t *testing.T) {
	h, b, _ := feedSite(t)
	feedStaff(t, b)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.SetStaff("prog2", []board.Agent{{ID: "b1", Name: "Bo", Role: "agent"}}); err != nil {
		t.Fatal(err)
	}
	other := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Elsewhere"}))
	mark := true
	if _, err := b.UpdateStory("demo", "tester", other.ID, board.StoryPatch{AutoBuild: &mark}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog2", other.ID, board.StatusChange{To: board.InProgress, Take: true}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/w/demo/stories/"+id+"/lines", "bp_good")

	if err := b.PostWorkLines("demo", "prog2", other.ID,
		[]byte(`{"agent_id":"b1","kind":"step","text":"Work on another story"}`+"\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(300 * time.Millisecond)
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("the stream ended")
			}
			if strings.HasPrefix(l, "data:") {
				t.Fatalf("another story's line arrived: %q", l)
			}
		case <-deadline:
			return
		}
	}
}

// A story's instructions reach the watchers of its lines stream: a posted
// instruction arrives as the story's view of its instructions, and the
// program's answer arrives with it.
func TestInstructionChangesArriveOnTheLinesStream(t *testing.T) {
	h, b, _ := feedSite(t)
	feedStaff(t, b)
	id := heldStoryIn(t, b, "demo", "Watched")
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/w/demo/stories/"+id+"/lines", "bp_good")

	if _, err := b.Instruct("demo", "tester", id,
		board.NewInstruction{Kind: board.Nudge, Text: "wrap up"}); err != nil {
		t.Fatal(err)
	}
	ev, data := nextEvent(t, lines)
	if ev != "instruction" {
		t.Fatalf("event %q, want instruction", ev)
	}
	var v board.InstructionView
	if err := json.Unmarshal([]byte(data), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Open) != 1 || v.Open[0].Kind != board.Nudge || v.Open[0].Text != "wrap up" || v.Open[0].By != "tester" {
		t.Fatalf("the view is %+v, want the open nudge", v)
	}
	if v.Last != nil {
		t.Fatalf("the view carries %+v as an outcome; a posted nudge has none", v.Last)
	}

	// The program's answer takes the nudge off the open list and leaves its
	// outcome in its place.
	open := v.Open
	if err := b.AckInstruction("demo", "prog", id,
		board.Ack{ID: open[0].ID, Done: true}); err != nil {
		t.Fatal(err)
	}
	ev, data = nextEvent(t, lines)
	if ev != "instruction" {
		t.Fatalf("event %q, want instruction", ev)
	}
	v = board.InstructionView{}
	if err := json.Unmarshal([]byte(data), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Open) != 0 || v.Last == nil || v.Last.Kind != board.Nudge || !v.Last.Done {
		t.Fatalf("the view is %+v, want the outcome of the answered nudge", v)
	}
}

// A change that leaves a story's instructions as they are sends nothing on
// its lines stream: a log entry on the story, a change to another story.
func TestUnchangedInstructionsSendNothing(t *testing.T) {
	h, b, _ := feedSite(t)
	feedStaff(t, b)
	id := heldStoryIn(t, b, "demo", "Watched")
	other := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Elsewhere"}))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/w/demo/stories/"+id+"/lines", "bp_good")

	// A log entry on the story: the view stays empty, so nothing arrives.
	if _, err := b.AddLogEntry("demo", "tester", id,
		board.NewLogEntry{Kind: "note", Text: "A note"}); err != nil {
		t.Fatal(err)
	}
	// A change to another story.
	mark := true
	if _, err := b.UpdateStory("demo", "tester", other.ID, board.StoryPatch{AutoBuild: &mark}); err != nil {
		t.Fatal(err)
	}

	deadline := time.After(300 * time.Millisecond)
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("the stream ended")
			}
			if strings.HasPrefix(l, "event: instruction") {
				t.Fatalf("an unchanged view was sent: %q", l)
			}
		case <-deadline:
			return
		}
	}
}

// A flood of lines far past the hub's buffer drops the watcher, whatever the
// handler is doing, so the stream ends and the page reconnects to catch up
// from the read route, as a workspace's feed drops it.
func TestTheStoryLinesStreamDropsASlowWatcher(t *testing.T) {
	h, b, hub := feedSite(t)
	feedStaff(t, b)
	id := heldStoryIn(t, b, "demo", "Watched")
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/w/demo/stories/"+id+"/lines", "bp_good")

	ls := []board.WorkLine{{AgentID: "a1", Kind: "step", Text: "Read the plan"}}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				for range 10 * live.Buffer {
					hub.PublishLines("demo", id, ls)
				}
			}
		}
	}()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case _, ok := <-lines:
			if !ok {
				close(stop)
				<-done
				return // the stream ended: the slow watcher was dropped
			}
		case <-deadline:
			close(stop)
			<-done
			t.Fatal("the slow watcher was not dropped")
		}
	}
}

func TestStoryLinesNeedSigningIn(t *testing.T) {
	h, _ := withDemo(t)
	w := get(h, "/w/demo/stories/S-1/lines", "")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/sign-in" {
		t.Fatalf("status %d, location %q", w.Code, w.Header().Get("Location"))
	}
}

func TestStoryLinesForAnUnknownWorkspaceOrStoryAreNotFound(t *testing.T) {
	h, _ := withDemo(t)
	if w := get(h, "/w/nowhere/stories/S-1/lines", "bp_good"); w.Code != http.StatusNotFound {
		t.Fatalf("an unknown workspace answered %d", w.Code)
	}
	if w := get(h, "/w/demo/stories/S-9/lines", "bp_good"); w.Code != http.StatusNotFound {
		t.Fatalf("an unknown story answered %d", w.Code)
	}
}
