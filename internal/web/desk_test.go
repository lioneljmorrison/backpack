package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// The desk (S-141) is one place for everything waiting on the owner: every
// open question across the workspaces the page can read, answerable there,
// and every phase holding proposed stories, oldest first.

// deskSite serves the pages over a board with workspaces "demo" and
// "other", holding the connection too, so a test can set a story's times
// directly: the board stamps times to the second, and two waits created one
// after another can share it.
func deskSite(t *testing.T) (http.Handler, *board.Board, *falkordb.FalkorDB, string) {
	t.Helper()
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	for _, ws := range []board.Workspace{{Slug: "demo", Name: "Demo"}, {Slug: "other", Name: "Other project"}} {
		must[board.Workspace](t)(b.CreateWorkspace("tester", ws))
	}
	return New(known, b, nil, nil, nil, nil, nil, nil), b, db, prefix
}

// waitAt sets a story's time directly, as a fixture: "q_at" is when its
// question was asked, "created_at" when the story was created.
func waitAt(t *testing.T, db *falkordb.FalkorDB, prefix, ws, id, prop, at string) {
	t.Helper()
	if _, err := db.SelectGraph(prefix+"ws:"+ws).Query(
		"MATCH (s:Story {id: $id}) SET s."+prop+" = $at",
		map[string]any{"id": id, "at": at}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestTheDeskListsEveryOpenQuestionOldestFirst(t *testing.T) {
	h, b, db, prefix := deskSite(t)
	older := must[board.Story](t)(b.AddStory("other", "tester", board.NewStory{Title: "Older wait"}))
	older = must[board.Story](t)(b.AskQuestion("other", "agent", older.ID, board.NewQuestion{Text: "Which database?", Options: []string{"FalkorDB", "Typesense"}}))
	waitAt(t, db, prefix, "other", older.ID, "q_at", "2026-12-15T09:00:00Z")
	newer := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Newer wait"}))
	newer = must[board.Story](t)(b.AskQuestion("demo", "agent", newer.ID, board.NewQuestion{Text: "Which colour?", Options: []string{"Teal", "Amber"}}))
	waitAt(t, db, prefix, "demo", newer.ID, "q_at", "2026-12-16T09:00:00Z")

	page := get(h, "/desk", "bp_good").Body.String()
	wantPage(t, get(h, "/desk", "bp_good"),
		// Every question, across the workspaces, with its story and the
		// answer form the story page's has: a button per option and a text
		// box, each carrying its workspace, story and question.
		"Other project", "Demo",
		"Which database?", "Which colour?",
		`href="/w/other/stories/`+older.ID+`"`, `href="/w/demo/stories/`+newer.ID+`"`,
		`action="/desk/answer"`,
		`name="ws" value="other"`, `name="story" value="`+older.ID+`"`, `name="question" value="`+older.Question.ID+`"`,
		`name="option" value="0"`, `>FalkorDB<`, `>Amber<`,
		`<textarea name="text"`,
	)
	if !before(page, "Which database?", "Which colour?") {
		t.Error("the desk is not oldest first")
	}
	// The desk is a page without a workspace: it watches the company feed
	// and re-reads itself on story changes only.
	if !strings.Contains(page, `data-live="/events" data-live-kinds="story"`) {
		t.Errorf("the desk does not watch the company feed for story changes: %s", page)
	}
}

func TestAQuestionIsAnsweredOnTheDesk(t *testing.T) {
	h, b := withDemo(t)
	s, _ := asked(t, b)
	shown := act(t, h, "/desk/answer", url.Values{
		"ws": {"demo"}, "story": {s.ID}, "question": {s.Question.ID}, "option": {"1"},
	}, "/desk")
	got := must[board.Story](t)(b.Story("demo", s.ID))
	if got.Status != board.Backlog || got.Question.Answer != "Cron job" || got.Question.AnsweredBy != "tester" {
		t.Fatalf("story %+v", got)
	}
	log := must[[]board.LogEntry](t)(b.Log("demo", s.ID))
	if d := log[len(log)-2]; d.Kind != "decision" || d.Reason != "Answered on the desk" {
		t.Fatalf("decision %+v", d)
	}
	if strings.Contains(shown, "Pick a scheduler") || !strings.Contains(shown, "Nothing waits on you") {
		t.Errorf("the answered question is still on the desk: %s", shown)
	}
}

func TestAFreeTextAnswerFromTheDesk(t *testing.T) {
	h, b := withDemo(t)
	s, _ := asked(t, b)
	act(t, h, "/desk/answer", url.Values{
		"ws": {"demo"}, "story": {s.ID}, "question": {s.Question.ID}, "text": {"  Neither  "},
	}, "/desk")
	if got := must[board.Story](t)(b.Story("demo", s.ID)); got.Question.Answer != "Neither" {
		t.Fatalf("answer %q", got.Question.Answer)
	}
}

// A phase waits by its oldest proposed story: the wait begins when the first
// proposal appears, not when the phase was created. Phases with nothing
// proposed are not on the desk, and a question and a phase share one list,
// oldest first.
func TestTheDeskListsEachPhaseWaitingForApproval(t *testing.T) {
	h, b, db, prefix := deskSite(t)
	first := must[board.Phase](t)(b.AddPhase("demo", "tester", "First phase", "Invented for the test"))
	second := must[board.Phase](t)(b.AddPhase("demo", "tester", "Second phase", "Invented for the test"))
	must[board.Phase](t)(b.AddPhase("demo", "tester", "Empty phase", "Invented for the test"))
	one := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "One", Reasoning: "Invented for the test", Proposed: true, Phase: first.Number}))
	two := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Two", Reasoning: "Invented for the test", Proposed: true, Phase: first.Number}))
	waitAt(t, db, prefix, "demo", one.ID, "created_at", "2026-12-15T08:00:00Z")
	waitAt(t, db, prefix, "demo", two.ID, "created_at", "2026-12-15T08:30:00Z")
	askedStory := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Asked"}))
	if _, err := b.AskQuestion("demo", "tester", askedStory.ID, board.NewQuestion{Text: "Which way?", Options: []string{"One", "Two"}}); err != nil {
		t.Fatal(err)
	}
	waitAt(t, db, prefix, "demo", askedStory.ID, "q_at", "2026-12-15T09:00:00Z")
	later := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Late proposal", Reasoning: "Invented for the test", Proposed: true, Phase: second.Number}))
	waitAt(t, db, prefix, "demo", later.ID, "created_at", "2026-12-15T10:00:00Z")

	page := get(h, "/desk", "bp_good").Body.String()
	wantPage(t, get(h, "/desk", "bp_good"),
		"First phase", `href="/w/demo/phases/1"`, "2 stories waiting for approval",
		"Second phase", "1 story waiting for approval",
		"2026-12-15 08:00", // the first phase waits from its oldest proposal
		"Which way?",
	)
	if strings.Contains(page, "Empty phase") {
		t.Error("a phase with nothing proposed is on the desk")
	}
	if !before(page, "First phase", "Which way?") || !before(page, "Which way?", "Second phase") {
		t.Error("the desk is not oldest first across questions and phases")
	}
}

