package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// activityHarness runs activity.js against a stand-in activity page (the
// notable list, the empty note and a stubbed feed, no browser) and prints
// one line per check that failed. It takes the script's path.
//
// The events are invented; the times are worked out from a clock the
// harness moves itself, so the formatting is tested without waiting.
const activityHarness = `
const fs = require("fs");
const vm = require("vm");

const fails = [];
const check = (ok, what) => { if (!ok) fails.push(what); };

// A controllable clock: activity.js reads its "now" through Date.now().
const realNow = Date.now();
let fakeNow = realNow;
class FakeDate extends Date { static now() { return fakeNow; } }
const iso = (ms) => new FakeDate(ms).toISOString();

// A stand-in DOM: just enough of the elements the script builds.
function El(tag) {
  this.tagName = tag;
  this.className = "";
  this.textContent = "";
  this.children = [];
  this.attrs = {};
}
El.prototype.setAttribute = function (k, v) { this.attrs[k] = String(v); };
El.prototype.getAttribute = function (k) { return k in this.attrs ? this.attrs[k] : null; };
El.prototype.appendChild = function (n) { this.children.push(n); return n; };
El.prototype.replaceChildren = function (...ns) { this.children.length = 0; for (const n of ns) this.appendChild(n); };
El.prototype.insertBefore = function (n, o) { const i = this.children.indexOf(o); this.children.splice(i < 0 ? 0 : i, 0, n); return n; };
Object.defineProperty(El.prototype, "firstChild", { get() { return this.children[0] || null; } });

// The list stand-in: the list and the empty note, as a fresh activity page
// renders them.
const feedList = new El("ol");
feedList.className = "feed-list";
feedList.hidden = true;
const feedEmpty = new El("p");
feedEmpty.className = "feed-empty muted";
feedEmpty.textContent = "Nothing notable yet.";
feedEmpty.hidden = false;

const listeners = {};
const document = {
  addEventListener(name, fn) { (listeners[name] ||= []).push(fn); },
  querySelector(sel) {
    if (sel === ".feed-list") return feedList;
    if (sel === ".feed-empty") return feedEmpty;
    return null;
  },
  createElement(tag) { return new El(tag); },
};

const sources = [];
class FakeEventSource {
  constructor(url) { this.url = url; this.handlers = {}; sources.push(this); }
  addEventListener(type, fn) { (this.handlers[type] ||= []).push(fn); }
  close() {}
}
const ctx = {
  document,
  window: { EventSource: FakeEventSource },
  EventSource: FakeEventSource,
  Date: FakeDate,
  console,
};
vm.runInNewContext(fs.readFileSync(process.argv[2], "utf8"), ctx);

for (const fn of listeners["DOMContentLoaded"] || []) fn();
const source = sources[0];
if (!source) { console.log("the script did not open the feed"); process.exit(0); }
const emit = (type, data) => {
  const raw = typeof data === "string" ? data : JSON.stringify(data);
  for (const fn of source.handlers[type] || []) fn({ data: raw });
};

// The page's script keeps the notable events list: the opening message
// rebuilds it whole — a reconnect after a drop leaves no duplicates, and
// the empty note follows the rows — a single event goes to the top, the
// list trims to fifty, a repeated event (same workspace and id) is
// skipped, malformed data and missing fields are ignored, and the event
// text is built as text only. The page reads the company feed through
// exactly one subscription.
check(sources.length === 1, "the page opened " + sources.length + " feeds, want 1");
check(source.url === "/events", "the page reads the company feed, got " + source.url);

const nt = (o) => Object.assign({ workspace: "demo", workspace_name: "Demo", story: "S-1",
  story_title: "Watched", text: "moved to review", at: iso(fakeNow), id: "L-1" }, o);
const rowText = (i) => {
  const c = feedList.children[i];
  if (!c || !c.children) return "(no row " + i + ")";
  return c.children.map((k) => k.textContent).join(" | ");
};

// A fresh list starts as the page rendered it: empty, the note showing.
check(feedList.children.length === 0 && !feedEmpty.hidden && feedList.hidden === true,
  "the list does not start empty with the note showing");

// The opening message rebuilds the list whole, newest first, and the
// note follows the rows.
emit("notables", [nt({ id: "L-2", text: "merged into dev (b6ae87b)" }), nt({ id: "L-1" })]);
check(feedList.children.length === 2, "the opening list built " + feedList.children.length + " rows, want 2");
check(feedEmpty.hidden === true && feedList.hidden === false, "the rows left the note showing");
check(rowText(0).includes("merged into dev (b6ae87b)"), "the opening is not newest first: " + rowText(0));

// A reconnect's fresh message rebuilds it whole: no row is left behind
// or doubled.
emit("notables", [nt({ id: "L-2", text: "merged into dev (b6ae87b)" }), nt({ id: "L-1" })]);
check(feedList.children.length === 2, "the reconnect left " + feedList.children.length + " rows, want 2");

// The empty list brings the note back.
emit("notables", []);
check(feedList.children.length === 0 && !feedEmpty.hidden, "the empty list left rows or hid the note");

// A single event goes to the top, with its time, its workspace link by
// name and its story link by id and title.
emit("notable", nt({ id: "L-1", text: "first" }));
emit("notable", nt({ id: "L-2", text: "second" }));
check(feedList.children.length === 2 && feedEmpty.hidden === true, "the events did not fill the list");
check(rowText(0).includes("second") && rowText(1).includes("first"), "the new event is not at the top: " + rowText(0));
const row = feedList.children[0] || { children: [], attrs: {} };
const kids = row.children;
check(kids[0] && kids[0].tagName === "time" && kids[0].attrs && kids[0].attrs["datetime"] === iso(fakeNow),
  "the row lacks the time: " + JSON.stringify(kids[0] && kids[0].attrs));
check(kids[1] && kids[1].tagName === "a" && kids[1].attrs && kids[1].attrs["href"] === "/w/demo" &&
  kids[1].textContent === "Demo",
  "the row's workspace link is wrong: " + JSON.stringify(kids[1]));
check(kids[2] && kids[2].tagName === "a" && kids[2].attrs &&
  kids[2].attrs["href"] === "/w/demo/stories/S-1" && kids[2].textContent === "S-1 Watched",
  "the row's story link is wrong: " + JSON.stringify(kids[2]));

// A repeated event — the same workspace and id — is skipped; the same
// id in another workspace is another event.
emit("notable", nt({ id: "L-2", text: "second" }));
check(feedList.children.length === 2, "a repeated event doubled the list: " + feedList.children.length);
emit("notable", nt({ workspace: "other", workspace_name: "Other", id: "L-2", text: "elsewhere" }));
check(feedList.children.length === 3, "another workspace's event was skipped: " + feedList.children.length);

// The list trims to fifty: the newest fifty, the oldest out.
const fifty = [];
for (let i = 50; i >= 1; i--) fifty.push(nt({ id: "L-" + i, text: "event " + i }));
emit("notables", fifty);
check(feedList.children.length === 50 && rowText(0).includes("event 50"),
  "the list did not rebuild to fifty: " + feedList.children.length + " / " + rowText(0));
emit("notable", nt({ id: "L-51", text: "event 51" }));
check(feedList.children.length === 50 && rowText(0).includes("event 51"),
  "the list did not trim to the fifty newest: " + feedList.children.length + " / " + rowText(0));
check(!rowText(49).includes("event 1"), "the oldest row survived the trim: " + rowText(49));

// Malformed data and missing fields are nothing the list acts on.
const before = feedList.children.length;
emit("notable", "{not json");
emit("notable", "null");
emit("notable", JSON.stringify({ text: "no id or workspace" }));
emit("notables", "{not json");
emit("notables", "null");
check(feedList.children.length === before, "malformed data disturbed the list: " + feedList.children.length);

// The event text is built as text only: markup is shown as text.
emit("notable", nt({ id: "L-99", text: "<b>bold</b>" }));
const top = feedList.children[0] || {};
const span = (top.children || [])[3];
check(span && span.textContent === "<b>bold</b>" && span.tagName === "span",
  "the event text is not shown as text: " + JSON.stringify(span && { tag: span.tagName, text: span.textContent }));

console.log(fails.join("\n"));
`

// runActivityHarness runs the activity page's script through the harness.
func runActivityHarness(t *testing.T) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	harness := filepath.Join(dir, "harness.js")
	if err := os.WriteFile(harness, []byte(activityHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, harness, filepath.Join("static", "activity.js")).CombinedOutput()
	if err != nil {
		t.Fatalf("harness failed: %v\n%s", err, out)
	}
	if len(out) > 1 {
		t.Fatalf("activity.js:\n%s", out)
	}
}

// The activity page's script keeps the notable events list: the opening
// message rebuilds it whole — a reconnect after a drop leaves no
// duplicates, and the empty note follows the rows — a single event goes to
// the top, the list trims to fifty, a repeated event is skipped, and
// malformed data or markup is ignored or shown as text. The page reads
// the company feed through exactly one subscription.
func TestTheActivityScriptKeepsTheNotableList(t *testing.T) {
	runActivityHarness(t)
}
