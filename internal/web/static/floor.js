// Keep the floor's desks and header current. The page reads the company
// feed: it opens with every agent's state — the fresh first message a
// reconnect takes too — and then sends one update per agent. Each update
// rebuilds that agent's desk, and an update for an agent with no desk adds
// one. The header keeps the pulse — the lines per minute over the last
// minute — and the counts. The dot is worked out from the heartbeat time and
// turns amber two minutes after the last line, so the desks are re-read
// every second, without waiting for an event.
document.addEventListener("DOMContentLoaded", () => {
  const floor = document.querySelector(".floor");
  const head = document.querySelector(".floor-head");
  if (!floor || !head || !window.EventSource) return;

  // The company feed: the one address that carries every agent, whatever
  // workspace they work in.
  const FEED = "/events";
  // The dot rule as the floor page works it out: amber two minutes after
  // the last line.
  const SILENT_AFTER = 2 * 60 * 1000;
  // The desk's steps in order; the last is reached with the story, never by
  // a stage line.
  const STAGES = ["plan", "tests", "build", "check", "review", "pr", "merged"];
  const states = new Map(); // agent id → its latest state
  const desks = new Map(); // agent id → its desk element

  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  }

  // heardAgo is how long ago, to the second, as the floor page says it.
  function heardAgo(ms) {
    const s = Math.floor(ms / 1000);
    if (s < 60) return s + "s ago";
    if (s < 3600) return Math.floor(s / 60) + "m ago";
    return Math.floor(s / 3600) + "h ago";
  }

  // dotFor is the desk's dot and its last-heard words: green while lines
  // arrive, amber when the agent has gone silent, grey while it holds no
  // story or one that has merged, and "not heard from yet" until its first
  // line. An unparseable heartbeat time is no heartbeat.
  function dotFor(st, now) {
    const at = st.at ? Date.parse(st.at) : NaN;
    if (isNaN(at)) return ["never", "Not heard from yet"];
    const ago = now - at;
    const heard = "last heard " + heardAgo(ago);
    if (!st.story || st.merged) return ["resting", heard];
    return [ago < SILENT_AFTER ? "live" : "silent", heard];
  }

  // initials are two letters, as the floor page's: the first letters of the
  // first two name words, or a single word's first two letters.
  function initials(name) {
    const words = String(name || "").trim().split(/\s+/).filter((w) => w !== "");
    if (words.length === 0) return "";
    if (words.length === 1) return [...words[0]].slice(0, 2).join("").toUpperCase();
    return words.slice(0, 2).map((w) => [...w][0]).join("").toUpperCase();
  }

  // chipLabel is the desk's status chip, worked out from its dot: working
  // while lines arrive, silent when it has gone quiet, resting — the grey
  // dot — otherwise.
  function chipLabel(dot) {
    if (dot === "live") return "Working";
    if (dot === "silent") return "Silent";
    return "Resting";
  }

  // colourOk is the agent's own colour only when it is a hex colour, so it
  // never reaches the style attribute as anything else.
  const colourOk = (c) => /^#[0-9a-fA-F]{6}$/.test(String(c || ""));

  // The header's pulse: the company's lines per minute over the last minute,
  // drawn as a line. Agent updates carry the lines of one accepted batch;
  // the window keeps a minute of them, in twelve five-second bins, the
  // newest at the right. It starts empty on page load — a snapshot carries
  // no lines — and fills as lines arrive.
  const WINDOW = 60000;
  const BINS = 12;
  const BIN = WINDOW / BINS;
  const W = 120;
  const H = 24;
  const pulseLine = head.querySelector(".pulse-line");
  let arrivals = []; // {at, lines}, oldest first

  function notePulse(st, now) {
    if (st && typeof st.lines === "number" && st.lines > 0) arrivals.push({ at: now, lines: st.lines });
  }

  // pulsePoints is the line's points: each bin's lines as a per-minute
  // rate, scaled to the window's top; a flat line along the bottom when the
  // window holds no lines.
  function pulsePoints(now) {
    while (arrivals.length && now - arrivals[0].at >= WINDOW) arrivals.shift();
    const bins = new Array(BINS).fill(0);
    for (const a of arrivals) {
      const i = BINS - 1 - Math.floor((now - a.at) / BIN);
      if (i >= 0) bins[i] += a.lines;
    }
    const rates = bins.map((n) => n * (WINDOW / BIN));
    const top = Math.max(1, ...rates);
    return rates
      .map((r, i) => {
        const x = (i * W) / (BINS - 1);
        const y = H - 1 - (r / top) * (H - 3);
        return x.toFixed(1) + "," + y.toFixed(1);
      })
      .join(" ");
  }

  function drawPulse(now) {
    if (pulseLine) pulseLine.setAttribute("points", pulsePoints(now));
  }

  // refreshAtWork counts the agents whose dot is live — the same rule the
  // desks work it out by.
  function refreshAtWork() {
    const now = Date.now();
    let n = 0;
    for (const st of states.values()) if (dotFor(st, now)[0] === "live") n++;
    const e = head.querySelector(".n-at");
    if (e) e.textContent = String(n);
  }

  function stepLabel(name) {
    return name === "pr" ? "PR" : name[0].toUpperCase() + name.slice(1);
  }

  // storyOf is the desk's story: the workspace by name over the story by
  // id and title, or the word "Resting" when the agent holds no story —
  // none, or one that has merged.
  function storyOf(st) {
    const p = el("p", "desk-story");
    if (!st.story || st.merged) {
      p.appendChild(el("span", "muted", "Resting"));
      if (st.workspace) p.appendChild(document.createTextNode(" · " + (st.workspace_name || st.workspace)));
      return p;
    }
    if (st.workspace) {
      const a = el("a", "ws", st.workspace_name || st.workspace);
      a.setAttribute("href", "/w/" + st.workspace);
      p.appendChild(a);
    }
    const a = el("a", "story", st.story + " " + (st.story_title || st.story));
    a.setAttribute("href", "/w/" + st.workspace + "/stories/" + st.story);
    p.appendChild(a);
    return p;
  }

  // stageTextOf is the desk's stage line: the stage it stands on, with the
  // try it is on.
  function stageTextOf(st) {
    const parts = [];
    if (STAGES.indexOf(st.stage) >= 0) parts.push(stepLabel(st.stage));
    if (st.try) parts.push("try " + st.try);
    return parts.join(" · ");
  }

  // stageOf is the desk's stage bar: seven segments and where the agent
  // stands on them, with the stage text under.
  function stageOf(st) {
    const div = el("div", "stage");
    const segs = el("span", "segs");
    const cur = STAGES.indexOf(st.stage);
    STAGES.forEach((name, i) => {
      let state = "todo";
      if (name === "merged" && st.merged) state = "merged";
      else if (cur >= 0 && i < cur) state = "done";
      else if (name === st.stage) state = "now";
      else if (name === "merged") state = ""; // reached with the story
      segs.appendChild(el("span", "st" + (state ? " " + state : "")));
    });
    div.appendChild(segs);
    const text = stageTextOf(st);
    if (text) div.appendChild(el("span", "stage-text", text));
    return div;
  }

  function buildDesk(st) {
    const art = el("article", "desk");
    art.setAttribute("data-agent", st.agent_id);
    const head = el("header", "desk-head");
    const avatar = el("span", "avatar");
    const ini = el("span", "initials", initials(st.name));
    if (colourOk(st.colour)) ini.setAttribute("style", "--agent: " + st.colour);
    avatar.appendChild(ini);
    const [dot, heard] = dotFor(st, Date.now());
    const dotEl = el("span", "dot " + dot);
    dotEl.setAttribute("title", heard);
    avatar.appendChild(dotEl);
    head.appendChild(avatar);
    const who = el("span", "who");
    who.appendChild(el("strong", "", st.name || ""));
    who.appendChild(el("span", "muted", st.role || ""));
    head.appendChild(who);
    head.appendChild(el("span", "chip " + dot, chipLabel(dot)));
    art.appendChild(head);
    if (st.model) art.appendChild(el("span", "model", st.model));
    art.appendChild(storyOf(st));
    if (st.story) art.appendChild(stageOf(st));
    const box = el("p", "linebox");
    if (st.text) box.appendChild(el("span", "line", st.text));
    if (dot === "live") box.appendChild(el("span", "caret"));
    art.appendChild(box);
    art.appendChild(el("p", "heard", heard));
    return art;
  }

  // apply puts one agent's state on the floor: its desk is rebuilt, or
  // added when it has none. The lines it carries feed the pulse, and the
  // header's at-work count follows the dot.
  function apply(st) {
    if (!st || typeof st.agent_id !== "string" || !st.agent_id) return;
    states.set(st.agent_id, st);
    notePulse(st, Date.now());
    drawPulse(Date.now());
    refreshAtWork();
    const fresh = buildDesk(st);
    const old = desks.get(st.agent_id);
    if (old) floor.replaceChild(fresh, old);
    else floor.appendChild(fresh);
    desks.set(st.agent_id, fresh);
  }

  // applyAll takes the opening message — every agent's state — as the whole
  // truth: the desks stand on it, and none on anything before it.
  function applyAll(list) {
    states.clear();
    desks.clear();
    floor.replaceChildren();
    for (const st of list) apply(st);
    if (desks.size === 0) floor.appendChild(el("p", "muted empty-floor", "No agents yet."));
    refreshAtWork();
  }

  // tick re-reads the desks every second: the heartbeat is the truth, so a
  // dot turns amber on its own, two minutes after the last line, without an
  // event to say so. A desk whose dot changes is rebuilt whole, so the chip
  // and the caret on its line follow the dot.
  function tick() {
    const now = Date.now();
    drawPulse(now);
    refreshAtWork();
    for (const [id, st] of states) {
      const art = desks.get(id);
      if (!art) continue;
      const [dot, heard] = dotFor(st, now);
      const d = art.querySelector(".dot");
      if (d && d.className !== "dot " + dot) {
        const fresh = buildDesk(st);
        floor.replaceChild(fresh, art);
        desks.set(id, fresh);
        continue;
      }
      const h = art.querySelector(".heard");
      if (h) h.textContent = heard;
    }
  }
  setInterval(tick, 1000);

  const source = new EventSource(FEED);
  source.addEventListener("agents", (e) => {
    let list;
    try {
      list = JSON.parse(e.data);
    } catch {
      return; // not an event this page understands
    }
    if (Array.isArray(list)) applyAll(list);
  });
  source.addEventListener("agent", (e) => {
    let st;
    try {
      st = JSON.parse(e.data);
    } catch {
      return; // not an event this page understands
    }
    apply(st);
  });
  // The counts that need the board — stories in flight and what waits for
  // the owner — are read again from the page itself on a change: the markup
  // the server renders carries their numbers. A burst of changes collapses
  // into one read: the read waits a moment after the last change, and a
  // change that lands while a read is in flight waits for it, so at most one
  // read is in flight and the counts may lag a moment.
  const REFETCH_AFTER = 1000;
  let refetchTimer = null;
  let refetching = false;

  function scheduleRefetch() {
    if (refetchTimer) clearTimeout(refetchTimer);
    refetchTimer = setTimeout(() => {
      refetchTimer = null;
      refetchCounts();
    }, REFETCH_AFTER);
  }

  function refetchCounts() {
    if (refetching) {
      scheduleRefetch(); // the read in flight is followed by this one
      return;
    }
    refetching = true;
    fetch("/")
      .then((res) => (res.ok ? res.text() : ""))
      .then((html) => {
        if (!html) return;
        const pick = (cls) => {
          const m = html.match(new RegExp('<strong class="' + cls + '">([0-9]+)'));
          const e = m && head.querySelector("." + cls);
          if (e) e.textContent = m[1];
        };
        pick("n-flight");
        pick("n-wait");
      })
      .catch(() => {}) // the page keeps the counts it has
      .finally(() => { refetching = false; });
  }

  source.addEventListener("change", scheduleRefetch);
});
