package board_test

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/falkor/falkortest"
)

// A person turns a model on or off for the whole engine (S-243). Everything
// here is invented.

func catalogued(name string, ids ...string) board.CatalogueService {
	s := board.CatalogueService{Name: name, State: "listed", CheckedAt: "2026-12-29T08:00:00Z"}
	for _, id := range ids {
		s.Models = append(s.Models, board.CatalogueModel{ID: id})
	}
	return s
}

func list(t *testing.T, b *board.Board, actor string, services ...board.CatalogueService) {
	t.Helper()
	if err := b.SetCatalogue(actor, services); err != nil {
		t.Fatal(err)
	}
}

func scorecard(t *testing.T, b *board.Board, actor, source, model string) {
	t.Helper()
	if err := b.SetScorecard(actor, []board.Score{{Job: "decide", Source: source, Model: model, InUse: true}}); err != nil {
		t.Fatal(err)
	}
}

func switchModel(t *testing.T, b *board.Board, by, source, model string, on bool) {
	t.Helper()
	if err := b.SwitchModel(by, "prog", source, model, on); err != nil {
		t.Fatal(err)
	}
}

// switched is the job list's two lists.
func switched(t *testing.T, b *board.Board, actor string) (off, on []board.ModelRef) {
	t.Helper()
	b.CreateWorkspace("tester", board.Workspace{Slug: "demo", Name: "Demo"}) // refused the second time
	l, err := b.Jobs("demo", actor)
	if err != nil {
		t.Fatal(err)
	}
	if l.ModelsOff == nil || l.ModelsOn == nil {
		t.Fatalf("the lists must be present, got %#v %#v", l.ModelsOff, l.ModelsOn)
	}
	return l.ModelsOff, l.ModelsOn
}

func modelChoices(t *testing.T, b *board.Board) map[board.ModelRef]board.ModelChoice {
	t.Helper()
	all, err := b.ModelChoices()
	if err != nil {
		t.Fatal(err)
	}
	return all["prog"]
}

func ref(source, model string) board.ModelRef { return board.ModelRef{Source: source, Model: model} }

func TestTheFirstOffKeepsWhoAndWhenAndWakesTheProgram(t *testing.T) {
	b := newBoard(t)
	var told []string
	b.OnPause(func(actor string) { told = append(told, actor) })
	list(t, b, "prog", catalogued("service-a", "model-a"))
	switchModel(t, b, "ann", "service-a", "model-a", false)
	c := modelChoices(t, b)[ref("service-a", "model-a")]
	if c.On || c.By != "ann" || c.At == "" {
		t.Fatalf("choice %+v", c)
	}
	wantTold(t, &told, "prog")
	off, on := switched(t, b, "prog")
	if !slices.Equal(off, []board.ModelRef{ref("service-a", "model-a")}) || len(on) != 0 {
		t.Fatalf("off %v on %v", off, on)
	}
	if off, on := switched(t, b, "other"); len(off)+len(on) != 0 {
		t.Fatalf("another program is told %v %v", off, on)
	}
}

// Pressed twice or from two tabs: the last choice stands, as one record, and
// repeating a choice keeps the first who and when.
func TestARepeatedSwitchKeepsWhoAndWhenAndTheLastChoiceStands(t *testing.T) {
	b := newBoard(t)
	told := 0
	b.OnPause(func(string) { told++ })
	list(t, b, "prog", catalogued("service-a", "model-a"))
	switchModel(t, b, "ann", "service-a", "model-a", false)
	first := modelChoices(t, b)[ref("service-a", "model-a")]
	switchModel(t, b, "bob", "service-a", "model-a", false)
	if again := modelChoices(t, b)[ref("service-a", "model-a")]; again != first || told != 1 {
		t.Fatalf("choice %+v, was %+v; told %d times", again, first, told)
	}
	switchModel(t, b, "bob", "service-a", "model-a", true)
	if c := modelChoices(t, b); len(c) != 1 || !c[ref("service-a", "model-a")].On || c[ref("service-a", "model-a")].By != "bob" || told != 2 {
		t.Fatalf("choices %+v, told %d times", c, told)
	}
	off, on := switched(t, b, "prog")
	if len(off) != 0 || !slices.Equal(on, []board.ModelRef{ref("service-a", "model-a")}) {
		t.Fatalf("off %v on %v", off, on)
	}
}

func TestPressesAtOnceMakeOneRecord(t *testing.T) {
	b := newBoard(t)
	list(t, b, "prog", catalogued("service-a", "model-a"))
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if err := b.SwitchModel("ann", "prog", "service-a", "model-a", false); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if off, _ := switched(t, b, "prog"); len(off) != 1 {
		t.Fatalf("off %v", off)
	}
}

// The job stream compares lists byte for byte, so they come in one order.
func TestTheSwitchedListsAreSortedByServiceThenModel(t *testing.T) {
	b := newBoard(t)
	list(t, b, "prog", catalogued("zulu", "b", "a"), catalogued("alpha", "z", "c", "d"))
	for _, m := range []board.ModelRef{ref("zulu", "b"), ref("alpha", "z"), ref("zulu", "a"), ref("alpha", "c")} {
		switchModel(t, b, "ann", m.Source, m.Model, false)
	}
	switchModel(t, b, "ann", "alpha", "d", true)
	off, on := switched(t, b, "prog")
	want := []board.ModelRef{ref("alpha", "c"), ref("alpha", "z"), ref("zulu", "a"), ref("zulu", "b")}
	if !slices.Equal(off, want) || !slices.Equal(on, []board.ModelRef{ref("alpha", "d")}) {
		t.Fatalf("off %v on %v", off, on)
	}
}

