package web

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The models page (S-190) shows the scorecard a program sends: since S-247 one
// grid of models and jobs (models_grid_test.go), with each model's record at
// its jobs folded under it. Everything here is invented.

var modelsAt = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

// tried is a row in use with a full record; a test changes what it is about.
func tried(job, source, model string) board.Score {
	return board.Score{
		Job: job, Source: source, Model: model,
		Usable: 9, Tries: 12, RecentUsable: 7, RecentTries: 10,
		AverageSeconds: 42, LastUsed: "2026-12-29T08:00:00Z", Group: "ok", InUse: true,
	}
}

// untried is a row in use that no job has reached yet.
func untried(job, source, model, group string) board.Score {
	return board.Score{Job: job, Source: source, Model: model, Group: group, InUse: true}
}

// modelsPage sends prog's scorecard and answers the page.
func modelsPage(t *testing.T, scores ...board.Score) string {
	t.Helper()
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetScorecard("prog", scores))
	w := getAt(h, "/models", modelsAt)
	wantPage(t, w)
	return w.Body.String()
}

func wantAll(t *testing.T, page string, shows ...string) {
	t.Helper()
	for _, s := range shows {
		if !strings.Contains(page, s) {
			t.Errorf("page does not show %q in %s", s, page)
		}
	}
}

func wantNone(t *testing.T, page string, hides ...string) {
	t.Helper()
	for _, s := range hides {
		if strings.Contains(page, s) {
			t.Errorf("page shows %q in %s", s, page)
		}
	}
}

func wantOrder(t *testing.T, page string, inOrder ...string) {
	t.Helper()
	for i := 1; i < len(inOrder); i++ {
		if !before(page, inOrder[i-1], inOrder[i]) {
			t.Errorf("%q is not before %q in %s", inOrder[i-1], inOrder[i], page)
		}
	}
}

func TestTheModelsPageShowsARowPerModel(t *testing.T) {
	page := modelsPage(t, tried("find_defects", "service-a", "vendor/model-a:free"))
	wantAll(t, page,
		`href="/">← The floor</a>`, "<h1>Models</h1>",
		"not that it was right", "A model never checks its own work.",
		`<th scope="col">Find defects</th>`,
		"Asked first",
		`<strong title="vendor/model-a:free">model-a</strong>`, "service-a",
		"width: 70%", "7 of last 10",
		"42 s on average · 12 tries in all",
	)
	// Nothing is tried before, and only builds say how builders are chosen.
	wantNone(t, page, "Tried before", "Builders are chosen")
}

func TestTheModelsPageShowsJobsInTheirOrderAndUnknownOnesLast(t *testing.T) {
	var scores []board.Score
	for _, job := range []string{"new_job", "write_question", "rescue", "decide", "find_defects", "build", "check_tests", "write_tests"} {
		scores = append(scores, tried(job, "service-a", "model-a"))
	}
	var columns []string
	for _, name := range []string{"Write tests", "Check tests", "Build", "Find defects", "Decide", "Rescue", "Write a question", "new_job"} {
		columns = append(columns, `<th scope="col">`+name+`</th>`)
	}
	wantOrder(t, modelsPage(t, scores...), columns...)
}

// A model's place is shown at each job, so the rows keep one order: the
// service's own list, and then by name.
func TestModelsComeAsTheirServiceListsThem(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetCatalogue("prog", []board.CatalogueService{listed("s",
		offeredModel("zed", ""), offeredModel("mid", ""))}))
	setSources(t, b.SetScorecard("prog", []board.Score{
		withPlace(tried("decide", "s", "bee"), 1, 1, 1, 0, ""), tried("decide", "s", "mid"),
		tried("decide", "s", "ay"), withPlace(tried("decide", "s", "zed"), 2, 1, 1, 0, ""),
	}))
	w := getAt(h, "/models", modelsAt)
	wantPage(t, w)
	wantOrder(t, w.Body.String(), ">zed</strong>", ">mid</strong>", ">ay</strong>", ">bee</strong>")
}

func TestAModelsGroupSaysWhenItIsAsked(t *testing.T) {
	for _, c := range []struct{ group, tag, bar string }{
		{"ok", `<span class="score-when tag good">Asked first</span>`, `class="score-bar"`},
		{"unproven", `<span class="score-when tag">Asked next</span>`, `class="score-bar"`},
		{"unreliable", `<span class="score-when tag bad">Asked last</span>`, `class="score-bar poor"`},
		{"", `<span class="score-when"></span>`, `class="score-bar"`},
	} {
		s := tried("decide", "s", "m")
		s.Group = c.group
		page := modelsPage(t, s)
		wantAll(t, page, c.tag, c.bar)
		if c.group == "" {
			wantNone(t, page, "Asked first", "Asked next", "Asked last")
		}
	}
}

