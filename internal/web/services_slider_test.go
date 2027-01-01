package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// The handle that sets a service's stop limit (S-249). Everything here is
// invented.

const (
	slider = `type="range"`
	// What the page paints of the slider only once the script has run.
	hiddenHandleKey = `<span class="pay-key pay-key-handle" hidden>`
	// The red line's key, which the script hides where every bar has a handle.
	lineKey = `<span class="pay-key pay-key-line">`
)

// A limit has a handle beside its box: hidden until the script shows it, and
// with no name, so only the number is sent.
func TestALimitHasAHiddenSliderThatSendsNothing(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{limited(inUse(90))}))
	page := servicesBody(h)
	wantAll(t, page,
		`<input class="pay-slide" type="range" min="1" max="100" step="1" value="90" autocomplete="off" aria-label="Stop slider, percent: claude week" aria-valuetext="90%" hidden>`,
		`<span class="pay-at" aria-hidden="true" hidden>90%</span>`,
		`style="--at: 90"`,
		`<span class="pay-unsaved" role="status"></span>`,
		hiddenHandleKey, "Red handle: no new work starts past here. Drag it, then Save.",
		// The script hides this one: the handle is the red mark (S-249).
		lineKey,
		`src="/static/services.js?v=`)
}

// A runner that takes no limits keeps its plain red mark, and needs no script.
func TestNoLimitsMeansNoSlider(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{limited()}))
	page := servicesBody(h)
	wantAll(t, page, "pay-stop")
	wantNone(t, page, slider, "pay-at", "pay-key-handle", "services.js", "pay-track")
}

// With no usage to draw, the handle stands on an empty bar, which is not
// painted without the script; the legend explains only the handle.
func TestAWindowWithNoUsageHasAHiddenEmptyBar(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	unread := board.Source{Name: "claude", State: "standby", Reason: "no reading yet",
		Limits: []board.ReportedLimit{inUse(80)}}
	stale := limited(inUse(80))
	stale.Windows[0].ResetAt = "2020-01-01T00:00:00Z"
	for name, src := range map[string]board.Source{"unread": unread, "reset": stale} {
		setSources(t, b.SetSources("prog", []board.Source{src}))
		page := servicesBody(h)
		wantAll(t, page, `<span class="pay-track" style="--at: 80" hidden>`, `<span class="pay-groove" aria-hidden="true"></span>`,
			slider, `<p class="pay-legend muted" hidden>`, hiddenHandleKey)
		wantNone(t, page, "pay-bar", "pay-fill", "White line", "Red line")
		if name == "unread" {
			wantAll(t, page, "no reading yet</span>")
		}
	}
}

// Refused, the box and the handle show the limit in use, and the words the
// value the engine would not take.
func TestARefusedLimitShowsTheOneInUse(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	setSources(t, b.SetSources("prog", []board.Source{limited(inUse(90))}))
	saveLimit(t, h, "week", "70")
	setSources(t, b.SetSources("prog", []board.Source{limited(refusal(90, 70, "Too low for this plan."))}))
	page := servicesBody(h)
	wantAll(t, page, `name="stop" min="1" max="100" step="1" required autocomplete="off" value="90"`,
		`style="--at: 90"`, `aria-valuetext="90%"`, "The engine refused 70%: Too low for this plan.")
	wantNone(t, page, `value="70"`)
}

// A window read with no limit keeps its plain red line, and so the key to it.
func TestAPlainRedLineKeepsItsKeyBesideAHandle(t *testing.T) {
	h, b, _, _ := payrollSite(t)
	mixed := limited(inUse(90))
	mixed.Windows = append(mixed.Windows, board.SourceWindow{Name: "day", Share: 10, Stop: 80, ResetAt: "2099-01-01T00:00:00Z", Length: "24h"})
	setSources(t, b.SetSources("prog", []board.Source{mixed}))
	page := servicesBody(h)
	wantAll(t, page, hiddenHandleKey, "Red line: no new work starts past here.")
	wantNone(t, page, "pay-key-line")
}

