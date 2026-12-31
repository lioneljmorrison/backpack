package web

import (
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The floor's waiting banner (S-164): a story that asks a question or hits
// a problem is impossible to miss. The board is real; every story, question
// and text here is invented.

// bannerOf is the waiting banner's markup, from the section's open tag to
// its close.
func bannerOf(t *testing.T, page string) string {
	t.Helper()
	i := strings.Index(page, `<section class="waiting-banner"`)
	if i < 0 {
		t.Fatalf("the page has no waiting banner; body %s", page)
	}
	j := strings.Index(page[i:], "</section>")
	if j < 0 {
		t.Fatalf("the waiting banner never closes; body %s", page)
	}
	return page[i : i+j]
}

// askIn asks "prog" — the story's holder — a question on it.
func askIn(t *testing.T, b *board.Board, ws, id, text string, options ...string) {
	t.Helper()
	if _, err := b.AskQuestion(ws, "prog", id, board.NewQuestion{Text: text, Options: options}); err != nil {
		t.Fatal(err)
	}
}

// The banner says what waits: the count, the story by id and title linking
// to it, the agent that asked, the question in plain readable form, its
// options and a way to answer it on the desk.
func TestTheFloorBannerSaysWhatWaits(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	askIn(t, b, "demo", id, "Which way?", "Left", "Right")
	qid := must[board.Story](t)(b.Story("demo", id)).Question.ID
	banner := bannerOf(t, get(h, "/", "bp_good").Body.String())
	for _, want := range []string{
		`<strong>1</strong>`,
		"story waiting on you",
		`href="/w/demo/stories/` + id + `">` + id + ` Watched</a>`,
		"asked by ",
		">prog<",
		">Which way?<",
		"Left / Right",
		`href="/desk#q-` + qid + `">Answer it</a>`,
		`href="/desk"`,
		"Open your desk",
	} {
		if !strings.Contains(banner, want) {
			t.Fatalf("the banner lacks %q; banner %s", want, banner)
		}
	}
}

// Several stories wait at once: the banner names each, oldest ask first when
// nothing waits behind any. The asked times share a second, so the first is
// the story with the lower id, whatever order the board read them in.
func TestTheFloorBannerShowsEveryWaitingStory(t *testing.T) {
	h, b := floorSite(t)
	first := heldStoryIn(t, b, "demo", "First")
	second := heldStoryIn(t, b, "demo", "Second")
	askIn(t, b, "demo", first, "Which way?", "Left", "Right")
	askIn(t, b, "demo", second, "Now what?", "Yes", "No")
	banner := visibleBanner(t, get(h, "/", "bp_good").Body.String())
	if !strings.Contains(banner, `<strong>2</strong>`) || !strings.Contains(banner, "stories waiting on you") {
		t.Fatalf("the banner does not count both waiting stories; banner %s", banner)
	}
	inOrder(t, banner, "Which way?", "Now what?")
	if strings.Contains(banner, "behind it") || strings.Contains(banner, "more on your desk") {
		t.Fatalf("the banner names work or questions that are not there; banner %s", banner)
	}
}

// The question holding up the most unfinished stories comes first, however
// late it was asked and however far down the line the stories are.
func TestTheFloorBannerPutsTheQuestionHoldingUpTheMostFirst(t *testing.T) {
	h, b := floorSite(t)
	add := func(title, after string) string {
		id := must[board.Story](t)(b.AddStory("demo", "tester", board.NewStory{Title: title})).ID
		if after != "" {
			must[board.Story](t)(b.AddDependency("demo", "tester", id, after))
		}
		return id
	}
	tidy := heldStoryIn(t, b, "demo", "Tidy up")
	small := heldStoryIn(t, b, "demo", "Small")
	big := heldStoryIn(t, b, "demo", "Big")
	add("After small", small)
	two := add("Two", big)
	three := add("Three", two)
	four := add("Four", two)
	// Reached two ways, it counts once.
	must[board.Story](t)(b.AddDependency("demo", "tester", four, three))
	dropped := add("Dropped", big)
	must[board.Story](t)(b.SetStatus("demo", "tester", dropped, board.StatusChange{To: board.Closed, Reason: "not needed"}))
	askIn(t, b, "demo", tidy, "Tidy now?", "Yes", "No")
	askIn(t, b, "demo", small, "Small one?", "Yes", "No")
	askIn(t, b, "demo", big, "Try again?", "Yes", "No")
	banner := visibleBanner(t, get(h, "/", "bp_good").Body.String())
	inOrder(t, banner, "3 stories wait behind it", "Try again?", "1 story waits behind it", "Small one?", "Tidy now?")
	if n := strings.Count(banner, "behind it"); n != 2 {
		t.Fatalf("%d stories say what waits behind them, want 2; banner %s", n, banner)
	}
}

// Many questions keep the banner short: the first three, and how many more
// the desk holds.
func TestTheFloorBannerStaysShort(t *testing.T) {
	h, b := floorSite(t)
	for _, title := range []string{"One", "Two", "Three", "Four", "Five"} {
		askIn(t, b, "demo", heldStoryIn(t, b, "demo", title), "About "+title+"?", "Yes", "No")
	}
	banner := visibleBanner(t, get(h, "/", "bp_good").Body.String())
	inOrder(t, banner, `<strong>5</strong>`, "About One?", "About Two?", "About Three?", "and 2 more on your desk")
	if strings.Contains(banner, "About Four?") {
		t.Fatalf("the banner shows more than three; banner %s", banner)
	}
}

// visibleBanner is the banner without its payload, which carries the whole
// list for the live re-read.
func visibleBanner(t *testing.T, page string) string {
	t.Helper()
	banner, _, _ := strings.Cut(bannerOf(t, page), "<script")
	return banner
}

func inOrder(t *testing.T, s string, wants ...string) {
	t.Helper()
	rest := s
	for _, want := range wants {
		_, after, ok := strings.Cut(rest, want)
		if !ok {
			t.Fatalf("%q is missing or out of order; in %s", want, s)
		}
		rest = after
	}
}

// A malformed or huge question — a stored blob, a runner bug — renders
// escaped and truncated: an ugly but contained one-liner, and the layout
// never breaks.
func TestTheFloorBannerKeepsAMalformedQuestionContained(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	huge := strings.Repeat("x", 900) + `<script>alert(1)</script>`
	askIn(t, b, "demo", id, huge, "Yes", "No")
	body := get(h, "/", "bp_good").Body.String()
	if strings.Contains(body, `<script>alert(1)</script>`) {
		t.Fatal("the page carries the raw script tag; the question text must be escaped")
	}
	banner := bannerOf(t, body)
	if !strings.Contains(banner, "…") {
		t.Fatalf("the banner does not truncate the huge question; banner %s", banner)
	}
	if !strings.Contains(banner, `&lt;script&gt;alert(1)&lt;/script&gt;`) {
		t.Fatalf("the banner does not escape the question text; banner %s", banner)
	}
}

// The question answered in another tab: the banner clears on the next read
// of the page, and the floor's live re-read takes the new page in.
func TestTheFloorBannerClearsWhenTheQuestionIsAnswered(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	askIn(t, b, "demo", id, "Which way?", "Left", "Right")
	first := get(h, "/", "bp_good").Body.String()
	if strings.Contains(first, `<section class="waiting-banner" hidden`) {
		t.Fatal("the banner is hidden while the question is open")
	}
	opt := 0
	if _, err := b.AnswerQuestion("demo", "tester", id, board.Answer{Option: &opt}); err != nil {
		t.Fatal(err)
	}
	second := get(h, "/", "bp_good").Body.String()
	if !strings.Contains(second, `<section class="waiting-banner" hidden`) {
		t.Fatal("the banner does not clear once the question is answered")
	}
	if strings.Contains(bannerOf(t, second), "Answer it") {
		t.Fatal("the answered question still offers an answer")
	}
}

// A story leaves while its question is open — closed, or moved back to the
// column it left, which withdraws the question: the board's facts no
// longer count it and the banner shows no ghost. (A story cannot merge out
// of hold with an open question — the board refuses — so closing is the
// way a story leaves while it waits.)
func TestTheFloorBannerShowsNoGhostOfALeavingStory(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	askIn(t, b, "demo", id, "Which way?", "Left", "Right")
	if _, err := b.SetStatus("demo", "prog", id, board.StatusChange{To: board.Closed, Reason: "Invented for the test"}); err != nil {
		t.Fatal(err)
	}
	second := get(h, "/", "bp_good").Body.String()
	if !strings.Contains(second, `<section class="waiting-banner" hidden`) {
		t.Fatal("the banner still shows after the story left the hold")
	}
	if strings.Contains(bannerOf(t, second), "Which way?") {
		t.Fatal("the banner shows a ghost of the closed story")
	}
}

// The activity page's "asked" feed line shows the question text readable —
// escaped, one line, truncated — and only the question: the options live on
// the banner and the desk card.
func TestTheFeedLineShowsTheQuestionAsked(t *testing.T) {
	h, b, _, _, _ := notablesSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	askIn(t, b, "demo", id, "Which\nway?", "Left", "Right")
	list := feedListOf(t, get(h, "/activity", "bp_good").Body.String())
	if !strings.Contains(list, `class="feed-text">asked: Which way?</span>`) {
		t.Fatalf("the feed line does not show the question on one line; list %s", list)
	}
	if strings.Contains(list, "Left") || strings.Contains(list, "Options:") {
		t.Fatalf("the feed line shows the options; they live on the banner and the desk; list %s", list)
	}
}

// A huge question stays a contained one-liner in the feed too.
func TestTheFeedLineTruncatesAHugeQuestion(t *testing.T) {
	h, b, _, _, _ := notablesSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	askIn(t, b, "demo", id, strings.Repeat("x", 300), "Yes", "No")
	list := feedListOf(t, get(h, "/activity", "bp_good").Body.String())
	if !strings.Contains(list, strings.Repeat("x", 99)+"…") {
		t.Fatalf("the feed line does not truncate the huge question; list %s", list)
	}
	if strings.Contains(list, strings.Repeat("x", 100)) {
		t.Fatalf("the feed line carries the whole huge question; list %s", list)
	}
}
