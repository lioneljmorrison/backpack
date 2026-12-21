package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	falkordb "github.com/FalkorDB/falkordb-go/v2"
	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
	filestore "github.com/lioneljmorrison/backpack/internal/files"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// The company feed's activity page and the feed's notables messages
// (S-142): the list of notable events newest first, the workspace by name,
// the story by id and title, the wording the tracker keeps, and the header
// link that reaches the page from every signed-in page. The board is real;
// the workspaces, stories and times are invented.

// notablesSite serves the pages over a board with workspace "demo", holding
// the hub, the alarms tracker and the notables tracker wired to the board's
// hooks the way the server wires it: story changes re-read the story's
// notable events, and lines rear the silence timer.
func notablesSite(t *testing.T) (http.Handler, *board.Board, *live.Hub, *falkordb.FalkorDB, string) {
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
	}, hub.PublishAlarm, hub.PublishAlarm, alarmSilence, b.CompletedStageTimes)
	notables := live.NewNotables(b.Workspaces, b.NotableEntries, b.ProgramStaff, hub.PublishNotable)
	b.OnChange(func(c board.Change) {
		hub.Publish(c)
		alarms.Changed(c)
		notables.Changed(c)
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
	return New(known, b, nil, hub, alarms, nil, notables, nil), b, hub, db, prefix
}

// toReview moves a story to review, as a program with a pull request does.
func toReview(t *testing.T, b *board.Board, ws, id string) {
	t.Helper()
	if _, err := b.SetStatus(ws, "prog", id, board.StatusChange{To: board.InReview, PRURL: "https://example.invalid/pr/1"}); err != nil {
		t.Fatal(err)
	}
}

// feedListOf is the activity page's list markup, between the list's open
// and close.
func feedListOf(t *testing.T, page string) string {
	t.Helper()
	i := strings.Index(page, `class="feed-list"`)
	if i < 0 {
		t.Fatalf("the page has no feed list; body %s", page)
	}
	j := strings.Index(page[i:], "</ol>")
	if j < 0 {
		t.Fatalf("the feed list never closes; body %s", page)
	}
	return page[i : i+j]
}

// The activity page lists the notable events newest first — the workspace
// by name linking to it, the story by id and title linking to it, the time,
// and the wording — through a real board and tracker. A fresh board shows
// the empty note.
func TestTheActivityPageListsTheNotableEvents(t *testing.T) {
	h, b, _, _, _ := notablesSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	toReview(t, b, "demo", id)
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.Merged, Commit: "abc1234567"}); err != nil {
		t.Fatal(err)
	}
	w := get(h, "/activity", "bp_good")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d; body %s", w.Code, w.Body)
	}
	page := w.Body.String()
	if !strings.Contains(page, `<h1>What just happened</h1>`) {
		t.Fatal("the page has no heading; body " + page)
	}
	list := feedListOf(t, page)
	if n := strings.Count(list, `class="feed-item"`); n != 2 {
		t.Fatalf("the page lists %d events, want 2; list %s", n, list)
	}
	merged := strings.Index(list, "merged")
	review := strings.Index(list, "moved to review")
	if merged < 0 || review < 0 || merged > review {
		t.Fatalf("the page is not newest first (merged at %d, review at %d)", merged, review)
	}
	for _, want := range []string{
		`<time datetime="`,
		`href="/w/demo">Demo</a>`,
		`href="/w/demo/stories/` + id + `">` + id + ` Watched</a>`,
		`class="feed-text">moved to review</span>`,
		`class="feed-text">merged`,
	} {
		if !strings.Contains(list, want) {
			t.Fatalf("the page lacks %q; list %s", want, list)
		}
	}
	if !strings.Contains(page, `class="feed-empty muted" hidden`) {
		t.Fatal("the page with events does not hide the empty note; body " + page)
	}

	// A fresh board shows the empty note.
	h2, _, _, _, _ := notablesSite(t)
	w2 := get(h2, "/activity", "bp_good")
	if w2.Code != http.StatusOK {
		t.Fatalf("status %d; body %s", w2.Code, w2.Body)
	}
	page2 := w2.Body.String()
	if !strings.Contains(page2, `class="feed-list" hidden`) || !strings.Contains(page2, "Nothing notable yet.") {
		t.Fatalf("a fresh activity page shows no empty note; body %s", page2)
	}
	if !strings.Contains(page2, `<h1>What just happened</h1>`) {
		t.Fatal("a fresh activity page has no heading; body " + page2)
	}
	if strings.Contains(page2, `class="feed-empty muted" hidden`) {
		t.Fatal("a fresh activity page hides the empty note; body " + page2)
	}
}

