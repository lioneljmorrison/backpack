package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// between is the part of page from the first start to the next end.
func between(t *testing.T, page, start, end string) string {
	t.Helper()
	i := strings.Index(page, start)
	if i < 0 {
		t.Fatalf("page has no %q", start)
	}
	j := strings.Index(page[i:], end)
	if j < 0 {
		t.Fatalf("page has no %q after %q", end, start)
	}
	return page[i : i+j]
}

// wantEffort checks that part holds a tag reading exactly want.
func wantEffort(t *testing.T, part, want string) {
	t.Helper()
	if !strings.Contains(part, ">"+want+"<") {
		t.Errorf("want %q in:\n%s", want, part)
	}
}

func TestABoardCardNamesItsEffortAndABigOneSaysItShouldBeSplit(t *testing.T) {
	h, b := withDemo(t)
	for n, want := range map[int]string{
		1: "Effort 1", 5: "Effort 5",
		8: "Effort 8, should be split", 13: "Effort 13, should be split",
	} {
		s := story(t, b, board.NewStory{Title: "Sized", Effort: n})
		page := get(h, "/w/demo", "bp_good").Body.String()
		wantEffort(t, between(t, page, `data-id="`+s.ID+`"`, "</article>"), want)
	}
}

func TestEveryPlaceAProposalIsApprovedNamesItsEffort(t *testing.T) {
	h, b := withDemo(t)
	must[board.Phase](t)(b.AddPhase("demo", "tester", "Foundations", ""))
	loose := story(t, b, board.NewStory{Title: "Loose", Effort: 8, Proposed: true, Reasoning: "x"})
	phased := story(t, b, board.NewStory{Title: "Phased", Effort: 3, Phase: 1, Proposed: true, Reasoning: "x"})

	home := get(h, "/w/demo", "bp_good").Body.String()
	approve := between(t, home, `id="approve"`, "</form>")
	wantEffort(t, between(t, approve, `value="`+loose.ID+`"`, "</label>"), "Effort 8, should be split")
	wantEffort(t, between(t, approve, `value="`+phased.ID+`"`, "</label>"), "Effort 3")

	phase := get(h, "/w/demo/phases/1", "bp_good").Body.String()
	form := between(t, phase, `action="/w/demo/phases/1/approve"`, "</form>")
	wantEffort(t, between(t, form, `value="`+phased.ID+`"`, "</p>"), "Effort 3")

	desk := get(h, "/desk", "bp_good").Body.String()
	wantEffort(t, between(t, desk, `class="desk-item story"`, "</article>"), "Effort 8, should be split")

	own := get(h, "/w/demo/stories/"+loose.ID, "bp_good").Body.String()
	wantEffort(t, between(t, own, `<div class="tags">`, "</div>"), "Effort 8, should be split")
}

func TestThePhasePagesListsNameEachStorysEffort(t *testing.T) {
	h, b := withDemo(t)
	must[board.Phase](t)(b.AddPhase("demo", "tester", "Foundations", ""))
	left := story(t, b, board.NewStory{Title: "Left", Effort: 2, Phase: 1})
	done := story(t, b, board.NewStory{Title: "Done", Effort: 13, Phase: 1})
	loose := story(t, b, board.NewStory{Title: "Loose", Effort: 5})
	for _, c := range []board.StatusChange{{To: board.InProgress, Branch: "feature/x"}, {To: board.InReview, PRURL: "https://example.invalid/pr/1"}, {To: board.Merged, Commit: "abc123"}} {
		must[board.Story](t)(b.SetStatus("demo", "tester", done.ID, c))
	}

	page := get(h, "/w/demo/phases/1", "bp_good").Body.String()
	wantEffort(t, between(t, between(t, page, "What is left", "Done ("), `/stories/`+left.ID+`"`, "</a>"), "Effort 2")
	wantEffort(t, between(t, between(t, page, "Done (", "Add stories"), `/stories/`+done.ID+`"`, "</a>"), "Effort 13, should be split")
	wantEffort(t, between(t, between(t, page, "Add stories", "</form>"), `value="`+loose.ID+`"`, "</label>"), "Effort 5")
}

func TestAStoryWithNoEffortShowsNoNumberAnywhere(t *testing.T) {
	h, b := withDemo(t)
	must[board.Phase](t)(b.AddPhase("demo", "tester", "Foundations", ""))
	s := story(t, b, board.NewStory{Title: "Unsized", Proposed: true, Reasoning: "x"})
	story(t, b, board.NewStory{Title: "Unsized too", Phase: 1, Proposed: true, Reasoning: "x"})

	for _, path := range []string{"/w/demo", "/w/demo/stories/" + s.ID, "/w/demo/phases/1", "/desk"} {
		page := get(h, path, "bp_good").Body.String()
		if strings.Contains(page, "tag effort") || strings.Contains(page, "Effort 0") {
			t.Errorf("%s shows an effort for a story with none", path)
		}
	}
}

