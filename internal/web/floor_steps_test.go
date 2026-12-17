package web

import (
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The stage's first line and the bar's clock: an invented start, with the
// lines' times worked out from it. Every line carries the invented actor
// "prog".
var stepsAt = time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

// line is one kept work line at a time worked out from stepsAt.
func line(kind, text string, after time.Duration) board.WorkLine {
	return board.WorkLine{AgentID: "a1", Kind: kind, Text: text,
		Actor: "prog", At: stepsAt.Add(after).Format(time.RFC3339)}
}

// stageLine is one stage line, with its stage and try.
func stageLine(stage string, try int, after time.Duration) board.WorkLine {
	l := line("stage", "On the "+stage+" stage", after)
	l.Stage, l.Try = stage, try
	return l
}

// outcomeOf is the step for one stage name.
func outcomeOf(t *testing.T, steps []step, name string) step {
	t.Helper()
	for i, s := range steps {
		if s.Label == stepLabel(name) {
			return steps[i]
		}
	}
	t.Fatalf("the bar has no %q step", name)
	return step{}
}

// A stage that ended with a result line shows its check and how long it
// took: the time from the stage's stage line to its result line.
func TestAStageThatEndedWellShowsACheckWithItsDuration(t *testing.T) {
	lines := []board.WorkLine{
		stageLine("plan", 1, 0),
		line("result", "Planned it", 45*time.Second),
		stageLine("build", 1, time.Minute),
	}
	steps := stageStepsOf(board.AgentState{Stage: "build", Try: 1}, false, lines, stepsAt.Add(2*time.Minute))
	plan := outcomeOf(t, steps, "plan")
	if plan.Outcome != "ok" {
		t.Errorf("plan ended well but its outcome is %q", plan.Outcome)
	}
	if plan.State != "done" {
		t.Errorf("plan is %q, want done", plan.State)
	}
	if plan.Duration != "45s" {
		t.Errorf("plan took %q, want 45s", plan.Duration)
	}
	if !strings.Contains(plan.Title, "45s") {
		t.Errorf("plan's hover is %q, want it to carry the duration", plan.Title)
	}
	build := outcomeOf(t, steps, "build")
	if build.Outcome != "" {
		t.Errorf("the stage on has outcome %q, want none yet", build.Outcome)
	}
}

// A stage longer than a minute reads in minutes, and one over an hour in
// hours, as heardAgo does.
func TestADurationsVoiceMatchesTheHeardOnes(t *testing.T) {
	lines := []board.WorkLine{
		stageLine("plan", 1, 0),
		line("result", "Planned it", 90*time.Second),
		stageLine("tests", 1, 2*time.Minute),
		line("result", "Tested it", 2*time.Minute+3*time.Hour),
		stageLine("build", 1, 4*time.Hour),
	}
	steps := stageStepsOf(board.AgentState{Stage: "build", Try: 1}, false, lines, stepsAt.Add(5*time.Hour))
	if d := outcomeOf(t, steps, "plan").Duration; d != "1m" {
		t.Errorf("a stage of 90s reads %q, want 1m", d)
	}
	if d := outcomeOf(t, steps, "tests").Duration; d != "3h" {
		t.Errorf("a stage of 3h reads %q, want 3h", d)
	}
}

// A stage that failed shows its cross with the reason for hover.
func TestAStageThatFailedShowsACrossWithItsReason(t *testing.T) {
	lines := []board.WorkLine{
		stageLine("tests", 1, 0),
		line("failure", "Two tests failed", 15*time.Second),
		stageLine("build", 1, 20*time.Second),
	}
	steps := stageStepsOf(board.AgentState{Stage: "build", Try: 1}, false, lines, stepsAt.Add(time.Minute))
	tests := outcomeOf(t, steps, "tests")
	if tests.Outcome != "bad" {
		t.Errorf("tests failed but its outcome is %q", tests.Outcome)
	}
	if tests.Reason != "Two tests failed" {
		t.Errorf("tests' reason is %q", tests.Reason)
	}
	if !strings.Contains(tests.Title, "Two tests failed") {
		t.Errorf("tests' hover is %q, want it to carry the reason", tests.Title)
	}
	if tests.Duration != "" {
		t.Errorf("a failed stage's duration is %q, want none", tests.Duration)
	}
}

// A retried stage shows its latest outcome: the failure of an earlier try
// is history, and the later result — timed from the later try's stage
// line — is what stands.
func TestARetriedStageShowsItsLatestOutcome(t *testing.T) {
	lines := []board.WorkLine{
		stageLine("build", 1, 0),
		line("failure", "The build broke", 10*time.Second),
		stageLine("build", 2, 20*time.Second),
		line("step", "Building again", 30*time.Second),
		line("result", "Built", 50*time.Second),
	}
	steps := stageStepsOf(board.AgentState{Stage: "build", Try: 2}, false, lines, stepsAt.Add(time.Minute))
	build := outcomeOf(t, steps, "build")
	if build.Outcome != "ok" {
		t.Errorf("the retry ended well but its outcome is %q", build.Outcome)
	}
	if build.Reason != "" {
		t.Errorf("the retry left the earlier failure behind: %q", build.Reason)
	}
	if build.Duration != "30s" {
		t.Errorf("the retry took %q, want 30s from the second try's stage line", build.Duration)
	}
}

// A failure in one try and a result in a later one of another stage each
// stand on their own stage.
func TestOneStagesFailureAndAnotherStagesLaterResult(t *testing.T) {
	lines := []board.WorkLine{
		stageLine("plan", 1, 0),
		line("failure", "The plan fell over", 5*time.Second),
		stageLine("plan", 2, 10*time.Second),
		line("result", "Planned it", 40*time.Second),
		stageLine("tests", 1, time.Minute),
		line("failure", "Tests failed", 90*time.Second),
	}
	steps := stageStepsOf(board.AgentState{Stage: "tests", Try: 1}, false, lines, stepsAt.Add(2*time.Minute))
	if o := outcomeOf(t, steps, "plan"); o.Outcome != "ok" || o.Reason != "" {
		t.Errorf("plan's outcome is %q/%q, want ok with no reason", o.Outcome, o.Reason)
	}
	if o := outcomeOf(t, steps, "tests"); o.Outcome != "bad" || o.Reason != "Tests failed" {
		t.Errorf("tests' outcome is %q/%q, want bad/Tests failed", o.Outcome, o.Reason)
	}
}

// The stage on counts up from its own stage line, and the bar never
// claims it finished: no outcome, and the elapsed read from the stage
// line's time.
func TestTheStageOnCountsUpFromItsFirstLine(t *testing.T) {
	lines := []board.WorkLine{
		stageLine("build", 2, 0),
		line("step", "Building", time.Minute),
		line("step", "Still building", 2*time.Minute),
	}
	steps := stageStepsOf(board.AgentState{Stage: "build", Try: 2}, false, lines, stepsAt.Add(3*time.Minute))
	build := outcomeOf(t, steps, "build")
	if build.State != "now" {
		t.Errorf("build is %q, want now", build.State)
	}
	if build.Outcome != "" {
		t.Errorf("build has outcome %q, want none: it has not finished", build.Outcome)
	}
	if build.Since != stepsAt.Format(time.RFC3339) {
		t.Errorf("build counts from %q, want %q", build.Since, stepsAt.Format(time.RFC3339))
	}
	if build.Elapsed != "3m" {
		t.Errorf("build has run %q, want 3m", build.Elapsed)
	}
	// A stage before the one on has neither.
	if s := outcomeOf(t, steps, "plan"); s.Since != "" || s.Elapsed != "" {
		t.Errorf("a finished stage counts: since %q elapsed %q", s.Since, s.Elapsed)
	}
}

// A stage that runs long with no lines at all still counts from when the
// agent said it started, from the stage line alone.
func TestALongStageWithNoLinesKeepsCounting(t *testing.T) {
	lines := []board.WorkLine{
		stageLine("review", 1, 0),
	}
	steps := stageStepsOf(board.AgentState{Stage: "review", Try: 1}, false, lines, stepsAt.Add(2*time.Hour))
	rev := outcomeOf(t, steps, "review")
	if rev.Elapsed != "2h" {
		t.Errorf("review has run %q, want 2h", rev.Elapsed)
	}
}

// A work line naming a stage the bar does not know is ignored for the bar
// and never crashes it: no outcome lands anywhere, and a result or failure
// with no stage line before it lands nowhere either.
func TestALineNamingAStageTheBarDoesNotKnowIsIgnored(t *testing.T) {
	lines := []board.WorkLine{
		stageLine("deploy", 1, 0), // not one of the bar's stages
		line("result", "Deployed", 5*time.Second),
		line("failure", "Deploy failed", 10*time.Second),
		line("result", "Result with no stage line", 15*time.Second),
		stageLine("build", 1, time.Minute),
	}
	steps := stageStepsOf(board.AgentState{Stage: "build", Try: 1}, false, lines, stepsAt.Add(2*time.Minute))
	for _, s := range steps {
		if s.Outcome != "" {
			t.Errorf("%q has outcome %q, want none: its lines named no known stage", s.Label, s.Outcome)
		}
	}
	if len(steps) != len(stageSteps) {
		t.Fatalf("the bar has %d steps, want %d", len(steps), len(stageSteps))
	}
}

// The current stage's stage line fell outside the recent window: the bar
// shows the stage on but no elapsed — it never fakes a start time.
func TestNoElapsedWhenTheStagesFirstLineIsOutOfTheWindow(t *testing.T) {
	lines := []board.WorkLine{
		stageLine("plan", 1, 0),
		line("result", "Planned it", 30*time.Second),
		stageLine("build", 1, time.Minute),
		line("result", "Built", 2*time.Minute),
	}
	steps := stageStepsOf(board.AgentState{Stage: "review", Try: 1}, false, lines, stepsAt.Add(3*time.Minute))
	rev := outcomeOf(t, steps, "review")
	if rev.State != "now" {
		t.Errorf("review is %q, want now", rev.State)
	}
	if rev.Since != "" || rev.Elapsed != "" {
		t.Errorf("review fakes a start: since %q elapsed %q", rev.Since, rev.Elapsed)
	}
}

// A story with no lines keeps the old bar: the stage on counts up from
// nothing shown, and nothing else stands.
func TestABarWithNoLines(t *testing.T) {
	steps := stageStepsOf(board.AgentState{Stage: "build", Try: 2}, false, nil, stepsAt)
	if len(steps) != len(stageSteps) {
		t.Fatalf("the bar has %d steps, want %d", len(steps), len(stageSteps))
	}
	build := outcomeOf(t, steps, "build")
	if build.State != "now" || build.Outcome != "" || build.Since != "" {
		t.Errorf("build is %q/%q/%q, want now with nothing else", build.State, build.Outcome, build.Since)
	}
}

// The desk's bar shows the four states at once: the plan ended well and
// carries its check and how long it took, the tests failed and carry
// their cross with the reason for hover, the stage on counts up, and the
// stages ahead stay empty.
func TestTheDeskStageBarShowsChecksAndCrosses(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	body := `{"agent_id":"a1","kind":"stage","stage":"plan","try":1,"text":"On the plan stage"}` + "\n" +
		`{"agent_id":"a1","kind":"result","text":"Planned it"}` + "\n" +
		`{"agent_id":"a1","kind":"stage","stage":"tests","try":1,"text":"On the tests stage"}` + "\n" +
		`{"agent_id":"a1","kind":"failure","text":"Tests fell over"}` + "\n" +
		`{"agent_id":"a1","kind":"stage","stage":"build","try":1,"text":"On the build stage"}` + "\n"
	if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
		t.Fatal(err)
	}
	// The desk is asked a minute and a half after the lines were kept, so
	// the stage on has run at least a minute.
	kept := heartbeatAt(t, b)
	desk := deskOf(t, getAt(h, "/", kept.Add(90*time.Second)).Body.String(), "a1")
	for _, want := range []string{
		`title="Plan · done in`,           // the check's hover carries the duration
		`title="Tests · Tests fell over"`, // the cross's hover carries the reason
		`<i class="mark mark-ok"></i>`,
		`<i class="mark mark-bad"></i>`,
		`class="st todo"`,
		`class="elapsed" data-since="`,
		">1m<",
	} {
		if !strings.Contains(desk, want) {
			t.Fatalf("the desk lacks %q; desk %s", want, desk)
		}
	}
	if n := strings.Count(desk, "mark-ok") + strings.Count(desk, "mark-bad"); n != 2 {
		t.Fatalf("the desk shows %d marks, want 2; desk %s", n, desk)
	}
}

// The card's last line carries the same check or cross: a result line a
// green one, a failure line a red one, and a line that is neither none.
func TestTheCardsLastLineCarriesTheCheckOrTheCross(t *testing.T) {
	h, b := floorSite(t)
	id := heldStoryIn(t, b, "demo", "Watched")
	for _, c := range []struct{ kind, mark string }{
		{"result", "mark mark-ok"},
		{"failure", "mark mark-bad"},
		{"step", ""},
	} {
		body := `{"agent_id":"a1","kind":"` + c.kind + `","text":"Last word"}` + "\n"
		if err := b.PostWorkLines("demo", "prog", id, []byte(body)); err != nil {
			t.Fatal(err)
		}
		desk := deskOf(t, get(h, "/", "bp_good").Body.String(), "a1")
		if c.mark == "" {
			if strings.Contains(desk, `class="mark `) {
				t.Fatalf("a %s line's desk carries a mark; desk %s", c.kind, desk)
			}
			continue
		}
		if !strings.Contains(desk, `<i class="`+c.mark+`"></i>`) {
			t.Fatalf("a %s line's desk lacks the %s mark; desk %s", c.kind, c.mark, desk)
		}
	}
}