// sliderHarness runs services.js against a stand-in Services page with one
// limit (no browser) and prints one line per check that failed. It takes the
// script's path.
const sliderHarness = `
const fs = require("fs");
const vm = require("vm");

const fails = [];
const check = (ok, what) => { if (!ok) fails.push(what); };

function El(props) {
  Object.assign(this, { attrs: {}, listeners: {}, textContent: "", hidden: true }, props);
}
El.prototype.setAttribute = function (k, v) { this.attrs[k] = String(v); };
El.prototype.addEventListener = function (k, f) { (this.listeners[k] ||= []).push(f); };
El.prototype.fire = function (k) { for (const f of this.listeners[k] || []) f({ target: this }); };

// The saved stop is a fraction, as a program may report: the browser would
// round the handle, never the box.
// As in a browser, such a value fails the box's step of 1, so it reads invalid.
const box = new El({ value: "87.5", defaultValue: "87.5", validity: { valid: false } });
const slide = new El({ value: "88" });
const at = new El({ textContent: "87.5%" });
const unsaved = new El({});
const track = new El({ vars: {}, style: { setProperty(k, v) { track.vars[k] = String(v); } } });
const legend = new El({});
const key = new El({});
const lineKey = new El({ hidden: false });
slide.closest = () => track;
const parts = { ".pay-slide": slide, 'input[name="stop"]': box, ".pay-at": at, ".pay-unsaved": unsaved };
const row = { querySelector: (s) => parts[s] || null };
const page = { classes: new Set(), classList: { add(c) { page.classes.add(c); } } };
const document = {
  querySelector: (s) => s === ".sv" ? page : null,
  querySelectorAll: (s) => s === ".pay-window" ? [row]
    : s === ".pay-legend, .pay-key-handle" ? [legend, key] : s === ".pay-key-line" ? [lineKey] : [],
};
vm.runInNewContext(fs.readFileSync(process.argv[2], "utf8"), { document, console });

check(!slide.hidden && !at.hidden && !track.hidden && !legend.hidden && !key.hidden, "the script did not show the slider");
check(page.classes.has("slides"), "the page is not marked as sliding");
check(lineKey.hidden, "the red line's key still shows beside the handle");
check(box.value === "87.5" && at.textContent === "87.5%", "loading changed the box or the number");
check(unsaved.textContent === "", "unsaved at rest: " + unsaved.textContent);

const painted = (v, what) => check(at.textContent === v + "%" && track.vars["--at"] === v && slide.attrs["aria-valuetext"] === v + "%",
  what + ": " + JSON.stringify([at.textContent, track.vars, slide.attrs]));

slide.value = "60"; box.validity.valid = true; slide.fire("input");
check(box.value === "60", "dragging did not fill the box: " + box.value);
painted("60", "dragged");
check(unsaved.textContent === "Not saved.", "dragged, it does not say it is not saved");

box.value = "45"; box.fire("input");
check(slide.value === "45", "typing did not move the handle: " + slide.value);
painted("45", "typed");

for (const bad of ["", "150", "0", "7.5"]) {
  box.value = bad; box.validity.valid = false; box.fire("input");
  check(slide.value === "45" && box.value === bad, JSON.stringify(bad) + " moved the handle to " + slide.value);
  painted("45", JSON.stringify(bad));
  check(unsaved.textContent === "Not saved.", JSON.stringify(bad) + " reads as saved");
}

box.value = "87.5"; box.validity.valid = false; box.fire("input");
check(unsaved.textContent === "", "back at the saved value, it still says not saved");
check(slide.value === "87.5", "back at the saved value, the handle stayed at " + slide.value);
painted("87.5", "back at the saved value");

console.log(fails.join("\n"));
`

func TestTheScriptKeepsTheHandleAndTheBoxInStep(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	harness := filepath.Join(t.TempDir(), "harness.js")
	if err := os.WriteFile(harness, []byte(sliderHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, harness, filepath.Join("static", "services.js")).CombinedOutput()
	if err != nil {
		t.Fatalf("harness failed: %v\n%s", err, out)
	}
	if len(out) > 1 {
		t.Fatalf("services.js:\n%s", out)
	}
}