// A model is reported by the program's list or its scorecard, under that
// service and that exact name.
func TestOnlyAModelTheProgramReportedCanBeSwitched(t *testing.T) {
	b := newBoard(t)
	refused := func(source, model string) {
		t.Helper()
		wantNotTaken(t, b.SwitchModel("ann", "prog", source, model, false), "has not reported")
	}
	refused("service-a", "model-a") // nothing sent at all
	odd := `vendor/<b>odd & "model"`
	list(t, b, "prog", catalogued("service-a", "model-a", odd), catalogued("service-b", "model-b"))
	if err := b.SetScorecard("prog", []board.Score{
		{Job: "decide", Source: "service-c", Model: "model-c", InUse: true},
		{Job: "decide", Source: "service-c", Model: `<x> & "scored"`, InUse: true},
	}); err != nil {
		t.Fatal(err)
	}
	list(t, b, "other", catalogued("service-a", "theirs"))
	scorecard(t, b, "other", "service-a", "their-scored")
	refused("service-a", "model-b") // another service's
	refused("service-b", "model-a") // and the other way round
	refused("service-a", "model")   // the start of a name
	refused("service", "model-a")   // the start of a service
	refused("service-c", "model")   // the start of a scored name
	refused("service-a", "model-c") // scored under another service
	refused("service-a", "theirs")  // another program's
	refused("service-a", "their-scored")
	refused("service-a", "service-a") // a service is not a model
	if c := modelChoices(t, b); len(c) != 0 {
		t.Fatalf("refusals stored %v", c)
	}
	switchModel(t, b, "ann", "service-a", odd, false)
	switchModel(t, b, "ann", "service-b", "model-b", false)
	switchModel(t, b, "ann", "service-c", "model-c", false)
	switchModel(t, b, "ann", "service-c", `<x> & "scored"`, false)
}

// Both reports are searched as JSON text, so a name the encoding escapes must
// still match, whole, and a name that reads as another field must not.
func TestASwitchMatchesAWholeNameWhateverItHolds(t *testing.T) {
	b := newBoard(t)
	const service = `s "q" \ <l> & co`
	const listed, scored = `vendor\"listed" <a> & b`, `vendor\"scored" <a> & b`
	list(t, b, "prog", catalogued(service, listed))
	scorecard(t, b, "prog", service, scored)
	refused := func(source, model string) {
		t.Helper()
		wantNotTaken(t, b.SwitchModel("ann", "prog", source, model, false), "has not reported")
	}
	for _, name := range []string{listed, scored} {
		refused(service, strings.TrimSuffix(name, " & b"))   // the start of a name
		refused(service, strings.TrimPrefix(name, "vendor")) // and the end of one
		refused(strings.TrimSuffix(service, " & co"), name)
		refused(strings.TrimPrefix(service, "s "), name)
	}
	refused(service, `x","model":"y`)
	refused(`x","model":"y`, scored)
	refused(service, scored+`","in_use":true`)
	refused(service, listed+`","first_listed":"`)
	refused(service+`","state":"listed`, listed)
	if c := modelChoices(t, b); len(c) != 0 {
		t.Fatalf("refusals stored %v", c)
	}
	switchModel(t, b, "ann", service, listed, false)
	switchModel(t, b, "ann", service, scored, false)
}

func TestAModelOnlyOnTheScorecardCanBeSwitched(t *testing.T) {
	b := newBoard(t)
	scorecard(t, b, "prog", "service-c", "model-c")
	switchModel(t, b, "ann", "service-c", "model-c", false)
	if off, _ := switched(t, b, "prog"); len(off) != 1 {
		t.Fatalf("off %v", off)
	}
}

func TestAChoiceOutlivesTheModelTheListsAndARestart(t *testing.T) {
	db, prefix := falkortest.Prefix(t)
	open := func() *board.Board {
		b, err := board.New(db, prefix+"system", prefix+"ws:")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := open()
	list(t, b, "prog", catalogued("service-a", "model-a"))
	switchModel(t, b, "ann", "service-a", "model-a", false)
	list(t, b, "prog")
	if err := b.SetScorecard("prog", nil); err != nil {
		t.Fatal(err)
	}
	b = open()
	if off, _ := switched(t, b, "prog"); len(off) != 1 {
		t.Fatalf("off %v", off)
	}
	// The model is gone, and the choice can still be changed.
	switchModel(t, b, "bob", "service-a", "model-a", true)
	if _, on := switched(t, b, "prog"); len(on) != 1 {
		t.Fatalf("on %v", on)
	}
}

func TestASwitchWithABadNameIsRefused(t *testing.T) {
	b := newBoard(t)
	list(t, b, "prog", catalogued("service-a", "model-a"))
	for _, bad := range []board.ModelRef{
		ref("", "model-a"), ref("service-a", ""), ref("a\nb", "model-a"), ref("service-a", "a\x00b"),
		ref(strings.Repeat("s", 41), "model-a"), ref("service-a", strings.Repeat("m", 201)),
	} {
		if err := b.SwitchModel("ann", "prog", bad.Source, bad.Model, false); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	if c := modelChoices(t, b); len(c) != 0 {
		t.Fatalf("stored %v", c)
	}
}