// The floor keeps its desks, chat and alarms: the notable-event feed moved
// off it to the activity page.
func TestTheFloorCarriesNoFeedBand(t *testing.T) {
	h, b, _, _, _ := notablesSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	toReview(t, b, "demo", id)
	page := get(h, "/", "bp_good").Body.String()
	if !strings.Contains(page, `<div class="floor">`) {
		t.Fatal("the floor has no desk grid; body " + page)
	}
	if strings.Contains(page, `feed-list`) || strings.Contains(page, `feed-band`) ||
		strings.Contains(page, "What just happened") || strings.Contains(page, "Nothing notable yet.") {
		t.Fatal("the floor still carries the feed band; it belongs on /activity")
	}
}

// Every signed-in page's header links to the activity page beside Projects,
// the icon named for assistive technology and hidden from it, and the link
// marked as the current page only on the activity page itself.
func TestTheHeaderLinksToTheActivityPage(t *testing.T) {
	h, _, _, _, _ := notablesSite(t)
	floor := get(h, "/", "bp_good").Body.String()
	for _, want := range []string{
		`<nav aria-label="Home">`,
		`<a href="/workspaces">Projects</a>`,
		`<a class="activity-link" href="/activity" aria-label="Activity">`,
		`aria-hidden="true"`,
	} {
		if !strings.Contains(floor, want) {
			t.Fatalf("the floor's header lacks %q; body %s", want, floor)
		}
	}
	if strings.Contains(floor, `aria-label="Activity" aria-current`) {
		t.Fatal("the floor marks the activity link current; only /activity may")
	}
	act := get(h, "/activity", "bp_good").Body.String()
	if !strings.Contains(act, `<a class="activity-link" href="/activity" aria-label="Activity" aria-current="page">`) {
		t.Fatal("the activity page does not mark its header link current; body " + act)
	}
}

// A workspace being joined is left out of the list — a tracker refilled
// from the board reads nothing of it — and the page still answers 200.
func TestTheActivityPageLeavesOutAWorkspaceBeingJoined(t *testing.T) {
	_, b, _, db, prefix := notablesSite(t)
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "other", Name: "Other"}))
	demoID := heldStoryIn(t, b, "demo", "Watched")
	otherID := heldStoryIn(t, b, "other", "Elsewhere")
	toReview(t, b, "demo", demoID)
	toReview(t, b, "other", otherID)
	// The join begins: "other" is being joined into "demo" from now on.
	falkortest.MarkEntry(t, db, prefix+"system", "other", map[string]any{"joining": "demo"})
	// A fresh tracker, as a restart would build: the refill skips the
	// workspace being joined, and the page answers with the rest.
	hub := live.New()
	n := live.NewNotables(b.Workspaces, b.NotableEntries, b.ProgramStaff, hub.PublishNotable)
	n.Fill()
	h := New(known, b, nil, hub, nil, nil, n, nil)
	w := get(h, "/activity", "bp_good")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d; body %s", w.Code, w.Body)
	}
	list := feedListOf(t, w.Body.String())
	if !strings.Contains(list, "moved to review") {
		t.Fatalf("the page lacks the readable workspace's event; list %s", list)
	}
	if strings.Contains(list, "Elsewhere") || strings.Contains(list, `href="/w/other"`) {
		t.Fatalf("the page carries the workspace being joined; list %s", list)
	}
}

// The page renders at most fifty rows: invented reads answering sixty fill
// the tracker, and the page lists the newest fifty.
func TestTheActivityPageRendersAtMostFiftyRows(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}))
	hub := live.New()
	entries := []board.NotableEntry{}
	for i := 60; i >= 1; i-- { // the invented read answers newest first
		entries = append(entries, board.NotableEntry{
			LogEntry: board.LogEntry{ID: fmt.Sprintf("L-%d", i),
				At:   time.Date(2026, 12, 16, 9, i, 0, 0, time.UTC).Format(time.RFC3339),
				Kind: "status", To: "in_review", Actor: "prog"},
			StoryID: "S-1", StoryTitle: "Watched",
		})
	}
	n := live.NewNotables(
		func() ([]board.Workspace, error) { return []board.Workspace{{Slug: "demo", Name: "Demo"}}, nil },
		func(ws, story string, limit int) ([]board.NotableEntry, error) { return entries, nil },
		func() ([]board.ProgramStaff, error) { return nil, nil },
		hub.PublishNotable)
	n.Fill()
	h := New(known, b, nil, hub, nil, nil, n, nil)
	w := get(h, "/activity", "bp_good")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	list := feedListOf(t, w.Body.String())
	if got := strings.Count(list, `class="feed-item"`); got != 50 {
		t.Fatalf("the page lists %d events, want 50", got)
	}
	// The newest (9:60, an hour on) is kept; the oldest (9:10) is not.
	if !strings.Contains(list, `datetime="2026-12-16T10:00:00Z"`) {
		t.Fatal("the cap dropped the newest event")
	}
	if strings.Contains(list, `datetime="2026-12-16T09:10:00Z"`) {
		t.Fatal("the cap kept the oldest event")
	}
}

