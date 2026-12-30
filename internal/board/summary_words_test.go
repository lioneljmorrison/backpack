package board

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --- S-187: the plan and the code's comment say fully how a summary measures
// time ---

// cutShortWords is where a stage cut short ends, in both places.
const cutShortWords = "to the next stage line, or to the story's last line when no stage line follows"

// oldCutShortWords is the wording that left the last line out.
const oldCutShortWords = "to the next stage line when cut short"

// planSummaryWords is what docs/PLAN.md says from "(S-127)" to the end of that
// paragraph, on one line.
func planSummaryWords(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "PLAN.md"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "(S-127)"); n != 1 {
		t.Fatalf("docs/PLAN.md names (S-127) %d times, want once", n)
	}
	_, rest, _ := strings.Cut(string(data), "(S-127)")
	paragraph, _, _ := strings.Cut(rest, "\n\n")
	return strings.Join(strings.Fields(paragraph), " ")
}

// summaryComment is the comment on buildStreamSummary, on one line.
func summaryComment(t *testing.T) string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "stream_summary.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range file.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Name.Name == "buildStreamSummary" {
			return strings.Join(strings.Fields(f.Doc.Text()), " ")
		}
	}
	t.Fatal("stream_summary.go has no buildStreamSummary")
	return ""
}

func mustSay(t *testing.T, words string, phrases ...string) {
	t.Helper()
	for _, p := range phrases {
		if !strings.Contains(words, p) {
			t.Errorf("the words do not say %q:\n%s", p, words)
		}
	}
}

func TestThePlanSaysHowTheSummaryMeasuresTime(t *testing.T) {
	words := planSummaryWords(t)
	for name, phrase := range map[string]string{
		"where a stage cut short ends":      cutShortWords,
		"when a stage is marked unfinished": "marked unfinished only when its last run has no end",
		"how an added failure is timed":     "a stage's failure added after other agents did its work is timed from the stage line to the failure, unlike in the run view",
	} {
		t.Run(name, func(t *testing.T) { mustSay(t, words, phrase) })
	}
	t.Run("the old wording is gone", func(t *testing.T) {
		if strings.Contains(words, oldCutShortWords) {
			t.Fatalf("the plan still says %q", oldCutShortWords)
		}
	})
}

func TestTheSummaryCommentSaysWhereACutShortStageEnds(t *testing.T) {
	words := summaryComment(t)
	mustSay(t, words, cutShortWords)
	if strings.Contains(words, oldCutShortWords) {
		t.Fatalf("the comment still says %q", oldCutShortWords)
	}
}

// What the two places already said rightly is still said.
func TestTheRestOfTheSummaryWordsStay(t *testing.T) {
	t.Run("the plan", func(t *testing.T) {
		mustSay(t, planSummaryWords(t),
			"each stage line measured from its start to the end its agent reported",
			"with the runs of the stage added up",
			"read the way the run view reads them, without the failure's reason",
			"only when no attempt names one",
			"Work lines are for watching; the board and the log are the record.")
	})
	t.Run("the comment", func(t *testing.T) {
		mustSay(t, summaryComment(t),
			"Each stage is measured from its stage line to the end its agent reported",
			"a stage cut short on its last run is marked unfinished",
			"the summary says models are not recorded only when none is named")
	})
}

// The summary measures stages as the words say.
func TestTheSummaryMeasuresCutShortStagesAsTheWordsSay(t *testing.T) {
	for _, c := range []struct {
		name  string
		want  string
		lines []string
	}{
		{"to the next stage line, whoever sent it", "plan 1 try in 9m0s (unfinished), build 1 try in 3m0s", []string{
			"0|planner|stage|plan:1 Planning the story, try 1",
			"4|planner|step|Reading the code",
			"9|other/builder|stage|build:1 Building the change, try 1",
			"12|other/builder|result|Building the change, try 1 finished",
		}},
		{"to the last line when no stage line follows", "plan 1 try in 2m0s, build 1 try in 9m0s (unfinished)", []string{
			"0|planner|stage|plan:1 Planning the story, try 1",
			"2|planner|result|Planning the story, try 1 finished",
			"2|builder|stage|build:1 Building the change, try 1",
			"5|builder|step|Writing it",
			"11|checker|step|Reading along",
		}},
		{"an earlier run with no end leaves no mark", "build 2 tries in 7m0s, review 1 try in 2m0s", []string{
			"0|builder|stage|build:1 Building the change, try 1",
			"4|reviewer|stage|review:1 Reviewing the build, try 1",
			"6|reviewer|result|Reviewing the build, try 1 finished",
			"7|builder|stage|build:2 Building the change, try 2",
			"10|builder|result|Building the change, try 2 finished",
		}},
	} {
		t.Run(c.name, func(t *testing.T) { wantStages(t, c.want, c.lines...) })
	}
}

// A stage's failure added after other agents did its work is timed from the
// stage line in the summary, and is one moment in the run view's history.
func TestAnAddedStageFailureIsTimedFromItsStageLine(t *testing.T) {
	for _, c := range []struct {
		name   string
		want   string
		moment string
		lines  []string
	}{
		{"the agent began another job inside the stage",
			"checking the tests with m1 done in 5m0s, working on the story unfinished after 3m0s, running the checks failed after 10m0s",
			"2026-12-15T10:10:00Z", []string{
				"0|builder|stage|check:1 Running the checks, try 1",
				"5|builder|result|Checked the tests in 5 min with m1",
				"6|builder|still_running|Still working: running the checks, about 4,000 tokens so far",
				"7|checker|step|Reading the change",
				"10|builder|failure|the branch could not be pushed",
			}},
		{"the latest stage line counts",
			"running the checks failed after 4m0s, checking the tests with m1 done in 3m0s, running the checks failed after 7m0s",
			"2026-12-15T10:12:00Z", []string{
				"0|builder|stage|check:1 Running the checks, try 1",
				"4|builder|failure|Running the checks, try 1 finished",
				"5|builder|stage|check:2 Running the checks, try 2",
				"6|checker|step|claude is running the check_tests job on m1",
				"9|checker|result|Checked the tests in 3 min with m1",
				"12|builder|failure|the branch could not be pushed",
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := attemptRunData(t, c.lines...)
			if got := attemptsSection(t, buildStreamSummary(data, len(c.lines), true)); got != c.want {
				t.Fatalf("attempts: %s\nwant:     %s", got, c.want)
			}
			shown := WalkRun(parseWorkLines(data), true).Attempts
			if last := shown[len(shown)-1]; last.Start != c.moment || last.End != c.moment {
				t.Fatalf("the run view's failure runs from %q to %q, want %q for both", last.Start, last.End, c.moment)
			}
		})
	}
}

// With its stage line gone, an added failure's time is unknown, never 0s.
func TestAnAddedStageFailureWithNoStageLineHasNoTime(t *testing.T) {
	data := attemptRunData(t,
		"0|builder|still_running|Still working: running the checks, about 4,000 tokens so far",
		"3|checker|step|Reading the change",
		"8|builder|failure|the branch could not be pushed")
	got := attemptsSection(t, buildStreamSummary(data, 9, true))
	if !strings.HasSuffix(got, " failed after an unknown time") {
		t.Fatalf("attempts: %s\nwant the failure after an unknown time", got)
	}
}
