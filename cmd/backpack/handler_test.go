package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
	filestore "github.com/lioneljmorrison/backpack/internal/files"
	"github.com/lioneljmorrison/backpack/internal/live"
	"github.com/lioneljmorrison/backpack/internal/telegram"
)

// The server's handler gives the pages the alarms tracker: a floor reloaded
// after an agent has gone silent shows the alarm, and the header counts it.
// The two-minute rule itself is proved on the fake clock in internal/live;
// here the tracker's timer is short, so the test can ask the page after the
// silence has passed.
func TestTheServersHandlerGivesThePagesTheAlarms(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	hub := live.New()
	alarms := live.NewAlarms(func(ws, id string) bool {
		st, err := b.Story(ws, id)
		return err == nil && st.ID != "" && st.Status == board.InProgress
	}, func(ws, id string) bool {
		st, err := b.Story(ws, id)
		return err == nil && st.ID != "" && (st.Status == board.InProgress || st.Status == board.InReview)
	}, hub.PublishAlarm, hub.PublishAlarm, 100*time.Millisecond, b.CompletedStageTimes)
	b.OnChange(func(c board.Change) {
		hub.Publish(c)
		alarms.Changed(c)
	})
	b.OnAgents(hub.PublishAgent)
	b.OnWorkLines(func(ws, id string, lines []board.WorkLine) {
		hub.PublishLines(ws, id, lines)
		alarms.Lines(ws, id, lines)
	})
	if _, err := b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	fs, err := filestore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b.SetFiles(fs)
	if err := b.SetStaff("prog", []board.Agent{
		{ID: "a1", Name: "Alice", Role: "agent"},
	}); err != nil {
		t.Fatal(err)
	}
	s, err := b.AddStory("demo", "tester", board.NewStory{Title: "Watched"})
	if err != nil {
		t.Fatal(err)
	}
	mark := true
	if _, err := b.UpdateStory("demo", "tester", s.ID, board.StoryPatch{AutoBuild: &mark}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog", s.ID, board.StatusChange{To: board.InProgress, Take: true}); err != nil {
		t.Fatal(err)
	}
	// a1's line rears the silence timer; nothing else comes, so the alarm
	// is up once the short silence has passed.
	if err := b.PostWorkLines("demo", "prog", s.ID, []byte(`{"agent_id":"a1","kind":"step","text":"Read the plan"}`+"\n")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * 100 * time.Millisecond)

	h := newAPIHandler(config{}, nil, knownActor, b, nil, hub, nil, (*telegram.Service)(nil), alarms, nil)
	r := httptest.NewRequest("GET", "/", nil)
	// The pages' sign-in cookie, holding the token the lookup accepts.
	r.AddCookie(&http.Cookie{Name: "backpack_token", Value: "bp_good"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	page := w.Body.String()
	if !strings.Contains(page, `class="desk-alarm"`) || !strings.Contains(page, "no line for 2 minutes") {
		t.Fatalf("the reloaded floor shows no alarm; body %s", page)
	}
	if !strings.Contains(page, `<strong class="n-alarm">1</strong>`) {
		t.Fatalf("the header does not count the alarm; body %s", page)
	}
}

// knownActor is the pages' lookup for the test: every token is live for
// "tester".
func knownActor(string) (string, bool, error) { return "tester", true, nil }
