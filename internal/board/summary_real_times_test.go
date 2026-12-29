package board_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// --- S-177: a merged story's log says how long its stages really ran, and the
// history reads it ---

// keepStageRun writes a story's work-lines file, and the record beside it, as
// a run spread over time leaves them. Each line is a minute, an agent, a kind,
// a stage (empty but on a stage line) and a text. torn is added at the end as
// it stands: a line a failed write left half-written.
func keepStageRun(t *testing.T, dir, id, torn string, lines ...[5]string) {
	t.Helper()
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	var sb strings.Builder
	for _, p := range lines {
		after, err := time.ParseDuration(p[0] + "m")
		if err != nil {
			t.Fatal(err)
		}
		l := board.WorkLine{Actor: "prog", AgentID: p[1], Kind: p[2], Stage: p[3], Text: p[4], At: start.Add(after).Format(time.RFC3339)}
		if l.Stage != "" {
			l.Try = 1
		}
		data, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		sb.Write(append(data, '\n'))
	}
	if err := os.WriteFile(filepath.Join(dir, "stream-demo-"+id), []byte(sb.String()+torn), 0o600); err != nil {
		t.Fatal(err)
	}
	record := fmt.Sprintf(`{"appended":%d}`, len(lines))
	if err := os.WriteFile(filepath.Join(dir, "streamrec-demo-"+id), []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A 46-minute run in which every stage worked first time: the log and the
// alarm's history hold each stage's real time, and a line left half-written
// stops neither.
func TestAMergedStoryKeepsItsStagesRealTimes(t *testing.T) {
	for name, torn := range map[string]string{"whole lines": "", "a half-written last line": `{"agent_id":"rev`} {
		t.Run(name, func(t *testing.T) {
			b, dir, id := streamBoard(t)
			keepStageRun(t, dir, id, torn,
				[5]string{"0", "planner", "stage", "plan", "Planning the story, try 1"},
				[5]string{"8", "planner", "result", "", "Planning the story, try 1 finished"},
				[5]string{"8", "builder", "stage", "build", "Building the change, try 1"},
				[5]string{"33", "builder", "result", "", "Building the change, try 1 finished"},
				[5]string{"33", "reviewer", "stage", "review", "Reviewing the build, try 1"},
				[5]string{"46", "reviewer", "result", "", "Reviewing the build, try 1 finished"},
			)
			mergeStory(t, b, id)

			texts := summaryTexts(t, b, id)
			if len(texts) != 1 {
				t.Fatalf("the log holds %d work summaries, want 1", len(texts))
			}
			for _, want := range []string{"6 lines kept of 6 posted", "span 46m0s",
				"; stages: plan 1 try in 8m0s, build 1 try in 25m0s, review 1 try in 13m0s; "} {
				if !strings.Contains(texts[0], want) {
					t.Fatalf("summary %q does not contain %q", texts[0], want)
				}
			}

			got, err := b.CompletedStageTimes("demo")
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]time.Duration{"plan": 8 * time.Minute, "build": 25 * time.Minute, "review": 13 * time.Minute}
			if len(got) != 1 || !maps.Equal(got[0], want) {
				t.Fatalf("the history is %v, want %v", got, want)
			}
		})
	}
}

// A summary written in the old form is still read beside a new one with a
// stage cut short.
func TestOldAndNewSummariesAreBothRead(t *testing.T) {
	b, g := newWorkspaceGraph(t)
	dir := withFiles(t, b)
	old := marked(t, b, "Finished long ago")
	if _, err := take(b, "prog", old.ID); err != nil {
		t.Fatal(err)
	}
	mergeStory(t, b, old.ID) // it has no lines, so it gains no summary of its own
	text := "Work summary: 3 lines kept of 3 posted, 0 dropped by the 1 MiB cap; " +
		"first line at 2020-01-01T10:00:00Z, last line at 2020-01-01T10:12:30Z, span 12m30s; " +
		"stages: build 1 try in 0s, tests 2 tries in 2m30s; agents: a1; models are not recorded on work lines"
	if _, err := g.Query(`MATCH (s:Story {id: $id})
		CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-9000', at: '2020-01-01T11:00:00Z', actor: 'backpack', kind: 'note', text: $text})`,
		map[string]any{"id": old.ID, "text": text}, nil); err != nil {
		t.Fatal(err)
	}

	fresh := marked(t, b, "Finished now")
	if _, err := take(b, "prog", fresh.ID); err != nil {
		t.Fatal(err)
	}
	keepStageRun(t, dir, fresh.ID, "",
		[5]string{"0", "planner", "stage", "plan", "Planning the story, try 1"},
		[5]string{"9", "builder", "stage", "build", "Building the change, try 1"},
		[5]string{"21", "builder", "result", "", "Building the change, try 1 finished"},
	)
	mergeStory(t, b, fresh.ID)

	got, err := b.CompletedStageTimes("demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("the history holds %d summaries, want 2: %v", len(got), got)
	}
	if want := (map[string]time.Duration{"plan": 9 * time.Minute, "build": 12 * time.Minute}); !maps.Equal(got[0], want) {
		t.Fatalf("the new summary reads %v, want %v", got[0], want)
	}
	if want := (map[string]time.Duration{"build": 0, "tests": 150 * time.Second}); !maps.Equal(got[1], want) {
		t.Fatalf("the old summary reads %v, want %v", got[1], want)
	}
}