// The feed opens with the whole list as one notables message, the workspace
// names enriched, after the agents, the conversation and the alarms — the
// openings keep their order.
func TestTheFeedOpeningCarriesTheNotablesList(t *testing.T) {
	h, b, _, _, _ := notablesSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	post := func(lines ...string) {
		t.Helper()
		if err := b.PostWorkLines("demo", "prog", id, []byte(strings.Join(lines, "\n")+"\n")); err != nil {
			t.Fatal(err)
		}
	}
	post(stageLineJSON(1), stageLineJSON(2), stageLineJSON(3)) // the loop alarm stands
	toReview(t, b, "demo", id)                                 // and the story is notable
	time.Sleep(100 * time.Millisecond)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")

	if ev, _ := nextEvent(t, lines); ev != "agents" {
		t.Fatalf("the feed opened with %q, want agents", ev)
	}
	if ev, _ := nextEvent(t, lines); ev != "chat" {
		t.Fatalf("the feed opened with %q after the agents, want chat", ev)
	}
	if ev, _ := nextEvent(t, lines); ev != "alarm" {
		t.Fatalf("the feed opened with %q after the conversation, want alarm", ev)
	}
	ev, data := nextEvent(t, lines)
	if ev != "notables" {
		t.Fatalf("the feed opened with %q after the alarms, want notables", ev)
	}
	var list []feedNotable
	if err := json.Unmarshal([]byte(data), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("the opening carries %d notables, want 1: %s", len(list), data)
	}
	if nt := list[0]; nt.Workspace != "demo" || nt.Story != id || nt.StoryTitle != "Watched" ||
		nt.Text != "moved to review" || nt.At == "" || nt.ID == "" || nt.WorkspaceName != "Demo" {
		t.Fatalf("the opening notable is %+v", nt)
	}
}

// A story moved to review after the page connects carries one notable
// message with its content, and only one.
func TestTheFeedCarriesANotableAsItHappens(t *testing.T) {
	h, b, _, _, _ := notablesSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")
	openAgents(t, lines)

	toReview(t, b, "demo", id)
	var got feedNotable
	found := false
	for !found {
		ev, data := nextEvent(t, lines)
		if ev != "notable" {
			continue // the change event rides the same feed
		}
		if err := json.Unmarshal([]byte(data), &got); err != nil {
			t.Fatal(err)
		}
		found = true
	}
	if got.Workspace != "demo" || got.Story != id || got.StoryTitle != "Watched" ||
		got.Text != "moved to review" || got.At == "" || got.ID == "" || got.WorkspaceName != "Demo" {
		t.Fatalf("the notable is %+v", got)
	}
	// One event per move: nothing more arrives.
	quiet := time.After(300 * time.Millisecond)
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("the stream ended")
			}
			if strings.Contains(l, "notable") {
				t.Fatalf("the move carried more than one notable: %q", l)
			}
		case <-quiet:
			return
		}
	}
}

// An event from a workspace the connection does not know — one created
// after the page connected — goes out without a name and falls back to the
// slug.
func TestTheFeedCarriesAnUnknownWorkspacesNotableBySlug(t *testing.T) {
	h, b, _, _, _ := notablesSite(t)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")
	openAgents(t, lines)

	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "late", Name: "Late"}))
	id := heldStoryIn(t, b, "late", "Elsewhere")
	toReview(t, b, "late", id)
	var data string
	deadline := time.After(2 * time.Second)
	for data == "" {
		select {
		case <-deadline:
			t.Fatal("the late workspace's move carried no notable")
		default:
		}
		ev, d := nextEvent(t, lines)
		if ev == "notable" {
			data = d
		}
	}
	if strings.Contains(data, "workspace_name") {
		t.Fatalf("the notable names a workspace the connection does not know: %s", data)
	}
	var nt feedNotable
	if err := json.Unmarshal([]byte(data), &nt); err != nil {
		t.Fatal(err)
	}
	if nt.Workspace != "late" || nt.Story != id || nt.Text != "moved to review" {
		t.Fatalf("the notable is %+v", nt)
	}
}
