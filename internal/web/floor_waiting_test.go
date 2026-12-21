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

// Several stories wait at once: the count names every one, the banner
// carries the first, and the rest stay reachable on the desk — none is
// silently hidden. The asked times share a second, so the first is the
// story with the lower id, whatever order the board read them in.
func TestTheFloorBannerCountsEveryWaitingStory(t *testing.T) {
	h, b := floorSite(t)
	first := heldStoryIn(t, b, "demo", "First")
	second := heldStoryIn(t, b, "demo", "Second")
	askIn(t, b, "demo", second, "Now what?", "Yes", "No")
	askIn(t, b, "demo", first, "Which way?", "Left", "Right")
	banner := bannerOf(t, get(h, "/", "bp_good").Body.String())
	if !strings.Contains(banner, `<strong>2</strong>`) || !strings.Contains(banner, "stories waiting on you") {
		t.Fatalf("the banner does not count both waiting stories; banner %s", banner)
	}
	if !strings.Contains(banner, "Which way?") {
		t.Fatalf("the banner hides the first waiting story; banner %s", banner)
	}
	// The banner's markup carries the whole waiting list as JSON for the
	// live re-read — the count needs it — so the absence check reads the
	// visible markup only, up to the payload: the second story must not be
	// shown as an item, wherever the desk carries it alone.
	visible := banner
	if i := strings.Index(banner, "<script"); i >= 0 {
		visible = banner[:i]
	}
	if strings.Contains(visible, "Now what?") {
		t.Fatalf("the banner shows a story the desk should carry alone; banner %s", banner)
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
