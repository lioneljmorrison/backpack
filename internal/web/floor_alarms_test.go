package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
	filestore "github.com/lioneljmorrison/backpack/internal/files"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// alarmSilence is the alarm site's two minutes: the real rule is proved on
// the fake clock in internal/live; here the timer is short, so a test can
// ask the page after the silence has passed.
const alarmSilence = 100 * time.Millisecond

// alarmSite serves the pages over a board with workspace "demo", a files
// directory and "prog" a roster of two agents, with the alarms tracker wired
// to the board's hooks the way the server wires it: lines rear the silence
// timer, story changes clear what has moved on. The silence timer is the
// duration given: the loop tests give it an hour, so only the loop alarm can
// rise under them.
func alarmSite(t *testing.T, after time.Duration) (http.Handler, *board.Board) {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	hub := live.New()
	alarms := live.NewAlarms(func(ws, id string) bool {
		s, err := b.Story(ws, id)
		return err == nil && s.ID != "" && s.Status == board.InProgress
	}, func(ws, id string) bool {
		s, err := b.Story(ws, id)
		return err == nil && s.ID != "" && (s.Status == board.InProgress || s.Status == board.InReview)
	}, hub.PublishAlarm, hub.PublishAlarm, after, b.CompletedStageTimes)
	b.OnChange(func(c board.Change) {
		hub.Publish(c)
		alarms.Changed(c)
	})
	b.OnAgents(hub.PublishAgent)
	b.OnWorkLines(func(ws, id string, lines []board.WorkLine) {
		hub.PublishLines(ws, id, lines)
		alarms.Lines(ws, id, lines)
	})
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}))
	s, err := filestore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b.SetFiles(s)
	if err := b.SetStaff("prog", []board.Agent{
		{ID: "a1", Name: "Alice", Role: "agent", Model: "m1", Colour: "#123456"},
		{ID: "a2", Name: "Bob", Role: "reviewer"},
	}); err != nil {
		t.Fatal(err)
	}
	return New(known, b, nil, hub, alarms, nil), b
}

// raiseAlarm gives "prog" a story in demo that a1 works, posts its line and
// waits for its silence to pass: the alarm is up when the wait is over. It
// answers the story's id.
func raiseAlarm(t *testing.T, b *board.Board) string {
	t.Helper()
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * alarmSilence)
	return id
}

// A desk whose agent has gone silent on a story in progress carries the
// alarm in red, and the header counts it.
func TestTheFloorDeskShowsTheSilentAlarm(t *testing.T) {
	h, b := alarmSite(t, alarmSilence)
	raiseAlarm(t, b)
	page := get(h, "/", "bp_good").Body.String()
	desk := deskOf(t, page, "a1")
	if !strings.Contains(desk, `class="desk-alarm"`) || !strings.Contains(desk, "no line for 2 minutes") {
		t.Fatalf("the silent desk shows no alarm; desk %s", desk)
	}
	if !strings.Contains(page, `<strong class="n-alarm">1</strong>`) {
		t.Fatalf("the header does not count the alarm; body %s", page)
	}
	// The agent that has sent no line has no alarm.
	if strings.Contains(deskOf(t, page, "a2"), `class="desk-alarm"`) {
		t.Fatal("an agent that has sent no line alarms")
	}
}

// The alarm clears itself: a line arrives, or the story leaves in progress —
// to review, or back to the backlog by a take back.
func TestTheAlarmClearsOnALineAndOnTheStoryMoving(t *testing.T) {
	for _, tc := range []struct {
		name string
		then func(t *testing.T, b *board.Board, id string)
	}{
		{"a line arrives", func(t *testing.T, b *board.Board, id string) {
			if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
				t.Fatal(err)
			}
		}},
		{"the story goes to review", func(t *testing.T, b *board.Board, id string) {
			if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.InReview, PRURL: "https://example.invalid/pr/1"}); err != nil {
				t.Fatal(err)
			}
		}},
		{"the story is taken back", func(t *testing.T, b *board.Board, id string) {
			if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.Backlog}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, b := alarmSite(t, alarmSilence)
			id := raiseAlarm(t, b)
			if !strings.Contains(get(h, "/", "bp_good").Body.String(), `class="desk-alarm"`) {
				t.Fatal("the alarm was not raised")
			}
			tc.then(t, b, id)
			page := get(h, "/", "bp_good").Body.String()
			if strings.Contains(page, `class="desk-alarm"`) || !strings.Contains(page, `<strong class="n-alarm">0</strong>`) {
				t.Fatalf("the alarm did not clear; body %s", page)
			}
		})
	}
}

