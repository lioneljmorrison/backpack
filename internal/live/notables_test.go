package live

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The notables tracker (S-142) keeps the company feed's list: the latest 50
// notable events, newest first, worded once and de-duplicated by workspace
// and entry. The reads are invented — no database — as the alarms tracker's
// tests are. Workspaces, stories and times are invented.

// ntSec builds the n-th second of a fixed day, as the board's times read.
func ntSec(n int) string {
	return time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Second).Format(time.RFC3339)
}

// ntEntry is one invented candidate entry of story "S-1" ("Watched").
func ntEntry(id, at string, kind string, set func(e *board.LogEntry)) board.NotableEntry {
	e := board.LogEntry{ID: id, At: at, Kind: kind, Actor: "prog"}
	set(&e)
	return board.NotableEntry{LogEntry: e, StoryID: "S-1", StoryTitle: "Watched"}
}

func ntReview(id, at string) board.NotableEntry {
	return ntEntry(id, at, "status", func(e *board.LogEntry) { e.From, e.To = "in_progress", "in_review" })
}

func ntMerged(id, at string) board.NotableEntry {
	return ntEntry(id, at, "status", func(e *board.LogEntry) {
		e.From, e.To, e.Into, e.Commit = "in_review", "merged", "dev", "b6ae87b1234567"
	})
}

func ntAsked(id, at, question string) board.NotableEntry {
	return ntEntry(id, at, "status", func(e *board.LogEntry) {
		e.From, e.To = "backlog", "on_hold"
		e.Reason = question
		e.Text = "Options: One / Two"
	})
}

func ntOrdinaryHold(id, at string) board.NotableEntry {
	return ntEntry(id, at, "status", func(e *board.LogEntry) {
		e.From, e.To, e.Reason = "backlog", "on_hold", "waiting on the vendor"
	})
}

func ntAnswer(id, at, actor string) board.NotableEntry {
	return ntEntry(id, at, "decision", func(e *board.LogEntry) {
		e.Actor = actor
		e.Text = "Which way? → One"
		e.Reason = "Answered over the API"
	})
}

func ntDecision(id, at, actor, text, reason string) board.NotableEntry {
	return ntEntry(id, at, "decision", func(e *board.LogEntry) {
		e.Actor, e.Text, e.Reason = actor, text, reason
	})
}

// notablesNotes records what the tracker publishes and answers the invented
// reads.
type notablesNotes struct {
	published []Notable
	reads     [][3]string // workspace, story, limit as recorded
	entries   map[string][]board.NotableEntry
	refuse    map[string]error // workspace (or "ws/story") → the read refuses
	fail      map[string]error // workspace → the read fails outright
	roster    []string
}

func (n *notablesNotes) workspaces() ([]board.Workspace, error) {
	wss := []board.Workspace{}
	for ws := range n.entries {
		wss = append(wss, board.Workspace{Slug: ws, Name: ws})
	}
	slices.SortFunc(wss, func(a, b board.Workspace) int { return strings.Compare(a.Slug, b.Slug) })
	return wss, nil
}

func (n *notablesNotes) entriesRead(ws, story string, limit int) ([]board.NotableEntry, error) {
	n.reads = append(n.reads, [3]string{ws, story, strconv.Itoa(limit)})
	key := ws
	if story != "" {
		key = ws + "/" + story
	}
	if err := n.refuse[key]; err != nil {
		return nil, err
	}
	if err := n.fail[ws]; err != nil {
		return nil, err
	}
	var out []board.NotableEntry
	for _, e := range n.entries[ws] {
		if story == "" || e.StoryID == story {
			out = append(out, e)
		}
	}
	return limitOf(out, limit), nil
}

func (n *notablesNotes) programs() ([]board.ProgramStaff, error) {
	ps := []board.ProgramStaff{}
	for _, actor := range n.roster {
		ps = append(ps, board.ProgramStaff{Actor: actor, Staff: []board.Agent{{ID: "a1", Name: "Alice", Role: "agent"}}})
	}
	return ps, nil
}

func (n *notablesNotes) publish(nt Notable) { n.published = append(n.published, nt) }

func (n *notablesNotes) texts() []string {
	out := []string{}
	for _, p := range n.published {
		out = append(out, p.Text)
	}
	return out
}

// limitOf keeps the newest limit of the entries, as the real read does.
func limitOf(entries []board.NotableEntry, limit int) []board.NotableEntry {
	if limit > 0 && len(entries) > limit {
		return entries[:limit]
	}
	return entries
}

