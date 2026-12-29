package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

// --- S-177: a summary says how long each stage really ran ---

// stageRunData is a story's kept lines from "minute|agent|kind|text" strings.
// A stage line's text starts "plan:1 " and so on: the stage and the try. An
// agent written "other/builder" belongs to the program "other"; any other
// belongs to "prog". A minute that is not a number is kept as the line's time
// as it stands. Everything here is invented.
func stageRunData(t *testing.T, specs ...string) []byte {
	t.Helper()
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	for _, s := range specs {
		p := strings.SplitN(s, "|", 4)
		l := WorkLine{Actor: "prog", AgentID: p[1], Kind: p[2], Text: p[3], At: p[0]}
		if actor, agent, ok := strings.Cut(p[1], "/"); ok {
			l.Actor, l.AgentID = actor, agent
		}
		if m, err := strconv.Atoi(p[0]); err == nil {
			l.At = start.Add(time.Duration(m) * time.Minute).Format(time.RFC3339)
		}
		if l.Kind == "stage" {
			head, text, _ := strings.Cut(p[3], " ")
			stage, try, _ := strings.Cut(head, ":")
			l.Stage, l.Text = stage, text
			if _, err := fmt.Sscan(try, &l.Try); err != nil {
				t.Fatal(err)
			}
		}
		line, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(append(line, '\n'))
	}
	return buf.Bytes()
}

// stagesSection is what a summary says after "stages: ".
func stagesSection(t *testing.T, text string) string {
	t.Helper()
	_, rest, ok := strings.Cut(text, "; stages: ")
	if !ok {
		t.Fatalf("summary %q has no stages section", text)
	}
	section, _, _ := strings.Cut(rest, "; ")
	return section
}

func wantStages(t *testing.T, want string, specs ...string) {
	t.Helper()
	if got := stagesSection(t, buildStreamSummary(stageRunData(t, specs...), len(specs), true)); got != want {
		t.Fatalf("stages: %s\nwant:   %s", got, want)
	}
}

// A stage runs from its stage line to its own end.
func TestAStageIsMeasuredToItsEnd(t *testing.T) {
	for _, c := range []struct {
		name  string
		want  string
		lines []string
	}{
		{"one stage line and its close", "build 1 try in 12m0s", []string{
			"0|builder|stage|build:1 Building the change, try 1",
			"12|builder|result|Building the change, try 1 finished",
			"30|checker|step|Reading the change",
		}},
		{"a failure in the program's own words ends it", "check 1 try in 4m0s", []string{
			"0|builder|stage|check:1 Running the checks, try 1",
			"4|builder|failure|the branch could not be pushed",
			"9|reviewer|step|Reading the change",
		}},
		{"an interruption that was reported ends it", "build 1 try in 3m0s", []string{
			"0|builder|stage|build:1 Building the change, try 1",
			"3|builder|failure|The job was interrupted",
			"9|reviewer|step|Reading the change",
		}},
		{"a model's own end inside it does not end it", "plan 1 try in 20m0s", []string{
			"0|planner|stage|plan:1 Planning the story, try 1",
			"3|planner|result|Wrote the tests in 3 min with m1",
			"20|planner|result|Planning the story, try 1 finished",
			"25|checker|step|Reading the change",
		}},
		{"another agent's end does not end it", "plan 1 try in 8m0s", []string{
			"0|planner|stage|plan:1 Planning the story, try 1",
			"3|checker|result|Checked the tests in 3 min with m1",
			"4|checker|result|All read",
			"8|planner|result|Planning the story, try 1 finished",
		}},
		{"the same agent id under another program is another agent", "build 1 try in 10m0s", []string{
			"0|builder|stage|build:1 Building the change, try 1",
			"3|other/builder|result|Building the change, try 1 finished",
			"10|builder|result|Building the change, try 1 finished",
		}},
		{"a clock that went back is no time, never less", "build 1 try in 0s", []string{
			"10|builder|stage|build:1 Building the change, try 1",
			"5|builder|result|Building the change, try 1 finished",
		}},
		{"no stage line names no stage", "none", []string{
			"0|builder|step|Reading the code",
			"5|builder|result|Read it",
		}},
	} {
		t.Run(c.name, func(t *testing.T) { wantStages(t, c.want, c.lines...) })
	}
}

// A stage with no end runs to the next stage or the last line, and says so.
func TestAStageCutShortIsMarkedUnfinished(t *testing.T) {
	for _, c := range []struct {
		name  string
		want  string
		lines []string
	}{
		{"to the next stage", "plan 1 try in 9m0s (unfinished), build 1 try in 11m0s", []string{
			"0|planner|stage|plan:1 Planning the story, try 1",
			"2|planner|step|Reading the code",
			"9|builder|stage|build:1 Building the change, try 1",
			"20|builder|result|Building the change, try 1 finished",
		}},
		{"to the last line", "build 1 try in 7m0s (unfinished)", []string{
			"0|builder|stage|build:1 Building the change, try 1",
			"3|builder|step|Writing it",
			"7|checker|step|Reading along",
		}},
		{"only its model's job ended", "plan 1 try in 15m0s (unfinished), build 1 try in 1m0s", []string{
			"0|planner|stage|plan:1 Planning the story, try 1",
			"3|planner|result|Wrote the tests in 3 min with m1",
			"4|checker|step|claude is running the check_tests job on m2",
			"15|builder|stage|build:1 Building the change, try 1",
			"16|builder|result|Building the change, try 1 finished",
		}},
	} {
		t.Run(c.name, func(t *testing.T) { wantStages(t, c.want, c.lines...) })
	}
}

