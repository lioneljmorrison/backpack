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
	h, b, _, _, _ := floorSiteWithDB(t)
	return h, b
}

// floorSiteWithDB is floorSite with the store behind it and the files
// directory it was given, so a test can mark a registry entry the way a join
// would and open a second board over the same place, as a restart would.
func floorSiteWithDB(t *testing.T) (http.Handler, *board.Board, *falkordb.FalkorDB, string, string) {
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
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}))
	dir := t.TempDir()
	s, err := filestore.New(dir)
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
	return New(known, b, nil, hub, nil, nil, nil, nil), b, db, prefix, dir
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

// A desk whose story waits on an open question says so, in amber, whatever
// the clock says: waiting for the answer is not silence, and it does not
// depend on how long ago the last line was kept.
func TestADeskWaitsForYourAnswer(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AskQuestion("demo", "prog", id, board.NewQuestion{Text: "Which way?", Options: []string{"Left", "Right"}}); err != nil {
		t.Fatal(err)
	}
	kept := heartbeatAt(t, b)
	for _, at := range []time.Time{kept, kept.Add(time.Hour)} {
		desk := deskOf(t, getAt(h, "/", at).Body.String(), "a1")
		if !strings.Contains(desk, `class="dot silent"`) || !strings.Contains(desk, ">Waiting for your answer<") {
			t.Fatalf("the desk at %s does not say it is waiting; desk %s", at, desk)
		}
	}
}

// A desk whose story is on hold for another reason is paused: the grey dot,
// however long ago the last line was kept.
func TestADeskPausedSaysSo(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.OnHold, Reason: "waiting on infra"}); err != nil {
		t.Fatal(err)
	}
	kept := heartbeatAt(t, b)
	desk := deskOf(t, getAt(h, "/", kept.Add(10*time.Minute)).Body.String(), "a1")
	if !strings.Contains(desk, `class="dot resting"`) || !strings.Contains(desk, ">Paused<") {
		t.Fatalf("the paused desk shows no paused chip; desk %s", desk)
	}
}

// A heartbeat whose story is gone — the story's facts are simply not there —
// falls back to the heartbeat's age, exactly as before, and never errors.
func TestADeskFallsBackToTheHeartbeatsAge(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	st := board.AgentState{Story: "S-9", At: now.Add(-30 * time.Second).Format(time.RFC3339)}
	if dot, heard := dotState(st, false, now); dot != "live" || heard != "last heard 30s ago" {
		t.Fatalf("a fresh line falls back wrong: %s %q", dot, heard)
	}
	st.At = now.Add(-3 * time.Minute).Format(time.RFC3339)
	if dot, _ := dotState(st, false, now); dot != "silent" {
		t.Fatalf("a stale line falls back wrong: %s", dot)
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
	h, b, db, prefix, _ := floorSiteWithDB(t)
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

// The floor page's desks block is exactly what the feed's opening carries
// for the same board: one shape for both paths, so a desk rebuilt from a
// re-read page matches one rebuilt from an agent event. The block is built
// from the desks the handler already read — the serializer takes them as
// they stand and has no board to read from, so no extra read can hide in
// it. The fixture carries no stage line: the stage bar's elapsed time is
// the one thing the two clocks (the page's own and the feed's now) could
// disagree on, and without it the parity is exact bytes.
func TestTheFloorPagesDesksBlockIsExactlyTheFeedAgentStates(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	// A1 holds the story with a step and a result line — the last line's
	// kind gives the check mark, and the steps derive from the lines. A2
	// holds nothing.
	body := workLine + "\n" + `{"agent_id":"a1","kind":"result","text":"All green"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	// The feed's opening, over the same board.
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	lines := watch(t, srv, "/events", "bp_good")
	ev, feed := nextEvent(t, lines)
	if ev != "agents" {
		t.Fatalf("the feed opened with %q, want agents", ev)
	}
	// The page, asked over the same board.
	page := get(h, "/", "bp_good").Body.String()
	m := regexp.MustCompile(`<script type="application/json" id="desks-data">([\s\S]*?)</script>`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("the page carries no desks block; body %s", page)
	}
	if m[1] != feed {
		t.Fatalf("the page's desks are not the feed's opening:\npage %s\nfeed %s", m[1], feed)
	}
}

// shoulderOf is the HTML of one agent's shoulder panel on the floor.
func shoulderOf(t *testing.T, page, agent string) string {
	t.Helper()
	marker := `<section class="shoulder" data-agent="` + agent + `"`
	i := strings.Index(page, marker)
	if i < 0 {
		t.Fatalf("the floor has no shoulder panel for %s; body %s", agent, page)
	}
	end := strings.Index(page[i:], "</section>")
	if end < 0 {
		t.Fatalf("the shoulder panel for %s is not whole; body %s", agent, page)
	}
	return page[i : i+end]
}

// The panel over a desk's shoulder shows the agent's kept lines oldest at
// the top and newest at the bottom, each kind styled apart, with the time
// beside the line.
func TestTheShoulderPanelShowsTheStoredStream(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	body := strings.Join([]string{
		`{"agent_id":"a1","kind":"step","text":"Read the plan"}`,
		`{"agent_id":"a1","kind":"command","text":"make gates"}`,
		`{"agent_id":"a1","kind":"reasoning","text":"Considering the order"}`,
		`{"agent_id":"a1","kind":"result","text":"All green"}`,
		`{"agent_id":"a1","kind":"failure","text":"One test failed"}`,
	}, "\n") + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	sec := shoulderOf(t, get(h, "/", "bp_good").Body.String(), "a1")
	for _, want := range []string{
		"Read the plan", "make gates", "Considering the order", "All green", "One test failed",
		`wl-step`, `wl-command`, `wl-reasoning`, `wl-result`, `wl-failure`,
	} {
		if !strings.Contains(sec, want) {
			t.Fatalf("the panel lacks %q; panel %s", want, sec)
		}
	}
	first := strings.Index(sec, "Read the plan")
	last := strings.Index(sec, "One test failed")
	if first < 0 || last <= first {
		t.Fatalf("the panel does not keep the lines oldest at the top; panel %s", sec)
	}
	if !regexp.MustCompile(`wl-at">\d{4}-\d{2}-\d{2} \d{2}:\d{2}<`).MatchString(sec) {
		t.Fatalf("the lines carry no time; panel %s", sec)
	}
}

// The panel names the agent — its name, role, model and state — with the
// story and workspace it works and its stage steps with the try.
func TestTheShoulderPanelNamesTheAgentStoryAndStage(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	body := `{"agent_id":"a1","kind":"stage","stage":"build","try":2,"text":"On the build stage"}` + "\n" +
		`{"agent_id":"a1","kind":"step","text":"Building it"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	sec := shoulderOf(t, get(h, "/", "bp_good").Body.String(), "a1")
	for _, want := range []string{
		"Alice", "agent", `<span class="model">m1</span>`, `class="chip `,
		"Demo", "S-1 Watched", `class="st now"`, ">Build · try 2<",
	} {
		if !strings.Contains(sec, want) {
			t.Fatalf("the panel lacks %q; panel %s", want, sec)
		}
	}
}