// A question answered elsewhere leaves the desk: the next read shows the
// board as it is, and nothing on the desk is answered twice.
func TestAQuestionAnsweredElsewhereLeavesTheDesk(t *testing.T) {
	h, b := withDemo(t)
	s, page := asked(t, b)
	wantPage(t, get(h, "/desk", "bp_good"), "Queue or &lt;b&gt;cron&lt;/b&gt;?", "Pick a scheduler")
	act(t, h, page+"/answer", url.Values{"question": {s.Question.ID}, "option": {"0"}}, page)
	desk := get(h, "/desk", "bp_good").Body.String()
	if strings.Contains(desk, "Pick a scheduler") || !strings.Contains(desk, "Nothing waits on you") {
		t.Errorf("the answered question is still on the desk: %s", desk)
	}
}

// An answer to a question that is gone — answered, or no longer the story's
// open one — is refused by the board and shown on the desk, as on the story
// page; the story does not move a second time.
func TestAnAnswerToAGoneQuestionIsRefusedOnTheDesk(t *testing.T) {
	h, b := withDemo(t)
	s, _ := asked(t, b)
	form := url.Values{"ws": {"demo"}, "story": {s.ID}, "question": {s.Question.ID}, "option": {"0"}}
	act(t, h, "/desk/answer", form, "/desk")
	shown := act(t, h, "/desk/answer", form, "/desk")
	if !strings.Contains(shown, `class="error"`) || !strings.Contains(shown, "already answered") {
		t.Fatalf("a repeated answer was not refused on the desk: %s", shown)
	}
	if status(t, b, s.ID) != board.Backlog {
		t.Fatal("the repeated answer moved the story again")
	}
	stale := url.Values{"ws": {"demo"}, "story": {s.ID}, "question": {"old"}, "text": {"x"}}
	shown = act(t, h, "/desk/answer", stale, "/desk")
	if !strings.Contains(shown, `class="error"`) || status(t, b, s.ID) != board.Backlog {
		t.Fatalf("a stale answer was not refused on the desk: %s", shown)
	}
}

