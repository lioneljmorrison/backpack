package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// The projects page shows a card per workspace the token may use: the
// workspace by name with a link to its board, its current phase and progress,
// its stories by column as one bar, what is on hold and why, and how many
// questions are open.
func TestTheProjectsPageShowsACardPerWorkspace(t *testing.T) {
	h, b := newSite(t)
	for _, ws := range []board.Workspace{{Slug: "demo", Name: "Demo"}, {Slug: "other", Name: "Other project"}} {
		must[board.Workspace](t)(b.CreateWorkspace("tester", ws))
	}
	phase := must[board.Phase](t)(b.AddPhase("demo", "tester", "First phase", "Invented for the test"))
	must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "In the backlog", Phase: phase.Number}))
	held := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Held story", Phase: phase.Number}))
	if _, err := b.SetStatus("demo", "tester", held.ID, board.StatusChange{To: board.OnHold, Reason: "Waiting on a decision"}); err != nil {
		t.Fatal(err)
	}
	asked := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Asked"}))
	if _, err := b.AskQuestion("demo", "tester", asked.ID, board.NewQuestion{Text: "Which way?", Options: []string{"One", "Two"}}); err != nil {
		t.Fatal(err)
	}
	// Other project has two open questions, so the plural reads differently.
	for _, title := range []string{"Asked one", "Asked two"} {
		s := must[board.Story](t)(b.AddStory("other", "tester", board.NewStory{Title: title}))
		if _, err := b.AskQuestion("other", "tester", s.ID, board.NewQuestion{Text: "Which way?", Options: []string{"One", "Two"}}); err != nil {
			t.Fatal(err)
		}
	}
	w := get(h, "/workspaces", "bp_good")
	wantPage(t, w,
		// Every workspace gets a card, by name, with a link to its board.
		`data-ws="demo"`, "Demo", `href="/w/demo"`,
		`data-ws="other"`, "Other project", `href="/w/other"`,
		// The current phase, with its progress.
		"Phase 1", "First phase", "0 of 2 complete",
		// The stories by column as one bar.
		`data-col="backlog">1<`, `data-col="progress">0<`, `data-col="review">0<`, `data-col="merged">0<`,
		// What is on hold, and why.
		"Held story", "Waiting on a decision",
		// How many questions are open, plural and all. The script rebuilds
		// this line from the number it reads, so the rendered markup is the
		// hook it depends on: the class and the number at its head.
		`<span class="pj-q">1 question open</span>`,
		`<span class="pj-q">2 questions open</span>`,
	)
}

// A workspace with no phase and no stories still gets a card: the phase line
// says there is no phase, and the bar stands at nothing.
func TestAnEmptyWorkspaceStillGetsACard(t *testing.T) {
	h, b := newSite(t)
	must[board.Workspace](t)(b.CreateWorkspace("tester", board.Workspace{Slug: "fresh", Name: "Fresh"}))
	wantPage(t, get(h, "/workspaces", "bp_good"),
		`data-ws="fresh"`, "Fresh", `href="/w/fresh"`, "No phase yet.",
		`data-col="backlog">0<`, `data-col="progress">0<`, `data-col="review">0<`, `data-col="merged">0<`,
	)
}

// A workspace the token may not use — one being joined into another, or one
// already joined into one, as on the floor — is never shown: its card never
// appears, and the page never fails because of it.
func TestTheProjectsPageNeverShowsAForbiddenWorkspace(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	b, err := board.New(db, prefix+"system", prefix+"ws:")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct{ slug, name string }{
		{"demo", "Demo"}, {"demo-api", "Demo API"}, {"gone", "Gone away"},
	} {
		if _, err := b.CreateWorkspace("tester", board.Workspace{Slug: s.slug, Name: s.name}); err != nil {
			t.Fatal(err)
		}
	}
	// Fixtures are invented: demo-api is being joined into demo, gone was
	// joined into demo.
	falkortest.MarkEntry(t, db, prefix+"system", "demo-api", map[string]any{"joining": "demo"})
	falkortest.MarkEntry(t, db, prefix+"system", "gone", map[string]any{"joined_into": "demo", "joined_repos": []string{"api"}})
	h := New(known, b, nil, nil, nil, nil, nil, nil)
	w := get(h, "/workspaces", "bp_good")
	if w.Code != http.StatusOK {
		t.Fatalf("the page failed because of a forbidden workspace: %d %s", w.Code, w.Body)
	}
	page := w.Body.String()
	if !strings.Contains(page, `data-ws="demo"`) {
		t.Fatalf("the readable workspace has no card; body %s", page)
	}
	for _, want := range []string{`data-ws="demo-api"`, "Demo API", `data-ws="gone"`, "Gone away"} {
		if strings.Contains(page, want) {
			t.Fatalf("the page shows the forbidden workspace %q; body %s", want, page)
		}
	}
}

// A move updates the card's bar. The move rides the company feed as a change
// event, and reading the page again — what the page's script does on the
// event — shows the story in its new column.
func TestAMoveUpdatesTheCardsBar(t *testing.T) {
	h, b, _ := feedSite(t)
	id := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: "Mover"})).ID
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the stream is closed: cleanups run last first
	lines := watch(t, srv, "/events", "bp_good")
	openAgents(t, lines)

	// The card starts with the story in the backlog.
	wantPage(t, get(h, "/workspaces", "bp_good"), `data-col="backlog">1<`, `data-col="progress">0<`)

	if _, err := b.SetStatus("demo", "tester", id, board.StatusChange{To: board.InProgress}); err != nil {
		t.Fatal(err)
	}
	// The feed carries the move as a change event for the workspace.
	for {
		ev, data := nextEvent(t, lines)
		if ev != "change" {
			continue
		}
		var f feedEvent
		if err := json.Unmarshal([]byte(data), &f); err != nil {
			t.Fatal(err)
		}
		if f.Workspace == "demo" && f.Kind == board.KindStory && f.ID == id {
			break
		}
	}
	// The page read again shows the bar moved: the story left the backlog and
	// stands in progress.
	wantPage(t, get(h, "/workspaces", "bp_good"), `data-col="backlog">0<`, `data-col="progress">1<`)
}
