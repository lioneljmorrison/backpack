package board_test

import (
	"slices"
	"sync"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A person turns a model off, or back on, for one job (S-199). Everything here
// is invented.

func jobRef(job, source, model string) board.ModelJobRef {
	return board.ModelJobRef{Job: job, Source: source, Model: model}
}

func scored(t *testing.T, b *board.Board, actor string, refs ...board.ModelJobRef) {
	t.Helper()
	var scores []board.Score
	for _, r := range refs {
		scores = append(scores, board.Score{Job: r.Job, Source: r.Source, Model: r.Model, InUse: true})
	}
	if err := b.SetScorecard(actor, scores); err != nil {
		t.Fatal(err)
	}
}

func switchJob(t *testing.T, b *board.Board, by string, r board.ModelJobRef, allowed bool) {
	t.Helper()
	if err := b.SwitchModelJob(by, "prog", r.Job, r.Source, r.Model, allowed); err != nil {
		t.Fatal(err)
	}
}

// offJobs is the job list's cells that are off.
func offJobs(t *testing.T, b *board.Board, actor string) []board.ModelJobRef {
	t.Helper()
	b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}) // refused the second time
	l, err := b.Jobs("demo", actor)
	if err != nil {
		t.Fatal(err)
	}
	if l.ModelsOffJobs == nil {
		t.Fatal("the list must be present")
	}
	return l.ModelsOffJobs
}

func jobChoices(t *testing.T, b *board.Board) map[board.ModelJobRef]board.ModelChoice {
	t.Helper()
	all, err := b.ModelJobChoices()
	if err != nil {
		t.Fatal(err)
	}
	return all["prog"]
}

func TestAJobSwitchedOffIsToldToItsProgramOnceAndKeepsTheFirstWhoAndWhen(t *testing.T) {
	b := newBoard(t)
	var told []string
	b.OnPause(func(actor string) { told = append(told, actor) })
	decide := jobRef("decide", "service-a", "model-a")
	scored(t, b, "prog", decide)
	if got := offJobs(t, b, "prog"); len(got) != 0 {
		t.Fatalf("off before any press: %v", got)
	}
	switchJob(t, b, "ann", decide, false)
	first := jobChoices(t, b)[decide]
	if first.On || first.By != "ann" || first.At == "" {
		t.Fatalf("choice %+v", first)
	}
	switchJob(t, b, "bob", decide, false)
	if again := jobChoices(t, b)[decide]; again != first || len(jobChoices(t, b)) != 1 {
		t.Fatalf("choice %+v, was %+v", again, first)
	}
	wantTold(t, &told, "prog")
	if got := offJobs(t, b, "prog"); !slices.Equal(got, []board.ModelJobRef{decide}) {
		t.Fatalf("off %v", got)
	}
	if got := offJobs(t, b, "other"); len(got) != 0 {
		t.Fatalf("another program is told %v", got)
	}
	// A job choice is not a choice of the whole model.
	if c := modelChoices(t, b); len(c) != 0 {
		t.Fatalf("model choices %+v", c)
	}
}

// The record stays, so the page can say who asked for it back and that the
// engine has not agreed yet; the program is told only what is off.
func TestAJobSwitchedBackOnLeavesTheListAndKeepsWhoAsked(t *testing.T) {
	b := newBoard(t)
	told := 0
	b.OnPause(func(string) { told++ })
	decide := jobRef("decide", "service-a", "model-a")
	scored(t, b, "prog", decide)
	switchJob(t, b, "ann", decide, false)
	switchJob(t, b, "bob", decide, true)
	if c := jobChoices(t, b); len(c) != 1 || !c[decide].On || c[decide].By != "bob" || told != 2 {
		t.Fatalf("choices %+v, told %d times", c, told)
	}
	if got := offJobs(t, b, "prog"); len(got) != 0 {
		t.Fatalf("off %v", got)
	}
}

