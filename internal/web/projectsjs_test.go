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
El.prototype.appendChild = function (n) { this.children.push(n); return n; };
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

// The list the page renders: one card per workspace, each holding its
// numbers and its bar's segments. The markup mirrors the committed
// template's, for every number the script updates: the bar's columns are
// pj-n spans with a data-col each, and the questions line is a pj-q span
// whose whole text is the number and the plural — the template renders it
// only when the card has something waiting, so a card with nothing waiting
// has no pj-q span, as here "other" has none.
const list = new El("div");
list.className = "projects";
const COLS = ["backlog", "progress", "review", "merged"];
const qLine = (n) => n + (n === 1 ? " question open" : " questions open");
function card(ws, n) {
  const a = new El("article");
  a.className = "project";
  a.setAttribute("data-ws", ws);
  for (const col of COLS) {
    const s = new El("span");
    s.className = "pj-n";
    s.setAttribute("data-col", col);
    s.textContent = String(n[col]);
    a.appendChild(s);
    const seg = new El("span");
    seg.className = "pj-seg pj-" + col;
    seg.setAttribute("style", "flex-grow: " + n[col]);
    a.appendChild(seg);
  }
  if (n.questions > 0) {
    const q = new El("span");
    q.className = "pj-q";
    q.textContent = qLine(n.questions);
    a.appendChild(q);
  }
  list.appendChild(a);
  return a;
}
const demo = card("demo", { backlog: 1, progress: 0, review: 0, merged: 0, questions: 1 });
card("other", { backlog: 0, progress: 0, review: 0, merged: 0, questions: 0 });

// The markup the page re-read answers with: one card per workspace, with the
// numbers the scenario sets, in the template's own shape.
let fetched = { demo: { backlog: 1, progress: 0, review: 0, merged: 0, questions: 1 },
  other: { backlog: 0, progress: 0, review: 0, merged: 0, questions: 0 } };
const cardHtml = (ws, n) => '<article class="project" data-ws="' + ws + '">' +
  COLS.map((c) => '<span class="pj-n" data-col="' + c + '">' + n[c] + "</span>" +
    '<span class="pj-seg pj-' + c + '" style="flex-grow: ' + n[c] + '"></span>').join("") +
  (n.questions > 0 ? '<span class="pj-q">' + qLine(n.questions) + "</span>" : "") +
  "</article>";
const fetchHtml = () => Object.entries(fetched).map(([ws, n]) => cardHtml(ws, n)).join("");

const readyFns = [];
const document = {
  addEventListener(name, fn) { if (name === "DOMContentLoaded") readyFns.push(fn); },
  querySelector(sel) { return sel === ".projects" ? list : null; },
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

  // An event never adds a card the page did not render: a change for a
  // workspace with no card leaves the cards as they are.
  emit("stranger");
  await sleep(1100);
  check(list.querySelectorAll("[data-ws]").length === 2, "an event added a card: " + list.querySelectorAll("[data-ws]").length + " cards");

  // The fresh page's card for a workspace the page has no card for is not
  // taken as one to build: nothing about the stranger appears.
  check(fetches.length === 6, "the stranger's change made " + fetches.length + " reads, want 6");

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