// The company feed carries the alarm as it is raised and as it clears, and
// the opening message carries the alarms raised now.
func TestTheCompanyFeedCarriesTheAlarm(t *testing.T) {
	h, b := alarmSite(t, alarmSilence)
	id := heldStoryIn(t, b, "demo", "Watched")
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")
	openAgents(t, lines)

	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * alarmSilence)
	// The batch's agent update rides the feed first; the alarm follows.
	for {
		ev, data := nextEvent(t, lines)
		if ev == "alarm" {
			var al live.Alarm
			if err := json.Unmarshal([]byte(data), &al); err != nil {
				t.Fatal(err)
			}
			if al.Kind != live.AlarmKindSilent || al.Actor != "prog" || al.AgentID != "a1" ||
				al.Workspace != "demo" || al.Story != id || al.Since == "" || al.Text != "no line for 2 minutes" || al.Cleared {
				t.Fatalf("the raised alarm is %+v", al)
			}
			break
		}
	}
	// A line clears it: the feed says so, with the alarm it clears.
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	for {
		ev, data := nextEvent(t, lines)
		if ev == "alarm" {
			var al live.Alarm
			if err := json.Unmarshal([]byte(data), &al); err != nil {
				t.Fatal(err)
			}
			if !al.Cleared || al.AgentID != "a1" {
				t.Fatalf("the cleared alarm is %+v", al)
			}
			break
		}
	}
}

// stageLineJSON is one of a1's stage lines on build, at the given try.
func stageLineJSON(try int) string {
	return fmt.Sprintf(`{"agent_id":"a1","kind":"stage","text":"On build, try %d","stage":"build","try":%d}`, try, try)
}

// A looping agent's third try at one stage raises the loop alarm: its desk
// carries it in red and the header counts it, in the same shape as the
// silence alarm. Two tries raise nothing.
func TestTheFloorDeskShowsTheLoopAlarm(t *testing.T) {
	h, b := alarmSite(t, time.Hour) // only the loop alarm can rise here
	id := heldStoryIn(t, b, "demo", "Looping")
	post := func(lines ...string) {
		t.Helper()
		if err := b.PostWorkLines("demo", "prog", id, []byte(strings.Join(lines, "\n")+"\n")); err != nil {
			t.Fatal(err)
		}
	}
	post(stageLineJSON(1), stageLineJSON(2))
	if strings.Contains(get(h, "/", "bp_good").Body.String(), `class="desk-alarm"`) {
		t.Fatal("two tries at one stage raised an alarm")
	}
	post(stageLineJSON(3))
	page := get(h, "/", "bp_good").Body.String()
	desk := deskOf(t, page, "a1")
	if !strings.Contains(desk, `class="desk-alarm"`) || !strings.Contains(desk, "try 3 at build") {
		t.Fatalf("the looping desk shows no alarm; desk %s", desk)
	}
	if !strings.Contains(page, `<strong class="n-alarm">1</strong>`) {
		t.Fatalf("the header does not count the alarm; body %s", page)
	}
}

// A page that connects while an alarm stands is told of it in the opening:
// the alarms raised now, after the agents' states.
func TestTheFeedOpeningCarriesTheRaisedAlarms(t *testing.T) {
	h, b := alarmSite(t, alarmSilence)
	id := raiseAlarm(t, b)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	lines := watch(t, srv, "/events", "bp_good")
	openAgents(t, lines)

	ev, data := nextEvent(t, lines)
	if ev != "alarm" {
		t.Fatalf("the feed opened with %q after the agents, want alarm", ev)
	}
	var al live.Alarm
	if err := json.Unmarshal([]byte(data), &al); err != nil {
		t.Fatal(err)
	}
	if al.Kind != live.AlarmKindSilent || al.AgentID != "a1" || al.Story != id || al.Cleared {
		t.Fatalf("the opening alarm is %+v", al)
	}
}