func TestPressesOfAJobAtOnceMakeOneRecord(t *testing.T) {
	b := newBoard(t)
	decide := jobRef("decide", "service-a", "model-a")
	scored(t, b, "prog", decide)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if err := b.SwitchModelJob("ann", "prog", decide.Job, decide.Source, decide.Model, false); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := offJobs(t, b, "prog"); len(got) != 1 {
		t.Fatalf("off %v", got)
	}
}

func TestTheJobsSwitchedOffComeInOneOrder(t *testing.T) {
	b := newBoard(t)
	want := []board.ModelJobRef{
		jobRef("decide", "alpha", "c"), jobRef("rescue", "alpha", "c"),
		jobRef("check_tests", "alpha", "d"), jobRef("decide", "zulu", "a"),
	}
	scored(t, b, "prog", want...)
	for _, i := range []int{3, 1, 2, 0} {
		switchJob(t, b, "ann", want[i], false)
	}
	if got := offJobs(t, b, "prog"); !slices.Equal(got, want) {
		t.Fatalf("off %v", got)
	}
}

// A cell exists only where the program's scorecard has a row for that job,
// service and model, each named whole.
func TestAJobTheProgramNeverReportedIsRefusedAndStoresNothing(t *testing.T) {
	b := newBoard(t)
	refused := func(r board.ModelJobRef) {
		t.Helper()
		wantNotTaken(t, b.SwitchModelJob("ann", "prog", r.Job, r.Source, r.Model, false), "has not reported")
		wantNotTaken(t, b.SwitchModelJob("ann", "prog", r.Job, r.Source, r.Model, true), "has not reported")
	}
	refused(jobRef("decide", "service-a", "model-a")) // nothing sent at all
	const odd = `vendor\"odd" <a> & b`
	scored(t, b, "prog", jobRef("decide", "service-a", "model-a"), jobRef("rescue", "service-b", "model-b"),
		jobRef("decide", "service-a", odd))
	list(t, b, "prog", catalogued("service-a", "listed-only"))
	scored(t, b, "other", jobRef("decide", "service-a", "theirs"))
	refused(jobRef("rescue", "service-a", "model-a")) // a job it can't do
	refused(jobRef("decide", "service-b", "model-a")) // another service's
	refused(jobRef("decide", "service-a", "model-b")) // another model
	refused(jobRef("decid", "service-a", "model-a"))  // the start of a job
	refused(jobRef("decide", "service", "model-a"))   // the start of a service
	refused(jobRef("decide", "service-a", "model"))   // the start of a model
	refused(jobRef("decide", "service-a", "listed-only"))
	refused(jobRef("decide", "service-a", "theirs"))
	refused(jobRef("decide", "service-a", `model-a","usable":0`))
	if c := jobChoices(t, b); len(c) != 0 {
		t.Fatalf("refusals stored %v", c)
	}
	switchJob(t, b, "ann", jobRef("decide", "service-a", odd), false)
}

func TestAJobChoiceOutlivesTheScorecardRowAndTheModelBeingTurnedOff(t *testing.T) {
	b := newBoard(t)
	decide := jobRef("decide", "service-a", "model-a")
	scored(t, b, "prog", decide)
	switchJob(t, b, "ann", decide, false)
	switchModel(t, b, "ann", "service-a", "model-a", false)
	switchModel(t, b, "ann", "service-a", "model-a", true)
	scored(t, b, "prog")
	if got := offJobs(t, b, "prog"); !slices.Equal(got, []board.ModelJobRef{decide}) {
		t.Fatalf("off %v", got)
	}
	// The row is gone, and the choice can still be changed.
	switchJob(t, b, "bob", decide, true)
	if got := offJobs(t, b, "prog"); len(got) != 0 {
		t.Fatalf("off %v", got)
	}
}

func TestAJobSwitchWithABadNameIsRefused(t *testing.T) {
	b := newBoard(t)
	for _, bad := range []board.ModelJobRef{
		jobRef("", "service-a", "model-a"), jobRef("a\nb", "service-a", "model-a"),
		jobRef("decide", "", "model-a"), jobRef("decide", "service-a", "a\x00b"),
	} {
		if err := b.SwitchModelJob("ann", "prog", bad.Job, bad.Source, bad.Model, false); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}