func TestModelsNotUsedNowAreFoldedAway(t *testing.T) {
	old := tried("decide", "s", "old-model")
	old.InUse, old.Group = false, "unreliable"
	page := modelsPage(t, old, tried("decide", "s", "current-model"))
	wantAll(t, page, `<details class="mg-tried">`, "Tried before, not used now (1)",
		`<span class="score-when tag">Not used</span>`)
	wantOrder(t, page, ">current-model<", "Tried before, not used now", ">old-model<")
	// A model not asked at all is not asked last, and its bar is not red.
	wantNone(t, page, "Asked last", "score-bar poor")
}

func TestAJobWithNoModelInUseShowsOnlyItsFold(t *testing.T) {
	old := tried("decide", "s", "old-model")
	old.InUse = false
	page := modelsPage(t, old)
	if n := strings.Count(page, `<ul class="score-list">`); n != 1 {
		t.Errorf("%d lists, want only the folded one: %s", n, page)
	}
}

func TestAModelNeverTriedSaysSo(t *testing.T) {
	page := modelsPage(t, untried("decide", "s", "m", "ok"))
	wantAll(t, page, "No tries recorded")
	wantNone(t, page, `class="score-bar`, "on average", "in all")
}

func TestTheAverageAndTriesAreSaidPlainly(t *testing.T) {
	row := func(seconds float64, tries, recent int) board.Score {
		s := tried("decide", "s", "m")
		s.AverageSeconds, s.Tries, s.Usable = seconds, tries, min(tries, 9)
		s.RecentTries, s.RecentUsable = recent, min(recent, 7)
		return s
	}
	wantAll(t, modelsPage(t, row(89, 12, 10)), "89 s on average · 12 tries in all")
	wantAll(t, modelsPage(t, row(270, 12, 10)), "4 min on average · 12 tries in all")
	wantAll(t, modelsPage(t, row(30, 1, 1)), "30 s on average · 1 try in all", "1 of last 1", "width: 100%")
	untimed := modelsPage(t, row(0, 3, 3))
	wantAll(t, untimed, "3 tries in all")
	wantNone(t, untimed, "on average")
	// Tries with none of them recent: no bar to fill, and not "never".
	noRecent := modelsPage(t, row(30, 3, 0))
	wantAll(t, noRecent, "3 tries in all")
	wantNone(t, noRecent, "No tries recorded", `class="score-bar`, "of last")
}

func TestTheBuildBlockSaysHowBuildersAreChosen(t *testing.T) {
	s := tried("build", "s", "m")
	s.Group = ""
	page := modelsPage(t, s)
	wantAll(t, page, `<th scope="col">Build</th>`, "Builders are chosen by how often their builds pass review first time.")
	wantNone(t, page, "Asked first", "Asked next", "Asked last")
}

func TestModelNamesAreShortWithTheFullIDKept(t *testing.T) {
	for model, short := range map[string]string{
		"vendor/family/model-a:free": "model-a",
		"service/model-b-free":       "model-b",
		"model-c":                    "model-c",
		"vendor/":                    "vendor/",
		":free":                      ":free",
	} {
		wantAll(t, modelsPage(t, tried("decide", "s", model)),
			`<strong title="`+model+`">`+short+`</strong>`)
	}
}

func TestOddTextInAScorecardIsShownAsText(t *testing.T) {
	page := modelsPage(t, tried(`<i>job</i>`, `<b>s</b>`, `<img src=x onerror=alert(1)>"`))
	wantAll(t, page, "&lt;img", "&lt;b&gt;s", "&lt;i&gt;job")
	wantNone(t, page, "<img src=x", "<b>s", "<i>job")
}

func TestTheModelsPageSaysSoWhenNoScorecardIsSent(t *testing.T) {
	const none = "No program has sent its scorecard yet."
	h, b, _, _ := payrollSite(t)
	wantPage(t, getAt(h, "/models", modelsAt), none)
	// An empty list has nothing to show either.
	setSources(t, b.SetScorecard("prog", nil))
	wantPage(t, getAt(h, "/models", modelsAt), none)
}