// Fixtures are invented: demo-api is being joined into demo.
func TestTheDeskLeavesOutAWorkspaceBeingJoined(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"demo", "demo-api"} {
		if _, err := b.CreateWorkspace("tester", board.Workspace{Slug: s, Name: s}); err != nil {
			t.Fatal(err)
		}
	}
	their := must[board.Story](t)(b.AddStory("demo-api", "tester", board.NewStory{Title: "Over there"}))
	if _, err := b.AskQuestion("demo-api", "tester", their.ID, board.NewQuestion{Text: "Over there?", Options: []string{"One", "Two"}}); err != nil {
		t.Fatal(err)
	}
	here := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Here"}))
	if _, err := b.AskQuestion("demo", "tester", here.ID, board.NewQuestion{Text: "Here?", Options: []string{"One", "Two"}}); err != nil {
		t.Fatal(err)
	}
	falkortest.MarkEntry(t, db, prefix+"system", "demo-api", map[string]any{"joining": "demo"})
	h := New(known, b, nil, nil, nil, nil, nil, nil)
	page := get(h, "/desk", "bp_good")
	if page.Code != 200 {
		t.Fatalf("the page failed because of a forbidden workspace: %d %s", page.Code, page.Body)
	}
	body := page.Body.String()
	if !strings.Contains(body, "Here?") {
		t.Errorf("the readable workspace's question is missing; body %s", body)
	}
	if strings.Contains(body, "Over there?") {
		t.Errorf("the desk shows the joining workspace; body %s", body)
	}
}

// The floor's approval count is the doorway to the desk, an open question is
// said apart from it, and a workspace page keeps watching its own stream.
func TestTheFloorWaitingCountLeadsToTheDesk(t *testing.T) {
	h, b := withDemo(t)
	s := story(t, b, board.NewStory{Title: "Asked"})
	if _, err := b.AskQuestion("demo", "tester", s.ID, board.NewQuestion{Text: "Which way?", Options: []string{"One", "Two"}}); err != nil {
		t.Fatal(err)
	}
	page := get(h, "/", "bp_good").Body.String()
	if !strings.Contains(page, `<a class="stat" data-stat="waiting" href="/desk"><strong class="n-wait">0</strong> waiting for your approval</a>`) {
		t.Errorf("the floor's waiting count does not lead to the desk: %s", page)
	}
	if !strings.Contains(page, "Nothing running, 1 needs your answer") {
		t.Errorf("the floor does not say the question needs an answer: %s", page)
	}
	if !strings.Contains(get(h, "/w/demo", "bp_good").Body.String(), `data-live="/w/demo/events"`) {
		t.Error("a workspace page no longer watches its own stream")
	}
}

// A proposed story in no phase waits on a person like any other: the desk
// lists one entry per such story, oldest first by its creation time, each
// linking to its board's approval section where it can be approved.
func TestTheDeskListsAProposalInNoPhase(t *testing.T) {
	h, b, db, prefix := deskSite(t)
	one := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Phaseless one", Reasoning: "Invented for the test", Proposed: true}))
	waitAt(t, db, prefix, "demo", one.ID, "created_at", "2026-12-15T08:00:00Z")
	two := must[board.Story](t)(b.AddStory("other", "tester", board.NewStory{Title: "Phaseless two", Reasoning: "Invented for the test", Proposed: true}))
	waitAt(t, db, prefix, "other", two.ID, "created_at", "2026-12-15T09:00:00Z")

	page := get(h, "/desk", "bp_good").Body.String()
	wantPage(t, get(h, "/desk", "bp_good"),
		"Phaseless one", "Phaseless two",
		`href="/w/demo#approve"`, `href="/w/other#approve"`,
		"waiting for approval since",
	)
	if !before(page, "Phaseless one", "Phaseless two") {
		t.Error("the phase-less proposals are not oldest first")
	}
}

