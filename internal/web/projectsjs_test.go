package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// projectsHarness runs projects.js against a stand-in page (a list of cards,
// a stubbed feed and a stubbed fetch, no browser) and prints one line per
// check that failed. The scenario is the whole check; the numbers are
// invented.
const projectsHarness = `
const fs = require("fs");
const vm = require("vm");

const fails = [];
const check = (ok, what) => { if (!ok) fails.push(what); };

// A stand-in DOM: just enough of the elements the script reads and the
// selectors it uses — a class, or a data attribute.
function El(tag) {
  this.tagName = tag;
  this.className = "";
  this.textContent = "";
  this.children = [];
  this.attrs = {};
}
El.prototype.setAttribute = function (k, v) { this.attrs[k] = String(v); };
El.prototype.getAttribute = function (k) { return k in this.attrs ? this.attrs[k] : null; };
// parent links a child to its parent, non-enumerably, so remove and after
// can find it and the stand-in elements still stringify cleanly.
function parent(n, p) { if (n && typeof n === "object") Object.defineProperty(n, "parentNode", { value: p, configurable: true, writable: true }); }
El.prototype.appendChild = function (n) { this.children.push(n); parent(n, this); return n; };
El.prototype.remove = function () {
  const p = this.parentNode;
  if (!p) return;
  const i = p.children.indexOf(this);
  if (i >= 0) p.children.splice(i, 1);
};
El.prototype.after = function (n) {
  const p = this.parentNode;
  if (!p) return;
  p.children.splice(p.children.indexOf(this) + 1, 0, n);
  parent(n, p);
};
function matches(el, sel) {
  let m;
  if ((m = /^\[data-([a-z-]+)="([^"]+)"\]$/.exec(sel))) return el.attrs["data-" + m[1]] === m[2];
  if ((m = /^\[data-([a-z-]+)\]$/.exec(sel))) return "data-" + m[1] in el.attrs;
  if (sel[0] === ".") return (el.className || "").split(/\s+/).includes(sel.slice(1));
  return false;
}
function all(el, sel) {
  const out = [];
  (function walk(e) {
    for (const c of e.children) {
      if (matches(c, sel)) out.push(c);
      walk(c);
    }
  })(el);
  return out;
}
El.prototype.querySelectorAll = function (sel) { return all(this, sel); };
El.prototype.querySelector = function (sel) { return all(this, sel)[0] || null; };

// The list the page renders: one card per workspace. The markup mirrors the
// committed template's, for every part of the card the script updates: the
// bar's segments, the counts line holding the pj-n numbers, and — only when
// something waits — the waiting line holding the held stories and then the
// questions line, whose whole text is the number and the plural. "other"
// waits on nothing and has no waiting line; "holds" waits on a held story
// and one question.
const list = new El("div");
list.className = "projects";
const COLS = ["backlog", "progress", "review", "merged"];
const qLine = (n) => n + (n === 1 ? " question open" : " questions open");
const holdLine = (i) => '<span class="pj-hold">S-9 Held ' + i + " — held: Invented</span>";
function card(ws, n) {
  const a = new El("article");
  a.className = "project";
  a.setAttribute("data-ws", ws);
  const bar = new El("div");
  bar.className = "pjbar";
  const counts = new El("p");
  counts.className = "pj-counts";
  for (const col of COLS) {
    const seg = new El("span");
    seg.className = "pj-seg pj-" + col;
    seg.setAttribute("style", "flex-grow: " + n[col]);
    bar.appendChild(seg);
    const s = new El("span");
    s.className = "pj-n";
    s.setAttribute("data-col", col);
    s.textContent = String(n[col]);
    counts.appendChild(s);
  }
  a.appendChild(bar);
  a.appendChild(counts);
  if (n.hold > 0 || n.questions > 0) {
    const w = new El("p");
    w.className = "pj-wait";
    for (let i = 0; i < n.hold; i++) {
      const h = new El("span");
      h.className = "pj-hold";
      h.textContent = "S-9 Held " + i + " — held: Invented";
      w.appendChild(h);
    }
    if (n.questions > 0) {
      const q = new El("span");
      q.className = "pj-q";
      q.textContent = qLine(n.questions);
      w.appendChild(q);
    }
    a.appendChild(w);
  }
  list.appendChild(a);
  return a;
}
const demo = card("demo", { backlog: 1, progress: 0, review: 0, merged: 0, questions: 1, hold: 0 });
const other = card("other", { backlog: 0, progress: 0, review: 0, merged: 0, questions: 0, hold: 0 });
const holds = card("holds", { backlog: 0, progress: 0, review: 0, merged: 0, questions: 1, hold: 1 });

// The markup the page re-read answers with: one card per workspace, with the
// numbers the scenario sets, in the template's own shape.
let fetched = {
  demo: { backlog: 1, progress: 0, review: 0, merged: 0, questions: 1, hold: 0 },
  other: { backlog: 0, progress: 0, review: 0, merged: 0, questions: 0, hold: 0 },
  holds: { backlog: 0, progress: 0, review: 0, merged: 0, questions: 1, hold: 1 },
};
const cardHtml = (ws, n) => '<article class="project" data-ws="' + ws + '">' +
  '<div class="pjbar">' + COLS.map((c) => '<span class="pj-seg pj-' + c + '" style="flex-grow: ' + n[c] + '"></span>').join("") + "</div>" +
  '<p class="pj-counts">' + COLS.map((c) => '<span class="pj-n" data-col="' + c + '">' + n[c] + "</span>").join("") + "</p>" +
  ((n.hold > 0 || n.questions > 0)
    ? '<p class="pj-wait">' + Array.from({ length: n.hold }, (_, i) => holdLine(i)).join("") +
      (n.questions > 0 ? '<span class="pj-q">' + qLine(n.questions) + "</span>" : "") + "</p>"
    : "") +
  "</article>";
const fetchHtml = () => Object.entries(fetched).map(([ws, n]) => cardHtml(ws, n)).join("");

const readyFns = [];
const document = {
  addEventListener(name, fn) { if (name === "DOMContentLoaded") readyFns.push(fn); },
  querySelector(sel) { return sel === ".projects" ? list : null; },
  createElement(tag) { return new El(tag); },
};
const sources = [];
class FakeEventSource {
  constructor(url) { this.url = url; this.handlers = {}; sources.push(this); }
  addEventListener(type, fn) { (this.handlers[type] ||= []).push(fn); }
  close() {}
}
// The page re-read stub: fetches are recorded, and every one answers with
// the markup fetched holds. With holdFetch set, a fetch waits until the
// scenario calls releaseFetch, so one can be in flight.
const fetches = [];
let holdFetch = false;
let releaseFetch = null;
const ctx = {
  document,
  window: { EventSource: FakeEventSource },
  EventSource: FakeEventSource,
  setTimeout: (fn, ms) => setTimeout(fn, ms),
  clearTimeout: (t) => clearTimeout(t),
  fetch: (url) => {
    fetches.push(url);
    const answer = { ok: true, text: () => Promise.resolve(fetchHtml()) };
    if (holdFetch) return new Promise((resolve) => { releaseFetch = () => resolve(answer); });
    return Promise.resolve(answer);
  },
  console,
};
vm.runInNewContext(fs.readFileSync(process.argv[2], "utf8"), ctx);

// The harness runs the script's DOMContentLoaded body itself: the script has
// only that one listener.
for (const fn of readyFns) fn();

const source = sources[0];
if (!source) { console.log("the script did not open the feed"); process.exit(0); }
check(source.url === "/events", "the script reads the company feed, got " + source.url);
const emit = (ws) => {
  for (const fn of source.handlers["change"] || []) fn({ data: JSON.stringify({ workspace: ws, kind: "story", id: "S-1" }) });
};
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const num = (art, col) => { const e = art.querySelector('[data-col="' + col + '"]'); return e && e.textContent; };
const seg = (art, col) => { const e = art.querySelector(".pj-" + col); return e && e.attrs["style"]; };
const pjQ = (art) => { const e = art.querySelector(".pj-q"); return e && e.textContent; };

async function main() {
  // The card starts as the page rendered it: one question open, singular.
  check(pjQ(demo) === "1 question open", "the card does not start with its questions line: " + pjQ(demo));

  // A change does not read the page at once: the read waits a moment after
  // the change, so a burst collapses into one.
  emit("demo");
  check(fetches.length === 0, "the change read the page at once: " + fetches.length + " reads so far");
  fetched.demo = { backlog: 0, progress: 1, review: 0, merged: 0, questions: 2 };
  await sleep(1100);
  check(fetches.length === 1 && fetches[0] === "/workspaces", "the change event did not read the page again: " + JSON.stringify(fetches));
  check(num(demo, "backlog") === "0", "the moved card's backlog is " + num(demo, "backlog") + ", want 0");
  check(num(demo, "progress") === "1", "the moved card's progress is " + num(demo, "progress") + ", want 1");
  check(seg(demo, "backlog") === "flex-grow: 0", "the bar's backlog segment is " + seg(demo, "backlog"));
  check(seg(demo, "progress") === "flex-grow: 1", "the bar's progress segment is " + seg(demo, "progress"));
  // The questions line follows the number live, plural and all.
  check(pjQ(demo) === "2 questions open", "the questions line is " + pjQ(demo) + ", want 2 questions open");
  // The other card keeps its numbers: the fresh page agrees with them.
  check(num(list.querySelectorAll("[data-ws]")[1], "backlog") === "0", "the untouched card's numbers moved");

  // A burst of changes in quick succession is one read, trailing the last.
  fetched.demo.progress = 2;
  emit("demo");
  emit("other");
  check(fetches.length === 1, "the burst read the page at once: " + fetches.length + " reads so far");
  await sleep(1100);
  check(fetches.length === 2, "a burst of two changes made " + fetches.length + " reads in all, want 2");
  check(num(demo, "progress") === "2", "the burst left the progress at " + num(demo, "progress") + ", want 2");

  // A change that lands while a read is in flight waits for it: at most one
  // read at a time, and a trailing one once it lands.
  holdFetch = true;
  fetched.demo.progress = 3;
  emit("demo");
  await sleep(1100);
  check(fetches.length === 3, "the read after the window did not start: " + fetches.length + " reads");
  emit("demo");
  check(fetches.length === 3, "a change during the read fetched at once: " + fetches.length + " reads");
  holdFetch = false;
  releaseFetch();
  await sleep(20);
  check(num(demo, "progress") === "3", "the landed read left the progress at " + num(demo, "progress") + ", want 3");
  await sleep(1100);
  check(fetches.length === 4, "the trailing read did not follow the landed one: " + fetches.length + " reads");

  // The line reads singular again when the number falls back to one.
  fetched.demo.questions = 1;
  emit("demo");
  await sleep(1100);
  check(pjQ(demo) === "1 question open", "the questions line is " + pjQ(demo) + ", want 1 question open");

  // A card rendered with no questions line grows one when the fresh card
  // has one, in the template's place: a waiting line after the counts.
  fetched.other.questions = 1;
  emit("other");
  await sleep(1100);
  const ow = other.querySelector(".pj-wait");
  check(ow !== null && ow.tagName === "p", "the grown card has no waiting line");
  check(pjQ(other) === "1 question open", "the grown line reads " + pjQ(other) + ", want 1 question open");
  const oc = other.querySelector(".pj-counts");
  check(other.children.indexOf(ow) > other.children.indexOf(oc), "the grown waiting line is not after the counts");
  check(fetches.length === 6, "the grown line's change made " + fetches.length + " reads, want 6");

  // The line goes when the fresh card's is gone. A card holding a held
  // story keeps its waiting line for the held stories — they are never
  // touched — and loses only the questions line.
  fetched.holds.questions = 0;
  emit("holds");
  await sleep(1100);
  check(pjQ(holds) === null, "the answered question's line is still there: " + pjQ(holds));
  const hw = holds.querySelector(".pj-wait");
  check(hw !== null && hw.children.length === 1 && hw.children[0].className === "pj-hold",
    "the held lines did not stay: " + JSON.stringify(hw && hw.children.map((c) => c.className)));
  check(fetches.length === 7, "the answered question's change made " + fetches.length + " reads, want 7");

  // A card with nothing left waiting loses the waiting line whole: no empty
  // shell is left behind.
  fetched.demo.questions = 0;
  emit("demo");
  await sleep(1100);
  check(pjQ(demo) === null, "the answered question's line is still there: " + pjQ(demo));
  check(demo.querySelector(".pj-wait") === null, "an empty waiting shell is left behind");
  check(fetches.length === 8, "the empty shell's change made " + fetches.length + " reads, want 8");

  // An event never adds a card the page did not render: a change for a
  // workspace with no card leaves the cards as they are.
  emit("stranger");
  await sleep(1100);
  check(list.querySelectorAll("[data-ws]").length === 3, "an event added a card: " + list.querySelectorAll("[data-ws]").length + " cards");

  // The fresh page's card for a workspace the page has no card for is not
  // taken as one to build: nothing about the stranger appears.
  check(fetches.length === 9, "the stranger's change made " + fetches.length + " reads, want 9");

  console.log(fails.join("\n"));
}
main();
`

func TestTheProjectsScriptKeepsTheCardsCurrent(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	harness := filepath.Join(dir, "harness.js")
	if err := os.WriteFile(harness, []byte(projectsHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, harness, filepath.Join("static", "projects.js")).CombinedOutput()
	if err != nil {
		t.Fatalf("harness failed: %v\n%s", err, out)
	}
	if len(out) > 1 {
		t.Fatalf("projects.js:\n%s", out)
	}
}