// Overlapping stages each keep their own time.
func TestOverlappingStagesKeepTheirOwnTimes(t *testing.T) {
	both := []string{
		"0|builder|stage|build:1 Building the change, try 1",
		"5|reviewer|stage|review:1 Reviewing the build, try 1",
		"10|builder|result|Building the change, try 1 finished",
	}
	t.Run("both end", func(t *testing.T) {
		wantStages(t, "build 1 try in 10m0s, review 1 try in 15m0s",
			append(both[:3:3], "20|reviewer|result|Reviewing the build, try 1 finished")...)
	})
	t.Run("one is cut short", func(t *testing.T) {
		wantStages(t, "build 1 try in 10m0s, review 1 try in 15m0s (unfinished)",
			append(both[:3:3], "20|reviewer|step|Reading the change")...)
	})
}

// Several tries at a stage are added up, without what ran between them.
func TestTheTriesOfAStageAreAddedUp(t *testing.T) {
	for _, c := range []struct {
		name  string
		want  string
		lines []string
	}{
		{"another stage between them is not counted", "build 2 tries in 15m0s, review 1 try in 5m0s", []string{
			"0|builder|stage|build:1 Building the change, try 1",
			"10|builder|result|Building the change, try 1 finished",
			"10|reviewer|stage|review:1 Reviewing the build, try 1",
			"15|reviewer|failure|Reviewing the build, try 1 finished",
			"15|builder|stage|build:2 Building the change, try 2",
			"20|builder|result|Building the change, try 2 finished",
		}},
		{"an earlier try cut short does not mark it", "build 2 tries in 8m0s", []string{
			"0|builder|stage|build:1 Building the change, try 1",
			"5|builder|stage|build:2 Building the change, try 2",
			"8|builder|result|Building the change, try 2 finished",
		}},
		{"the last try cut short marks it", "build 2 tries in 7m0s (unfinished)", []string{
			"0|builder|stage|build:1 Building the change, try 1",
			"5|builder|result|Building the change, try 1 finished",
			"6|builder|stage|build:2 Building the change, try 2",
			"8|builder|step|Writing it",
		}},
		{"a stage line with no readable time counts as a try only", "build 2 tries in 2m0s", []string{
			"soon|builder|stage|build:1 Building the change, try 1",
			"5|builder|result|Building the change, try 1 finished",
			"6|builder|stage|build:2 Building the change, try 2",
			"8|builder|result|Building the change, try 2 finished",
		}},
	} {
		t.Run(c.name, func(t *testing.T) { wantStages(t, c.want, c.lines...) })
	}
}

// The history reads the mark, the old form, and what the summary writes.
func TestStageTimesAreReadInBothForms(t *testing.T) {
	for _, c := range []struct {
		name string
		text string
		want map[string]time.Duration
	}{
		{"the new form with a stage cut short",
			"Work summary: 4 lines kept of 4 posted; stages: plan 1 try in 9m0s (unfinished), build 2 tries in 15m0s; agents: a1",
			map[string]time.Duration{"plan": 9 * time.Minute, "build": 15 * time.Minute}},
		{"the only stage cut short",
			"Work summary: 2 lines kept of 2 posted; stages: review 1 try in 1h2m3s (unfinished); agents: a1",
			map[string]time.Duration{"review": time.Hour + 2*time.Minute + 3*time.Second}},
		{"the old form",
			"Work summary: 3 lines kept of 3 posted; stages: build 1 try in 0s, tests 2 tries in 2m30s; agents: a1; models are not recorded on work lines",
			map[string]time.Duration{"build": 0, "tests": 150 * time.Second}},
		{"what the summary itself writes",
			buildStreamSummary(stageRunData(t,
				"0|planner|stage|plan:1 Planning the story, try 1",
				"9|builder|stage|build:1 Building the change, try 1",
				"20|builder|result|Building the change, try 1 finished"), 3, true),
			map[string]time.Duration{"plan": 9 * time.Minute, "build": 11 * time.Minute}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := parseSummaryStages(c.text)
			if len(got) != len(c.want) {
				t.Fatalf("read %v from %q, want %v", got, c.text, c.want)
			}
			for stage, want := range c.want {
				if d, ok := got[stage]; !ok || d != want {
					t.Fatalf("stage %q read as %v, %t; want %v", stage, d, ok, want)
				}
			}
		})
	}
}