// offered checks a form's effort field offers none and the scale, no more,
// with the chosen value selected.
func offered(t *testing.T, form, chosen string) {
	t.Helper()
	field := between(t, form, `name="effort"`, "</select>")
	if n := strings.Count(field, "<option"); n != 7 {
		t.Errorf("%d options, want none and the six numbers:\n%s", n, field)
	}
	for _, v := range []string{"", "1", "2", "3", "5", "8", "13"} {
		option := `<option value="` + v + `">`
		if v == chosen && v != "" {
			option = `<option value="` + v + `" selected>`
		}
		// None carries no mark: a select shows its first option by default.
		if !strings.Contains(field, option) {
			t.Errorf("no %s in:\n%s", option, field)
		}
	}
}

func TestAStoryCanBeAddedWithAnEffortOrWithoutOne(t *testing.T) {
	h, b := withDemo(t)
	offered(t, get(h, "/w/demo/stories/new", "bp_good").Body.String(), "")

	for i, v := range []string{"5", ""} {
		id := []string{"S-1", "S-2"}[i]
		act(t, h, "/w/demo/stories", url.Values{"title": {"New"}, "effort": {v}}, "/w/demo/stories/"+id)
	}
	if got := must[board.Story](t)(b.Story("demo", "S-1")).Effort; got != 5 {
		t.Errorf("effort %d, want 5", got)
	}
	if got := must[board.Story](t)(b.Story("demo", "S-2")).Effort; got != 0 {
		t.Errorf("effort %d, want none", got)
	}
}

func TestAStorysEffortCanBeSetAndClearedOnItsPage(t *testing.T) {
	h, b := withDemo(t)
	s := story(t, b, board.NewStory{Title: "Sized"})
	back := "/w/demo/stories/" + s.ID
	offered(t, between(t, get(h, back, "bp_good").Body.String(), `action="`+back+`/effort"`, "</form>"), "")

	page := act(t, h, back+"/effort", url.Values{"effort": {"8"}}, back)
	offered(t, between(t, page, `action="`+back+`/effort"`, "</form>"), "8")
	if got := must[board.Story](t)(b.Story("demo", s.ID)).Effort; got != 8 {
		t.Fatalf("effort %d, want 8", got)
	}

	act(t, h, back+"/effort", url.Values{"effort": {""}}, back)
	if got := must[board.Story](t)(b.Story("demo", s.ID)).Effort; got != 0 {
		t.Fatalf("effort %d, want none", got)
	}
}

func TestAnEffortOffTheScaleIsRefusedOnBothForms(t *testing.T) {
	h, b := withDemo(t)
	s := story(t, b, board.NewStory{Title: "Sized", Effort: 3})
	back := "/w/demo/stories/" + s.ID
	for _, v := range []string{"4", "big"} {
		page := act(t, h, back+"/effort", url.Values{"effort": {v}}, back)
		if !strings.Contains(page, `class="error"`) {
			t.Errorf("%q was not refused on the story page", v)
		}
		page = act(t, h, "/w/demo/stories", url.Values{"title": {"New"}, "effort": {v}}, "/w/demo/stories/new")
		if !strings.Contains(page, `class="error"`) {
			t.Errorf("%q was not refused on the add form", v)
		}
	}
	if got := must[board.Story](t)(b.Story("demo", s.ID)).Effort; got != 3 {
		t.Errorf("effort %d, want it left at 3", got)
	}
	if n := len(must[[]board.Story](t)(b.Stories("demo"))); n != 1 {
		t.Errorf("%d stories, want only the first", n)
	}
}

// A body that cannot be read would otherwise look like "none" and clear the
// number.
func TestAMalformedEffortFormDoesNotClearTheNumber(t *testing.T) {
	h, b := withDemo(t)
	s := story(t, b, board.NewStory{Title: "Sized", Effort: 3})
	back := "/w/demo/stories/" + s.ID

	r := httptest.NewRequest("POST", "http://"+host+back+"/effort", strings.NewReader("effort=%zz"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.AddCookie(&http.Cookie{Name: cookieName, Value: "bp_good"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	wantRedirect(t, w, back)
	if got := must[board.Story](t)(b.Story("demo", s.ID)).Effort; got != 3 {
		t.Errorf("effort %d, want it left at 3", got)
	}
}