// newTestNotables builds the tracker over the invented notes.
func newTestNotables(n *notablesNotes) *Notables {
	return NewNotables(n.workspaces, n.entriesRead, n.programs, n.publish)
}

// The wording table: every rule, and the exclusions. A move to review, a
// merge, a question asked, a question answered and a program's decision are
// worded; a person's decision, Backpack's own decision, an ordinary hold and
// an ordinary status entry are nothing. A Telegram answer is answered. A
// long text is cut to one line of 100 characters. Events publish in the
// order they happened, oldest first.
func TestNotablesWordEveryRule(t *testing.T) {
	n := &notablesNotes{
		roster: []string{"prog"},
		entries: map[string][]board.NotableEntry{"demo": {
			ntDecision("L-10", ntSec(10), "prog", strings.Repeat("x", 300), "a reason"),
			ntMerged("L-9", ntSec(9)),
			ntReview("L-8", ntSec(8)),
			ntAsked("L-7", ntSec(7), "Which way?"),
			ntAnswer("L-6", ntSec(6), "telegram"),
			ntDecision("L-5", ntSec(5), "prog", "Keep ranks as text", "the store orders them as Go does"),
			ntDecision("L-4", ntSec(4), "backpack", "A summary decision", "written by Backpack"),
			ntDecision("L-3", ntSec(3), "tester", "A person's decision", "not the program's"),
			ntOrdinaryHold("L-2", ntSec(2)),
			ntEntry("L-1", ntSec(1), "status", func(e *board.LogEntry) { e.From, e.To = "backlog", "in_progress" }),
		}},
	}
	tr := newTestNotables(n)
	tr.Changed(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"})

	want := []string{
		"decision: Keep ranks as text — the store orders them as Go does",
		"answered: Which way? → One",
		"asked: Which way?",
		"moved to review",
		"merged into dev (b6ae87b)",
		"decision: " + strings.Repeat("x", 99) + "… — a reason",
	}
	if got := n.texts(); !slices.Equal(got, want) {
		t.Fatalf("published %q, want %q", got, want)
	}
	// The list holds the same six, newest first.
	list := tr.List()
	if len(list) != 6 {
		t.Fatalf("list holds %d, want 6", len(list))
	}
	if list[0].ID != "L-10" || list[5].ID != "L-5" {
		t.Fatalf("list is not newest first: %v", list)
	}
	if list[0].Workspace != "demo" || list[0].Story != "S-1" || list[0].StoryTitle != "Watched" || list[0].At != ntSec(10) {
		t.Fatalf("the newest event is %+v", list[0])
	}
}

// The same entry read twice — two changes for one story — yields one event
// and one publish.
func TestNotablesDeduplicateByWorkspaceAndEntry(t *testing.T) {
	n := &notablesNotes{
		entries: map[string][]board.NotableEntry{"demo": {ntMerged("L-2", ntSec(2)), ntReview("L-1", ntSec(1))}},
	}
	tr := newTestNotables(n)
	c := board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"}
	tr.Changed(c)
	tr.Changed(c)
	if got := n.texts(); !slices.Equal(got, []string{"moved to review", "merged into dev (b6ae87b)"}) {
		t.Fatalf("published %q, want one event per entry", got)
	}
	if len(tr.List()) != 2 {
		t.Fatalf("list holds %d, want 2", len(tr.List()))
	}
}

// Sixty candidates yield exactly fifty, the oldest dropped, and an event
// trimmed away at once is never published.
func TestNotablesCapFiftyAndTrimmedEventsAreNeverPublished(t *testing.T) {
	n := &notablesNotes{entries: map[string][]board.NotableEntry{}}
	entries := []board.NotableEntry{}
	for i := 60; i >= 1; i-- { // the read answers newest first
		entries = append(entries, ntReview("L-"+strconv.Itoa(i), ntSec(i)))
	}
	n.entries["demo"] = entries
	tr := newTestNotables(n)
	tr.Changed(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"})
	list := tr.List()
	if len(list) != 50 {
		t.Fatalf("list holds %d, want 50", len(list))
	}
	if list[0].ID != "L-60" || list[49].ID != "L-11" {
		t.Fatalf("the cap kept %s to %s, want L-60 to L-11", list[0].ID, list[49].ID)
	}
	if len(n.published) != 50 {
		t.Fatalf("published %d, want 50", len(n.published))
	}
	for _, p := range n.published {
		if seq, _ := strconv.Atoi(strings.TrimPrefix(p.ID, "L-")); seq <= 10 {
			t.Fatalf("a trimmed event was published: %s", p.ID)
		}
	}
}

// Newest first across workspaces, with the deterministic tie-break: time,
// then workspace, then entry number.
func TestNotablesOrderNewestFirstWithDeterministicTieBreak(t *testing.T) {
	n := &notablesNotes{entries: map[string][]board.NotableEntry{
		"c": {ntReview("L-5", ntSec(0))}, // an hour older
		"b": {ntReview("L-2", ntSec(60))},
		"a": {ntReview("L-3", ntSec(60)), ntReview("L-1", ntSec(60))},
	}}
	tr := newTestNotables(n)
	tr.Fill()
	got := []string{}
	for _, e := range tr.List() {
		got = append(got, e.Workspace+"/"+e.ID)
	}
	want := []string{"a/L-3", "a/L-1", "b/L-2", "c/L-5"}
	if !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}

// The refill skips a forbidden workspace (a read that refuses) and a read
// that fails outright: the rest fill, and nothing surfaces as an error.
func TestNotablesRefillSkipsForbiddenAndFailingWorkspaces(t *testing.T) {
	n := &notablesNotes{
		entries: map[string][]board.NotableEntry{
			"demo": {ntReview("L-1", ntSec(1))},
			"gone": {ntReview("L-2", ntSec(2))},
			"join": {ntReview("L-3", ntSec(3))},
			"down": {ntReview("L-4", ntSec(4))},
		},
		refuse: map[string]error{
			"gone": &board.Error{Kind: board.NotFound, Msg: "gone"},
			"join": &board.Error{Kind: board.Conflict, Msg: "being joined"},
		},
		fail: map[string]error{"down": errors.New("the graph is unreachable")},
	}
	tr := newTestNotables(n)
	tr.Fill()
	list := tr.List()
	if len(list) != 1 || list[0].Workspace != "demo" {
		t.Fatalf("list %+v, want only demo's event", list)
	}
	// A forbidden story read inside a live change is silent too.
	n.refuse["demo/S-1"] = &board.Error{Kind: board.Conflict, Msg: "being joined"}
	tr.Changed(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"})
	if len(tr.List()) != 1 {
		t.Fatalf("a refused read disturbed the list: %+v", tr.List())
	}
}

// After a restart — a fresh tracker filled from the same invented persisted
// state — the list is refilled, not empty.
func TestNotablesRefillAfterARestart(t *testing.T) {
	n := &notablesNotes{entries: map[string][]board.NotableEntry{
		"demo":  {ntMerged("L-2", ntSec(2)), ntReview("L-1", ntSec(1))},
		"other": {ntAsked("L-1", ntSec(3), "Which way?")},
	}}
	first := newTestNotables(n)
	first.Fill()
	second := newTestNotables(n) // a restart: a fresh tracker, the same board
	second.Fill()
	got := []string{}
	for _, e := range second.List() {
		got = append(got, e.Workspace+"/"+e.ID)
	}
	if want := []string{"other/L-1", "demo/L-2", "demo/L-1"}; !slices.Equal(got, want) {
		t.Fatalf("refilled %v, want %v", got, want)
	}
	if len(n.published) != 0 {
		t.Fatalf("the refill published %v; the feed reads the list at load", n.published)
	}
}

// A story-kind change reads that story, with the cap, and publishes what is
// new; idea, phase, workspace and branch changes read nothing. A refused read
// is silent.
func TestNotablesLiveCaptureReadsTheStoryChanged(t *testing.T) {
	n := &notablesNotes{entries: map[string][]board.NotableEntry{"demo": {ntReview("L-1", ntSec(1))}}}
	tr := newTestNotables(n)
	tr.Changed(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"})
	if len(n.reads) != 1 || n.reads[0] != [3]string{"demo", "S-1", "50"} {
		t.Fatalf("reads %v, want the story with the cap", n.reads)
	}
	for _, kind := range []string{board.KindIdea, board.KindPhase, board.KindWorkspace, board.KindBranch} {
		tr.Changed(board.Change{Workspace: "demo", Kind: kind, ID: "x"})
	}
	if len(n.reads) != 1 {
		t.Fatalf("reads %v, want only the story's", n.reads)
	}
}

// A nil tracker does nothing.
func TestANilNotablesTrackerDoesNothing(t *testing.T) {
	var tr *Notables
	tr.Changed(board.Change{Workspace: "demo", Kind: board.KindStory, ID: "S-1"})
	tr.Fill()
	if got := tr.List(); got != nil {
		t.Fatalf("a nil tracker listed %+v", got)
	}
}