// Markup in a line is shown as text in the panel, never served as markup.
func TestTheShoulderPanelShowsMarkupInALineAsText(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	body := `{"agent_id":"a1","kind":"output","text":"<script>alert(1)</script>"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	sec := shoulderOf(t, get(h, "/", "bp_good").Body.String(), "a1")
	if strings.Contains(sec, "<script>") {
		t.Fatalf("the line's markup was served raw; panel %s", sec)
	}
	if !strings.Contains(sec, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatalf("the line is not escaped; panel %s", sec)
	}
}

// A story with no kept lines says so in its panel. The reachable state is a
// closed story: the board removes its lines when it closes, while the
// agent's heartbeat still holds it.
func TestTheShoulderPanelOfAStoryWithNoLinesSaysSo(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.Closed, Reason: "Invented for the test"}); err != nil {
		t.Fatal(err)
	}
	sec := shoulderOf(t, get(h, "/", "bp_good").Body.String(), "a1")
	if !strings.Contains(sec, "No lines yet") {
		t.Fatalf("a story with no lines says nothing; panel %s", sec)
	}
}

// A completed story's panel says it is done, and carries no lines: the
// board answers a completed story's read empty.
func TestTheShoulderPanelOfAMergedStorySaysDone(t *testing.T) {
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
	sec := shoulderOf(t, get(h, "/", "bp_good").Body.String(), "a1")
	if !strings.Contains(sec, "This story is done") {
		t.Fatalf("a completed story does not say it is done; panel %s", sec)
	}
	if strings.Contains(sec, `<p class="wl"`) {
		t.Fatalf("a completed story's panel carries lines; panel %s", sec)
	}
}

// A story the agent has taken carries Take back in its panel — the story
// page's own form to the backlog. A desk holding no story opens its panel
// too (S-166): it says so and offers no story controls.
func TestTheShoulderPanelCarriesTakeBackForATakenStory(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	// A kept line is what puts the story in the agent's heartbeat.
	if err := b.PostWorkLines("demo", "prog", id, []byte(workLine+"\n")); err != nil {
		t.Fatal(err)
	}
	page := get(h, "/", "bp_good").Body.String()
	sec := shoulderOf(t, page, "a1")
	for _, want := range []string{
		`action="/w/demo/stories/` + id + `/status"`,
		`name="to" value="backlog"`,
		">Take back<",
	} {
		if !strings.Contains(sec, want) {
			t.Fatalf("the panel of a taken story lacks %q; panel %s", want, sec)
		}
	}
	rest := shoulderOf(t, page, "a2")
	if !strings.Contains(rest, "Not working a story.") {
		t.Fatalf("a desk holding no story does not say so; panel %s", rest)
	}
	if strings.Contains(rest, "Take back") {
		t.Fatalf("a desk holding no story offers Take back; panel %s", rest)
	}
}

// A resting desk — an agent holding no story, as after a restart while the
// story is still open — opens its panel too: "Not working a story.", and,
// when the agent kept lines on open stories before letting go, those recent
// lines as a snapshot at load time.
func TestARestingDeskOpensWithItsRecentLines(t *testing.T) {
	_, b, db, prefix, dir := floorSiteWithDB(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	body := `{"agent_id":"a1","kind":"step","text":"Read the plan"}` + "\n" +
		`{"agent_id":"a1","kind":"result","text":"All green"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	// A restart: a second board over the same graph and files dir. The
	// heartbeats live in memory only, so the agent now holds no story.
	b2, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := filestore.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	b2.SetFiles(s2)
	h2 := New(known, b2, nil, live.New(), nil, nil, nil, nil)
	page := get(h2, "/", "bp_good").Body.String()

	sec := shoulderOf(t, page, "a1")
	if !strings.Contains(sec, "Not working a story.") {
		t.Fatalf("a resting desk does not say so; panel %s", sec)
	}
	if !strings.Contains(sec, "Last lines from its open stories:") {
		t.Fatalf("a resting desk with recent lines does not name them; panel %s", sec)
	}
	first := strings.Index(sec, "Read the plan")
	last := strings.Index(sec, "All green")
	if first < 0 || last <= first {
		t.Fatalf("the recent lines are not kept oldest at the top; panel %s", sec)
	}
	if strings.Contains(sec, "Take back") || strings.Contains(sec, "shoulder-story") {
		t.Fatalf("a resting desk still carries story controls; panel %s", sec)
	}
	// A resting desk does not know its workspace: the heartbeat that carries
	// it lives in memory only and the restart emptied it, so the section's
	// data-ws is empty. Its recent lines still read, across every workspace.
	if !strings.Contains(page, `<section class="shoulder" data-agent="a1" data-ws="" data-story=""`) {
		t.Fatalf("a resting desk's panel does not render an empty story; body %s", page)
	}

	// An agent that never kept a line shows the honest empty state.
	quiet := shoulderOf(t, page, "a2")
	if !strings.Contains(quiet, "Not working a story.") || !strings.Contains(quiet, "No lines yet.") {
		t.Fatalf("a resting desk with no lines anywhere says neither; panel %s", quiet)
	}
	if strings.Contains(quiet, "Last lines from its open stories:") {
		t.Fatalf("a resting desk with no lines names some; panel %s", quiet)
	}
}

// The panel's earlier-lines read answers one page of the story's kept lines,
// newest first, as JSON — the same read the API's stream route answers from.
func TestTheShoulderRouteAnswersEarlierLines(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	body := strings.Join([]string{
		`{"agent_id":"a1","kind":"step","text":"first"}`,
		`{"agent_id":"a1","kind":"step","text":"second"}`,
		`{"agent_id":"a1","kind":"step","text":"third"}`,
	}, "\n") + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	// offset 2 from the newest is the oldest line.
	w := get(h, "/w/demo/stories/"+id+"/lines/page?offset=2&limit=1", "bp_good")
	if w.Code != http.StatusOK {
		t.Fatalf("the read answered %d: %s", w.Code, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("the read is not JSON: %q", ct)
	}
	if !strings.Contains(w.Body.String(), `"text":"first"`) {
		t.Fatalf("offset 2 answered the wrong line: %s", w.Body)
	}
	// Bad paging is refused before the board is read.
	if got := get(h, "/w/demo/stories/"+id+"/lines/page?offset=nope", "bp_good"); got.Code != http.StatusBadRequest {
		t.Fatalf("bad paging answered %d, want 400", got.Code)
	}
	// An unknown story is a 404.
	if got := get(h, "/w/demo/stories/S-9/lines/page", "bp_good"); got.Code != http.StatusNotFound {
		t.Fatalf("an unknown story answered %d, want 404", got.Code)
	}
	// A signed-out browser is sent to the sign-in page, not answered.
	if got := get(h, "/w/demo/stories/"+id+"/lines/page", ""); got.Code != http.StatusSeeOther {
		t.Fatalf("a signed-out read answered %d, want a redirect to sign-in", got.Code)
	}
}