func TestTheModelsPageNamesEachProgramAndWhenItSent(t *testing.T) {
	h, b, db, prefix := payrollSite(t)
	setSources(t, b.SetScorecard("beta", []board.Score{tried("decide", "s", "beta-model")}))
	setSources(t, b.SetScorecard("alpha", []board.Score{tried("decide", "s", "alpha-model")}))
	for _, actor := range []string{"alpha", "beta"} {
		if _, err := db.SelectGraph(prefix+"system").Query(
			"MATCH (p:ProgramScorecard {actor: $actor}) SET p.sent_at = $at",
			map[string]any{"actor": actor, "at": "2026-12-29T09:00:00Z"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, actor := range []string{"alpha", "beta"} {
		page := getAt(h, "/models?runner="+actor, modelsAt).Body.String()
		wantOrder(t, page, ">"+actor+"-model<", actor+" · sent")
		wantAll(t, page, `<time datetime="2026-12-29T09:00:00Z">2026-12-29 09:00</time> · 3h ago`)
		wantNone(t, page, map[string]string{"alpha": ">beta-model<", "beta": ">alpha-model<"}[actor])
	}
}

func TestTheFloorLinksToTheModelsPage(t *testing.T) {
	h, _, _, _ := payrollSite(t)
	wantPage(t, getAt(h, "/", modelsAt), `href="/models">models</a>`)
}

// A program may say where its order puts each model, and why (S-191).

// withPlace is a row the program's order puts at place, with its points.
func withPlace(s board.Score, place, risk, spent, cost int, note string) board.Score {
	s.Place, s.Risk, s.Time, s.Cost, s.Note = &place, &risk, &spent, &cost, note
	return s
}

const (
	oldOrder = "Among models marked the same, free ones are asked first"
	newOrder = "Where models have a place, they are asked in that order. " +
		"A new model may get an early turn on a job that isn’t hard, except at Decide. " +
		"Proven models (3 or more tries, at least one accepted) go quickest first, by the time they take for accepted work: " +
		"free and spare allowance count as a help, a plan used too fast counts against. " +
		"Then come others with only a few tries, and last those with nothing accepted. The order shown is for a small story."
)

func TestModelsWithPlacesShowThemAndSayWhy(t *testing.T) {
	failing := tried("decide", "s", "failing-one")
	failing.Group = "unreliable"
	page := modelsPage(t,
		tried("decide", "s", "no-place"),
		withPlace(failing, 3, 2, 2, 0, "Failing, so it goes last."),
		withPlace(tried("decide", "s", "second-one"), 2, 1, 1, 0, "Free and quick."),
		withPlace(untried("decide", "s", "new-one", "unproven"), 1, 3, 2, 1, "New, so it gets a turn."),
	)
	wantAll(t, page,
		`<span class="score-place">#1</span></span>`,
		`<span class="score-place">#2</span></span>`,
		`<span class="score-place">#3</span> <span class="tag bad">Asked last</span>`,
		"New, so it gets a turn.", "Free and quick.", "Failing, so it goes last.",
		"6 points: risk 3, time 2, cost 1",
		"2 points: risk 1, time 1, cost 0",
		`class="score-bar poor"`,
		newOrder,
	)
	wantNone(t, page, oldOrder)
	// The row with no place is as it was: only it says when it is asked.
	if n := strings.Count(page, "Asked first"); n != 1 {
		t.Errorf("Asked first %d times, want once: %s", n, page)
	}
}

func TestAPlaceAPointsSumAndANoteEachShowAlone(t *testing.T) {
	place := 1
	alone := tried("decide", "s", "placed-only")
	alone.Place = &place
	page := modelsPage(t, alone)
	wantAll(t, page, `<span class="score-place">#1</span>`)
	wantNone(t, page, "points:", `class="score-why`)

	one := withPlace(tried("decide", "s", "m"), 1, 1, 0, 0, "")
	page = modelsPage(t, one)
	wantAll(t, page, "1 point: risk 1, time 0, cost 0")

	noted := tried("decide", "s", "m")
	noted.Note = "<b>why</b>"
	page = modelsPage(t, noted)
	wantAll(t, page, "&lt;b&gt;why", oldOrder)
	wantNone(t, page, "<b>why", "points:", "Asked first")
}

func TestAScorecardWithoutPlacesReadsAsBefore(t *testing.T) {
	page := modelsPage(t, tried("decide", "s", "m"))
	wantAll(t, page, oldOrder, `<span class="score-when tag good">Asked first</span>`)
	wantNone(t, page, "score-place", "score-why", "asked in that order")
}

// A placed model that is not proven may get an early turn or go after the
// proven ones, so no tag says which: its place and note do (S-242).
func TestAPlacedUnprovenModelHasNoTagToContradictItsNote(t *testing.T) {
	note := func(s board.Score, place int, note string) board.Score {
		s.Place, s.Note, s.Group = &place, note, "unproven"
		return s
	}
	for _, c := range []struct {
		name string
		row  board.Score
	}{
		{"an early turn", note(untried("check_tests", "s", "m", ""), 1, "It gets an early turn.")},
		{"new at decide", note(untried("decide", "s", "m", ""), 2, "It goes after the proven models.")},
		{"a success and a failure", note(tried("check_tests", "s", "m"), 3, "It goes after the proven models.")},
		{"an older engine's points", withPlace(untried("decide", "s", "m", "unproven"), 2, 3, 2, 0, "It goes after the proven models.")},
	} {
		t.Run(c.name, func(t *testing.T) {
			page := modelsPage(t, c.row)
			wantAll(t, page, `<span class="score-place">#`+strconv.Itoa(*c.row.Place)+`</span></span>`, c.row.Note)
			wantNone(t, page, "Gets a turn", "Asked next", `class="tag`)
		})
	}
}

// A row in use that the program gave no place says why in its note, so no tag
// says it is asked first, next or last (S-242). A row not used keeps its tag.
func TestARowInUseWithANoteAndNoPlaceDoesNotSayWhenItIsAsked(t *testing.T) {
	for _, why := range []string{
		"No place: its service is closed to the engine just now.",
		"Nothing has been tried yet, so models are not compared.",
	} {
		for _, group := range []string{"ok", "unproven", "unreliable"} {
			s := tried("decide", "s", "m")
			s.Group, s.Note = group, why
			page := modelsPage(t, s)
			wantAll(t, page, `<span class="score-when"></span>`, why)
			wantNone(t, page, "Asked first", "Asked next", "Asked last")
		}
	}
	old := tried("decide", "s", "old-model")
	old.InUse, old.Note = false, "Taken out of the list."
	wantAll(t, modelsPage(t, old), `<span class="score-when tag">Not used</span>`, old.Note)
}

// A row in use says when the model can't be asked now (S-194), from the
// sources the same program reports.

// sentSource is a source a program reported, open with nothing used.
func sentSource(name, state, reason string, windows ...board.SourceWindow) board.Source {
	return board.Source{Name: name, State: state, Reason: reason, Windows: windows}
}

// used is a window at share of its source with a stop, resetting after modelsAt
// by the given time.
func used(share, stop float64, resetsIn time.Duration) board.SourceWindow {
	return board.SourceWindow{
		Name: "w", Share: share, Stop: stop, Length: "5h",
		ResetAt: modelsAt.Add(resetsIn).Format(time.RFC3339),
	}
}

func cutOff(name, reason string) board.Source {
	s := sentSource(name, "closed", reason)
	s.Unreachable = true
	return s
}

// modelsPageWith sends prog's sources and scorecard and answers the page.
func modelsPageWith(t *testing.T, sources []board.Source, scores ...board.Score) string {
	t.Helper()
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", sources))
	setSources(t, b.SetScorecard("prog", scores))
	w := getAt(h, "/models", modelsAt)
	wantPage(t, w)
	return w.Body.String()
}

const (
	notReachable = `<span class="tag warn">Not reachable</span>`
	usedUp       = `<span class="tag">Allowance used up</span>`
	closedTag    = `<span class="tag">Closed</span>`
)

func TestAModelThatCantBeReachedSaysSoWithTheReason(t *testing.T) {
	page := modelsPageWith(t, []board.Source{cutOff("s", "The <b>box</b> is off.")},
		untried("decide", "s", "m", "ok"))
	wantAll(t, page,
		`<span class="score-away">`+notReachable+` <span class="muted">The &lt;b&gt;box&lt;/b&gt; is off.</span></span>`,
		"No tries recorded")
	wantNone(t, page, usedUp, closedTag, "<b>box")

	silent := modelsPageWith(t, []board.Source{cutOff("s", "")}, tried("decide", "s", "m"))
	wantAll(t, silent, `<span class="score-away">`+notReachable+`</span>`)
}

// A window at its stop says so whatever else is true of its source; a closed
// source says why, in the program's words.
func TestAModelSaysItsAllowanceIsUsedUpOrItsSourceClosed(t *testing.T) {
	const why = ` <span class="muted">why &lt;it&gt; closed</span>`
	for _, c := range []struct {
		name   string
		source board.Source
		// want is what the row's line holds, empty for no line.
		want string
	}{
		{"closed", sentSource("s", "closed", "why <it> closed"), closedTag + why},
		{"closed with no reason", sentSource("s", "closed", ""), closedTag},
		{"closed with a window at its stop", sentSource("s", "closed", "why <it> closed", used(80, 80, time.Hour)), usedUp},
		{"closed with a window already reset", sentSource("s", "closed", "why <it> closed", used(90, 80, -time.Minute)), closedTag + why},
		{"at the stop", sentSource("s", "open", "", used(80, 80, time.Hour)), usedUp},
		{"past the stop", sentSource("s", "open", "", used(10, 80, time.Hour), used(90, 80, time.Hour)), usedUp},
		{"standing by at the stop", sentSource("s", "standby", "why <it> closed", used(100, 80, time.Hour)), usedUp},
		{"under the stop", sentSource("s", "open", "", used(79.9, 80, time.Hour)), ""},
		{"standing by", sentSource("s", "standby", "between shifts"), ""},
		{"open", sentSource("s", "open", ""), ""},
		// The reading is older than the window it was taken in.
		{"a window already reset", sentSource("s", "open", "", used(90, 80, -time.Minute)), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			page := modelsPageWith(t, []board.Source{c.source}, tried("decide", "s", "m"))
			wantNone(t, page, "Not reachable", "Resting", "between shifts")
			if c.want == "" {
				wantNone(t, page, usedUp, closedTag, "score-away")
				return
			}
			wantAll(t, page, `<span class="score-away">`+c.want+`</span>`)
		})
	}
}

// A source that can't be reached says that first, whatever its windows say.
func TestAnUnreachableSourceAtItsStopIsNotReachable(t *testing.T) {
	s := cutOff("s", "gone")
	s.Windows = []board.SourceWindow{used(90, 80, time.Hour)}
	page := modelsPageWith(t, []board.Source{s}, tried("decide", "s", "m"))
	wantAll(t, page, `<span class="score-away">`+notReachable+` <span class="muted">gone</span></span>`)
	wantNone(t, page, usedUp)
}

func TestOnlyARowsOwnSourceMarksIt(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("other", []board.Source{cutOff("s", "not this program's")}))
	setSources(t, b.SetSources("prog", []board.Source{cutOff("elsewhere", "not this source")}))
	setSources(t, b.SetScorecard("prog", []board.Score{tried("decide", "s", "m")}))
	w := getAt(h, "/models", modelsAt)
	wantPage(t, w)
	wantNone(t, w.Body.String(), "Not reachable", usedUp, closedTag, "score-away", "not this")
}

// A row with no place that can't be asked does not also say when it is asked.
func TestAMarkedRowWithNoPlaceDoesNotSayWhenItIsAsked(t *testing.T) {
	for _, group := range []string{"ok", "unproven", "unreliable"} {
		s := tried("decide", "s", "m")
		s.Group = group
		for _, source := range []board.Source{cutOff("s", "gone"), sentSource("s", "closed", "")} {
			page := modelsPageWith(t, []board.Source{source}, s)
			wantAll(t, page, `<span class="score-when"></span>`, "score-away")
			wantNone(t, page, "Asked first", "Asked next", "Asked last")
		}
	}
	// A placed row keeps its place and its tag.
	placed := withPlace(tried("decide", "s", "m"), 1, 1, 1, 0, "")
	placed.Group = "unreliable"
	wantAll(t, modelsPageWith(t, []board.Source{cutOff("s", "gone")}, placed),
		`<span class="score-place">#1</span> <span class="tag bad">Asked last</span>`, notReachable)
}

func TestAModelNotUsedIsNotMarkedAsWell(t *testing.T) {
	old := tried("decide", "s", "old-model")
	old.InUse = false
	page := modelsPageWith(t, []board.Source{cutOff("s", "gone")}, old)
	wantAll(t, page, "Not used")
	wantNone(t, page, "Not reachable", "score-away", "gone")
}

func TestTheMarkKeepsThePlaceTheNoteAndThePoints(t *testing.T) {
	builder := tried("build", "s", "builder")
	builder.Group = ""
	page := modelsPageWith(t, []board.Source{cutOff("s", "gone")},
		withPlace(tried("decide", "s", "placed"), 1, 1, 1, 0, "Free and quick."), builder)
	wantAll(t, page, `<span class="score-place">#1</span>`, "Free and quick.", "2 points: risk 1, time 1, cost 0")
	// On each model's row and again, with the reason, in its results.
	if n := strings.Count(page, notReachable); n != 4 {
		t.Errorf("Not reachable %d times, want twice for each model: %s", n, page)
	}
	// Each mark is with its own model, ahead of the note.
	wantOrder(t, page, ">builder<", "Not reachable", ">placed<")
	_, placed, _ := strings.Cut(page, ">placed<")
	wantOrder(t, placed, "Not reachable", "Free and quick.")
}
