package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// timesHarness runs times.js against a stand-in page (no browser) in the time
// zone given by TZ, and prints one line per check that failed. It takes the
// script's path and the zone's scenario. The times are invented; the
// harness's clock stands still at 2026-12-30T12:00:00Z.
const timesHarness = `
const fs = require("fs");
const vm = require("vm");
const fails = [];
const zone = process.argv[3];
const NOW = Date.parse("2026-12-30T12:00:00Z");
class FakeDate extends Date { constructor(...a) { super(...(a.length ? a : [NOW])); } }

let writes = 0;
function El(tag, attrs, text) {
  this.tagName = tag;
  this.nodeType = 1;
  this.attrs = attrs || {};
  this.children = [];
  this.text = text || "";
}
Object.defineProperty(El.prototype, "textContent", {
  get() { return this.text; },
  set(v) { writes++; this.text = String(v); },
});
El.prototype.getAttribute = function (k) { return k in this.attrs ? this.attrs[k] : null; };
El.prototype.querySelectorAll = function () {
  const out = [];
  for (const c of this.children) {
    if (c.tagName === "TIME" && "datetime" in c.attrs) out.push(c);
    out.push(...c.querySelectorAll());
  }
  return out;
};
const time = (at, form, text) => new El("TIME", Object.assign({ datetime: at }, form ? { "data-time": form } : {}), text || "as written");

// Each case: the instant, the form, and what each zone's reader is shown.
const cases = [
  ["2026-07-15T18:50:00Z", "", { "America/New_York": "2026-07-15 14:50", "Pacific/Auckland": "2026-07-16 06:50", UTC: "2026-07-15 18:50" }],
  ["2026-12-30T04:05:00Z", "", { "America/New_York": "2026-12-29 23:05", "Pacific/Auckland": "2026-12-30 17:05", UTC: "2026-12-30 04:05" }],
  // A row's time: the date only when it is not the reader's today. Now is
  // 07:00 on the 30th in New York, 01:00 on the 31st in Auckland, where this
  // one is today too.
  ["2026-12-30T11:30:00Z", "clock", { "America/New_York": "06:30", "Pacific/Auckland": "00:30", UTC: "11:30" }],
  ["2026-12-30T04:05:00Z", "clock", { "America/New_York": "29 Dec 23:05", "Pacific/Auckland": "30 Dec 17:05", UTC: "04:05" }],
  ["2026-12-30T04:05:00Z", "hm", { "America/New_York": "23:05", "Pacific/Auckland": "17:05", UTC: "04:05" }],
  ["2026-07-15T18:50:00+02:00", "hm", { "America/New_York": "12:50", "Pacific/Auckland": "04:50", UTC: "16:50" }],
];
const unreadable = ["", "yesterday", "2026-12-30", "2026-12-30T04:05:00", "2026-13-45T99:00:00Z"];

const root = new El("HTML");
const els = cases.map(([at, form]) => time(at, form));
const bad = unreadable.map((at) => time(at, ""));
root.children = [...els, ...bad];

let observed = null;
class Observer {
  constructor(fn) { this.fn = fn; }
  observe(target, options) {
    if (target !== root || !options.childList || !options.subtree) fails.push("the whole page is not watched");
    observed = this.fn;
  }
}
vm.runInNewContext(fs.readFileSync(process.argv[2], "utf8"),
  { document: { documentElement: root }, MutationObserver: Observer, Date: FakeDate, console });

cases.forEach(([at, form, want], i) => {
  if (els[i].text !== want[zone]) fails.push(at + " " + form + " reads " + els[i].text + ", want " + want[zone]);
});
unreadable.forEach((at, i) => {
  if (bad[i].text !== "as written") fails.push(JSON.stringify(at) + " was rewritten to " + bad[i].text);
});

// What arrives later: a time itself, or a piece of the page holding one; a
// text node, which is what a rewrite adds, is passed over.
if (!observed) {
  fails.push("nothing watches the page");
} else {
  const alone = time("2026-12-30T04:05:00Z", "hm");
  const inside = time("2026-12-30T04:05:00Z", "hm");
  const box = new El("DIV");
  box.children = [inside];
  observed([{ addedNodes: [alone, box, { nodeType: 3 }] }]);
  const want = cases[4][2][zone];
  if (alone.text !== want || inside.text !== want) fails.push("late arrivals read " + alone.text + " and " + inside.text);
  // A time already on the reader's clock is not written again, or each write
  // would set the watcher off.
  const before = writes;
  observed([{ addedNodes: [alone, box] }]);
  if (writes !== before) fails.push("a time already converted was written again");
}
console.log(fails.join("\n"));
`

// The page's times are put on the reader's own clock, summer time and the
// change of day included, as they load and as they arrive; what can't be read
// is left as it was.
func TestTheTimesScriptPutsTimesOnTheReadersClock(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	harness := filepath.Join(t.TempDir(), "harness.js")
	if err := os.WriteFile(harness, []byte(timesHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, zone := range []string{"America/New_York", "Pacific/Auckland", "UTC"} {
		t.Run(zone, func(t *testing.T) {
			cmd := exec.Command(node, harness, filepath.Join("static", "times.js"), zone)
			cmd.Env = append(os.Environ(), "TZ="+zone)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("harness failed: %v\n%s", err, out)
			}
			if len(out) > 1 {
				t.Fatalf("times.js in %s:\n%s", zone, out)
			}
		})
	}
}
