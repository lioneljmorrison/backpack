package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// floorHarness runs floor.js against a stand-in page (an empty floor, a
// header and a stubbed feed, no browser) and prints one line per check that
// failed. It takes the script's path and the scenario: "apply", "reconnect",
// "header" or "panel".
//
// The states are invented; the times are worked out from a clock the
// harness moves itself, so the two-minute dot rule is tested without
// waiting for it.
const floorHarness = `
const fs = require("fs");
const vm = require("vm");

const scenario = process.argv[3];
const fails = [];
const check = (ok, what) => { if (!ok) fails.push(what); };

// A controllable clock: floor.js reads its "now" through Date.now().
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
// parent links the child to its parent, non-enumerably, so the stand-in
// elements still stringify cleanly in a failed check's words.
function parent(n, p) { if (n && typeof n === "object") Object.defineProperty(n, "parentNode", { value: p, configurable: true, writable: true }); }
El.prototype.appendChild = function (n) { this.children.push(n); parent(n, this); return n; };
El.prototype.replaceChildren = function (...ns) { this.children.length = 0; for (const n of ns) this.appendChild(n); };
El.prototype.replaceChild = function (n, o) { const i = this.children.indexOf(o); if (i >= 0) { this.children[i] = n; parent(n, this); } return n; };
El.prototype.remove = function () {
  const p = this.parentNode;
  if (!p) return;
  const i = p.children.indexOf(this);
  if (i >= 0) p.children.splice(i, 1);
};
El.prototype.insertBefore = function (n, o) { const i = this.children.indexOf(o); this.children.splice(i < 0 ? 0 : i, 0, n); parent(n, this); return n; };
El.prototype.addEventListener = function (t, fn) { (this._ls ||= {})[t] ||= []; this._ls[t].push(fn); };
Object.defineProperty(El.prototype, "firstChild", { get() { return this.children[0] || null; } });
// classList reads and writes the element's classes, as the browser's does:
// the stand-in keeps them in className, the string the script and the page
// both carry.
Object.defineProperty(El.prototype, "classList", {
  get() {
    const self = this;
    const parts = () => (self.className || "").split(/\s+/).filter((c) => c !== "");
    return {
      contains: (c) => parts().includes(c),
      add(c) { if (!parts().includes(c)) self.className = (self.className ? self.className + " " : "") + c; },
      remove(c) { self.className = parts().filter((x) => x !== c).join(" "); },
    };
  },
});
El.prototype.querySelector = function (sel) { return find(this, sel.replace(/^\./, "")); };
// fire calls the listeners of one stand-in element, as a browser event would.
function fire(el, type, ev) {
  for (const fn of (el._ls && el._ls[type]) || []) fn(Object.assign({ target: el, currentTarget: el }, ev));
}
function find(el, cls) {
  for (const c of el.children) {
    if ((c.className || "").split(/\s+/).includes(cls)) return c;
    if (!c.children) continue; // a text node
    const deeper = find(c, cls);
    if (deeper) return deeper;
  }
  return null;
}
function textOf(n) {
  if (n == null) return "";
  return n.textContent + (n.children || []).map(textOf).join("");
}

const floor = new El("div");
floor.className = "floor";
const emptyP = new El("p");
emptyP.className = "muted empty-floor";
emptyP.textContent = "No agents yet.";
floor.appendChild(emptyP);

// The header stand-in: the pulse line and the three count numbers, as the
// page renders them.
const head = new El("div");
head.className = "floor-head";
const pulseLine = new El("polyline");
pulseLine.className = "pulse-line";
pulseLine.setAttribute("points", "0,23 120,23");
head.appendChild(pulseLine);
const statOf = (cls) => { const e = new El("strong"); e.className = cls; e.textContent = "0"; head.appendChild(e); return e; };
const nAt = statOf("n-at");
const nWait = statOf("n-wait");
const nAlarm = statOf("n-alarm");

// The waiting banner stand-in: as a fresh floor page renders it, hidden
// with nothing waiting.
const waitBanner = new El("section");
waitBanner.className = "waiting-banner";
waitBanner.hidden = true;

// The paused banner stand-in: hidden, with no program paused.
const pausedBanner = new El("section");
pausedBanner.className = "paused-banner";
pausedBanner.hidden = true;

// The body stand-in: the page's own classes, as layout.html renders them.
const body = new El("body");
body.className = "hq";

// The chat side panel's stand-ins, as a fresh floor page renders them: the
// panel shut, the toggle at the page's edge with its badge hidden over
// nothing unread, the list shut with the empty note in its place.
const chatToggle = new El("button");
chatToggle.className = "chat-toggle";
const chatBadge = new El("span");
chatBadge.className = "chat-badge";
chatBadge.textContent = "0";
chatBadge.hidden = true;
chatToggle.appendChild(chatBadge);
const chatList = new El("ol");
chatList.className = "chat-list";
chatList.hidden = true;
const chatEmpty = new El("p");
chatEmpty.className = "chat-empty muted";
chatEmpty.textContent = "Nothing asked yet.";
chatEmpty.hidden = false;
const chatClose = new El("button");
chatClose.className = "chat-close";
const chatPanel = new El("aside");
chatPanel.className = "chat-panel";
chatPanel.appendChild(chatClose);
chatPanel.appendChild(chatList);
chatPanel.appendChild(chatEmpty);

// The alarm list's stand-ins: the popover and the list inside it.
const alarmBox = new El("div");
alarmBox.className = "alarm-list";
const alarmUl = new El("ul");
alarmUl.innerHTML = "";

const listeners = {};
// The panels the scenario sets up, as the floor page renders them.
const sections = [];
const document = {
  addEventListener(name, fn) { (listeners[name] ||= []).push(fn); },
  body,
  querySelector(sel) {
    if (sel === ".floor") return floor;
    if (sel === ".floor-head") return head;
    if (sel === ".waiting-banner") return waitBanner;
    if (sel === ".paused-banner") return pausedBanner;
    if (sel === ".alarm-list") return alarmBox;
    if (sel === "[data-alarm-list]") return alarmUl;
    if (sel === "[data-chat-toggle]") return chatToggle;
    if (sel === "[data-chat-badge]") return chatBadge;
    if (sel === "[data-chat-panel]") return chatPanel;
    if (sel === "[data-chat-close]") return chatClose;
    if (sel === "[data-chat-list]") return chatList;
    if (sel === ".chat-empty") return chatEmpty;
    const m = /^section\.shoulder\[data-agent="([^"]+)"\]$/.exec(sel);
    if (m) return sections.find((s) => s.attrs["data-agent"] === m[1]) || null;
    return null;
  },
  createElement(tag) { return new El(tag); },
  createTextNode(text) { return { textContent: text }; },
};

const sources = [];
class FakeEventSource {
  constructor(url) { this.url = url; this.handlers = {}; this.closed = false; sources.push(this); }
  addEventListener(type, fn) { (this.handlers[type] ||= []).push(fn); }
  close() { this.closed = true; }
}
let tickFn = null;
// The page re-read stub: fetches are recorded, and every one answers with
// the markup the scenario sets in fetchHtml. With holdFetch set, a fetch
// waits until the scenario calls releaseFetch, so one can be in flight.
let fetchHtml = "";
// The answer to a read of the panel's earlier lines, as the page route
// answers it: JSON, newest first. With holdPages set, such a read waits
// until the scenario calls releasePages, so one can be in flight.
let pageJson = '{"lines":[]}';
let holdPages = 0;
const pendingPages = [];
const releasePages = () => { const fn = pendingPages.shift(); if (fn) fn(); };
let holdFetch = false;
let releaseFetch = null;
const fetches = [];
// The localStorage stand-in: seeded from the harness's fourth argument —
// what a reload would find in the store — and written by the script.
const store = process.argv[4] ? JSON.parse(process.argv[4]) : {};
const localStorage = {
  getItem: (k) => (k in store ? store[k] : null),
  setItem: (k, v) => { store[k] = String(v); },
};
const ctx = {
  document,
  window: { EventSource: FakeEventSource, localStorage },
  EventSource: FakeEventSource,
  setInterval: (fn) => { tickFn = fn; return 1; },
  setTimeout: (fn, ms) => setTimeout(fn, ms),
  clearTimeout: (t) => clearTimeout(t),
  Date: FakeDate,
  fetch: (url) => {
    fetches.push(url);
    if (url.indexOf("/lines/page") >= 0) {
      // The answer is read when the read starts, so a held read keeps its
      // own page whatever the scenario sets next.
      const payload = JSON.parse(pageJson);
      const answer = { ok: true, json: () => Promise.resolve(payload) };
      if (holdPages > 0) {
        holdPages--;
        return new Promise((resolve) => { pendingPages.push(() => resolve(answer)); });
      }
      return Promise.resolve(answer);
    }
    const answer = { ok: true, text: () => Promise.resolve(fetchHtml) };
    if (holdFetch) return new Promise((resolve) => { releaseFetch = () => resolve(answer); });
    return Promise.resolve(answer);
  },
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

// lineSource is the open panel's story-lines feed, if one is open.
const lineSource = () => sources.filter((s) => /\/lines$/.test(s.url) && !s.closed).pop() || null;
// fireLine sends one event to the open panel's story-lines feed.
const fireLine = (type, data) => {
  const s = lineSource();
  if (!s) return;
  const raw = typeof data === "string" ? data : JSON.stringify(data);
  for (const fn of s.handlers[type] || []) fn({ data: raw });
};

const desks = () => floor.children.filter((c) => c.tagName === "article");
const deskOf = (id) => desks().find((d) => d.attrs["data-agent"] === id);
const state = (o) => Object.assign({ name: "Alice", role: "agent" }, o);
const a1 = (o) => state(Object.assign({ agent_id: "a1", colour: "#123456", model: "m1",
  workspace: "demo", workspace_name: "Demo", story: "S-1", story_title: "Watched",
  stage: "build", try: 2, job: "building the change", job_start: iso(fakeNow - 60000),
  text: "Read the plan", at: iso(fakeNow) }, o));

// shoulder builds one panel as the floor page renders it: a section per
// desk, holding its story link, its job, its lines oldest at the top in
// the scrolling area, and its controls. An empty texts array is a story
// with no lines, which the page renders as the "No lines yet." note in
// place of the area. meta is optional: wsName, storyTitle and jobText
// name what the panel starts showing.
function shoulder(agent, ws, story, texts, meta) {
  meta = meta || {};
  const sec = new El("section");
  sec.className = "shoulder";
  sec.setAttribute("data-agent", agent);
  sec.setAttribute("data-ws", ws);
  sec.setAttribute("data-story", story);
  sec.hidden = true;
  const head = new El("div");
  head.className = "shoulder-head";
  const sp = new El("p");
  sp.className = "shoulder-story";
  const wa = new El("a");
  wa.className = "ws";
  wa.setAttribute("href", "/w/" + ws);
  wa.textContent = meta.wsName || ws;
  sp.appendChild(wa);
  sp.appendChild({ textContent: " · " });
  const sa = new El("a");
  sa.className = "story";
  sa.setAttribute("href", "/w/" + ws + "/stories/" + story);
  sa.textContent = meta.storyTitle ? story + " " + meta.storyTitle : story;
  sp.appendChild(sa);
  head.appendChild(sp);
  const close1 = new El("button");
  close1.className = "shoulder-close";
  close1.setAttribute("type", "button");
  close1.textContent = "Close";
  head.appendChild(close1);
  sec.appendChild(head);
  const jobP = new El("p");
  jobP.className = "desk-job";
  const jobS = new El("span");
  jobS.className = "job";
  jobS.textContent = meta.jobText || "";
  jobP.appendChild(jobS);
  sec.appendChild(jobP);
  if (texts.length > 0) {
    const lines = new El("div");
    lines.className = "shoulder-lines";
    for (const t of texts) {
      const p = new El("p");
      p.className = "wl";
      const at = new El("span");
      at.className = "wl-at";
      at.textContent = "2026-12-15 00:00";
      const ln = new El("span");
      ln.className = "wl-line wl-step";
      ln.textContent = t;
      p.appendChild(at);
      p.appendChild(ln);
      lines.appendChild(p);
    }
    sec.appendChild(lines);
  } else {
    const empty = new El("p");
    empty.className = "wl-empty muted";
    empty.textContent = "No lines yet.";
    sec.appendChild(empty);
  }
  const controls = new El("div");
  controls.className = "shoulder-controls";
  for (const action of ["/status", "/instruction"]) {
    const form = new El("form");
    form.className = "shoulder-form";
    form.setAttribute("action", "/w/" + ws + "/stories/" + story + action);
    controls.appendChild(form);
  }
  const heard = new El("span");
  heard.className = "heard";
  controls.appendChild(heard);
  sec.appendChild(controls);
  sections.push(sec);
  return sec;
}

// restShoulder builds one resting panel as the floor page renders it: the
// section of a desk that holds no story — empty data-ws and data-story, the
// header with its dot and chip, the "Not working a story." note, its recent
// lines oldest at the top (or the "No lines yet." note), and the controls
// with the last-heard and no forms.
function restShoulder(agent, texts) {
  const sec = new El("section");
  sec.className = "shoulder";
  sec.setAttribute("data-agent", agent);
  sec.setAttribute("data-ws", "");
  sec.setAttribute("data-story", "");
  sec.hidden = true;
  const head = new El("header");
  head.className = "shoulder-head";
  const av = new El("span");
  av.className = "avatar";
  const dot = new El("span");
  dot.className = "dot never";
  dot.setAttribute("title", "Not heard from yet");
  av.appendChild(dot);
  head.appendChild(av);
  const chip = new El("span");
  chip.className = "chip never";
  chip.textContent = "Free";
  head.appendChild(chip);
  const close2 = new El("button");
  close2.className = "shoulder-close";
  close2.setAttribute("type", "button");
  close2.textContent = "Close";
  head.appendChild(close2);
  sec.appendChild(head);
  const rest = new El("p");
  rest.className = "shoulder-rest muted";
  rest.textContent = "Not working a story.";
  sec.appendChild(rest);
  if (texts.length > 0) {
    const note = new El("p");
    note.className = "shoulder-rest-note muted";
    note.textContent = "Last lines from its open stories:";
    sec.appendChild(note);
    const lines = new El("div");
    lines.className = "shoulder-lines";
    for (const t of texts) {
      const p = new El("p");
      p.className = "wl";
      const ln = new El("span");
      ln.className = "wl-line wl-step";
      ln.textContent = t;
      p.appendChild(ln);
      lines.appendChild(p);
    }
    sec.appendChild(lines);
  } else {
    const empty = new El("p");
    empty.className = "wl-empty muted";
    empty.textContent = "No lines yet.";
    sec.appendChild(empty);
  }
  const controls = new El("div");
  controls.className = "shoulder-controls";
  const heard = new El("span");
  heard.className = "heard";
  heard.textContent = "Not heard from yet";
  controls.appendChild(heard);
  sec.appendChild(controls);
  sections.push(sec);
  return sec;
}

// headerScenario checks the header: at work from the desks' dots, the pulse
// from the lines agent updates carry, and the board's counts read again
// from the page when the board changes. It is the one scenario that waits:
// the re-read is a promise.
async function headerScenario() {
  // The header starts as the page rendered it: a flat pulse, no counts.
  check(pulseLine.attrs["points"] === "0,23 120,23", "the header does not start with a flat pulse, got " + pulseLine.attrs["points"]);

  // The opening message sets the count the page works out itself: the agent
  // with a fresh line is at work.
  emit("agents", [a1({}), state({ agent_id: "a2", name: "Bob", role: "reviewer" })]);
  check(nAt.textContent === "1", "the opening message left " + nAt.textContent + " at work, want 1");

  // An agent update carrying lines feeds the pulse: five lines in the last
  // bin are sixty a minute, the top of the line.
  emit("agent", a1({ lines: 5 }));
  const pts = String(pulseLine.attrs["points"]).split(" ");
  check(pts[pts.length - 1] === "120.0,2.0", "the pulse does not peak on the lines, got " + pulseLine.attrs["points"]);
  check(pts[0] === "0.0,23.0", "the pulse does not start flat, got " + pulseLine.attrs["points"]);

  // A minute later the window is empty again, and the heartbeat two minutes
  // old has the dot amber: nobody is at work.
  fakeNow += 61000;
  emit("agent", a1({ at: iso(fakeNow - 121000) }));
  check(String(pulseLine.attrs["points"]).endsWith("120.0,23.0"), "the pulse does not fall flat after the minute, got " + pulseLine.attrs["points"]);
  check(nAt.textContent === "0", "a heartbeat two minutes old still counts as at work: " + nAt.textContent);

  // A change event reads the board's counts again from the page itself —
  // not at once: the read waits a moment after the change, so a burst
  // collapses into one.
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  fetchHtml = '<span class="stat" data-stat="waiting"><strong class="n-wait">3</strong> waiting for your approval</span>';
  emit("change", { workspace: "demo", kind: "story", id: "S-1" });
  check(fetches.length === 0, "the change read the page at once: " + fetches.length + " reads so far");
  await sleep(1100);
  check(fetches.length === 1 && fetches[0] === "/", "the change event did not read the page again: " + JSON.stringify(fetches));
  check(nWait.textContent === "3", "the change event left " + nWait.textContent + " waiting, want 3");

  // A burst of changes in quick succession is one read, trailing the last.
  fetchHtml = fetchHtml.replace(">3<", ">4<");
  emit("change", { workspace: "demo", kind: "story", id: "S-2" });
  emit("change", { workspace: "demo", kind: "story", id: "S-3" });
  check(fetches.length === 1, "the burst read the page at once: " + fetches.length + " reads so far");
  await sleep(1100);
  check(fetches.length === 2, "a burst of two changes made " + fetches.length + " reads in all, want 2");
  check(nWait.textContent === "4", "the burst left " + nWait.textContent + ", want 4");

  // A change that lands while a read is in flight waits for it: at most one
  // read at a time, and a trailing one once it lands.
  holdFetch = true;
  fetchHtml = fetchHtml.replace(">4<", ">5<");
  emit("change", { workspace: "demo", kind: "story", id: "S-4" });
  await sleep(1100);
  check(fetches.length === 3, "the read after the window did not start: " + fetches.length + " reads");
  emit("change", { workspace: "demo", kind: "story", id: "S-5" });
  check(fetches.length === 3, "a change during the read fetched at once: " + fetches.length + " reads");
  holdFetch = false;
  releaseFetch();
  await sleep(20);
  check(nWait.textContent === "5", "the landed read left " + nWait.textContent + ", want 5");
  await sleep(1100);
  check(fetches.length === 4, "the trailing read did not follow the landed one: " + fetches.length + " reads");
}

// desksPage is the floor page's desks payload as the server renders it: the
// desk truth in its script tag, the block the change-triggered re-read takes
// the desks from — the agents in the same shape the feed's agent updates
// carry. payload is the tag's content verbatim.
const desksPage = (payload) =>
  '<script type="application/json" id="desks-data">' + payload + "</script>";

// rereadScenario checks the change-triggered re-read carrying the desks:
// the one read after a board change applies the desks' truth beside the
// counts — a changed desk redraws, an unchanged one is left alone (its
// hover and open state would flicker), an absent agent's desk goes, a new
// one arrives, and an empty roster shows its note — without touching the
// alarms, the chat, the waiting banner or the open panel, and
// without feeding the pulse. A burst collapses into one read with exactly
// one trailing read, and a malformed, missing or non-list block leaves the
// desks as they are. It waits, like the header scenario: the re-read is a
// promise.
async function rereadScenario() {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const countsHtml = '<span class="stat"><strong class="n-wait">2</strong> waiting for your approval</span>';
  const a2 = () => state({ agent_id: "a2", name: "Bob", role: "reviewer", workspace: "demo" });
  const a4 = () => state({ agent_id: "a4", name: "Dee", role: "agent", workspace: "demo",
    story: "S-4", story_title: "Fourth", stage: "plan", try: 1, at: iso(fakeNow) });

  // Three desks stand on the opening message.
  emit("agents", [a1({}), a2(), a4()]);
  check(desks().length === 3, "the opening built " + desks().length + " desks, want 3");
  const d1 = deskOf("a1"), d2 = deskOf("a2"), d4 = deskOf("a4");
  // The pulse as it stands: the check below is that a snapshot leaves it be.
  const pulseBefore = pulseLine.attrs["points"];

  // Things a re-read must leave alone: an alarm on a desk and in the
  // header's count, a chat message, and a waiting banner a previous
  // re-read showed.
  emit("alarm", { kind: "silent", actor: "prog", agent_id: "a4", workspace: "demo", story: "S-4",
    since: iso(fakeNow - 120000), text: "no line for 2 minutes" });
  emit("chat-message", chatMessage(1, "Hello"));
  fetchHtml = waitingPage(JSON.stringify(waitingItems({})).replace(/</g, "\\u003c"));
  emit("change", { workspace: "demo", kind: "story", id: "S-1" });
  await sleep(1100);
  check(waitBanner.hidden === false, "the banner did not show the waiting story");
  check(nAlarm.textContent === "1" && chatRows().length === 1,
    "the setup disturbed the alarm or the chat");

  // The vanished agent's panel is open: the snapshot takes its desk away
  // and the panel must stand, open and working.
  const sec4 = shoulder("a4", "demo", "S-4", ["first", "second"]);
  fire(d4, "click", { target: d4.querySelector(".who") });
  check(sec4.hidden === false, "clicking a4's desk did not open its panel");

  // The re-read carries the desks in the one read that also refreshes the
  // counts: a changed desk redraws with its new line and story, the
  // unchanged desk is the same element, the absent agent's desk goes and
  // the new one arrives. The pulse stays flat throughout: a snapshot never
  // feeds it, even when an agent carries lines.
  fetchHtml = countsHtml + desksPage(JSON.stringify([
    a1({ story: "S-2", story_title: "Second", stage: "check", try: 3, text: "Wrote the tests" }),
    a2(),
    state({ agent_id: "a3", name: "Cid", role: "agent", workspace: "demo", workspace_name: "Demo",
      story: "S-3", story_title: "Third", stage: "plan", try: 1, at: iso(fakeNow), lines: 9 }),
  ]).replace(/</g, "\\u003c"));
  const readsBefore = fetches.length;
  emit("change", { workspace: "demo", kind: "story", id: "S-2" });
  await sleep(1100);
  check(fetches.length === readsBefore + 1 && fetches[fetches.length - 1] === "/",
    "the change did not re-read the page once: " + JSON.stringify(fetches));
  check(nWait.textContent === "2", "the re-read left " + nWait.textContent + ", want 2");
  const u1 = deskOf("a1");
  check(u1 !== null && u1 !== d1, "the changed desk was not redrawn");
  check(u1 && textOf(u1).includes("Wrote the tests") && textOf(u1).includes("S-2 Second"),
    "the redrawn desk lacks the new line or story: " + (u1 && textOf(u1)));
  check(deskOf("a2") === d2, "the unchanged desk was redrawn, flickering its hover");
  check(!deskOf("a4") && desks().length === 3,
    "the absent agent's desk stayed: " + desks().length + " desks");
  check(deskOf("a3") !== undefined, "the new agent got no desk");
  check(pulseLine.attrs["points"] === pulseBefore,
    "the snapshot fed the pulse: " + pulseLine.attrs["points"]);
  check(sec4.hidden === false, "the vanished agent's desk removal closed its open panel");
  const src4 = lineSource();
  check(src4 !== null && src4.url === "/w/demo/stories/S-4/lines",
    "the vanished agent's panel lost its lines feed");
  fireLine("line", { agent_id: "a4", kind: "step", text: "third", at: iso(fakeNow) });
  const area4 = sec4.querySelector(".shoulder-lines");
  check(area4 && area4.children.length === 3,
    "the vanished agent's panel stopped working: " + (area4 && area4.children.length) + " lines");
  // The alarm, the chat and the banner all stand through it.
  check(nAlarm.textContent === "1", "the re-read took the alarm's count: " + nAlarm.textContent);
  check(chatRows().length === 1, "the re-read took the chat: " + chatRows().length + " rows");
  check(waitBanner.hidden === false && textOf(waitBanner).includes("Which way?"),
    "the re-read took the waiting banner");

  // A burst of changes is one read trailing the last — the desks ride the
  // same read — and a change during the read waits for exactly one trailing
  // read once it lands.
  const readsBurst = fetches.length;
  holdFetch = true;
  fetchHtml = countsHtml + desksPage(JSON.stringify([a1({})]).replace(/</g, "\\u003c"));
  emit("change", { workspace: "demo", kind: "story", id: "S-3" });
  emit("change", { workspace: "demo", kind: "story", id: "S-2" });
  await sleep(1100);
  check(fetches.length === readsBurst + 1, "the burst read more than once: " + (fetches.length - readsBurst) + " reads");
  emit("change", { workspace: "demo", kind: "story", id: "S-1" });
  check(fetches.length === readsBurst + 1, "a change during the read fetched at once: " + fetches.length + " reads");
  holdFetch = false;
  releaseFetch();
  await sleep(20);
  check(desks().length === 1 && deskOf("a1") !== undefined && !deskOf("a3"),
    "the landed read did not take the desks: " + desks().length + " desks");
  check(nAt.textContent === "1", "the landed read left " + nAt.textContent + " at work, want 1");
  await sleep(1100);
  check(fetches.length === readsBurst + 2, "the trailing read did not follow the landed one: " + (fetches.length - readsBurst) + " reads");

  // An empty roster shows the note again, and the at-work count empties
  // with it.
  fetchHtml = countsHtml + desksPage("[]");
  emit("change", { workspace: "demo", kind: "story", id: "S-1" });
  await sleep(1100);
  check(desks().length === 0, "the empty roster left " + desks().length + " desks");
  check(floor.children.some((c) => (c.className || "").split(/\s+/).includes("empty-floor")),
    "the empty roster shows no note");
  check(nAt.textContent === "0", "the empty roster left " + nAt.textContent + " at work");

  // A malformed block, a missing one, one that is not a list or null
  // leaves the desks as they are — no rebuild, no crash.
  emit("agents", [a1({}), a2()]);
  const keep1 = deskOf("a1"), keep2 = deskOf("a2");
  const badBlocks = [
    desksPage("{not json"),
    "",
    desksPage('{"agent_id":"a1"}'),
    desksPage("null"),
  ];
  for (const block of badBlocks) {
    fetchHtml = countsHtml + block;
    emit("change", { workspace: "demo", kind: "story", id: "S-1" });
    await sleep(1100);
    check(deskOf("a1") === keep1 && deskOf("a2") === keep2,
      "a bad block rebuilt or dropped the desks: " + block.slice(0, 60));
  }
}

// panelScenario checks the over-the-shoulder panel: a click on the desk
// opens it and lifts the desk, a click on the desk's links still navigates,
// a rebuild keeps the choice, and scrolling the panel's lines up to the top
// loads the earlier page — one read at a time, ending when a page answers
// fewer lines than the page size, with markup in a line shown as text.
// A resting desk's panel opens too: it shows the agent's recent lines the
// page rendered, reads and subscribes to nothing, upgrades in place when
// the agent takes a story, and follows header-only updates.
async function panelScenario() {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const pageReads = () => fetches.filter((u) => u.indexOf("/lines/page") >= 0);

  const sec = shoulder("a1", "demo", "S-1", ["first", "second"]);
  emit("agents", [a1({})]);
  const d1 = deskOf("a1");
  if (!d1) { check(false, "the snapshot built no desk for a1"); return; }
  check(sec.hidden === true, "the panel starts open");
  fire(d1, "click", { target: d1.querySelector(".job") });
  check(sec.hidden === false, "clicking the desk did not open its panel");
  check(d1.className === "desk selected", "the chosen desk is not lifted: " + d1.className);

  // A click on the desk's story link still navigates: the panel is left be.
  fire(d1, "click", { target: d1.querySelector(".story") });
  check(sec.hidden === false, "clicking the desk's story link closed the panel");
  check(d1.className === "desk selected", "clicking the desk's story link dropped the lift");

  // Clicking the open desk again closes it.
  fire(d1, "click", { target: d1.querySelector(".job") });
  check(sec.hidden === true, "clicking the open desk again did not close its panel");
  check(d1.className === "desk", "the closed desk stays lifted: " + d1.className);

  // Opening again, then an agent update rebuilds the desk: the choice and
  // the panel survive the rebuild.
  fire(d1, "click", { target: d1.querySelector(".job") });
  emit("agent", a1({ text: "Wrote the tests" }));
  const u = deskOf("a1");
  check(u && u !== d1 && u.className === "desk selected", "the rebuilt desk lost its lift: " + (u && u.className));
  check(sec.hidden === false, "the rebuild closed the panel");

  // A story with fewer lines than a page reads nothing on a scroll.
  const lines1 = sec.querySelector(".shoulder-lines");
  check(lines1 !== null, "the panel has no line area");
  lines1.scrollTop = 0;
  fire(lines1, "scroll");
  await sleep(20);
  check(pageReads().length === 0, "a story with fewer lines than a page read an earlier one: " + JSON.stringify(pageReads()));

  // A full page of lines may have earlier ones: scrolling up to the top
  // reads one page, prepended oldest-first, with its markup as text.
  const texts = [];
  for (let i = 0; i < 50; i++) texts.push("line " + i);
  const big = shoulder("a2", "demo", "S-2", texts);
  emit("agent", state({ agent_id: "a2", name: "Cara", role: "agent", workspace: "demo", workspace_name: "Demo", story: "S-2", story_title: "Second", stage: "plan", try: 1, at: iso(fakeNow) }));
  const d2 = deskOf("a2");
  if (!d2) { check(false, "the update built no desk for a2"); return; }
  fire(d2, "click", { target: d2.querySelector(".who") });
  check(big.hidden === false, "clicking a2's desk did not open its panel");
  check(sec.hidden === true, "opening a2's panel left a1's open");
  const lines2 = big.querySelector(".shoulder-lines");
  lines2.scrollTop = 200;
  fire(lines2, "scroll");
  check(pageReads().length === 0, "scrolling away from the top read: " + JSON.stringify(pageReads()));
  pageJson = JSON.stringify({ lines: [
    { agent_id: "a2", kind: "step", text: "<b>third</b>", at: "2026-12-14T10:00:00Z" },
    { agent_id: "a2", kind: "step", text: "second-older", at: "2026-12-14T09:00:00Z" },
  ]});
  lines2.scrollTop = 0;
  fire(lines2, "scroll");
  await sleep(20);
  check(pageReads().length === 1 && pageReads()[0] === "/w/demo/stories/S-2/lines/page?offset=50&limit=50",
    "the scroll did not read the earlier page: " + JSON.stringify(pageReads()));
  check(lines2.children.length === 52, "the earlier lines did not prepend: " + lines2.children.length + " lines");
  check(lines2.children[0].children[1].textContent === "second-older",
    "the earlier page is not oldest at the top: " + lines2.children[0].children[1].textContent);
  check(lines2.children[1].children[1].textContent === "<b>third</b>",
    "a fetched line's markup is not shown as text: " + lines2.children[1].children[1].textContent);
  check(lines2.children[0].children[1].className === "wl-line wl-step",
    "the fetched line's kind class is wrong: " + lines2.children[0].children[1].className);
  check(lines2.children[0].children[0].textContent === "2026-12-14 09:00",
    "the fetched line's time is " + lines2.children[0].children[0].textContent);

  // A page that answers fewer lines than the page size ends the loading.
  fire(lines2, "scroll");
  await sleep(20);
  check(pageReads().length === 1, "the end of the lines was read again: " + JSON.stringify(pageReads()));

  // A desk that holds no story opens its panel too: the panel shows the
  // agent and its recent lines as the page rendered them — no story's lines
  // are read and no lines route is opened, and scrolling the recent lines
  // reads no earlier page.
  const snaps = [];
  for (let i = 0; i < 50; i++) snaps.push("snap " + i);
  const rest = restShoulder("a3", snaps);
  emit("agent", state({ agent_id: "a3", name: "Dee", role: "agent" }));
  const d3 = deskOf("a3");
  if (!d3) { check(false, "the update built no desk for a3"); return; }
  fire(d3, "click", { target: d3.querySelector(".who") });
  check(rest.hidden === false, "clicking a resting desk did not open its panel");
  check(lineSource() === null, "opening a resting panel opened a lines feed");
  const restLines = rest.querySelector(".shoulder-lines");
  check(restLines !== null, "the resting panel has no line area");
  restLines.scrollTop = 0;
  fire(restLines, "scroll");
  await sleep(20);
  check(pageReads().length === 1, "scrolling a resting panel's recent lines read a page: " + JSON.stringify(pageReads()));

  // The agent takes a story while its resting panel is open: the panel
  // upgrades in place — the story link and the stage appear, the resting
  // body goes, the new story's first page is read oldest first, and the
  // lines feed opens on the new story.
  pageJson = JSON.stringify({ lines: [
    { agent_id: "a3", kind: "step", text: "First on S-3", at: "2026-12-21T10:00:00Z" },
  ]});
  emit("agent", state({ agent_id: "a3", name: "Dee", role: "agent", workspace: "demo",
    workspace_name: "Demo", story: "S-3", story_title: "Third", stage: "build", try: 1, at: iso(fakeNow) }));
  await sleep(20);
  check(rest.getAttribute("data-ws") === "demo" && rest.getAttribute("data-story") === "S-3",
    "the take did not point the resting panel at the story: " + rest.getAttribute("data-ws") + "/" + rest.getAttribute("data-story"));
  const rStory = rest.querySelector(".story");
  check(rStory !== null && rStory.getAttribute("href") === "/w/demo/stories/S-3" && rStory.textContent === "S-3 Third",
    "the take did not give the panel a story link: " + JSON.stringify(rStory && rStory.textContent));
  check(rest.querySelector(".desk-job") !== null, "the take did not give the panel a job");
  check(rest.querySelector(".shoulder-rest") === null && rest.querySelector(".shoulder-rest-note") === null,
    "the take left the resting body on the panel");
  check(pageReads().length === 2 && pageReads()[1] === "/w/demo/stories/S-3/lines/page?offset=0&limit=50",
    "the take did not read the new story's first page: " + JSON.stringify(pageReads()));
  const rLines = rest.querySelector(".shoulder-lines");
  check(rLines !== null && rLines !== restLines && rLines.children.length === 1 &&
    rLines.children[0].children[1].textContent === "First on S-3",
    "the take's first page did not land: " + JSON.stringify(rLines && rLines.children.length));
  check(lineSource() !== null && lineSource().url === "/w/demo/stories/S-3/lines",
    "the take did not open the new story's lines feed");

  // An update for a resting panel that names no story refreshes its header
  // only — the dot and the chip — and leaves the body be.
  const quiet = restShoulder("a4", []);
  emit("agent", state({ agent_id: "a4", name: "Eve", role: "agent" }));
  const d4 = deskOf("a4");
  if (!d4) { check(false, "the update built no desk for a4"); return; }
  fire(d4, "click", { target: d4.querySelector(".who") });
  check(quiet.hidden === false, "clicking the quiet desk did not open its panel");
  const readsBefore = pageReads().length;
  emit("agent", state({ agent_id: "a4", name: "Eve", role: "agent", at: iso(fakeNow), lines: 1 }));
  const qDot = quiet.querySelector(".dot");
  check(qDot !== null && qDot.className === "dot resting" && qDot.getAttribute("title") === "Free",
    "the resting header's dot did not follow the update: " + JSON.stringify(qDot && [qDot.className, qDot.getAttribute("title")]));
  const qChip = quiet.querySelector(".chip");
  check(qChip !== null && qChip.className === "chip resting" && qChip.textContent === "Free",
    "the resting header's chip did not follow the update: " + JSON.stringify(qChip && [qChip.className, qChip.textContent]));
  const qHeard = quiet.querySelector(".heard");
  check(qHeard !== null && qHeard.textContent === "",
    "the resting panel says how long it has been quiet: " + JSON.stringify(qHeard && qHeard.textContent));
  check(quiet.querySelector(".shoulder-rest") !== null && quiet.querySelector(".wl-empty") !== null,
    "the header-only update disturbed the resting body");
  check(pageReads().length === readsBefore,
    "the header-only update read a page: " + JSON.stringify(pageReads()));

  // The side drawer: its close button shuts the open panel, a click on
  // anything else leaves it be, and Escape shuts the desk panel first —
  // the chat panel only when no desk panel is open, and nothing with
  // neither open.
  const closeBtn = quiet.querySelector(".shoulder-close");
  check(closeBtn !== null, "the panel has no close button");
  // The update above rebuilt the desk, so the desk to check and to click
  // is the one the floor carries now, not the stand-in from before.
  const d4now = deskOf("a4");
  check(d4now !== null, "the quiet desk vanished from the floor");
  for (const fn of listeners["click"] || []) fn({ target: body });
  check(quiet.hidden === false, "a click on nothing closed the open panel");
  for (const fn of listeners["click"] || []) fn({ target: closeBtn });
  check(quiet.hidden === true, "the close button did not close the open panel");
  check(d4now && d4now.className === "desk", "the closed desk stays lifted: " + (d4now && d4now.className));
  // Escape shuts the open desk panel before the chat panel.
  fire(d4now, "click", { target: d4now.querySelector(".who") });
  check(quiet.hidden === false, "clicking the desk did not reopen its panel");
  fire(chatToggle, "click", {});
  check(chatPanel.classList.contains("open"), "the chat toggle did not open the chat panel");
  for (const fn of listeners["keydown"] || []) fn({ key: "Escape" });
  check(quiet.hidden === true, "Escape did not close the open desk panel");
  check(chatPanel.classList.contains("open"), "Escape closed the chat panel while a desk panel was open");
  // With no desk panel open, Escape closes the chat panel as today.
  for (const fn of listeners["keydown"] || []) fn({ key: "Escape" });
  check(!chatPanel.classList.contains("open"), "Escape no longer closes the chat panel");
  // Escape with nothing open does nothing.
  for (const fn of listeners["keydown"] || []) fn({ key: "Escape" });
  check(quiet.hidden === true && !chatPanel.classList.contains("open"),
    "Escape with nothing open changed the page");
}

// liveScenario checks the panel updating live: opening a desk subscribes to
// the story's lines route, a new line appears at the bottom, the view stays
// at the bottom unless the reader has scrolled up, an alarm on the desk leaves
// the panel's lines be, and a dropped route reconnects and fills the gap from
// the read route. A story the page rendered with no lines builds the area as
// the first line arrives — live, from a reconnect's fill, or both together.
// It is the one scenario that waits: the gap fill is a fetch.
async function liveScenario() {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

  const sec = shoulder("a1", "demo", "S-1", ["first", "second"]);
  emit("agents", [a1({})]);
  const d1 = deskOf("a1");
  if (!d1) { check(false, "the snapshot built no desk for a1"); return; }
  fire(d1, "click", { target: d1.querySelector(".job") });
  check(sec.hidden === false, "clicking the desk did not open its panel");
  const lines = sec.querySelector(".shoulder-lines");
  check(lines !== null, "the panel has no line area");
  check(lineSource() !== null, "opening the panel did not subscribe to the story's lines");
  // wlText is one line's text, or a marker when the line is not there, so a
  // missing line fails the check cleanly rather than crashing.
  const wlText = (i) => {
    const c = lines.children[i];
    return c && c.children && c.children[1] ? c.children[1].textContent : "(no line " + i + ")";
  };

  // The panel sits at the bottom: scrollHeight minus scrollTop minus the
  // visible height is nothing.
  lines.clientHeight = 300;
  lines.scrollHeight = 1000;
  lines.scrollTop = 700;

  // A new line appears at the bottom, and the view stays at the bottom.
  fireLine("line", { agent_id: "a1", kind: "step", text: "third", at: "2026-12-15T10:00:00Z" });
  check(lines.children.length === 3, "the new line did not appear: " + lines.children.length + " lines");
  check(wlText(2) === "third", "the new line's text is " + wlText(2));
  check(lines.children[2] && lines.children[2].children[0] &&
        lines.children[2].children[0].textContent === "2026-12-15 10:00",
    "the new line's time is " + (lines.children[2] && lines.children[2].children[0] && lines.children[2].children[0].textContent));
  check(lines.scrollTop === lines.scrollHeight,
    "the panel did not stay at the bottom: " + lines.scrollTop + " of " + lines.scrollHeight);

  // Scrolled up, a new line appears but the view does not jump: the new
  // lines wait below where the reader is.
  lines.scrollTop = 100;
  fireLine("line", { agent_id: "a1", kind: "step", text: "fourth", at: "2026-12-15T10:01:00Z" });
  check(lines.children.length === 4, "the new line did not appear while scrolled up: " + lines.children.length);
  check(lines.scrollTop === 100, "the panel jumped while the reader was scrolled up: " + lines.scrollTop);

  // An alarm on the desk leaves the panel's lines be.
  emit("alarm", { kind: "silent", actor: "prog", agent_id: "a1",
    since: iso(fakeNow - 120000), text: "no line for 2 minutes" });
  check(lines.children.length === 4, "an alarm disturbed the panel's lines: " + lines.children.length);

  // The story's instructions arrive as their view: an open instruction and
  // an outcome appear on the panel as text only — markup in a nudge's words
  // is shown as text — an empty view takes the area away, and malformed data
  // leaves it be.
  fireLine("instruction", { open: [{ kind: "nudge", text: "<b>wrap up</b>", by: "Jev", at: "2026-12-15T10:04:00Z" }], last: null });
  let area = sec.querySelector(".shoulder-instructions");
  check(area !== null && textOf(area).includes("nudge") && textOf(area).includes("<b>wrap up</b>"),
    "the instruction is not shown as text: " + textOf(area));
  fireLine("instruction", { open: [], last: { kind: "pause", done: false, reason: "building tests", by: "prog", at: "2026-12-15T10:05:00Z" } });
  area = sec.querySelector(".shoulder-instructions");
  check(area !== null && textOf(area).includes("pause refused: building tests by prog"),
    "the refused pause is not on the panel: " + textOf(area));
  fireLine("instruction", "{not json");
  fireLine("instruction", "null");
  check(textOf(sec.querySelector(".shoulder-instructions") || { textContent: "(gone)" }).includes("building tests"),
    "malformed data disturbed the panel");
  fireLine("instruction", { open: [], last: null });
  check(sec.querySelector(".shoulder-instructions") === null,
    "an empty view left an area on the panel");
  check(lines.children.length === 4, "the instruction events disturbed the panel's lines: " + lines.children.length);

  // The route drops and reconnects: the gap is filled from the read route,
  // whose page is newest first — the lines newer than the newest the panel
  // has are appended, oldest first.
  fireLine("error");
  pageJson = JSON.stringify({ lines: [
    { agent_id: "a1", kind: "step", text: "sixth", at: "2026-12-15T10:03:00Z" },
    { agent_id: "a1", kind: "step", text: "fifth", at: "2026-12-15T10:02:00Z" },
    { agent_id: "a1", kind: "step", text: "fourth", at: "2026-12-15T10:01:00Z" },
  ]});
  lines.scrollHeight = 1400;
  lines.clientHeight = 300;
  lines.scrollTop = 1100; // at the bottom again
  fireLine("open");
  await sleep(20);
  check(lines.children.length === 6, "the reconnect did not fill the gap: " + lines.children.length + " lines");
  check(wlText(4) === "fifth", "the gap is not oldest first: " + wlText(4));
  check(wlText(5) === "sixth", "the gap's newest line is " + wlText(5));
  check(lines.scrollTop === lines.scrollHeight,
    "the panel did not stay at the bottom after the gap fill: " + lines.scrollTop + " of " + lines.scrollHeight);

  // The first lines. A story the page rendered with no lines has the
  // "No lines yet." note; the panel builds the line area in the note's
  // place as lines arrive — live, from a reconnect's fill, or both
  // together. emptyPanel opens one such story's panel.
  const emptyPanel = (id, story) => {
    const s = shoulder(id, "demo", story, []);
    emit("agent", state({ agent_id: id, name: id, role: "agent", workspace: "demo",
      workspace_name: "Demo", story: story, story_title: story, stage: "plan", try: 1, at: iso(fakeNow) }));
    const d = deskOf(id);
    if (!d) { check(false, "the update built no desk for " + id); return null; }
    check(s.querySelector(".wl-empty") !== null, "the empty story's panel holds no note");
    fire(d, "click", { target: d.querySelector(".heard") });
    check(s.hidden === false, "clicking " + id + "'s desk did not open its panel");
    return s;
  };
  // lineText is one line's text in an area, or a marker when it is not
  // there, so a missing line fails the check cleanly rather than crashing.
  const lineText = (s, i) => {
    const l = s.querySelector(".shoulder-lines");
    const c = l && l.children[i];
    return c && c.children && c.children[1] ? c.children[1].textContent : "(no line " + i + ")";
  };

  // The first live line builds the area in the note's place: the line
  // appears, newest at the bottom, and the note is gone.
  const sA = emptyPanel("a2", "S-2");
  if (sA) {
    fireLine("line", { agent_id: "a2", kind: "step", text: "first work line", at: "2026-12-15T11:00:00Z" });
    const areas = sA.children.filter((c) => c.className === "shoulder-lines").length;
    check(areas === 1, "the first line left " + areas + " line areas, want 1");
    check(sA.querySelector(".wl-empty") === null, "the first line left the note behind");
    check(lineText(sA, 0) === "first work line", "the first line is not on the panel: " + lineText(sA, 0));
    check(lineText(sA, 1) === "(no line 1)", "the first line's panel holds more than the line: " + lineText(sA, 1));
    check(sA.hidden === false && sec.hidden === true, "opening the empty panel closed a1's");
  }

  // A reconnect's gap fill builds the area too when the story had no
  // lines at render: the fill's lines are the area's, oldest first.
  const sB = emptyPanel("a3", "S-3");
  if (sB) {
    fireLine("error");
    pageJson = JSON.stringify({ lines: [
      { agent_id: "a3", kind: "step", text: "second", at: "2026-12-15T12:01:00Z" },
      { agent_id: "a3", kind: "step", text: "first", at: "2026-12-15T12:00:00Z" },
    ]});
    fireLine("open");
    await sleep(20);
    check(sB.querySelector(".shoulder-lines") !== null, "the gap fill did not build a line area");
    check(sB.querySelector(".wl-empty") === null, "the gap fill left the note behind");
    check(lineText(sB, 0) === "first", "the filled area is not oldest first: " + lineText(sB, 0));
    check(lineText(sB, 1) === "second", "the filled area's newest line is " + lineText(sB, 1));
  }

  // The first line and a gap fill answering together: one area, no
  // duplicates. The line builds the area while the fill is in flight; the
  // fill anchors on the line it has and adds only what is newer. The page
  // fetch answers in microtasks, so the line fired after "open" lands
  // before the fill's answer does.
  const sC = emptyPanel("a4", "S-4");
  if (sC) {
    fireLine("error");
    pageJson = JSON.stringify({ lines: [
      { agent_id: "a4", kind: "step", text: "newer", at: "2026-12-15T13:01:00Z" },
      { agent_id: "a4", kind: "step", text: "live", at: "2026-12-15T13:00:00Z" },
    ]});
    fireLine("open");
    fireLine("line", { agent_id: "a4", kind: "step", text: "live", at: "2026-12-15T13:00:00Z" });
    await sleep(20);
    const areas = sC.children.filter((c) => c.className === "shoulder-lines").length;
    check(areas === 1, "the race left " + areas + " line areas, want 1");
    check(sC.querySelector(".wl-empty") === null, "the race left the note behind");
    check(lineText(sC, 0) === "live", "the race is not oldest first: " + lineText(sC, 0));
    check(lineText(sC, 1) === "newer", "the race did not add the newer line: " + lineText(sC, 1));
    check(lineText(sC, 2) === "(no line 2)", "the race duplicated a line: " + lineText(sC, 2));
  }
}

// The header's alarm count and the list it opens: the word follows the
// count, the count can be pressed only while an alarm stands, the list is
// the server's, re-read as the alarms change, and it shuts when the last one
// clears — but not while a reconnect passes the count through nothing.
async function alarmListScenario() {
  const toggle = new El("button");
  toggle.className = "alarm-toggle";
  toggle.disabled = true;
  const word = new El("span");
  word.className = "alarm-word";
  head.appendChild(toggle);
  head.appendChild(word);
  let shut = 0;
  alarmBox.hidePopover = () => { shut++; };
  const settle = () => new Promise((resolve) => setTimeout(resolve, 1300));
  const page = (items) => '<ul data-alarm-list>' + items + '</ul>';
  const loop = (agent, o) => Object.assign({ kind: "loop", actor: "prog", agent_id: agent }, o);

  fetchHtml = page("<li>one</li>");
  emit("alarm", loop("a1"));
  check(word.textContent === "alarm", "one alarm reads " + word.textContent);
  check(toggle.disabled === false, "the count of one alarm cannot be pressed");
  await settle();
  check(alarmUl.innerHTML === "<li>one</li>", "the list is " + alarmUl.innerHTML);

  fetchHtml = page("<li>one</li><li>two</li>");
  emit("alarm", loop("a2"));
  check(word.textContent === "alarms", "two alarms read " + word.textContent);
  await settle();
  check(alarmUl.innerHTML === "<li>one</li><li>two</li>", "the second alarm is not listed: " + alarmUl.innerHTML);

  // A reconnect: the opening clears the alarms and sends them again.
  emit("agents", []);
  emit("alarm", loop("a1"));
  emit("alarm", loop("a2"));
  await settle();
  check(shut === 0, "a reconnect shut the list");

  fetchHtml = page("<li>two</li>");
  emit("alarm", loop("a1", { cleared: true }));
  await settle();
  check(alarmUl.innerHTML === "<li>two</li>", "the cleared alarm is still listed: " + alarmUl.innerHTML);
  check(shut === 0, "the list shut while an alarm stands");

  fetchHtml = page("");
  emit("alarm", loop("a2", { cleared: true }));
  check(word.textContent === "alarms" && nAlarm.textContent === "0", "none reads " + nAlarm.textContent + " " + word.textContent);
  check(toggle.disabled === true, "the count of no alarms can be pressed");
  await settle();
  check(alarmUl.innerHTML === "", "the list is not empty: " + alarmUl.innerHTML);
  check(shut === 1, "the list did not shut as the last alarm cleared: " + shut);
}

// pauseButtonScenario checks that the panel offers Pause or Resume by the
// story's view, never both, and keeps to it when the controls are rebuilt.
function pauseButtonScenario() {
  const sec = restShoulder("a1", ["earlier"]);
  emit("agents", [state({ agent_id: "a1" })]);
  emit("agent", a1({ taken: true }));
  fire(deskOf("a1"), "click", { target: deskOf("a1").querySelector(".who") });
  const form = (act) => sec.querySelector(".shoulder-controls").children
    .find((c) => c.getAttribute && c.getAttribute("data-act") === act);
  const shown = () => ["pause", "resume"].filter((a) => form(a) && !form(a).hidden).join(",");
  check(shown() === "pause", "a running story offers " + shown());
  fireLine("instruction", { open: [{ kind: "pause", by: "Jev" }], last: null, paused: true });
  check(shown() === "resume", "a story asked to pause offers " + shown());
  let t = textOf(sec.querySelector(".shoulder-instructions"));
  check(t.includes("pause asked"), "an untaken pause does not say asked: " + t);
  fireLine("instruction", { open: [], last: { kind: "nudge", done: true, by: "prog" }, paused: true });
  check(shown() === "resume", "a paused story offers " + shown());
  // The job ends and the next begins: the controls are built afresh.
  emit("agent", a1({ taken: true, ended: true, job_end: iso(fakeNow) }));
  check(shown() === "", "a resting panel offers " + shown());
  emit("agent", a1({ taken: true, story: "S-2" }));
  check(shown() === "pause", "the next story offers " + shown());
  fireLine("instruction", { open: [], last: { kind: "pause", done: true, by: "prog" }, paused: true });
  check(shown() === "resume", "the next story, paused, offers " + shown());
  fireLine("instruction", { open: [{ kind: "resume", by: "Jev" }], last: null, paused: false });
  check(shown() === "pause", "a story asked to resume offers " + shown());
  t = textOf(sec.querySelector(".shoulder-instructions"));
  check(t.includes("resume asked"), "an untaken resume does not say asked: " + t);
  // Straight from a paused story to the next, without a rest between.
  fireLine("instruction", { open: [], last: { kind: "pause", done: true, by: "prog" }, paused: true });
  emit("agent", a1({ taken: true, story: "S-3" }));
  check(shown() === "pause", "a paused story's Resume stayed on the next: " + shown());
}

// alarmScenario checks the alarm: an alarm event raises the alarm on its
// desk and in the header's count, a cleared event takes them away, an alarm
// for an agent with no desk is counted and lands when a desk arrives, an
// idle alarm — no agent, a source instead — is counted in the header alone
// and never lands on a desk, and the fresh opening message takes the
// alarms whole — none left behind.
function alarmScenario() {
  emit("agents", [a1({})]);
  check(nAlarm.textContent === "0", "the floor starts with " + nAlarm.textContent + " alarms, want 0");

  // The raised alarm shows on the desk in its own line, and the count.
  emit("alarm", { kind: "silent", actor: "prog", agent_id: "a1", workspace: "demo", story: "S-1",
    since: iso(fakeNow - 120000), text: "no line for 2 minutes" });
  const banner = deskOf("a1").querySelector(".desk-alarm");
  check(banner !== null && banner.textContent === "no line for 2 minutes",
    "the alarm is not on the desk: " + JSON.stringify(banner && banner.textContent));
  check(nAlarm.textContent === "1", "the header counts " + nAlarm.textContent + " alarms, want 1");

  // A line clears it: the cleared event takes the banner and the count.
  emit("alarm", { kind: "silent", actor: "prog", agent_id: "a1", cleared: true });
  check(deskOf("a1").querySelector(".desk-alarm") === null, "the cleared alarm is still on the desk");
  check(nAlarm.textContent === "0", "the header counts " + nAlarm.textContent + " alarms after the clear, want 0");

  // An alarm for an agent with no desk is counted, and lands on its desk
  // when the agent's update arrives.
  emit("alarm", { kind: "silent", actor: "prog", agent_id: "a9", text: "no line for 2 minutes" });
  check(nAlarm.textContent === "1", "an alarm for an agent with no desk is not counted: " + nAlarm.textContent);
  emit("agent", state({ agent_id: "a9", name: "Eve", role: "agent" }));
  check(deskOf("a9").querySelector(".desk-alarm") !== null, "the added desk has no alarm");

  // The fresh opening message takes the alarms whole: a reconnect is told
  // of them again, and none is left behind.
  emit("alarm", { kind: "silent", actor: "prog", agent_id: "a1", text: "no line for 2 minutes" });
  emit("agents", [a1({}), state({ agent_id: "a2", name: "Bob", role: "reviewer" })]);
  check(deskOf("a1").querySelector(".desk-alarm") === null, "the fresh message left an alarm behind");
  check(nAlarm.textContent === "0", "the fresh message left " + nAlarm.textContent + " alarms, want 0");

  // Malformed alarm data is nothing the desks act on.
  emit("alarm", "{not json");
  emit("alarm", "null");
  emit("alarm", JSON.stringify({ agent_id: "" }));
  check(nAlarm.textContent === "0", "malformed alarm data disturbed the count: " + nAlarm.textContent);

  // An idle alarm has no agent: it attaches to no desk, but the header
  // still counts it — two idle sources of one program count as two, a
  // cleared one decrements, and the fresh opening message takes them
  // whole like the rest.
  const idleAlarm = (source, o) => Object.assign({ kind: "idle", actor: "prog", agent_id: "",
    source: source, since: iso(fakeNow - 300000), text: "free for 5 minutes while work waits" }, o);
  emit("alarm", idleAlarm("claude"));
  check(nAlarm.textContent === "1", "the idle alarm is not counted: " + nAlarm.textContent);
  check(desks().every((d) => d.querySelector(".desk-alarm") === null), "an idle alarm landed on a desk");
  emit("alarm", idleAlarm("codex"));
  check(nAlarm.textContent === "2", "two idle sources count " + nAlarm.textContent + ", want 2");
  emit("alarm", idleAlarm("claude", { cleared: true }));
  check(nAlarm.textContent === "1", "the cleared idle alarm left " + nAlarm.textContent + ", want 1");
  emit("agents", [a1({})]);
  check(nAlarm.textContent === "0", "the fresh message left " + nAlarm.textContent + " idle alarms, want 0");
}

// pausedScenario checks the banner of programs that say they cannot work:
// each message is the whole list, so it shows, changes and goes with it.
function pausedScenario() {
  emit("agents", [a1({})]);
  check(pausedBanner.hidden === true, "a fresh floor shows the paused banner");
  const pause = (o) => Object.assign({ actor: "prog", id: "p1", since: "2026-12-28T10:00:00Z", try_asked: false,
    connected: true, problems: [{ text: "the <b>host</b> is off", fix: "Turn it on" }] }, o);
  emit("pauses", [pause()]);
  let t = textOf(pausedBanner);
  check(pausedBanner.hidden === false, "the banner stayed hidden");
  for (const w of ["prog", "is paused", "2026-12-28 10:00", "the <b>host</b> is off", "Turn it on", "Try again"])
    check(t.includes(w), "the banner lacks " + w + ": " + t);
  check(!t.includes("not connected"), "a connected program reads as away: " + t);
  check(nAlarm.textContent === "1", "the pause is not counted: " + nAlarm.textContent);
  const form = pausedBanner.querySelector(".paused-try");
  check(form.getAttribute("action") === "/programs/try-again" && form.getAttribute("method") === "post", "the form goes elsewhere");
  const sent = Object.fromEntries(form.children.filter((c) => c.tagName === "input").map((c) => [c.getAttribute("name"), c.getAttribute("value")]));
  check(sent.program === "prog" && sent.pause === "p1", "the form sends " + JSON.stringify(sent));

  emit("alarm", { kind: "silent", actor: "prog", agent_id: "a1", text: "no line for 2 minutes" });
  check(nAlarm.textContent === "2", "a pause and an alarm count " + nAlarm.textContent);

  emit("pauses", [pause({ try_asked: true })]);
  t = textOf(pausedBanner);
  check(t.includes("Checking") && !t.includes("Try again"), "after a press: " + t);
  emit("pauses", [pause({ try_asked: true, connected: false })]);
  t = textOf(pausedBanner);
  check(t.includes("not connected") && t.includes("when it connects"), "a press while away: " + t);
  emit("pauses", [pause({ checked_at: "2026-12-28T10:05:00Z" }), pause({ actor: "other", id: "p2" })]);
  t = textOf(pausedBanner);
  check(t.includes("2026-12-28 10:05") && t.includes("still paused") && t.includes("Try again") && t.includes("other"), "after the check: " + t);

  emit("pauses", "{not json");
  emit("pauses", "null");
  check(pausedBanner.hidden === false, "malformed data hid the banner");
  emit("pauses", []);
  check(pausedBanner.hidden === true && textOf(pausedBanner) === "", "the banner outlived the pause");
  check(nAlarm.textContent === "1", "the ended pauses are still counted: " + nAlarm.textContent);

  // A reconnect starts afresh: a pause that ended meanwhile goes.
  emit("pauses", [pause()]);
  emit("agents", [a1({})]);
  check(pausedBanner.hidden === true, "a reconnect kept an old pause");
}

// kindsScenario checks the alarm map keyed on the kind and the agent, as
// the server raises them: an agent holds one alarm of each kind at once,
// so a cleared event takes its own kind's alarm only — the other kinds
// stand on the desk and in the count — a cleared event for an alarm the
// client never held changes nothing, two kinds clearing close together
// each take their own, and a reconnect's opening carries both kinds.
// The desk shows one alarm per agent: the one the server-rendered page
// shows, the last in List order — the kind that sorts last.
function kindsScenario() {
  emit("agents", [a1({}), state({ agent_id: "a2", name: "Bob", role: "reviewer" })]);
  const alarmText = (id) => {
    const d = deskOf(id);
    const b = d && d.querySelector(".desk-alarm");
    return b === null ? "(none)" : b.textContent;
  };

  // Two kinds raised for one agent: the header counts both, and the desk
  // shows the one the server-rendered page shows — silent sorts last, so
  // its alarm stands whatever order the events arrived in.
  emit("alarm", { kind: "silent", actor: "prog", agent_id: "a1", workspace: "demo", story: "S-1",
    since: iso(fakeNow - 120000), text: "no line for 2 minutes" });
  emit("alarm", { kind: "loop", actor: "prog", agent_id: "a1", workspace: "demo", story: "S-1",
    since: iso(fakeNow - 300000), text: "same failure 3 times in a row" });
  check(nAlarm.textContent === "2", "two kinds of one agent count " + nAlarm.textContent + ", want 2");
  check(alarmText("a1") === "no line for 2 minutes",
    "the desk does not show the last alarm in List order: " + alarmText("a1"));

  // A stage change clears the loop alarm: the silence stands, on the desk
  // and in the count.
  emit("alarm", { kind: "loop", actor: "prog", agent_id: "a1", cleared: true });
  check(nAlarm.textContent === "1", "clearing one kind left " + nAlarm.textContent + " alarms, want 1");
  check(alarmText("a1") === "no line for 2 minutes",
    "clearing the loop alarm took the silence alarm with it: " + alarmText("a1"));

  // A cleared event for an alarm the client never held changes nothing:
  // a kind it does not hold, another program's alarm, another agent's.
  emit("alarm", { kind: "overrun", actor: "prog", agent_id: "a1", cleared: true });
  check(nAlarm.textContent === "1", "clearing a kind never held moved the count: " + nAlarm.textContent);
  emit("alarm", { kind: "silent", actor: "other", agent_id: "a1", cleared: true });
  check(nAlarm.textContent === "1", "clearing another program's alarm moved the count: " + nAlarm.textContent);
  emit("alarm", { kind: "silent", actor: "prog", agent_id: "a2", cleared: true });
  check(nAlarm.textContent === "1", "clearing another agent's alarm moved the count: " + nAlarm.textContent);
  check(alarmText("a1") === "no line for 2 minutes",
    "a cleared event for an alarm never held disturbed the desk: " + alarmText("a1"));

  // Two kinds clearing close together: each takes its own, and the desk
  // and the count end empty.
  emit("alarm", { kind: "loop", actor: "prog", agent_id: "a1", text: "same failure 3 times in a row" });
  check(nAlarm.textContent === "2", "the pair did not raise: " + nAlarm.textContent);
  emit("alarm", { kind: "loop", actor: "prog", agent_id: "a1", cleared: true });
  check(nAlarm.textContent === "1", "the first clear left " + nAlarm.textContent + ", want 1");
  emit("alarm", { kind: "silent", actor: "prog", agent_id: "a1", cleared: true });
  check(nAlarm.textContent === "0", "the two clears left " + nAlarm.textContent + " alarms, want 0");
  check(alarmText("a1") === "(none)", "the two clears left an alarm on the desk: " + alarmText("a1"));

  // A reconnect's opening carries both kinds: after the fresh message
  // both raised alarms arrive and both stand — counted whole, the desk
  // showing the last in List order.
  emit("agents", [a1({})]);
  check(nAlarm.textContent === "0", "the fresh message left " + nAlarm.textContent + " alarms, want 0");
  emit("alarm", { kind: "loop", actor: "prog", agent_id: "a1", text: "same failure 3 times in a row" });
  emit("alarm", { kind: "silent", actor: "prog", agent_id: "a1", text: "no line for 2 minutes" });
  check(nAlarm.textContent === "2", "the opening carried " + nAlarm.textContent + " alarms, want 2");
  check(alarmText("a1") === "no line for 2 minutes",
    "the desk after the reconnect does not show the last alarm in List order: " + alarmText("a1"));
}

// followScenario checks the open panel following its agent: an update
// naming a different story rebuilds the panel from the new story's first
// page — oldest first, the lines feed re-subscribed, the story link, the
// stage and the control forms re-pointed — a read in flight for the old
// story lands nowhere the panel shows, an update naming no story keeps the
// panel as it has, a story that merges while open says it is done, and a
// closed panel has nothing to follow. It is the one scenario that waits:
// the rebuild reads a page.
async function followScenario() {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const pageReads = () => fetches.filter((u) => u.indexOf("/lines/page") >= 0);

  // The panel starts on a full page of the old story, so scrolling up
  // reads an earlier one.
  const texts = [];
  for (let i = 0; i < 50; i++) texts.push("line " + i);
  const sec = shoulder("a1", "demo", "S-1", texts,
    { wsName: "Demo", storyTitle: "Watched", jobText: "Building the change · try 2" });
  emit("agents", [a1({})]);
  const d1 = deskOf("a1");
  if (!d1) { check(false, "the snapshot built no desk for a1"); return; }
  fire(d1, "click", { target: d1.querySelector(".job") });
  check(sec.hidden === false, "clicking the desk did not open its panel");
  const lines1 = sec.querySelector(".shoulder-lines");
  check(lines1 !== null && lines1.children.length === 50,
    "the panel does not start with the story's lines");
  check(lineSource() !== null && lineSource().url === "/w/demo/stories/S-1/lines",
    "opening the panel did not subscribe to the story's lines");

  // The reader scrolls up: an earlier page for the old story is in flight
  // when the agent moves.
  holdPages = 1;
  pageJson = JSON.stringify({ lines: [
    { agent_id: "a1", kind: "step", text: "old-earlier", at: "2026-12-14T09:00:00Z" },
  ]});
  lines1.scrollTop = 0;
  fire(lines1, "scroll");
  check(pageReads().length === 1 && pageReads()[0] === "/w/demo/stories/S-1/lines/page?offset=50&limit=50",
    "the scroll did not read the earlier page: " + JSON.stringify(pageReads()));

  // The agent takes another story in another workspace: the panel follows
  // — the new story's first page, oldest first, in a fresh area.
  pageJson = JSON.stringify({ lines: [
    { agent_id: "a1", kind: "step", text: "newest", at: "2026-12-16T10:02:00Z" },
    { agent_id: "a1", kind: "step", text: "oldest", at: "2026-12-16T10:00:00Z" },
  ]});
  emit("agent", a1({ story: "S-2", story_title: "Chased", workspace: "other",
    workspace_name: "Other", stage: "plan", try: 1, job: "planning the story", taken: true }));
  await sleep(20);
  check(sec.getAttribute("data-story") === "S-2" && sec.getAttribute("data-ws") === "other",
    "the panel still stands on the old story: " + sec.getAttribute("data-ws") + "/" + sec.getAttribute("data-story"));
  check(pageReads().length === 2 && pageReads()[1] === "/w/other/stories/S-2/lines/page?offset=0&limit=50",
    "the move did not read the new story's first page: " + JSON.stringify(pageReads()));
  const lines2 = sec.querySelector(".shoulder-lines");
  check(lines2 !== null && lines2 !== lines1, "the move left the old story's line area on the panel");
  check(lines2 !== null && lines2.children.length === 2,
    "the new story's first page did not land: " + (lines2 && lines2.children.length) + " lines");
  check(lines2 !== null && lines2.children.length === 2 && lines2.children[0].children[1].textContent === "oldest",
    "the first page is not oldest first: " + (lines2 && lines2.children[0].children[1].textContent));
  check(lines2 !== null && lines2.children.length === 2 && lines2.children[1].children[1].textContent === "newest",
    "the first page's newest line is " + (lines2 && lines2.children[1].children[1].textContent));
  const wsLink = sec.querySelector(".ws");
  check(wsLink !== null && wsLink.getAttribute("href") === "/w/other" && wsLink.textContent === "Other",
    "the panel's workspace link did not follow the agent");
  const storyLink = sec.querySelector(".story");
  check(storyLink !== null && storyLink.getAttribute("href") === "/w/other/stories/S-2" && storyLink.textContent === "S-2 Chased",
    "the panel's story link did not follow the agent");
  const jobNow = sec.querySelector(".job");
  check(jobNow !== null && jobNow.textContent === "Planning the story",
    "the panel's job did not follow the agent: " + JSON.stringify(jobNow && jobNow.textContent));
  const controls = sec.querySelector(".shoulder-controls");
  const actions = controls ? controls.children
    .filter((c) => c.getAttribute && c.getAttribute("action"))
    .map((f) => f.getAttribute("action")) : [];
  check(actions.length > 0 && actions.every((a) => a.indexOf("/w/other/stories/S-2/") === 0),
    "the panel's control forms still point at the old story: " + JSON.stringify(actions));
  check(lineSource() !== null && lineSource().url === "/w/other/stories/S-2/lines",
    "the panel did not follow to the new story's lines");

  // A line posted to the new story arrives live.
  fireLine("line", { agent_id: "a1", kind: "step", text: "live", at: "2026-12-16T10:03:00Z" });
  check(lines2 !== null && lines2.children.length === 3 && lines2.children[2].children[1].textContent === "live",
    "the new story's live line did not land");

  // The in-flight read for the old story lands after the move: it answers
  // for the area the panel dropped, and reaches nothing the panel shows.
  releasePages();
  await sleep(20);
  check(sec.children.indexOf(lines1) === -1, "the old story's line area is still on the panel");
  check(sec.querySelector(".shoulder-lines") === lines2 && lines2.children.length === 3,
    "the old story's read landed on the panel after the move");

  // The agent moves to a workspace the page cannot read: the update names
  // no story, and the panel keeps what it has.
  const src = lineSource();
  emit("agent", a1({ story: "", story_title: "", workspace: "hidden",
    workspace_name: "Hidden", stage: "", try: 0 }));
  check(sec.getAttribute("data-story") === "S-2" && sec.getAttribute("data-ws") === "other",
    "an update naming no story moved the panel");
  check(lineSource() === src && src.closed === false,
    "an update naming no story disturbed the panel's lines");
  check(pageReads().length === 2,
    "an update naming no story read a page: " + JSON.stringify(pageReads()));

  // The story merges while the panel is open: the agent lets go of it, and
  // the panel rests, as the page renders it — nothing is read or subscribed.
  emit("agent", a1({ story: "S-2", story_title: "Chased", workspace: "other",
    workspace_name: "Other", stage: "merged", try: 1, merged: true }));
  check(sec.getAttribute("data-story") === "" && sec.querySelector(".shoulder-story") === null &&
    sec.querySelector(".desk-job") === null && sec.querySelector(".shoulder-form") === null,
    "the merged story is still on the panel");
  check(sec.querySelector(".shoulder-rest") !== null, "the panel does not say it rests");
  check(sec.querySelector(".shoulder-lines") === null, "the merged story still shows lines");
  check(lineSource() === null, "the merge left a lines feed open");
  check(pageReads().length === 2, "the merge read a page: " + JSON.stringify(pageReads()));

  // The panel is closed when the move lands: there is nothing to follow.
  const dNow = deskOf("a1");
  fire(dNow, "click", { target: dNow.querySelector(".heard") });
  check(sec.hidden === true, "clicking the open desk did not close its panel");
  emit("agent", a1({ story: "S-3", story_title: "Later", stage: "build", try: 2 }));
  check(sec.hidden === true, "a move while the panel is closed opened it");
  check(sec.getAttribute("data-story") === "", "a move while the panel is closed re-pointed it");
  check(pageReads().length === 2, "a move while the panel is closed read a page: " + JSON.stringify(pageReads()));
  check(lineSource() === null, "a move while the panel is closed opened a lines feed");
}

// waitingItems is one waiting story as the page's JSON payload carries it.
const waitingItems = (o) => Object.assign({ ws: "demo", ws_name: "Demo", story_id: "S-1",
  story_title: "Watched", asked_by: "prog", question_id: "abc123", text: "Which way?",
  options: ["Left", "Right"] }, o);
// waitingPage is the floor page's waiting payload as the server renders
// it: the JSON in its script tag, with the escaping Go's json encoder
// applies. payload is the tag's content verbatim.
const waitingPage = (payload) =>
  '<script type="application/json" id="waiting-data">' + payload + "</script>";

// bannerScenario checks the waiting banner: the change event re-reads the
// page and the banner takes the waiting list from it — shown, cleared,
// contained — without a reload. It waits, like the header scenario: the
// re-read is a promise.
async function bannerScenario() {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  check(waitBanner.hidden === true, "a fresh floor shows the waiting banner");

  // A story waits: the re-read shows the banner with the count, the story,
  // the asker, the question, its options and a way to answer it.
  fetchHtml = waitingPage(JSON.stringify(waitingItems({})).replace(/</g, "\\u003c"));
  emit("change", { workspace: "demo", kind: "story", id: "S-1" });
  check(fetches.length === 0, "the change read the page at once: " + fetches.length + " reads so far");
  await sleep(1100);
  check(fetches.length === 1 && fetches[0] === "/", "the change did not re-read the page: " + JSON.stringify(fetches));
  check(waitBanner.hidden === false, "the waiting banner stayed hidden with a story waiting");
  const t = textOf(waitBanner);
  check(t.includes("1 story waiting on you"), "the banner's count line reads: " + t);
  check(t.includes("Which way?"), "the banner lacks the question: " + t);
  check(t.includes("Left / Right"), "the banner lacks the options: " + t);
  check(t.includes("S-1 Watched"), "the banner lacks the story: " + t);
  check(t.includes("prog"), "the banner lacks the asker: " + t);
  const answer = waitBanner.querySelector(".answer");
  check(answer && answer.attrs["href"] === "/desk#q-abc123", "the answer link is wrong: " + JSON.stringify(answer));

  // Several wait: each is shown in the page's order with what waits behind
  // it, up to three, and the rest are counted.
  const many = (n) => waitingPage(JSON.stringify(Array.from({ length: n }, (_, i) =>
    waitingItems({ story_id: "S-" + (i + 1), text: "Question " + (i + 1) + "?", behind: i === 0 ? "4 stories wait behind it" : "" }))));
  const items = () => waitBanner.children.filter((c) => c.className === "waiting-item");
  fetchHtml = many(5);
  emit("change", { workspace: "demo", kind: "story", id: "S-1" });
  await sleep(1100);
  check(items().length === 3, "five waiting show " + items().length + " items, want 3");
  check(textOf(items()[0]).includes("Question 1?") && textOf(items()[0]).includes("4 stories wait behind it"),
    "the first item reads: " + textOf(items()[0]));
  check(!textOf(items()[1]).includes("behind it"), "the second item reads: " + textOf(items()[1]));
  check(textOf(waitBanner).includes("and 2 more on your desk"), "the banner does not count the rest: " + textOf(waitBanner));
  fetchHtml = many(2);
  emit("change", { workspace: "demo", kind: "story", id: "S-1" });
  await sleep(1100);
  check(items().length === 2, "two waiting show " + items().length + " items");
  check(!textOf(waitBanner).includes("more on your desk"), "two waiting still count more: " + textOf(waitBanner));

  // The question answered in another tab: the next re-read clears it.
  fetchHtml = waitingPage("null");
  emit("change", { workspace: "demo", kind: "story", id: "S-1" });
  await sleep(1100);
  check(waitBanner.hidden === true, "the answered question still shows on the banner");
  check(textOf(waitBanner) === "", "the cleared banner still carries text: " + textOf(waitBanner));

  // A malformed or huge question stays contained: plain text, cut on one
  // line. The payload's escaping must never break the page.
  const awkward = waitingItems({ text: "</script><b>x</b> " + "y".repeat(400) });
  fetchHtml = waitingPage(JSON.stringify(awkward).replace(/</g, "\\u003c"));
  emit("change", { workspace: "demo", kind: "story", id: "S-1" });
  await sleep(1100);
  check(waitBanner.hidden === false, "the awkward question hid the banner");
  const at = textOf(waitBanner);
  check(at.includes("…"), "the huge question is not truncated: " + at);
  check(at.includes("</script><b>x</b>"), "the question text is not kept as plain text: " + at);
  // The visible one-liner stays cut: the summary carries the cut line. The
  // full text waits shut inside the details — the way to expand it — as
  // plain text, so it is the summary the containment is measured on.
  const art = waitBanner.children[1];
  const sum = art.children.find((c) => c.tagName === "details").children[0];
  check(!sum.textContent.includes("y".repeat(160)), "the truncated question is too long: " + sum.textContent);

  // A payload that does not parse leaves the banner as it was.
  fetchHtml = '<script type="application/json" id="waiting-data">{not json}</script>';
  emit("change", { workspace: "demo", kind: "story", id: "S-1" });
  await sleep(1100);
  check(waitBanner.hidden === false, "a malformed payload hid the banner");
  check(textOf(waitBanner).includes("…"), "a malformed payload changed the banner: " + textOf(waitBanner));
}

// chatMessage is one kept message as the feed's event carries it.
const chatMessage = (seq, text) => ({ seq, actor: "prog", text, at: iso(fakeNow) });
// chatPage is the floor page's conversation payload as the server renders
// it: the JSON in its script tag, the tag the panel's open re-read takes
// the conversation from. payload is the tag's content verbatim.
const chatPage = (payload) =>
  '<script type="application/json" id="chat-data">' + payload + "</script>";
// chatRows are the messages the chat panel's list holds.
const chatRows = () => chatList.children.filter((c) => c.tagName === "li");
// CHAT_OPEN_KEY is the store's key for whether the panel was open.
const CHAT_OPEN_KEY = "backpack.floor.chat.open";

// chatPanelScenario checks the chat side panel: the toggle opens it over
// the desks and the close button, Escape or the toggle shuts it again, the
// conversation is read again on the open so the panel is never stale,
// messages keep arriving while it is shut with the badge counting what
// came in, the state is stored, and a slide interrupted mid-way settles
// cleanly. It waits, like the header scenario: the open's re-read of the
// page is a promise.
async function chatPanelScenario() {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

  // A fresh floor starts with the panel shut, the page unmarked and the
  // badge hidden over nothing unread.
  check(!chatPanel.classList.contains("open"), "a fresh floor starts with the chat panel open");
  check(body.className === "hq", "a fresh floor's body does not carry the page's own classes: " + body.className);
  check(chatBadge.hidden === true, "a fresh floor shows the chat badge over nothing unread");

  // The toggle opens the panel: it carries the open class, the page is
  // marked (the sheet and the scroll lock live in the styles), the state is
  // stored, the list scrolls to the latest message, and the conversation
  // is read again from the page.
  fetchHtml = chatPage(JSON.stringify([chatMessage(1, "Hello"), chatMessage(2, "There")]));
  chatList.scrollHeight = 400;
  chatList.clientHeight = 200;
  chatList.scrollTop = 0;
  fire(chatToggle, "click", {});
  check(chatPanel.classList.contains("open"), "the toggle did not open the chat panel");
  check(body.classList.contains("chat-open"), "opening the chat panel left the page unmarked");
  check(chatList.scrollTop === 400, "opening the chat panel did not scroll to the latest message");
  check(chatBadge.hidden === true, "opening the chat panel raised the badge");
  check(store[CHAT_OPEN_KEY] === "open", "opening the chat panel did not store the state: " + JSON.stringify(store));
  await sleep(20);
  check(fetches.includes("/"), "opening the chat panel did not re-read the page: " + JSON.stringify(fetches));
  check(chatRows().length === 2, "opening the chat panel did not take the conversation: " + chatRows().length + " rows");
  check(chatList.hidden === false && chatEmpty.hidden === true, "the conversation did not take the empty note's place");

  // Messages keep arriving while the panel is open: the list grows inside
  // it, the view stays at the bottom, and the badge is untouched.
  chatList.scrollHeight = 600;
  chatList.scrollTop = 400;
  emit("chat-message", chatMessage(3, "More"));
  check(chatRows().length === 3, "a message while open did not join the list: " + chatRows().length + " rows");
  check(chatList.scrollTop === 600, "a message while open left the view off the bottom: " + chatList.scrollTop);
  check(chatBadge.hidden === true, "a message while open raised the badge");
  emit("chat-message", chatMessage(3, "More"));
  check(chatRows().length === 3, "a repeated message while open doubled its row");

  // While the panel is shut the messages keep arriving, and the badge
  // counts what came in: once per message, not per answer line.
  fire(chatClose, "click", {});
  check(!chatPanel.classList.contains("open"), "the close button did not shut the chat panel");
  check(!body.classList.contains("chat-open"), "shutting the chat panel left the page marked");
  check(store[CHAT_OPEN_KEY] === "closed", "shutting the chat panel did not store the state: " + JSON.stringify(store));
  emit("chat-message", chatMessage(4, "While shut"));
  emit("chat-message", chatMessage(4, "While shut"));
  emit("chat-line", { seq: 4, lines: [{ seq: 90, agent_id: "prog", text: "Answered." }] });
  check(chatBadge.hidden === false, "a message while shut did not raise the badge");
  check(chatBadge.textContent === "1", "the badge reads " + chatBadge.textContent + ", want 1");

  // The toggle reopens it: the badge is cleared and the panel is whole.
  fire(chatToggle, "click", {});
  check(chatPanel.classList.contains("open"), "the toggle did not reopen the chat panel");
  check(chatBadge.hidden === true, "reopening the chat panel left the badge up");
  check(chatRows().length === 4, "reopening the chat panel lost messages: " + chatRows().length + " rows");

  // A slide interrupted: shut mid-open and reopened, it settles cleanly —
  // no half-open state — and closing again settles shut.
  fire(chatClose, "click", {});
  fire(chatToggle, "click", {});
  fire(chatToggle, "click", {});
  fire(chatToggle, "click", {});
  check(chatPanel.classList.contains("open"), "a slide interrupted mid-open left the panel shut");
  check(body.classList.contains("chat-open"), "a slide interrupted mid-open left the page unmarked");
  check(store[CHAT_OPEN_KEY] === "open", "a slide interrupted mid-open stored the wrong state: " + JSON.stringify(store));
  fire(chatToggle, "click", {});
  check(!chatPanel.classList.contains("open"), "a settled close left the panel open");
  check(!body.classList.contains("chat-open"), "a settled close left the page marked");
  check(store[CHAT_OPEN_KEY] === "closed", "a settled close stored the wrong state: " + JSON.stringify(store));

  // Escape shuts the open panel; on the shut panel it leaves the page
  // alone.
  fire(chatToggle, "click", {});
  for (const fn of listeners["keydown"] || []) fn({ key: "Escape" });
  check(!chatPanel.classList.contains("open"), "Escape did not shut the chat panel");
  check(!body.classList.contains("chat-open"), "Escape left the page marked");
  for (const fn of listeners["keydown"] || []) fn({ key: "Escape" });
  check(!chatPanel.classList.contains("open"), "Escape on the shut panel opened it");

  // The waiting banner and the chat toggle both stand: a re-read raises
  // the banner above the desks while the toggle stays at the page's edge,
  // neither hiding the other.
  fetchHtml = waitingPage(JSON.stringify(waitingItems({})).replace(/</g, "\\u003c"));
  emit("change", { workspace: "demo", kind: "story", id: "S-1" });
  await sleep(1100);
  check(waitBanner.hidden === false, "the chat panel hid the waiting banner");
  check(chatToggle.className === "chat-toggle", "the waiting banner moved the chat toggle: " + chatToggle.className);
  check(chatBadge.hidden === true, "the waiting banner raised the chat badge");
}

// chatReloadScenario checks the reload with the panel open: the store says
// it was open, so the page restores it and reads the conversation again —
// the panel is never stale — and messages that arrive while it is restored
// open still join it. It waits, like the header scenario: the load's
// re-read of the page is a promise.
async function chatReloadScenario() {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  // The restore and its re-read run at load, before the scenario; the page
  // markup is set here, before the re-read lands.
  fetchHtml = chatPage(JSON.stringify([chatMessage(1, "Hello"), chatMessage(2, "There")]));
  await sleep(20);
  check(chatPanel.classList.contains("open"), "a reload with the panel open did not restore it");
  check(body.classList.contains("chat-open"), "a reload with the panel open left the page unmarked");
  check(fetches.length === 1 && fetches[0] === "/", "the restored panel did not re-read the page once: " + JSON.stringify(fetches));
  check(chatRows().length === 2, "the restored panel did not take the conversation: " + chatRows().length + " rows");
  check(chatBadge.hidden === true, "the restored panel raised the badge");

  // A message arriving while the restored panel is open joins it at the
  // bottom, and the opening message rebuilds it whole without doubling.
  chatList.scrollHeight = 300;
  chatList.clientHeight = 100;
  chatList.scrollTop = 200;
  emit("chat-message", chatMessage(3, "More"));
  check(chatRows().length === 3, "a message while the restored panel is open did not join the list: " + chatRows().length + " rows");
  check(chatList.scrollTop === 300, "a message while the restored panel is open left the view off the bottom: " + chatList.scrollTop);
  emit("chat", [chatMessage(1, "Hello"), chatMessage(2, "There"), chatMessage(3, "More")]);
  check(chatRows().length === 3, "the opening message doubled a row on the restored panel: " + chatRows().length + " rows");
}

// stampsScenario checks the times the script paints (S-214): each is a time
// element carrying the exact instant, so the page's one script can put it on
// the reader's clock, and nothing the script compares is the painted text.
async function stampsScenario() {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const stamps = (n, out = []) => {
    if (n.tagName === "time") out.push(n);
    for (const c of n.children || []) stamps(c, out);
    return out;
  };
  const says = (e) => [e.getAttribute("datetime"), e.getAttribute("data-time"), e.textContent].join(" ");

  emit("pauses", [{ actor: "prog", id: "p1", since: "2026-12-28T10:00:00Z", checked_at: "2026-12-28T10:05:00Z",
    connected: false, try_asked: false, problems: [] }]);
  const paused = stamps(pausedBanner).map((e) => e.getAttribute("datetime") + " " + e.textContent).join("; ");
  check(paused === "2026-12-28T10:00:00Z 2026-12-28 10:00; 2026-12-28T10:05:00Z 2026-12-28 10:05",
    "the paused banner's times are " + paused);
  check(textOf(pausedBanner).includes("since 2026-12-28 10:00 · not connected"), "the pause reads " + textOf(pausedBanner));

  // A resting desk's last job: the hour and minute are a time of their own.
  emit("agent", a1({ agent_id: "a9", ended: true, job_end: "2026-12-15T10:00:30Z",
    last_job: "Last: failed while building on S-1, at 10:00. The reason is on the story" }));
  const last = deskOf("a9") && deskOf("a9").querySelector(".last-job");
  const at = last ? stamps(last) : [];
  check(at.length === 1 && says(at[0]) === "2026-12-15T10:00:30Z hm 10:00", "the last job's time is " + at.map(says));
  check(textOf(last) === "Last: failed while building on S-1, at 10:00. The reason is on the story", "it reads " + textOf(last));

  // A panel's lines, once the shared script has put them on the reader's
  // clock: a reconnect still knows the line it has.
  const sec = shoulder("a1", "demo", "S-1", []);
  emit("agents", [a1({})]);
  fire(deskOf("a1"), "click", { target: deskOf("a1").querySelector(".job") });
  fireLine("line", { agent_id: "a1", kind: "step", text: "third", at: "2026-12-15T10:00:00Z" });
  const lines = sec.querySelector(".shoulder-lines");
  const stamp = lines && lines.children[0].children[0];
  check(stamp && stamp.tagName === "time" && stamp.className === "wl-at" &&
    stamp.getAttribute("datetime") === "2026-12-15T10:00:00Z", "a live line's time is not a time element");
  if (!stamp) return;
  stamp.textContent = "2026-12-15 05:00";
  pageJson = JSON.stringify({ lines: [
    { agent_id: "a1", kind: "step", text: "fourth", at: "2026-12-15T10:01:00Z" },
    { agent_id: "a1", kind: "step", text: "third", at: "2026-12-15T10:00:00Z" },
  ] });
  fireLine("error", "{}");
  fireLine("open", "{}");
  await sleep(20);
  check(lines.children.length === 2, "the reconnect left " + lines.children.length + " lines, want 2: " + textOf(lines));
}

const finish = () => console.log(fails.join("\n"));
if (scenario === "stamps") {
  stampsScenario().then(finish);
} else if (scenario === "header") {
  headerScenario().then(finish);
} else if (scenario === "reread") {
  rereadScenario().then(finish);
} else if (scenario === "banner") {
  bannerScenario().then(finish);
} else if (scenario === "chatpanel") {
  chatPanelScenario().then(finish);
} else if (scenario === "chatreload") {
  chatReloadScenario().then(finish);
} else if (scenario === "panel") {
  panelScenario().then(finish);
} else if (scenario === "live") {
  liveScenario().then(finish);
} else if (scenario === "alarm") {
  alarmScenario();
} else if (scenario === "paused") {
  pausedScenario();
} else if (scenario === "pausebutton") {
  pauseButtonScenario();
} else if (scenario === "kinds") {
  kindsScenario();
} else if (scenario === "alarmlist") {
  alarmListScenario().then(finish);
} else if (scenario === "follow") {
  followScenario().then(finish);
} else if (scenario === "apply") {
  check(source.url === "/events?runs=1", "the script reads the company feed, got " + source.url);
  check(typeof tickFn === "function", "the script re-reads the desks on a timer");

  // The opening message is every agent's state: it builds the desks.
  emit("agents", [a1({}), state({ agent_id: "a2", name: "Bob", role: "reviewer" })]);
  check(desks().length === 2, "the snapshot built " + desks().length + " desks, want 2");
  const d1 = deskOf("a1");
  if (!d1) { check(false, "the snapshot built no desk for a1"); }
  else {
    const dot = d1.querySelector(".dot");
    check(dot && dot.className === "dot live", "a fresh line shows no teal dot, got " + (dot && dot.className));
    check(dot && dot.attrs["title"] === "Working", "the dot says " + (dot && dot.attrs["title"]));
    const chip = d1.querySelector(".chip");
    check(chip && chip.className === "chip live" && textOf(chip) === "Working",
      "a working desk shows no working chip: " + JSON.stringify(chip));
    const model = d1.querySelector(".model");
    check(model && model.textContent === "m1", "the desk lacks the model line, got " + (model && model.textContent));
    const story = d1.querySelector(".desk-story");
    const t = textOf(story);
    check(t.includes("Demo"), "the desk lacks the workspace name: " + t);
    check(t.includes("S-1 Watched"), "the desk lacks the story by id and title: " + t);
    check((story.children || []).some((c) => c.attrs && c.attrs["href"] === "/w/demo/stories/S-1"),
      "the desk's story link does not name the story");
    const line = d1.querySelector(".line");
    check(line && line.textContent === "Read the plan", "the desk lacks the line, got " + (line && line.textContent));
    check(d1.querySelector(".caret") !== null, "a working desk shows no typing caret");
    check(d1.querySelector(".segs") === null, "the desk still carries the story's bar");
    const job = d1.querySelector(".job");
    check(job && job.textContent === "Building the change · try 2", "the job is " + (job && job.textContent));
    const el1 = d1.querySelector(".elapsed");
    check(el1 && el1.textContent === "1 min", "the time on the job is " + (el1 && el1.textContent));
    check(d1.querySelector(".heard") === null, "a working desk says how long it has been quiet");
    const ini = d1.querySelector(".initials");
    check(ini && ini.textContent === "AL" && ini.attrs["style"] === "--agent: #123456",
      "the initials or colour are wrong: " + JSON.stringify(ini));
  }
  const d2 = deskOf("a2");
  check(d2 && (d2.querySelector(".dot") || {}).className === "dot never", "an agent not heard from shows no grey dot");
  check(d2 && (d2.querySelector(".chip") || {}).className === "chip never", "an agent not heard from shows no resting chip");
  check(d2 && (d2.querySelector(".heard") || {}).textContent === "Not heard from yet", "an agent not heard from says nothing");
  check(d2 && d2.querySelector(".caret") === null, "an agent not heard from shows a caret");

  // An update applies to its desk: the new line, the new stage.
  emit("agent", a1({ text: "Wrote the tests", stage: "check", job: "running the checks", try: 1, at: iso(fakeNow - 30000) }));
  check(desks().length === 2, "an update built " + desks().length + " desks, want no more");
  const u = deskOf("a1");
  check((u.querySelector(".line") || {}).textContent === "Wrote the tests", "the update's line did not land");
  check((u.querySelector(".dot") || {}).className === "dot live", "a recent line shows no teal dot");
  check(u.querySelector(".caret") !== null, "a working desk shows no typing caret");
  check((u.querySelector(".job") || {}).textContent === "Running the checks", "the update's job did not land");

  // The dot turns amber two minutes after the heartbeat, and back with a
  // fresh line; the caret goes with the amber.
  emit("agent", a1({ at: iso(fakeNow - 121000) }));
  check((deskOf("a1").querySelector(".dot") || {}).className === "dot silent",
    "a line two minutes old shows no amber dot");
  check(deskOf("a1").querySelector(".caret") === null, "a silent desk keeps its caret");
  emit("agent", a1({ at: iso(fakeNow - 119000) }));
  check((deskOf("a1").querySelector(".dot") || {}).className === "dot live",
    "a line just under two minutes shows no teal dot");
  check(deskOf("a1").querySelector(".caret") !== null, "a fresh line shows no caret");

  // The timer turns the dot amber without an event: the heartbeat is old
  // enough now that the two minutes have passed.
  fakeNow += 3000;
  tickFn();
  const dot = deskOf("a1").querySelector(".dot");
  check(dot && dot.className === "dot silent", "the timer did not turn the dot amber");
  check((deskOf("a1").querySelector(".heard") || {}).textContent === "Nothing heard for 2 min",
    "the timer did not say how long it is quiet, got " + (deskOf("a1").querySelector(".heard") || {}).textContent);
  fakeNow += 60000;
  tickFn();
  check((deskOf("a1").querySelector(".heard") || {}).textContent === "Nothing heard for 3 min",
    "the quiet time did not count up: " + (deskOf("a1").querySelector(".heard") || {}).textContent);
  check((deskOf("a1").querySelector(".elapsed") || {}).textContent === "2 min",
    "the time on the job did not count up: " + (deskOf("a1").querySelector(".elapsed") || {}).textContent);
  check(deskOf("a1").querySelector(".caret") === null, "the timer left the caret on a silent desk");
  fakeNow = realNow;

  // An update for an agent with no desk adds one.
  emit("agent", state({ agent_id: "a3", name: "Cara", role: "agent", workspace: "late" }));
  const d3 = deskOf("a3");
  check(desks().length === 3, "an update for a stranger built " + desks().length + " desks, want 3");
  check(d3 && textOf(d3).includes("Cara"), "the added desk lacks the agent's name");
  check(d3 && (d3.querySelector(".dot") || {}).className === "dot never", "the added desk's dot is wrong");

  // Malformed data is nothing the desks act on.
  emit("agent", "{not json");
  emit("agent", "null");
  check(desks().length === 3, "malformed data disturbed the desks");

} else if (scenario === "hold") {
  // The story an agent holds decides its card, not the clock: a fresh
  // heartbeat on a story waiting for an answer shows amber and "Waiting
  // for your answer", and a story paused for any other reason shows grey
  // and "Paused" — even with a heartbeat fresh enough to look working.
  emit("agents", [
    a1({ story_status: "on_hold", question_open: true, hold_reason: "Which way?" }),
    state({ agent_id: "a2", name: "Bob", role: "agent", story: "S-2", story_title: "Paused thing",
      story_status: "on_hold", hold_reason: "waiting on infra", at: iso(fakeNow) }),
  ]);
  const w = deskOf("a1");
  check(w && (w.querySelector(".dot") || {}).className === "dot silent",
    "a waiting desk does not show the amber dot: " + JSON.stringify(w && (w.querySelector(".dot") || {}).className));
  const wc = w && w.querySelector(".chip");
  check(wc && wc.className === "chip silent" && textOf(wc) === "Waiting for your answer",
    "a waiting desk shows " + JSON.stringify(wc));
  check(w && w.querySelector(".caret") === null, "a waiting desk shows a caret");
  const p = deskOf("a2");
  check(p && (p.querySelector(".dot") || {}).className === "dot resting",
    "a paused desk does not show the grey dot: " + JSON.stringify(p && (p.querySelector(".dot") || {}).className));
  const pc = p && p.querySelector(".chip");
  check(pc && pc.className === "chip resting" && textOf(pc) === "Paused",
    "a paused desk shows " + JSON.stringify(pc));
  // The timer does not undo either card: waiting and paused do not depend
  // on the clock, so a tick keeps them as they are.
  fakeNow += 300000;
  tickFn();
  fakeNow = realNow;
  const w2 = deskOf("a1");
  check(w2 && (w2.querySelector(".dot") || {}).className === "dot silent" &&
    textOf(w2.querySelector(".chip")) === "Waiting for your answer",
    "the timer undid the waiting card");
  const p2 = deskOf("a2");
  check(p2 && (p2.querySelector(".dot") || {}).className === "dot resting" &&
    textOf(p2.querySelector(".chip")) === "Paused",
    "the timer undid the paused card");

} else if (scenario === "relay") {
  // A finished job lets go of the story at once, and stays at rest however
  // long it says nothing; a later line takes the story up again.
  const ended = { ended: true, job_end: iso(fakeNow), text: "Building the change, try 2 finished",
    last_job: "Last: built S-1, 1 min, at 10:00" };
  emit("agents", [a1({}), state({ agent_id: "a2", name: "Bob", role: "reviewer" })]);
  check(nAt.textContent === "1", "one agent at work, got " + nAt.textContent);
  emit("agent", a1(ended));
  const rests = (when) => {
    const d = deskOf("a1");
    check((d.querySelector(".dot") || {}).className === "dot resting" && textOf(d.querySelector(".chip")) === "Free",
      when + " the finished desk does not rest: " + textOf(d.querySelector(".chip")));
    check(d.querySelector(".desk-story") === null && d.querySelector(".desk-job") === null &&
      d.querySelector(".linebox") === null && d.querySelector(".heard") === null,
      when + " the finished desk keeps its story: " + textOf(d));
    check(textOf(d.querySelector(".last-job")) === "Last: built S-1, 1 min, at 10:00",
      when + " the desk does not say what it did last: " + textOf(d.querySelector(".last-job")));
    check(nAt.textContent === "0", when + " the header counts " + nAt.textContent + " at work");
  };
  rests("at once");
  fakeNow += 3600000;
  tickFn();
  rests("an hour later");
  fakeNow = realNow;
  emit("agent", a1({ job_start: iso(fakeNow), text: "On to the next task" }));
  check((deskOf("a1").querySelector(".elapsed") || {}).textContent === "0 s" && nAt.textContent === "1",
    "a later line did not start the job again: " + textOf(deskOf("a1")));
  // A start the board does not know shows no time.
  emit("agent", a1({ job_start: "" }));
  check(deskOf("a1").querySelector(".elapsed") === null, "a time was made up");
  // The asker waits although its job has ended; another finished agent on
  // the same story rests, and so does one whose story went back.
  const held = Object.assign({ story_status: "on_hold", question_open: true }, ended);
  emit("agent", a1(Object.assign({ asked: true }, held)));
  check(textOf(deskOf("a1").querySelector(".chip")) === "Waiting for your answer" &&
    deskOf("a1").querySelector(".desk-story") !== null && deskOf("a1").querySelector(".elapsed") === null &&
    deskOf("a1").querySelector(".heard") === null, "the asker's desk: " + textOf(deskOf("a1")));
  emit("agent", a1(held));
  check(textOf(deskOf("a1").querySelector(".chip")) === "Free", "a finished agent that did not ask waits");
  emit("agent", a1({ story_status: "backlog", at: iso(fakeNow - 600000) }));
  check(textOf(deskOf("a1").querySelector(".chip")) === "Free" && deskOf("a1").querySelector(".desk-story") === null,
    "a desk whose story went back does not rest: " + textOf(deskOf("a1")));
} else if (scenario === "relaypanel") {
  // The open panel follows the desk: the controls of a taken story, rest
  // when the job ends, and the story again when the next begins.
  const sec = restShoulder("a1", ["earlier"]);
  emit("agents", [state({ agent_id: "a1" })]);
  // The job begins while the panel is closed: opening it shows the desk as
  // it is now, not as the page loaded.
  emit("agent", a1({ taken: true }));
  fire(deskOf("a1"), "click", { target: deskOf("a1").querySelector(".who") });
  const actions = () => (sec.querySelector(".shoulder-controls").children || [])
    .filter((c) => c.getAttribute && c.getAttribute("action")).map((f) => f.getAttribute("action"));
  check(actions().length === 5 && actions().every((a) => a.indexOf("/w/demo/stories/S-1/") === 0),
    "a taken story's panel carries no controls: " + JSON.stringify(actions()));
  check((sec.querySelector(".job") || {}).textContent === "Building the change · try 2", "the panel shows no job");
  emit("agent", a1({ taken: true, ended: true, job_end: iso(fakeNow), last_job: "Last: built S-1, at 10:00" }));
  check(sec.getAttribute("data-story") === "" && sec.querySelector(".shoulder-story") === null &&
    sec.querySelector(".desk-job") === null && actions().length === 0,
    "the finished agent's panel keeps the story");
  check(sec.querySelector(".shoulder-rest") !== null, "the panel does not say it rests");
  check(lineSource() === null, "the finished agent's panel still subscribes");
  check(textOf(sec.querySelector(".chip")) === "Free", "the panel's chip does not rest");
  emit("agent", a1({ taken: true, text: "Next task" }));
  check(sec.getAttribute("data-story") === "S-1" && sec.querySelector(".shoulder-story") !== null &&
    sec.querySelector(".shoulder-rest") === null && actions().length === 5,
    "the next job did not come back to the panel");
  check(lineSource() !== null && lineSource().url === "/w/demo/stories/S-1/lines", "the panel did not subscribe again");
  // The job ends while the panel is closed: it opens at rest.
  fire(deskOf("a1"), "click", { target: deskOf("a1").querySelector(".who") });
  emit("agent", a1({ taken: true, ended: true, job_end: iso(fakeNow) }));
  fire(deskOf("a1"), "click", { target: deskOf("a1").querySelector(".who") });
  check(sec.getAttribute("data-story") === "" && actions().length === 0 && lineSource() === null,
    "a panel closed while the job ended opens with the story");
} else if (scenario === "clockback") {
  emit("agents", [a1({})]);
  emit("agent", a1({ lines: 5 }));
  const pts = () => String(pulseLine.attrs["points"]).split(" ");
  const sound = (when) => {
    check(pts().length === 12 && pts().every((p) => /^\d+\.\d,\d+\.\d$/.test(p)),
      when + " the pulse is not twelve points of numbers: " + pulseLine.attrs["points"]);
  };
  // The computer's clock steps back a little: the line is newer than now,
  // and counts in the newest slot.
  fakeNow -= 3000;
  tickFn();
  sound("after a small step back");
  check(pts()[11] === "120.0,2.0", "the line newer than now is not in the newest slot: " + pulseLine.attrs["points"]);
  // It steps back by ten minutes: the line still leaves the window a minute
  // later, and does not stay until the clock has caught up.
  fakeNow -= 600000;
  tickFn();
  sound("after a long step back");
  fakeNow += 61000;
  tickFn();
  sound("a minute after the step back");
  check(pts()[11] === "120.0,23.0", "the line stayed up after its minute: " + pulseLine.attrs["points"]);
} else if (scenario === "reconnect") {
  emit("agents", [a1({}), state({ agent_id: "a2", name: "Bob", role: "reviewer" })]);
  emit("agent", a1({ text: "Wrote the tests" }));
  check((deskOf("a1").querySelector(".line") || {}).textContent === "Wrote the tests", "the update did not land before the drop");

  // The feed drops and the page reconnects: the fresh first message is every
  // agent's state, and the desks take it whole — no desk is left behind or
  // doubled.
  emit("agents", [
    a1({ story: "S-2 Second", story_title: "Second thing", text: "Fresh start", stage: "plan", try: 1,
      job: "planning the story" }),
    state({ agent_id: "a2", name: "Bob", role: "reviewer" }),
  ]);
  check(desks().length === 2, "the fresh message left " + desks().length + " desks, want 2");
  const d = deskOf("a1");
  check(d && textOf(d.querySelector(".desk-story")).includes("S-2 Second"), "the fresh message did not rebuild the story");
  check(d && (d.querySelector(".line") || {}).textContent === "Fresh start", "the fresh message did not rebuild the line");
  check((d.querySelector(".job") || {}).textContent === "Planning the story", "the fresh message did not rebuild the job");

} else {
  check(false, "unknown scenario " + scenario);
}

if (scenario !== "header" && scenario !== "reread" && scenario !== "banner" && scenario !== "chatpanel" && scenario !== "chatreload" && scenario !== "panel" && scenario !== "live" && scenario !== "follow" && scenario !== "alarmlist" && scenario !== "stamps") finish();
`

