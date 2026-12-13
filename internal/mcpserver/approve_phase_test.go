package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// approvedPhase is a board whose phase 1 a person has approved, holding S-1.
func approvedPhase(t *testing.T) (*board.Board, *mcp.ClientSession) {
	t.Helper()
	b, cs := connect(t)
	if _, err := b.AddPhase("demo", "tester", "One", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AddStory("demo", "tester", board.NewStory{Title: "Build", Phase: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ApprovePhase("demo", "tester", 1, []string{"S-1"}, nil); err != nil {
		t.Fatal(err)
	}
	return b, cs
}

func TestAddStoryOverMCPDoesNotTakeAFollowUpReason(t *testing.T) {
	b, cs := approvedPhase(t)
	args := map[string]any{"workspace": "demo", "title": "Found", "found_in": "S-1", "reasoning": "next to it",
		"follow_up_reason": "a gap"}
	refused(t, cs, "add_story", args)
	// Without the field, it is proposed as always, and the phase's count is untouched.
	delete(args, "follow_up_reason")
	got := use(t, cs, "add_story", args)
	if got["status"] != "proposed" {
		t.Fatalf("added %v", got)
	}
	if p, _ := b.Phase("demo", 1); p.Approval == nil || p.Approval.FollowUps != 0 {
		t.Fatalf("phase %+v", p.Approval)
	}
}

func TestBatchCannotSmuggleAFollowUpReasonOrAnApprovalThrough(t *testing.T) {
	b, cs := approvedPhase(t)
	rs := results(t, cs,
		action("add_story", map[string]any{"title": "Found", "found_in": "S-1", "reasoning": "x", "follow_up_reason": "a gap"}),
		action("add_bug_fix", map[string]any{"title": "Bug", "kind": "bug", "found_in": "S-1", "reasoning": "x",
			"after": "S-1", "fix": "f", "no_design_choice": true, "no_contract_change": true, "nothing_else": true,
			"follow_up_reason": "a gap"}),
		action("approve_phase", map[string]any{"phase": 1, "stories": []string{}}),
		action("withdraw_phase", map[string]any{"phase": 1}),
		action("update_phase", map[string]any{"number": 1, "approved": true}),
		action("update_story", map[string]any{"id": "S-1", "auto_build": true}))
	for i, r := range rs {
		if r["ok"] != false {
			t.Errorf("action %d went through: %v", i, r)
		}
	}
	if why, _ := rs[2]["error"].(string); !strings.Contains(why, "approve_phase") {
		t.Errorf("approve_phase answered %v", rs[2])
	}
	if p, _ := b.Phase("demo", 1); p.Approval == nil || p.Approval.FollowUps != 0 {
		t.Fatalf("phase %+v", p.Approval)
	}
	if got := order(t, b); len(got) != 1 {
		t.Fatalf("stories %v", got)
	}
}

func order(t *testing.T, b *board.Board) []string {
	t.Helper()
	ss, err := b.Stories("demo")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range ss {
		ids = append(ids, s.ID)
	}
	return ids
}