// The approval link must reach a phase-less proposal: the board page carries
// the approval section's id, so the desk's link lands there.
func TestTheApprovalLinkReachesTheApprovalSection(t *testing.T) {
	h, b := withDemo(t)
	st := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Phaseless", Reasoning: "Invented for the test", Proposed: true}))
	page := get(h, "/w/demo", "bp_good").Body.String()
	if !strings.Contains(page, `id="approve"`) {
		t.Fatalf("the board's approval section carries no id to link to; body %s", page)
	}
	if !before(page, `id="approve"`, st.ID) {
		t.Error("the approval section does not precede the proposal on the board")
	}
	desk := get(h, "/desk", "bp_good").Body.String()
	if !strings.Contains(desk, `href="/w/demo#approve"`) {
		t.Errorf("the desk's entry does not link to the approval section; body %s", desk)
	}
}

// A proposal that joins a phase is counted by the phase entry and must leave
// the story entry: no double count.
func TestAProposalJoiningAPhaseLeavesTheStoryEntry(t *testing.T) {
	h, b, _, _ := deskSite(t)
	st := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Joins later", Reasoning: "Invented for the test", Proposed: true}))
	page := get(h, "/desk", "bp_good").Body.String()
	if !strings.Contains(page, "Joins later") {
		t.Fatalf("the phase-less proposal is not on the desk; body %s", page)
	}
	phase := must[board.Phase](t)(b.AddPhase("demo", "tester", "First phase", "Invented for the test"))
	must[board.Story](t)(b.UpdateStory("demo", "tester", st.ID, board.StoryPatch{Phase: &phase.Number}))
	page = get(h, "/desk", "bp_good").Body.String()
	if !strings.Contains(page, "First phase") || !strings.Contains(page, "1 story waiting for approval") {
		t.Errorf("joining the phase did not bring the phase entry; body %s", page)
	}
	if strings.Contains(page, "Joins later") {
		t.Error("the story entry stayed after the proposal joined a phase: double count")
	}
}

// The floor's approval count counts the phase-less proposals too, and with the
// open question it equals the desk's entries exactly.
func TestTheFloorCountsAProposalInNoPhase(t *testing.T) {
	h, b, db, prefix := deskSite(t)
	one := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Phaseless one", Reasoning: "Invented for the test", Proposed: true}))
	waitAt(t, db, prefix, "demo", one.ID, "created_at", "2026-12-15T08:00:00Z")
	two := must[board.Story](t)(b.AddStory("other", "tester", board.NewStory{Title: "Phaseless two", Reasoning: "Invented for the test", Proposed: true}))
	waitAt(t, db, prefix, "other", two.ID, "created_at", "2026-12-15T09:00:00Z")
	asked := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Asked"}))
	if _, err := b.AskQuestion("demo", "tester", asked.ID, board.NewQuestion{Text: "Which way?", Options: []string{"One", "Two"}}); err != nil {
		t.Fatal(err)
	}
	phase := must[board.Phase](t)(b.AddPhase("demo", "tester", "First phase", "Invented for the test"))
	must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "In the phase", Reasoning: "Invented for the test", Proposed: true, Phase: phase.Number}))

	// Two phase-less proposals, one question, one phase holding a proposal: three
	// to approve, one to answer.
	page := get(h, "/", "bp_good").Body.String()
	if !strings.Contains(page, `<strong class="n-wait">3</strong>`) || !strings.Contains(page, "1 needs your answer") {
		t.Fatalf("the floor's waiting count does not count the phase-less proposals; body %s", page)
	}
	desk := get(h, "/desk", "bp_good").Body.String()
	if n := strings.Count(desk, `<article class="desk-item`); n != 4 {
		t.Errorf("the desk holds %d entries, the floor counts 3 to approve and 1 to answer", n)
	}
}
