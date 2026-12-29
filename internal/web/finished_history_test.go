package web

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// keepFinishedRun writes a story's work-lines file and its record as a run
// spread over time leaves them, from "minute|agent|kind|text" strings. The
// agents, models and lines are invented.
func keepFinishedRun(t *testing.T, dir, id string, specs ...string) {
	t.Helper()
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	var sb strings.Builder
	for _, s := range specs {
		p := strings.SplitN(s, "|", 4)
		after, err := time.ParseDuration(p[0] + "m")
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(board.WorkLine{Actor: "prog", AgentID: p[1], Kind: p[2], Text: p[3], At: start.Add(after).Format(time.RFC3339)})
		if err != nil {
			t.Fatal(err)
		}
		sb.Write(append(data, '\n'))
	}
	for name, data := range map[string]string{
		"stream-demo-" + id:    sb.String(),
		"streamrec-demo-" + id: fmt.Sprintf(`{"appended":%d}`, len(specs)),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// A finished story's page still says which model did each job, how long it
// took and how it ended, once its lines are gone.
func TestAFinishedStorysPageKeepsItsAttempts(t *testing.T) {
	for name, finish := range map[string][]board.StatusChange{
		"merged": {{To: board.InReview, PRURL: "https://example.invalid/pr/1"}, {To: board.Merged}},
		"closed": {{To: board.Closed, Reason: "Not needed"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := runSite(t)
			id := heldStoryIn(t, f.b, "demo", "Export a board")
			keepFinishedRun(t, f.dir, id,
				"0|checker|step|opencode is running the check_tests job on vendor/nemotron-3.5",
				"17|checker|failure|Checked the tests in 17 min with nemotron-3.5: the answer could not be used (not JSON)",
				"17|checker|step|Trying another model: gpt-6.2-sol, second attempt",
				"26|checker|result|Checked the tests in 9 min with gpt-6.2-sol",
			)
			for _, c := range finish {
				if _, err := f.b.SetStatus("demo", "prog", id, c); err != nil {
					t.Fatal(err)
				}
			}
			ls, err := f.b.ReadWorkLines("demo", id)
			if err != nil || len(ls) != 0 {
				t.Fatalf("%d lines are left, %v; want none", len(ls), err)
			}
			says(t, "the story's page", f.page(t, "/w/demo/stories/"+id, "", 0),
				"attempts: checking the tests with nemotron-3.5 failed after 17m0s, checking the tests with gpt-6.2-sol done in 9m0s")
		})
	}
}
