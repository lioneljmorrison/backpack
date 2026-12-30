package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"testing"
	"time"
)

// --- S-177: a summary keeps every attempt: the job, the model, how long it
// took and how it ended ---

// attemptRunData is a story's kept lines from "minute|agent|kind|text"
// strings. A stage line's text starts "plan:1 " and so on: the stage and the
// try. The agents, models and lines are invented.
func attemptRunData(t *testing.T, specs ...string) []byte {
	t.Helper()
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	for _, s := range specs {
		p := strings.SplitN(s, "|", 4)
		m, err := strconv.Atoi(p[0])
		if err != nil {
			t.Fatal(err)
		}
		l := WorkLine{Actor: "prog", AgentID: p[1], Kind: p[2], Text: p[3], At: start.Add(time.Duration(m) * time.Minute).Format(time.RFC3339)}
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

// attemptsSection is what a summary says between its stages and its agents.
func attemptsSection(t *testing.T, text string) string {
	t.Helper()
	_, rest, ok := strings.Cut(text, "; attempts: ")
	if !ok {
		t.Fatalf("summary %q has no attempts section", text)
	}
	section, _, ok := strings.Cut(rest, "; agents: ")
	if !ok {
		t.Fatalf("summary %q names no agents after the attempts", text)
	}
	return section
}

var retriedRun = []string{
	"0|planner|stage|plan:1 Planning the story, try 1",
	"0|planner|step|claude is running the write_tests job on claude-opus-5-5",
	"4|planner|result|Wrote the tests in 4 min with claude-opus-5-5",
	"4|checker|step|opencode is running the check_tests job on vendor/nemotron-3.5:free",
	"21|checker|failure|Checked the tests in 17 min with nemotron-3.5: the answer could not be used (not JSON)",
	"21|checker|step|Trying another model: gpt-6.2-sol, second attempt",
	"21|checker|step|codex is running the check_tests job on gpt-6.2-sol",
	"30|checker|result|Checked the tests in 9 min with gpt-6.2-sol",
	"30|planner|result|Planning the story, try 1 finished",
}

func TestASummaryKeepsEveryAttempt(t *testing.T) {
	for _, c := range []struct {
		name  string
		want  string
		lines []string
	}{
		{"a failed model and the one tried after it",
			"writing the tests with claude-opus-5-5 done in 4m0s, checking the tests with nemotron-3.5 failed after 17m0s, checking the tests with gpt-6.2-sol done in 9m0s",
			retriedRun},
		{"stopped part-way", "checking the tests with m1 stopped after 2m0s", []string{
			"0|checker|step|claude is running the check_tests job on m1",
			"2|checker|result|Checking the tests stopped after 2 min with m1",
		}},
		{"no model named", "building the change done in 4m0s", []string{
			"0|builder|stage|build:1 Building the change, try 1",
			"1|builder|step|Writing it",
			"4|builder|result|Building the change, try 1 finished",
		}},
		{"no job named", "working on the story unfinished after 3m0s", []string{
			"0|builder|step|Reading the code",
			"3|builder|step|Still reading",
		}},
		{"a stage that failed after another agent did its work",
			"checking the tests with m1 done in 6m0s, running the checks failed after 10m0s", []string{
				"0|builder|stage|check:1 Running the checks, try 1",
				"0|checker|step|claude is running the check_tests job on m1",
				"6|checker|result|Checked the tests in 6 min with m1",
				"10|builder|failure|the branch could not be pushed",
			}},
		{"only the close of a stage whose start is gone", "none", []string{
			"0|planner|result|Planning the story, try 1 finished",
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			text := buildStreamSummary(attemptRunData(t, c.lines...), len(c.lines), true)
			if got := attemptsSection(t, text); got != c.want {
				t.Fatalf("attempts: %s\nwant:     %s", got, c.want)
			}
		})
	}
}

// An attempt nobody ended runs to the next attempt or the last line, and is
// never called done.
func TestAnAttemptCutShortIsUnfinished(t *testing.T) {
	for _, c := range []struct {
		name  string
		want  string
		lines []string
	}{
		{"to the next attempt", "planning the story unfinished after 6m0s, building the change done in 4m0s", []string{
			"0|planner|stage|plan:1 Planning the story, try 1",
			"2|planner|step|Reading the code",
			"6|builder|stage|build:1 Building the change, try 1",
			"7|builder|step|Writing it",
			"10|builder|result|Building the change, try 1 finished",
		}},
		{"to the last line", "checking the tests with m1 unfinished after 5m0s", []string{
			"0|checker|step|claude is running the check_tests job on m1",
			"5|checker|still_running|Still working: checking the tests, about 4,000 tokens so far",
		}},
		{"the program started again", "building the change unfinished after 5m0s, building the change done in 4m0s", []string{
			"0|builder|stage|build:1 Building the change, try 1",
			"1|builder|step|Writing it",
			"5|builder|stage|build:1 Building the change, try 1",
			"9|builder|result|Building the change, try 1 finished",
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			text := buildStreamSummary(attemptRunData(t, c.lines...), len(c.lines), true)
			if got := attemptsSection(t, text); got != c.want {
				t.Fatalf("attempts: %s\nwant:     %s", got, c.want)
			}
		})
	}
}

// Two agents at work at once each keep their own time and ending.
func TestOverlappingAttemptsKeepTheirOwnTimes(t *testing.T) {
	lines := []string{
		"0|finder|step|claude is running the find_defects job on m1",
		"2|decider|step|codex is running the decide job on m2",
		"7|finder|result|Looked for defects in 7 min with m1",
		"12|decider|failure|Deciding a question failed after 10 min with m2: no quota",
	}
	got := attemptsSection(t, buildStreamSummary(attemptRunData(t, lines...), len(lines), true))
	if want := "looking for defects with m1 done in 7m0s, deciding a question with m2 failed after 10m0s"; got != want {
		t.Fatalf("attempts: %s\nwant:     %s", got, want)
	}
}

// With older lines gone, or their count unreadable, a start nobody saw is
// said to be unknown, never 0 seconds.
func TestAnAttemptWhoseStartIsGoneHasNoTime(t *testing.T) {
	lines := []string{
		"0|checker|still_running|Still working: checking the tests, about 4,000 tokens so far",
		"5|checker|result|Checked the tests in 17 min with m1",
	}
	failed := []string{"5|checker|failure|Checking the tests failed after 17 min with m1: no quota"}
	for _, c := range []struct {
		name     string
		lines    []string
		posted   int
		recordOK bool
		want     string
	}{
		{"every line kept", lines, 2, true, "checking the tests with m1 done in 5m0s"},
		{"older lines dropped", lines, 9, true, "checking the tests with m1 done in an unknown time"},
		{"the record cannot be read", lines, 0, false, "checking the tests with m1 done in an unknown time"},
		{"a failure with older lines dropped", failed, 9, true, "checking the tests with m1 failed after an unknown time"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := attemptsSection(t, buildStreamSummary(attemptRunData(t, c.lines...), c.posted, c.recordOK)); got != c.want {
				t.Fatalf("attempts: %s\nwant:     %s", got, c.want)
			}
		})
	}
}

// The summary says models are not recorded only when it names none, and never
// carries a failure's reason.
func TestTheSummaryOwnsUpToModelsOnlyWhenItNamesNone(t *testing.T) {
	const none = "models are not recorded on work lines"
	named := buildStreamSummary(attemptRunData(t, retriedRun...), len(retriedRun), true)
	if strings.Contains(named, none) || !strings.HasSuffix(named, "; agents: checker, planner") {
		t.Fatalf("a summary that names models ends %q", named)
	}
	if strings.Contains(named, "not JSON") {
		t.Fatalf("the summary carries the failure's reason: %q", named)
	}
	plain := buildStreamSummary(attemptRunData(t, "0|builder|step|Reading the code", "3|builder|step|Still reading"), 2, true)
	if !strings.HasSuffix(plain, "; attempts: working on the story unfinished after 3m0s; agents: builder; "+none) {
		t.Fatalf("a summary that names no model ends %q", plain)
	}
}

// The attempts are never read back as stages.
func TestTheAttemptsAreNotReadAsStageTimes(t *testing.T) {
	lines := []string{
		"0|builder|stage|build:1 Building the change, try 1",
		"1|builder|step|claude is running the write_tests job on m1",
		"5|builder|stage|build:2 Building the change, try 2",
		"5|builder|step|claude is running the write_tests job on m1",
	}
	text := buildStreamSummary(attemptRunData(t, lines...), len(lines), true)
	if got := attemptsSection(t, text); strings.Count(got, "writing the tests with m1") != 2 {
		t.Fatalf("attempts: %s", got)
	}
	if got, want := parseSummaryStages(text), (map[string]time.Duration{"build": 5 * time.Minute}); !maps.Equal(got, want) {
		t.Fatalf("stage times %v from %q, want %v", got, text, want)
	}
}

// The finished story's summary counts the same tries, each with its time.
func TestTheSummaryCountsEveryTryOnce(t *testing.T) {
	ls := runLines(joined(firstTry, sendRetries, sendsAtLast)...)
	var kept strings.Builder
	for _, l := range ls {
		b, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		kept.Write(append(b, '\n'))
	}
	got := buildStreamSummary([]byte(kept.String()), len(ls), true)
	want := "; attempts: writing the tests with m1 done in 2m0s, checking the tests with m2 done in 1m0s, " +
		"sending the task to the builder failed after 6m0s, sending the task to the builder failed after 3m0s, " +
		"sending the task to the builder failed after 3m0s, sending the task to the builder done in 3m0s;"
	if !strings.Contains(got, want) {
		t.Fatalf("summary %q\nwant it to hold %q", got, want)
	}
}
