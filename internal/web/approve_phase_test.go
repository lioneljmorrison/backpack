package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

func TestThePhasePageListsWhatWouldBeApprovedWithOneButtonSendingExactlyThose(t *testing.T) {
	h, b := withDemo(t)
	must[board.Phase](t)(b.AddPhase("demo", "tester", "Foundations", ""))
	one := story(t, b, board.NewStory{Title: "Pour footings", Phase: 1, Proposed: true, Reasoning: "first"})
	two := story(t, b, board.NewStory{Title: "Lay the slab", Phase: 1})
	three := story(t, b, board.NewStory{Title: "Frame the walls", Phase: 1})
	story(t, b, board.NewStory{Title: "Unphased chore", Proposed: true, Reasoning: "x"})
	must[board.Story](t)(b.SetStatus("demo", "tester", three.ID, board.StatusChange{To: board.InProgress, Branch: "feature/x"}))

	w := get(h, "/w/demo/phases/1", "bp_good")
	wantPage(t, w, `action="/w/demo/phases/1/approve"`, "Approve and build",
		`name="id" value="`+one.ID+`"`, `name="id" value="`+two.ID+`"`)
	page := w.Body.String()
	if strings.Contains(page, `name="id" value="`+three.ID+`"`) {
		t.Errorf("the approval offers %s, which is in progress", three.ID)
	}
	if strings.Contains(page, "Withdraw") {
		t.Error("an unapproved phase offers to withdraw")
	}
}

func TestApprovingFromThePhasePageMovesTheShownStoriesAndShowsTheApproval(t *testing.T) {
	h, b := withDemo(t)
	must[board.Phase](t)(b.AddPhase("demo", "tester", "Foundations", ""))
	one := story(t, b, board.NewStory{Title: "Pour footings", Phase: 1, Proposed: true, Reasoning: "first"})
	page := act(t, h, "/w/demo/phases/1/approve", url.Values{"id": {one.ID}, "follow_up_limit": {"3"}}, "/w/demo/phases/1")
	got := must[board.Story](t)(b.Story("demo", one.ID))
	if got.Status != board.Backlog || !got.AutoBuild {
		t.Fatalf("story %+v", got)
	}
	for _, shown := range []string{"Approved by tester", "0 of 3 follow-up stories", "Withdraw"} {
		if !strings.Contains(page, shown) {
			t.Errorf("page does not show %q", shown)
		}
	}
}

func TestApprovingFromThePhasePageShowsTheBoardsRefusalWhenAStoryChanged(t *testing.T) {
	h, b := withDemo(t)
	must[board.Phase](t)(b.AddPhase("demo", "tester", "Foundations", ""))
	one := story(t, b, board.NewStory{Title: "Pour footings", Phase: 1, Proposed: true, Reasoning: "first"})
	must[board.Story](t)(b.SetStatus("demo", "tester", one.ID, board.StatusChange{To: board.Closed, Reason: "dropped"}))
	page := act(t, h, "/w/demo/phases/1/approve", url.Values{"id": {one.ID}}, "/w/demo/phases/1")
	if !strings.Contains(page, one.ID) || !strings.Contains(page, "nothing was approved") {
		t.Fatal("the refusal is not shown")
	}
	if p := must[board.Phase](t)(b.Phase("demo", 1)); p.Approval != nil {
		t.Fatalf("approved %+v", p.Approval)
	}
}

func TestAPhaseWithABadLimitIsNotApprovedFromThePage(t *testing.T) {
	h, b := withDemo(t)
	must[board.Phase](t)(b.AddPhase("demo", "tester", "Foundations", ""))
	page := act(t, h, "/w/demo/phases/1/approve", url.Values{"follow_up_limit": {"many"}}, "/w/demo/phases/1")
	if !strings.Contains(page, "follow_up_limit") {
		t.Fatal("the refusal is not shown")
	}
}

func TestWithdrawingFromThePhasePageClearsTheApproval(t *testing.T) {
	h, b := withDemo(t)
	must[board.Phase](t)(b.AddPhase("demo", "tester", "Foundations", ""))
	must[board.Phase](t)(b.ApprovePhase("demo", "tester", 1, nil, nil))
	page := act(t, h, "/w/demo/phases/1/withdraw", url.Values{}, "/w/demo/phases/1")
	if p := must[board.Phase](t)(b.Phase("demo", 1)); p.Approval != nil {
		t.Fatalf("still approved %+v", p.Approval)
	}
	if strings.Contains(page, "Withdraw") {
		t.Error("a withdrawn phase offers to withdraw")
	}
}
