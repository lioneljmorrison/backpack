package mcpserver_test

import (
	"strings"
	"testing"
)

func TestAStoryEffortIsSetReadAndClearedOverMCP(t *testing.T) {
	_, cs := connect(t)
	use(t, cs, "add_story", map[string]any{"workspace": "demo", "title": "Sized", "effort": 3, "reasoning": "r"})
	use(t, cs, "add_story", map[string]any{"workspace": "demo", "title": "Unsized", "reasoning": "r"})
	if s := readStory(t, cs, "S-1"); s["effort"] != float64(3) {
		t.Fatalf("story %v", s)
	}
	if s := readStory(t, cs, "S-2"); hasKey(s, "effort") {
		t.Fatalf("a story with no number shows one: %v", s)
	}
	got := use(t, cs, "update_story", map[string]any{"workspace": "demo", "id": "S-1", "effort": 0})
	if c, _ := got["changed"].([]any); len(c) != 1 || c[0] != "effort" {
		t.Fatalf("answer %v", got)
	}
	if s := readStory(t, cs, "S-1"); hasKey(s, "effort") {
		t.Fatalf("cleared, still shows: %v", s)
	}
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"add_story", map[string]any{"workspace": "demo", "title": "X", "effort": 4, "reasoning": "r"}},
		{"update_story", map[string]any{"workspace": "demo", "id": "S-1", "effort": 4}},
	} {
		if msg := refused(t, cs, c.tool, c.args); !strings.Contains(msg, "effort") {
			t.Fatalf("%s: %s", c.tool, msg)
		}
	}
}

func TestABugFixCarriesItsEffort(t *testing.T) {
	_, cs := connect(t)
	use(t, cs, "add_story", map[string]any{"workspace": "demo", "title": "Export", "reasoning": "r"})
	use(t, cs, "add_bug_fix", map[string]any{"workspace": "demo", "title": "Crash", "kind": "bug", "found_in": "S-1",
		"after": "S-1", "reasoning": "r", "effort": 13, "fix": "check for nil",
		"no_design_choice": true, "no_contract_change": true, "nothing_else": true})
	if s := readStory(t, cs, "S-2"); s["effort"] != float64(13) {
		t.Fatalf("story %v", s)
	}
}

func hasKey(m map[string]any, k string) bool {
	_, ok := m[k]
	return ok
}
