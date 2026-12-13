package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Fixtures are invented.

func asked(t *testing.T, b *board.Board) (board.Story, string) {
	t.Helper()
	s := story(t, b, board.NewStory{Title: "Pick a scheduler"})
	s = must[board.Story](t)(b.AskQuestion("demo", "agent", s.ID, board.NewQuestion{Text: "Queue or <b>cron</b>?", Options: []string{"Queue", "Cron job"}}))
	return s, "/w/demo/stories/" + s.ID
}

func TestTheStoryPageShowsAnOpenQuestionWithAButtonPerOptionAndATextBox(t *testing.T) {
	h, b := withDemo(t)
	s, page := asked(t, b)
	body := get(h, page, "bp_good").Body.String()
	for _, want := range []string{
		`action="/w/demo/stories/` + s.ID + `/answer"`,
		`name="question" value="` + s.Question.ID + `"`,
		`name="option" value="0"`, `name="option" value="1"`, `>Queue<`, `>Cron job<`,
		`<textarea name="text"`,
		`Queue or &lt;b&gt;cron&lt;/b&gt;?`, // escaped
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestAnAnswerFromTheStoryPageIsLoggedAsGivenThere(t *testing.T) {
	h, b := withDemo(t)
	s, page := asked(t, b)
	shown := act(t, h, page+"/answer", url.Values{"question": {s.Question.ID}, "option": {"1"}}, page)
	got := must[board.Story](t)(b.Story("demo", s.ID))
	if got.Status != board.Backlog || got.Question.Answer != "Cron job" || got.Question.AnsweredBy != "tester" {
		t.Fatalf("story %+v", got)
	}
	log := must[[]board.LogEntry](t)(b.Log("demo", s.ID))
	if d := log[len(log)-2]; d.Kind != "decision" || d.Reason != "Answered on the story page" {
		t.Fatalf("decision %+v", d)
	}
	for _, want := range []string{"Answered", "Cron job", "tester"} {
		if !strings.Contains(shown, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(shown, `name="option"`) {
		t.Error("an answered question still offers buttons")
	}
}

func TestAFreeTextAnswerFromTheStoryPage(t *testing.T) {
	h, b := withDemo(t)
	s, page := asked(t, b)
	act(t, h, page+"/answer", url.Values{"question": {s.Question.ID}, "text": {"  Neither  "}}, page)
	if got := must[board.Story](t)(b.Story("demo", s.ID)); got.Question.Answer != "Neither" {
		t.Fatalf("answer %q", got.Question.Answer)
	}
}

func TestAStaleOrEmptyAnswerShowsWhyAndChangesNothing(t *testing.T) {
	h, b := withDemo(t)
	s, page := asked(t, b)
	shown := act(t, h, page+"/answer", url.Values{"question": {"old"}, "option": {"0"}}, page)
	if !strings.Contains(shown, `class="error"`) || status(t, b, s.ID) != board.OnHold {
		t.Fatal("a stale answer was not refused on the page")
	}
	shown = act(t, h, page+"/answer", url.Values{"question": {s.Question.ID}}, page)
	if !strings.Contains(shown, `class="error"`) || status(t, b, s.ID) != board.OnHold {
		t.Fatal("an empty answer was not refused on the page")
	}
	shown = act(t, h, page+"/answer", url.Values{"question": {s.Question.ID}, "option": {"x"}}, page)
	if !strings.Contains(shown, `class="error"`) || status(t, b, s.ID) != board.OnHold {
		t.Fatal("a bad option was not refused on the page")
	}
}

func TestAQuestionNoLongerNeededSaysSoAndOffersNoAnswer(t *testing.T) {
	h, b := withDemo(t)
	s, page := asked(t, b)
	must[board.Story](t)(b.SetStatus("demo", "tester", s.ID, board.StatusChange{To: board.Backlog}))
	body := get(h, page, "bp_good").Body.String()
	if !strings.Contains(body, "No longer needed") || strings.Contains(body, `name="option"`) {
		t.Fatalf("page:\n%s", body)
	}
}

func TestAStoryOnHoldForAQuestionStillOffersItsMoves(t *testing.T) {
	h, b := withDemo(t)
	s, page := asked(t, b)
	wantPage(t, get(h, page, "bp_good"), `action="/w/demo/stories/`+s.ID+`/status"`, `value="backlog"`)
}

func TestTheBoardNamesAStoryWaitingOnAnAnswer(t *testing.T) {
	h, b := withDemo(t)
	asked(t, b)
	wantPage(t, get(h, "/w/demo", "bp_good"), "Pick a scheduler")
}
