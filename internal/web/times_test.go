package web

import (
	"bytes"
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Every time a page paints carries its exact instant in a <time datetime>,
// which is what times.js puts on the reader's clock (S-214).

// No template paints a recorded time outside a <time datetime>.
func TestEveryTemplateTimeCarriesItsInstant(t *testing.T) {
	names, err := fs.Glob(files, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	stamped := regexp.MustCompile(`<time[^>]* datetime="\{\{[^}]*\}\}"[^>]*>\{\{when [^}]*\}\}</time>`)
	for _, name := range names {
		data, err := fs.ReadFile(files, name)
		if err != nil {
			t.Fatal(err)
		}
		if left := stamped.ReplaceAllString(string(data), ""); strings.Contains(left, "{{when ") {
			t.Errorf("%s paints a time with no <time datetime> around it", name)
		}
	}
}

// Every page runs times.js before the scripts that add to the page, and
// without scripts says the times are UTC, outside the part a live page swaps.
func TestEveryPageRunsTheTimesScriptAndSaysUTCWithoutIt(t *testing.T) {
	f := runSite(t)
	page := f.pageAt(t, "/", time.Now())
	at := strings.Index(page, `<script src="/static/times.js?v=`)
	if at < 0 || at > strings.Index(page, "/static/floor.js") {
		t.Errorf("the floor does not load times.js first: %s", page)
	}
	note := strings.Index(page, "<noscript><p class=\"muted utc-note\">Times are in UTC.</p></noscript>")
	if note < 0 || note > strings.Index(page, "<main") {
		t.Errorf("the page does not say its times are UTC without the script: %s", page)
	}
}

// A run panel's rows, its "until" and its "Nothing heard since" each carry
// the instant, and say which form to keep.
func TestARunPanelsTimesCarryTheirInstants(t *testing.T) {
	f := runSite(t)
	id := heldStoryIn(t, f.b, "demo", "Export a board")
	f.post(t, id, builtPlan...)
	until := later()
	f.wait(t, id, "the next model", until)
	p := panel(t, f.pageAt(t, "/", time.Now()), id)
	stamp := `<time datetime="` + until.Format(time.RFC3339) + `" data-time="clock">` + clockText(until, time.Now()) + `</time>`
	if !strings.Contains(p, "until "+stamp) {
		t.Errorf("the wait's time is not %s: %s", stamp, p)
	}
	row := regexp.MustCompile(`<span class="run-at"><time datetime="\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ" data-time="clock">\d\d:\d\d</time></span>`)
	if !row.MatchString(p) {
		t.Errorf("a row's time carries no instant: %s", p)
	}

	g := runSite(t)
	quiet := heldStoryIn(t, g.b, "demo", "Name the columns")
	g.post(t, quiet, "planner|stage|plan Planning the story")
	q := panel(t, g.page(t, "/", quiet, silentAfter+time.Minute), quiet)
	heard := regexp.MustCompile(`Nothing heard since <time datetime="\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ" data-time="hm">\d\d:\d\d</time>`)
	if !heard.MatchString(q) {
		t.Errorf("the quiet row's time carries no instant: %s", q)
	}
}

// The quiet floor's "merged at" carries the merge's instant.
func TestTheLastMergeCarriesItsInstant(t *testing.T) {
	var out bytes.Buffer
	last := &lastMerged{WS: "demo", ID: "S-1", Title: "Export a board", At: "2026-12-30T04:05:00Z", Clock: "04:05"}
	if err := parse(newAssets(files))["floor"].ExecuteTemplate(&out, "runs", runsView{Last: last}); err != nil {
		t.Fatal(err)
	}
	want := `merged at <time datetime="2026-12-30T04:05:00Z" data-time="clock">04:05</time>`
	if !strings.Contains(out.String(), want) {
		t.Errorf("the last merge is not %s: %s", want, out.String())
	}
}