// runFloorHarness runs the floor's script through the harness under the
// scenario. The optional seed is the JSON the localStorage stand-in starts
// with: what a reload would find in the store.
func runFloorHarness(t *testing.T, scenario string, seed ...string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	harness := filepath.Join(dir, "harness.js")
	if err := os.WriteFile(harness, []byte(floorHarness), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{harness, filepath.Join("static", "floor.js"), scenario}
	args = append(args, seed...)
	out, err := exec.Command(node, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("harness failed: %v\n%s", err, out)
	}
	if len(out) > 1 {
		t.Fatalf("floor.js:\n%s", out)
	}
}

// The floor's script applies each agent update to its desk — the line, the
// stage and the dot — adds a desk for an agent it has none for, and turns
// the dot amber two minutes after the heartbeat on its own timer.
func TestTheFloorScriptAppliesUpdatesAndAddsDesks(t *testing.T) {
	runFloorHarness(t, "apply")
}

// The floor's script lets a finished job go: the desk rests at once and
// stays so, a later line takes the story up again, and only the agent that
// asked a question waits for its answer.
func TestTheFloorScriptRestsAFinishedAgent(t *testing.T) {
	runFloorHarness(t, "relay")
}

// The open panel follows its desk into rest and out of it, with the controls
// of a taken story.
func TestTheFloorScriptsPanelFollowsTheDeskIntoRest(t *testing.T) {
	runFloorHarness(t, "relaypanel")
}

// An agent whose story waits for an answer shows "Waiting for your answer"
// with the amber dot, and one paused for any other reason shows "Paused"
// with the grey dot — neither turned back by the timer, for neither depends
// on the clock.
func TestTheFloorScriptSaysWaitingAndPaused(t *testing.T) {
	runFloorHarness(t, "hold")
}

// The feed drops and the page reconnects: the script takes the fresh first
// message, every agent's state, and the desks stand on it whole.
func TestTheFloorScriptTakesTheFreshFirstMessageOnReconnect(t *testing.T) {
	runFloorHarness(t, "reconnect")
}

// The floor's script keeps the header current: at work from the desks' dots,
// the pulse from the lines the agent updates carry, and the board's counts
// read again from the page when the board changes — coalesced, so a burst of
// changes makes one read and at most one read is in flight.
func TestTheFloorScriptKeepsTheHeaderCurrent(t *testing.T) {
	runFloorHarness(t, "header")
}

// The computer's clock stepping back leaves the header's pulse drawn: a line
// newer than now counts in the newest slot and still leaves after a minute.
func TestTheFloorScriptsPulseSurvivesTheClockSteppingBack(t *testing.T) {
	runFloorHarness(t, "clockback")
}

// The floor's script re-reads the desks on a board change: the change-
// triggered re-read carries the desks' truth beside the counts — a changed
// desk redraws, an unchanged one keeps its element, an absent agent's desk
// goes, an empty roster shows its note — without touching the alarms, the
// chat, the waiting banner or an open panel, and without feeding the
// pulse. A malformed, missing or non-list block leaves the desks as they
// are.
func TestTheFloorScriptReReadsTheDesksOnABoardChange(t *testing.T) {
	runFloorHarness(t, "reread")
}

// The floor's script keeps the waiting banner current: the change event
// re-reads the page and the banner takes the waiting list from it — shown,
// cleared, and a malformed or huge question contained — without a reload.
func TestTheFloorScriptKeepsTheWaitingBannerCurrent(t *testing.T) {
	runFloorHarness(t, "banner")
}

// Clicking a desk opens its over-the-shoulder panel and lifts the desk, a
// click on the desk's links still navigates, and a rebuild keeps the choice.
// Scrolling the panel's lines up to the top loads the earlier page — one
// read at a time, prepended oldest-first with its markup as text, and ending
// when a page answers fewer lines than the page size. A resting desk's
// panel opens too: it shows the recent lines the page rendered, reads and
// subscribes to nothing, upgrades in place when the agent takes a story, and
// follows header-only updates.
func TestTheFloorScriptOpensThePanelAndLoadsEarlierLines(t *testing.T) {
	runFloorHarness(t, "panel")
}

// Opening a desk's panel subscribes to the story's lines route: a new line
// appears at the bottom and the view stays at the bottom unless the reader
// has scrolled up, an alarm on the desk leaves the panel's lines be, and a
// dropped route reconnects and fills the gap from the read route. A story
// the page rendered with no lines builds the line area as the first line
// arrives — live, from a reconnect's fill, or both together without
// duplicates.
func TestTheFloorScriptUpdatesThePanelLive(t *testing.T) {
	runFloorHarness(t, "live")
}

// An open panel follows its agent to the story it takes next: an update
// naming a different story rebuilds the panel from the new story's first
// page — oldest first, the lines feed re-subscribed, the story link, the
// stage and the control forms re-pointed — a read in flight for the old
// story lands nowhere the panel shows, an update naming no story keeps the
// panel as it has, a story that merges while open says it is done, and a
// closed panel has nothing to follow.
func TestTheFloorScriptFollowsTheAgentToTheNextStory(t *testing.T) {
	runFloorHarness(t, "follow")
}

// The floor's script shows the alarm on its desk and in the header's count
// when an alarm event raises it, takes them away when one clears it, counts
// an alarm for an agent with no desk until a desk arrives, counts an idle
// alarm — no agent, a source instead — in the header alone, and takes the
// alarms whole on the fresh opening message — none left behind.
func TestTheFloorScriptShowsAndClearsTheAlarm(t *testing.T) {
	runFloorHarness(t, "alarm")
}

// The floor's script shows the programs that say they cannot work, from the
// whole list each message carries, and counts them with the alarms.
func TestTheFloorScriptShowsAPausedProgram(t *testing.T) {
	runFloorHarness(t, "paused")
}

// An agent can hold one alarm of each kind at once, so the floor's script
// keeps every alarm it holds: a cleared event takes its own kind's alarm
// only, leaving the others standing on the desk and in the count; a
// cleared event for an alarm never held changes nothing; two kinds
// clearing close together each take their own; and a reconnect's opening
// carries both. The desk shows one alarm per agent — the one the
// server-rendered page shows, the last in List order.
func TestTheFloorScriptKeepsEveryAlarmAnAgentHolds(t *testing.T) {
	runFloorHarness(t, "kinds")
}

// The floor's script keeps the company chat in a side panel: the toggle at
// the page's edge opens it over the desks, scrolls it to the latest
// message and reads the conversation again so the panel is never stale;
// the close button, Escape and the toggle shut it again; messages keep
// arriving while it is shut with the badge counting what came in, once per
// message and not per answer line; a slide interrupted mid-way settles
// cleanly; the open state is stored across reloads; and the waiting banner
// stands above the desks with the toggle clear of it.
func TestTheFloorScriptOpensTheChatSidePanel(t *testing.T) {
	runFloorHarness(t, "chatpanel")
}

// The floor's script restores the chat panel on a reload that found it
// open: the page re-reads the conversation on the restore so the panel is
// never stale, and messages that arrive while it is restored open still
// join it — and the opening message rebuilds it whole, without doubling a
// row.
func TestTheFloorScriptRestoresTheOpenChatPanel(t *testing.T) {
	runFloorHarness(t, "chatreload", `{"backpack.floor.chat.open":"open"}`)
}

// The desk panel opens as a side drawer docked to the window's right edge,
// and a shut panel stays shut: a shut .shoulder says display: none plainly
// (the base rule's display: flex beats the browser's [hidden] rule), the
// drawer geometry appears only in a rule scoped :not([hidden]) so it can
// never resurrect a shut panel, and no other .shoulder rule sets position.
// The close button is a plain type="button" button, never a submit.
func TestTheShoulderPanelOpensAsASideDrawer(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("static", "style.css"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(css), ".shoulder[hidden] { display: none; }") {
		t.Error("style.css no longer hides a shut .shoulder with display: none")
	}
	drawer := false
	for _, block := range strings.Split(string(css), "}") {
		sel, body, ok := strings.Cut(block, "{")
		if !ok {
			continue
		}
		sel = strings.TrimSpace(sel)
		if !strings.Contains(sel, ".shoulder") {
			continue
		}
		if strings.Contains(sel, ":not([hidden])") {
			if strings.Contains(sel, ".shoulder:not([hidden])") && strings.Contains(body, "position: fixed") {
				drawer = true
				for _, want := range []string{"top: 0", "right: 0", "bottom: 0", "width: 360px"} {
					if !strings.Contains(body, want) {
						t.Errorf("the drawer rule %q lacks %q", sel, want)
					}
				}
			}
		} else if strings.Contains(body, "position:") {
			t.Errorf("the rule %q sets position outside an open scope, so a shut panel could paint as a drawer", sel)
		}
	}
	if !drawer {
		t.Error("style.css has no .shoulder:not([hidden]) rule fixed to the window's right edge")
	}
	tpl, err := os.ReadFile(filepath.Join("templates", "floor.html"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`<button[^>]*class="shoulder-close"[^>]*>`).FindStringSubmatch(string(tpl))
	if m == nil {
		t.Fatal("floor.html's panel head has no shoulder-close button")
	}
	if !strings.Contains(m[0], `type="button"`) {
		t.Errorf("the panel's close button can submit: %s", m[0])
	}
}

// The floor's script keeps the header's alarm count, its word and the list it
// opens with the alarms raised now.
func TestTheFloorScriptKeepsTheAlarmList(t *testing.T) {
	runFloorHarness(t, "alarmlist")
}

// Every time the floor's script paints carries its exact instant, and a
// line put on the reader's clock is still known after a reconnect.
func TestTheFloorScriptStampsItsTimes(t *testing.T) {
	runFloorHarness(t, "stamps")
}

// The panel offers Pause or Resume, whichever applies, live.
func TestTheFloorScriptOffersPauseOrResume(t *testing.T) {
	runFloorHarness(t, "pausebutton")
}
