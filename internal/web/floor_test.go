package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
	filestore "github.com/lioneljmorrison/backpack/internal/files"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// floorSite serves the pages over a board with workspace "demo", a files
// directory and "prog" a roster of two agents, like the feed's.
func floorSite(t *testing.T) (http.Handler, *board.Board) {
	t.Helper()
	h, b, _, _ := floorSiteWithDB(t)
	return h, b
}

// floorSiteWithDB is floorSite with the store behind it, so a test can mark
// a registry entry the way a join would.
func floorSiteWithDB(t *testing.T) (http.Handler, *board.Board, *falkordb.FalkorDB, string) {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	hub := live.New()
	b.OnChange(hub.Publish)
	b.OnAgents(hub.PublishAgent)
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
	return New(known, b, nil, hub), b, db, prefix
}

// getAt fetches path as if the clock read then.
func getAt(h http.Handler, path string, at time.Time) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r = r.WithContext(context.WithValue(r.Context(), deskNowKey, at))
	r.AddCookie(&http.Cookie{Name: cookieName, Value: "bp_good"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// heartbeatAt is the time of a1's kept line, as the board recorded it.
func heartbeatAt(t *testing.T, b *board.Board) time.Time {
	t.Helper()
	states, err := b.AgentStates()
	if err != nil {
		t.Fatal(err)
	}
	if len(states) == 0 || states[0].At == "" {
		t.Fatal("no heartbeat to read a time from")
	}
	at, err := time.Parse(time.RFC3339, states[0].At)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// deskOf is the HTML of one agent's desk on the floor.
func deskOf(t *testing.T, page, agent string) string {
	t.Helper()
	marker := `data-agent="` + agent + `"`
	i := strings.Index(page, marker)
	if i < 0 {
		t.Fatalf("the page has no desk for %s; body %s", agent, page)
	}
	start := strings.LastIndex(page[:i], "<article")
	end := strings.Index(page[i:], "</article>")
	if start < 0 || end < 0 {
		t.Fatalf("the desk for %s is not whole; body %s", agent, page)
	}
	return page[start : i+end]
}

// The home page is the floor: a desk for every agent of every roster, with
// its staff details — the model on its own mono line — and a link away to
// the workspace list.
func TestTheFloorShowsADeskForEveryAgent(t *testing.T) {
	h, _ := floorSite(t)
	w := get(h, "/", "bp_good")
	page := w.Body.String()
	for _, want := range []string{
		`class="desk"`, "Alice", "agent", `<span class="model">m1</span>`, "Bob", "reviewer",
		`href="/workspaces"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("the floor lacks %q; body %s", want, page)
		}
	}
	if !strings.Contains(page, "AL") || !strings.Contains(page, "BO") {
		t.Fatalf("the desks lack their initials; body %s", page)
	}
}

// An agent whose line is older than two minutes shows the amber dot; a fresh
// line shows the green one.
func TestASilentAgentShowsAmberAndAFreshOneGreen(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	// The clock is the board's own time for the line, so the desk is asked
	// just after it, and three minutes after it.
	kept := heartbeatAt(t, b)
	fresh := getAt(h, "/", kept)
	if !strings.Contains(fresh.Body.String(), `class="dot live"`) {
		t.Fatalf("a fresh line shows no green dot; body %s", fresh.Body)
	}
	silent := getAt(h, "/", kept.Add(3*time.Minute))
	if !strings.Contains(silent.Body.String(), `class="dot silent"`) {
		t.Fatalf("a line three minutes old shows no amber dot; body %s", silent.Body)
	}
}

// An agent that holds no story rests: the grey dot and the word. A
// heartbeat's story is never empty once a line is kept, so this is the
// agent whose story has finished: its last line is about a merged story.
func TestAnAgentWithNoStoryRests(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []board.StatusChange{
		{To: board.InReview, PRURL: "https://example.invalid/pr/1"},
		{To: board.Merged, Commit: "abc123"},
	} {
		if _, err := b.SetStatus("demo", "prog", id, c); err != nil {
			t.Fatal(err)
		}
	}
	page := get(h, "/", "bp_good").Body.String()
	desk := deskOf(t, page, "a1")
	if !strings.Contains(desk, `class="dot resting"`) {
		t.Fatalf("an agent with no story shows no grey dot; desk %s", desk)
	}
	if !strings.Contains(desk, "Resting") {
		t.Fatalf("the resting desk says nothing; desk %s", desk)
	}
}

// An agent not heard from since a restart shows "not heard from yet".
func TestAnAgentNeverHeardFromSaysSo(t *testing.T) {
	h, _ := floorSite(t)
	page := get(h, "/", "bp_good").Body.String()
	if !strings.Contains(deskOf(t, page, "a1"), "Not heard from yet") {
		t.Fatalf("an agent with no heartbeat says nothing; body %s", page)
	}
}

// A desk shows its story and workspace, and last heard from the time it was
// asked.
func TestADeskShowsItsStoryWorkspaceAndLastHeard(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	// The desk is asked 25 seconds after the line was kept.
	page := getAt(h, "/", heartbeatAt(t, b).Add(25*time.Second)).Body.String()
	for _, want := range []string{"Watched", "Demo", "last heard 25s ago"} {
		if !strings.Contains(page, want) {
			t.Fatalf("the desk lacks %q; body %s", want, page)
		}
	}
}

// The stage bar is seven segments with the stage text under it: the stage
// the agent stands on is the one lit, and the stage text carries the try.
func TestADeskShowsItsStageBarAndTheTry(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	body := `{"agent_id":"a1","kind":"stage","stage":"build","try":2,"text":"On the build stage"}` + "\n" +
		`{"agent_id":"a1","kind":"step","text":"Building it"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	page := get(h, "/", "bp_good").Body.String()
	desk := deskOf(t, page, "a1")
	if n := strings.Count(desk, `<span class="st"`) + strings.Count(desk, `<span class="st `); n != 7 {
		t.Fatalf("the desk shows %d stage segments, want 7; desk %s", n, desk)
	}
	for _, want := range []string{`class="st now"`, ">Build · try 2<"} {
		if !strings.Contains(desk, want) {
			t.Fatalf("the desk lacks %q; desk %s", want, desk)
		}
	}
}

// A merged story shows the merged segment reached.
func TestAMergedStoryShowsTheMergedStep(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []board.StatusChange{
		{To: board.InReview, PRURL: "https://example.invalid/pr/1"},
		{To: board.Merged, Commit: "abc123"},
	} {
		if _, err := b.SetStatus("demo", "prog", id, c); err != nil {
			t.Fatal(err)
		}
	}
	page := get(h, "/", "bp_good").Body.String()
	if !strings.Contains(deskOf(t, page, "a1"), `class="st merged"`) {
		t.Fatalf("a merged story shows no merged segment; body %s", page)
	}
}

// A desk carries its state as a chip beside the name, worked out from the
// dot: working while its lines arrive, silent when it has gone quiet, and
// resting — the grey dot — when it holds no story or has not been heard
// from yet.
func TestADeskCarriesAStatusChip(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	kept := heartbeatAt(t, b)
	for _, c := range []struct {
		at   time.Time
		cls  string
		word string
	}{
		{kept, `class="chip live"`, "Working"},
		{kept.Add(3 * time.Minute), `class="chip silent"`, "Silent"},
	} {
		desk := deskOf(t, getAt(h, "/", c.at).Body.String(), "a1")
		if !strings.Contains(desk, c.cls) || !strings.Contains(desk, ">"+c.word+"<") {
			t.Fatalf("the desk at %s shows no %s chip; desk %s", c.at, c.word, desk)
		}
	}
	// The agent never heard from rests too: its grey chip says so.
	resting := deskOf(t, get(h, "/", "bp_good").Body.String(), "a2")
	if !strings.Contains(resting, `class="chip never"`) || !strings.Contains(resting, ">Resting<") {
		t.Fatalf("an agent not heard from shows no resting chip; desk %s", resting)
	}
}

// The floor carries the legend the look does: what the dots mean, for the
// states the board has.
func TestTheFloorCarriesItsLegend(t *testing.T) {
	h, _ := floorSite(t)
	body := get(h, "/", "bp_good").Body.String()
	if !strings.Contains(body, `class="legend"`) {
		t.Fatalf("the floor has no legend; body %s", body)
	}
	if !strings.Contains(body, "Heartbeat:") {
		t.Fatalf("the legend says nothing about the heartbeat; body %s", body)
	}
}

// A working desk's latest line carries a typing caret; a desk that has gone
// silent does not.
func TestACaretShowsOnALiveLineOnly(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	kept := heartbeatAt(t, b)
	live := deskOf(t, getAt(h, "/", kept).Body.String(), "a1")
	if !strings.Contains(live, `class="caret"`) {
		t.Fatalf("a working desk shows no typing caret; desk %s", live)
	}
	silent := deskOf(t, getAt(h, "/", kept.Add(3*time.Minute)).Body.String(), "a1")
	if strings.Contains(silent, `class="caret"`) {
		t.Fatalf("a silent desk keeps its caret; desk %s", silent)
	}
}

// HTML in a line is escaped on the desk, never served as markup.
func TestHTMLInALineIsEscaped(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	body := `{"agent_id":"a1","kind":"step","text":"<script>alert(1)</script>"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	page := get(h, "/", "bp_good").Body.String()
	if strings.Contains(page, "<script>") {
		t.Fatalf("the line's markup was served raw; body %s", page)
	}
	if !strings.Contains(page, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatalf("the line is not escaped; body %s", page)
	}
}

// The floor page loads its script, versioned like the other static files, so
// the desks can update live.
func TestTheFloorPageLoadsItsScript(t *testing.T) {
	h, _ := floorSite(t)
	body := get(h, "/", "bp_good").Body.String()
	if !regexp.MustCompile(`/static/floor\.js\?v=[0-9a-f]{12}`).MatchString(body) {
		t.Fatalf("the floor page does not load a versioned floor.js; body %s", body)
	}
}

// The floor's header counts the company: the agents at work, the stories in
// flight across the workspaces the page can read, and what waits for the
// owner — open questions and phases with proposed stories — beside the pulse
// the agent updates feed.
func TestTheFloorHeaderCountsTheCompany(t *testing.T) {
	h, b := floorSite(t)
	watched := heldStoryIn(t, b, "demo", "Watched")
	inReview := heldStoryIn(t, b, "demo", "Second")
	if _, err := b.SetStatus("demo", "prog", inReview, board.StatusChange{To: board.InReview, PRURL: "https://example.invalid/pr/2"}); err != nil {
		t.Fatal(err)
	}
	phase := must[board.Phase](t)(b.AddPhase("demo", "tester", "First phase", "A phase invented for the test"))
	must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{
		Title: "Proposed", Reasoning: "Invented for the test", Proposed: true, Phase: phase.Number,
	}))
	asked := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Asked"}))
	if _, err := b.AskQuestion("demo", "tester", asked.ID, board.NewQuestion{Text: "Which way?", Options: []string{"One", "Two"}}); err != nil {
		t.Fatal(err)
	}
	// An agent at work: a fresh line on a story it holds.
	if err := b.PostWorkLines("demo", "prog", watched, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	page := get(h, "/", "bp_good").Body.String()
	for _, want := range []string{
		`class="pulse"`,
		"at work", "stories in flight", "waiting for you",
		`<strong class="n-at">1</strong>`,
		`<strong class="n-flight">2</strong>`,
		`<strong class="n-wait">2</strong>`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("the floor header lacks %q; body %s", want, page)
		}
	}
}

// A workspace being joined into another stays listed but refuses reads: its
// stories are left out of every count, and the page never fails because of it.
func TestTheFloorHeaderLeavesOutAWorkspaceBeingJoined(t *testing.T) {
	h, b, db, prefix := floorSiteWithDB(t)
	if _, err := b.CreateWorkspace("tester", board.Workspace{Slug: "demo-api", Name: "Demo API"}); err != nil {
		t.Fatal(err)
	}
	heldStoryIn(t, b, "demo-api", "Over there")
	theirPhase := must[board.Phase](t)(b.AddPhase("demo-api", "tester", "Their phase", "Invented for the test"))
	must[board.Story](t)(b.AddStory("demo-api", "tester", board.NewStory{
		Title: "Their proposal", Reasoning: "Invented for the test", Proposed: true, Phase: theirPhase.Number,
	}))
	// demo keeps one story in flight and one agent at work.
	here := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", here, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	falkortest.MarkEntry(t, db, prefix+"system", "demo-api", map[string]any{"joining": "demo-web"})
	w := get(h, "/", "bp_good")
	if w.Code != http.StatusOK {
		t.Fatalf("the page failed because of the joining workspace: %d %s", w.Code, w.Body)
	}
	page := w.Body.String()
	for _, want := range []string{
		`<strong class="n-at">1</strong>`,
		`<strong class="n-flight">1</strong>`,
		`<strong class="n-wait">0</strong>`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("the floor header counts the joining workspace; lacks %q; body %s", want, page)
		}
	}
}

// An empty floor still carries its desk container, so the script can add a
// desk to a floor that starts with no agents.
func TestAnEmptyFloorStillHasItsDeskContainer(t *testing.T) {
	h, b := newSite(t)
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}))
	body := get(h, "/", "bp_good").Body.String()
	if !strings.Contains(body, `<div class="floor"`) {
		t.Fatalf("an empty floor has no desk container; body %s", body)
	}
	if !strings.Contains(body, "No agents yet") {
		t.Fatalf("an empty floor says nothing; body %s", body)
	}
}
