package board_test

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// approveBoard is a workspace with phase 1 holding S-1 (proposed), S-2
// (backlog) and S-3 (proposed), and phase 2 holding S-4 (proposed).
func approveBoard(t *testing.T) *board.Board {
	t.Helper()
	b := newWorkspace(t)
	addPhase(t, b, "One")
	addPhase(t, b, "Two")
	for _, n := range []board.NewStory{
		{Title: "A", Phase: 1, Proposed: true, Reasoning: "first"},
		{Title: "B", Phase: 1},
		{Title: "C", Phase: 1, Proposed: true, Reasoning: "third"},
		{Title: "D", Phase: 2, Proposed: true, Reasoning: "fourth"},
	} {
		addStory(t, b, n)
	}
	return b
}

func intp(n int) *int { return &n }

func approve(t *testing.T, b *board.Board, phase int, ids []string, limit *int) board.Phase {
	t.Helper()
	p, err := b.ApprovePhase("demo", actor, phase, ids, limit)
	if err != nil {
		t.Fatalf("approve phase %d: %v", phase, err)
	}
	return p
}

func statusOf(t *testing.T, b *board.Board, id string) board.Story {
	t.Helper()
	s, err := b.Story("demo", id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestApprovingAPhaseMovesProposedStoriesToTheBacklogAndMarksAllOfThem(t *testing.T) {
	b := approveBoard(t)
	p := approve(t, b, 1, []string{"S-1", "S-2"}, nil)
	if p.Approval == nil || p.Approval.By != actor || p.Approval.At == "" || p.Approval.Limit != 10 || p.Approval.FollowUps != 0 {
		t.Fatalf("approval %+v", p.Approval)
	}
	for _, id := range []string{"S-1", "S-2"} {
		if s := statusOf(t, b, id); s.Status != board.Backlog || !s.AutoBuild {
			t.Errorf("%s: %+v", id, s)
		}
	}
	// Not named: untouched.
	if s := statusOf(t, b, "S-3"); s.Status != board.Proposed || s.AutoBuild {
		t.Errorf("S-3 changed: %+v", s)
	}
	// The ordinary status entry on the one that moved, none on the one that
	// was already in the backlog.
	log, _ := b.Log("demo", "S-1")
	last := log[len(log)-1]
	if last.Kind != "status" || last.From != board.Proposed || last.To != board.Backlog || last.Actor != actor {
		t.Errorf("S-1 last entry %+v", last)
	}
	for _, e := range mustLog(t, b, "S-2") {
		if e.Kind == "status" {
			t.Errorf("S-2 got a status entry %+v", e)
		}
	}
}

func mustLog(t *testing.T, b *board.Board, id string) []board.LogEntry {
	t.Helper()
	l, err := b.Log("demo", id)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestApprovingKeepsTheRankOfTheStories(t *testing.T) {
	b := approveBoard(t)
	before := order(t, b)
	approve(t, b, 1, []string{"S-1", "S-3"}, nil)
	wantOrder(t, b, before...)
}

func TestApprovingIsRefusedWholeWhenAnyStoryDoesNotQualify(t *testing.T) {
	b := approveBoard(t)
	addStory(t, b, board.NewStory{Title: "E", Phase: 1})
	if _, err := b.SetStatus("demo", actor, "S-5", board.StatusChange{To: board.InProgress}); err != nil {
		t.Fatal(err)
	}
	for name, ids := range map[string][]string{
		"another phase": {"S-1", "S-4"},
		"in progress":   {"S-1", "S-5"},
		"no such story": {"S-1", "S-99"},
	} {
		_, err := b.ApprovePhase("demo", actor, 1, ids, nil)
		wantKind(t, err, board.Conflict)
		if bad := ids[1]; !strings.Contains(err.Error(), bad) || strings.Contains(err.Error(), "S-1,") {
			t.Errorf("%s: error %q does not name %s alone", name, err, bad)
		}
		if s := statusOf(t, b, "S-1"); s.Status != board.Proposed || s.AutoBuild {
			t.Errorf("%s: S-1 changed %+v", name, s)
		}
		if p, _ := b.Phase("demo", 1); p.Approval != nil {
			t.Errorf("%s: phase marked approved", name)
		}
	}
}

func TestApprovingAStoryThatChangedSinceItWasShownIsRefused(t *testing.T) {
	b := approveBoard(t)
	if _, err := b.SetStatus("demo", actor, "S-3", board.StatusChange{To: board.Closed, Reason: "no longer needed"}); err != nil {
		t.Fatal(err)
	}
	_, err := b.ApprovePhase("demo", actor, 1, []string{"S-1", "S-3"}, nil)
	wantKind(t, err, board.Conflict)
	if s := statusOf(t, b, "S-1"); s.Status != board.Proposed {
		t.Fatalf("S-1 moved: %+v", s)
	}
}

func TestAPhaseCanBeApprovedForFollowUpsAloneWithAnEmptyList(t *testing.T) {
	b := approveBoard(t)
	p := approve(t, b, 1, nil, intp(3))
	if p.Approval == nil || p.Approval.Limit != 3 {
		t.Fatalf("approval %+v", p.Approval)
	}
	if s := statusOf(t, b, "S-1"); s.Status != board.Proposed {
		t.Fatalf("S-1 moved: %+v", s)
	}
}

func TestApprovingRefusesAClosedOrCompletePhaseAMissingPhaseAndABadLimit(t *testing.T) {
	b := approveBoard(t)
	closed := true
	if _, err := b.UpdatePhase("demo", actor, 2, board.PhasePatch{Closed: &closed}); err != nil {
		t.Fatal(err)
	}
	_, err := b.ApprovePhase("demo", actor, 2, nil, nil)
	wantKind(t, err, board.Conflict)
	_, err = b.ApprovePhase("demo", actor, 9, nil, nil)
	wantKind(t, err, board.NotFound)
	for _, l := range []int{-1, 101} {
		_, err = b.ApprovePhase("demo", actor, 1, nil, intp(l))
		wantKind(t, err, board.Invalid)
	}

	// A phase whose stories are all complete.
	b3 := newWorkspace(t)
	addPhase(t, b3, "Done")
	addStory(t, b3, board.NewStory{Title: "X", Phase: 1})
	for _, to := range []board.StatusChange{{To: board.InProgress}, {To: board.InReview}, {To: board.Merged, Commit: "c9"}} {
		if _, err := b3.SetStatus("demo", actor, "S-1", to); err != nil {
			t.Fatal(err)
		}
	}
	_, err = b3.ApprovePhase("demo", actor, 1, nil, nil)
	wantKind(t, err, board.Conflict)
}

func TestApprovingAgainStartsTheFollowUpCountAfresh(t *testing.T) {
	b := approveBoard(t)
	approve(t, b, 1, []string{"S-1"}, intp(1))
	followUp(t, b, "S-1", "turned up one")
	if p, _ := b.Phase("demo", 1); p.Approval.FollowUps != 1 {
		t.Fatalf("count %+v", p.Approval)
	}
	p := approve(t, b, 1, []string{"S-3"}, intp(2))
	if p.Approval.FollowUps != 0 || p.Approval.Limit != 2 {
		t.Fatalf("approval %+v", p.Approval)
	}
}

func TestWithdrawingStopsFollowUpsAndKeepsTheMarksAlreadyMade(t *testing.T) {
	b := approveBoard(t)
	approve(t, b, 1, []string{"S-1"}, nil)
	p, err := b.WithdrawPhase("demo", actor, 1)
	if err != nil || p.Approval != nil {
		t.Fatalf("withdraw: %+v, %v", p, err)
	}
	if s := statusOf(t, b, "S-1"); !s.AutoBuild || s.Status != board.Backlog {
		t.Fatalf("S-1 %+v", s)
	}
	if s := followUp(t, b, "S-1", "after withdrawal"); s.Status != board.Proposed {
		t.Fatalf("follow-up %+v", s)
	}
	_, err = b.WithdrawPhase("demo", actor, 1)
	wantKind(t, err, board.Conflict)
	_, err = b.WithdrawPhase("demo", actor, 9)
	wantKind(t, err, board.NotFound)
}

func TestApprovingAndWithdrawingAreLoggedOnThePhase(t *testing.T) {
	b := approveBoard(t)
	approve(t, b, 1, []string{"S-1"}, nil)
	if _, err := b.WithdrawPhase("demo", actor, 1); err != nil {
		t.Fatal(err)
	}
	l, err := b.PhaseLog("demo", 1)
	if err != nil || len(l) != 2 || l[0].Actor != actor || !strings.Contains(l[0].Text, "pproved") || !strings.Contains(l[1].Text, "ithdrew") {
		t.Fatalf("log %+v, %v", l, err)
	}
}

func followUp(t *testing.T, b *board.Board, foundIn, why string) board.Story {
	t.Helper()
	s, err := b.AddStory("demo", actor, board.NewStory{Title: "Found on the way", FoundIn: foundIn, FollowUp: why})
	if err != nil {
		t.Fatalf("follow-up: %v", err)
	}
	return s
}

func TestAFollowUpInAnApprovedPhaseGoesStraightIntoTheBacklogMarkedAndLogged(t *testing.T) {
	b := approveBoard(t)
	approve(t, b, 1, []string{"S-1"}, nil)
	s := followUp(t, b, "S-1", "a test was missing")
	if s.Status != board.Backlog || !s.AutoBuild || s.Phase != 1 || s.FoundIn != "S-1" {
		t.Fatalf("follow-up %+v", s)
	}
	// With no place given it ranks right after the story it was found in.
	ids := order(t, b)
	if i := slices.Index(ids, "S-1"); ids[i+1] != s.ID {
		t.Fatalf("order %v", ids)
	}
	l := mustLog(t, b, s.ID)
	if len(l) != 1 || l[0].Kind != "decision" || l[0].Actor != actor || l[0].Reason != "a test was missing" {
		t.Fatalf("log %+v", l)
	}
	if p, _ := b.Phase("demo", 1); p.Approval.FollowUps != 1 {
		t.Fatalf("count %+v", p.Approval)
	}
}

func TestAFollowUpMayBePlacedWhereTheCallerSays(t *testing.T) {
	b := approveBoard(t)
	approve(t, b, 1, nil, nil)
	s, err := b.AddStory("demo", actor, board.NewStory{Title: "Found", FoundIn: "S-1", FollowUp: "why",
		Position: board.Position{After: "S-2"}})
	if err != nil || s.Status != board.Backlog {
		t.Fatalf("%+v, %v", s, err)
	}
	ids := order(t, b)
	if i := slices.Index(ids, "S-2"); ids[i+1] != s.ID {
		t.Fatalf("order %v", ids)
	}
}

func TestFollowUpsStopAtTheLimitAndAreProposedAfterIt(t *testing.T) {
	b := approveBoard(t)
	approve(t, b, 1, []string{"S-1"}, intp(2))
	for i := range 2 {
		if s := followUp(t, b, "S-1", "within the limit"); s.Status != board.Backlog {
			t.Fatalf("follow-up %d: %+v", i, s)
		}
	}
	s := followUp(t, b, "S-1", "one too many")
	if s.Status != board.Proposed || s.AutoBuild {
		t.Fatalf("over the limit: %+v", s)
	}
	// Never lost: it is on the board with its reason logged.
	l := mustLog(t, b, s.ID)
	if len(l) != 1 || l[0].Reason != "one too many" || !strings.HasPrefix(l[0].Text, "Proposed") {
		t.Fatalf("log %+v", l)
	}
	if p, _ := b.Phase("demo", 1); p.Approval.FollowUps != 2 {
		t.Fatalf("count %+v", p.Approval)
	}
}

func TestALimitOfZeroLetsNoFollowUpThrough(t *testing.T) {
	b := approveBoard(t)
	approve(t, b, 1, []string{"S-1"}, intp(0))
	if s := followUp(t, b, "S-1", "none allowed"); s.Status != board.Proposed {
		t.Fatalf("follow-up %+v", s)
	}
}

func TestAFollowUpOutsideAnApprovedPhaseIsProposed(t *testing.T) {
	b := approveBoard(t)
	approve(t, b, 1, []string{"S-1"}, nil)
	for _, found := range []string{"S-4"} { // phase 2 is not approved
		s := followUp(t, b, found, "not in an approved phase")
		if s.Status != board.Proposed || s.AutoBuild {
			t.Fatalf("follow-up %+v", s)
		}
	}
	// A story in no phase at all.
	addStory(t, b, board.NewStory{Title: "Loose"})
	if s := followUp(t, b, "S-5", "no phase"); s.Status != board.Proposed {
		t.Fatalf("follow-up %+v", s)
	}
}

func TestAFollowUpInAPhaseClosedAfterApprovalIsProposed(t *testing.T) {
	b := approveBoard(t)
	approve(t, b, 1, []string{"S-1"}, nil)
	closed := true
	if _, err := b.UpdatePhase("demo", actor, 1, board.PhasePatch{Closed: &closed}); err != nil {
		t.Fatal(err)
	}
	s, err := b.AddStory("demo", actor, board.NewStory{Title: "Found", FoundIn: "S-1", FollowUp: "late"})
	if err != nil || s.Status != board.Proposed {
		t.Fatalf("%+v, %v", s, err)
	}
}

func TestAFollowUpNeedsAFoundInStoryAndNamesNoOtherPhase(t *testing.T) {
	b := approveBoard(t)
	approve(t, b, 1, nil, nil)
	_, err := b.AddStory("demo", actor, board.NewStory{Title: "Found", FollowUp: "why"})
	wantKind(t, err, board.Invalid)
	_, err = b.AddStory("demo", actor, board.NewStory{Title: "Found", FoundIn: "S-1", FollowUp: "why", Phase: 2})
	wantKind(t, err, board.Conflict)
	_, err = b.AddStory("demo", actor, board.NewStory{Title: "Found", FoundIn: "S-99", FollowUp: "why"})
	wantKind(t, err, board.NotFound)
	if got := order(t, b); len(got) != 4 {
		t.Fatalf("a refused follow-up was added: %v", got)
	}
}

func TestTwoFollowUpsAtOnceCannotBothPassTheLastPlace(t *testing.T) {
	b := approveBoard(t)
	approve(t, b, 1, nil, intp(1))
	var wg sync.WaitGroup
	got := make(chan string, 3)
	// Each asks for its own place, so none is turned away for a taken gap.
	for _, after := range []string{"S-1", "S-2", "S-3"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := b.AddStory("demo", actor, board.NewStory{Title: "Found", FoundIn: "S-1", FollowUp: "racing",
				Position: board.Position{After: after}})
			if err != nil {
				got <- "error: " + err.Error()
				return
			}
			got <- s.Status
		}()
	}
	wg.Wait()
	close(got)
	counts := map[string]int{}
	for s := range got {
		counts[s]++
	}
	if counts[board.Backlog] != 1 || counts[board.Proposed] != 2 {
		t.Fatalf("outcomes %v", counts)
	}
}

func TestApprovalAndFollowUpsReachTheJobList(t *testing.T) {
	b := approveBoard(t)
	var changes []board.Change
	var mu sync.Mutex
	b.OnChange(func(c board.Change) { mu.Lock(); changes = append(changes, c); mu.Unlock() })
	approve(t, b, 1, []string{"S-1"}, nil)
	s := followUp(t, b, "S-1", "found")
	jobs, err := b.Jobs("demo", "prog")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, j := range jobs.Build {
		ids = append(ids, j.Story)
	}
	if !slices.Equal(ids, []string{"S-1", s.ID}) {
		t.Fatalf("jobs %v", ids)
	}
	has := func(c board.Change) bool { return slices.Contains(changes, c) }
	for _, want := range []board.Change{{"demo", board.KindStory, "S-1"}, {"demo", board.KindPhase, "1"}, {"demo", board.KindStory, s.ID}} {
		if !has(want) {
			t.Errorf("no change %+v in %v", want, changes)
		}
	}
}

func TestAFollowUpThatMayNotGoAheadIsProposedInTheFoundInStorysOpenPhase(t *testing.T) {
	b := approveBoard(t)
	// Not approved: phase 2.
	notApproved := followUp(t, b, "S-4", "not approved")
	// Over the limit: phase 1.
	approve(t, b, 1, []string{"S-1"}, intp(0))
	over := followUp(t, b, "S-1", "over the limit")
	for _, s := range []board.Story{notApproved, over} {
		if s.Status != board.Proposed {
			t.Fatalf("%+v", s)
		}
	}
	if notApproved.Phase != 2 || over.Phase != 1 {
		t.Fatalf("phases %d and %d", notApproved.Phase, over.Phase)
	}
	// Approving again with its id lets it go ahead.
	approve(t, b, 1, []string{over.ID}, nil)
	if s := statusOf(t, b, over.ID); s.Status != board.Backlog || !s.AutoBuild {
		t.Fatalf("%+v", s)
	}
}

func TestAProposedFollowUpNamingItsOwnPhaseKeepsIt(t *testing.T) {
	b := approveBoard(t)
	s, err := b.AddStory("demo", actor, board.NewStory{Title: "Found", FoundIn: "S-1", FollowUp: "why", Phase: 2})
	if err != nil || s.Status != board.Proposed || s.Phase != 2 {
		t.Fatalf("%+v, %v", s, err)
	}
}

func TestAProposedFollowUpFoundInAClosedPhaseHasNoPhaseAndIsNotRefused(t *testing.T) {
	b := approveBoard(t)
	closed := true
	if _, err := b.UpdatePhase("demo", actor, 1, board.PhasePatch{Closed: &closed}); err != nil {
		t.Fatal(err)
	}
	s := followUp(t, b, "S-1", "late")
	if s.Status != board.Proposed || s.Phase != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestAFollowUpFoundInAStoryWithNoPhaseIsProposedInNoPhaseAndLeavesTheWorkspaceIntact(t *testing.T) {
	b := newWorkspace(t)
	addStory(t, b, board.NewStory{Title: "Loose"})
	s, err := b.AddStory("demo", actor, board.NewStory{Title: "Found", FoundIn: "S-1", FollowUp: "a gap"})
	if err != nil {
		t.Fatalf("follow-up: %v", err)
	}
	if s.ID != "S-2" || s.Status != board.Proposed || s.Phase != 0 || s.AutoBuild {
		t.Fatalf("%+v", s)
	}
	l := mustLog(t, b, s.ID)
	if len(l) != 1 || l[0].Reason != "a gap" {
		t.Fatalf("log %+v", l)
	}
	// Nothing was left half-done: the next story and log ids follow on.
	next := addStory(t, b, board.NewStory{Title: "Next"})
	if next.ID != "S-3" {
		t.Fatalf("next story %s", next.ID)
	}
	n, err := b.AddLogEntry("demo", actor, next.ID, board.NewLogEntry{Kind: "note", Text: "x"})
	if err != nil || n.ID != "L-2" {
		t.Fatalf("next log %+v, %v", n, err)
	}
}
