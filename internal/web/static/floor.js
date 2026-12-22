// Keep the floor's desks and header current. The page reads the company
// feed: it opens with every agent's state — the fresh first message a
// reconnect takes too — and then sends one update per agent. Each update
// rebuilds that agent's desk, and an update for an agent with no desk adds
// one. The feed also carries the alarms, one event per alarm raised or
// cleared: the alarms an agent holds count in the header and show on its
// desk in red, and a cleared event takes its own kind's alarm only,
// leaving the others standing.
// And it carries the company feed's band: the opening notables message
// rebuilds the band of notable events whole, and each notable event goes to
// its top, the band holding the fifty newest. And the company
// conversation: the opening message rebuilds the panel whole, each kept
// message is appended as it arrives, and each accepted batch of answer
// lines is appended under its message as it arrives. The conversation
// sits in a side panel the toggle at the page's edge opens over the
// desks: the badge counts what arrives while it is shut, the page is
// re-read on the open so the panel is never stale, and the open state is
// remembered across reloads.
// The header keeps the pulse — the lines per minute over the last
// minute — and the counts. The dot is worked out from the heartbeat time and
// turns amber two minutes after the last line, so the desks are re-read
// every second, without waiting for an event.
document.addEventListener("DOMContentLoaded", () => {
  const floor = document.querySelector(".floor");
  const head = document.querySelector(".floor-head");
  // The waiting banner above the desks: the stories that wait on an open
  // question. A re-read of the floor keeps it current — the waiting list
  // rides in the page's own JSON script tag — so a question asked or
  // answered in another tab raises or clears it without a reload.
  const waitBanner = document.querySelector(".waiting-banner");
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
  // An agent can hold one alarm of each kind at once, so this map is keyed
  // on the kind and the agent, as the server raises them.
  const alarms = new Map(); // kind + actor + agent id → its alarm, raised or none
  // Idle alarms have no agent: one map of their own, keyed on the program
  // and its source, so two idle sources of one program count as two — the
  // way the server counts them.
  const idleAlarms = new Map(); // actor + source → its alarm, raised or none

  function alarmKey(al) {
    return (al.kind == null ? "" : String(al.kind)) + "\u0000" +
      String(al.actor == null ? "" : al.actor) + "/" + al.agent_id;
  }

  // alarmFor is the alarm an agent's desk shows, of the kinds it holds:
  // the server-rendered page shows one per agent — the last in List order
  // (program, agent, kind), so the kind that sorts last — and the desk
  // keeps in step. An agent that holds none shows none.
  function alarmFor(agentId) {
    let shown = null;
    for (const al of alarms.values()) {
      if (al.agent_id !== agentId) continue;
      if (!shown || String(al.kind) >= String(shown.kind)) shown = al;
    }
    return shown;
  }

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
  // line. An unparseable heartbeat time is no heartbeat. A story on hold
  // decides before the clock does: waiting for an answer keeps the amber
  // dot, paused for any other reason takes the grey — neither depends on
  // how long the heartbeat is old.
  function dotFor(st, now) {
    const at = st.at ? Date.parse(st.at) : NaN;
    if (isNaN(at)) return ["never", "Not heard from yet"];
    const ago = now - at;
    const heard = "last heard " + heardAgo(ago);
    if (!st.story || st.merged) return ["resting", heard];
    if (st.story_status === "on_hold") return [st.question_open ? "silent" : "resting", heard];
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

  // chipLabel is the desk's status chip, worked out from its state and its
  // dot, as the floor page's is: waiting for the person's answer when the
  // held story asks one, paused when the held story waits for anything
  // else, then working while lines arrive, silent when it has gone quiet,
  // resting — the grey dot — otherwise.
  function chipLabel(st, dot) {
    if (st.story_status === "on_hold") {
      return st.question_open ? "Waiting for your answer" : "Paused";
    }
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

  // refreshAlarms counts the alarms raised now, as refreshAtWork counts the
  // desks' dots: the events carry them whole, so no read is needed. The
  // header's count is the desks' alarms and the idle alarms together.
  function refreshAlarms() {
    const e = head.querySelector(".n-alarm");
    if (e) e.textContent = String(alarms.size + idleAlarms.size);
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

  // durText is how long a span, to the minute or the hour as the floor
  // page says its durations: seconds under a minute, minutes under an
  // hour, hours over it.
  function durText(ms) {
    const s = Math.floor(ms / 1000);
    if (s < 60) return s + "s";
    if (s < 3600) return Math.floor(s / 60) + "m";
    return Math.floor(s / 3600) + "h";
  }

  // elapsedOf is the current stage's time so far, counted from the time its
  // first line arrived — worked out from the start time, not the word the
  // feed carried, so a desk rebuilt moments after the feed says the same
  // thing the timer will. The word stands when there is no start time to
  // count from.
  function elapsedOf(step, now) {
    const at = step.since ? Date.parse(step.since) : NaN;
    if (!isNaN(at)) return durText(Math.max(0, now - at));
    return step.elapsed ? String(step.elapsed) : "";
  }

  // stageOf is the desk's stage bar: seven segments and where the agent
  // stands on them, with the stage text and the time under. When the feed
  // carries the stages' outcomes — a check or a cross over each finished
  // stage, with the reason on hover — the bar draws them; steps it cannot
  // use leave the bar to the stage the agent stands on, as before.
  function stageOf(st) {
    const now = Date.now();
    const div = el("div", "stage");
    const segs = el("span", "segs");
    const steps = Array.isArray(st.steps) && st.steps.length === STAGES.length ? st.steps : null;
    if (steps) {
      steps.forEach((s) => {
        const state = s && typeof s === "object" && typeof s.state === "string" ? s.state : "";
        const seg = el("span", "st" + (state ? " " + state : ""));
        if (s && s.title) seg.setAttribute("title", String(s.title));
        if (s && (s.outcome === "ok" || s.outcome === "bad")) seg.appendChild(el("i", "mark mark-" + s.outcome));
        segs.appendChild(seg);
      });
    } else {
      const cur = STAGES.indexOf(st.stage);
      STAGES.forEach((name, i) => {
        let state = "todo";
        if (name === "merged" && st.merged) state = "merged";
        else if (cur >= 0 && i < cur) state = "done";
        else if (name === st.stage) state = "now";
        else if (name === "merged") state = ""; // reached with the story
        segs.appendChild(el("span", "st" + (state ? " " + state : "")));
      });
    }
    div.appendChild(segs);
    const meta = el("span", "stage-meta");
    const text = stageTextOf(st);
    if (text) meta.appendChild(el("span", "stage-text", text));
    if (steps) {
      for (const s of steps) {
        if (!s || typeof s !== "object") continue;
        const e = elapsedOf(s, now);
        if (!e) continue;
        const span = el("span", "elapsed", e);
        if (s.since) span.setAttribute("data-since", String(s.since));
        meta.appendChild(span);
      }
    }
    div.appendChild(meta);
    return div;
  }

  function buildDesk(st) {
    const art = el("article", "desk");
    art.setAttribute("data-agent", st.agent_id);
    if (st.agent_id === chosen) art.className += " selected";
    art.addEventListener("click", (e) => deskClicked(e, art));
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
    head.appendChild(el("span", "chip " + dot, chipLabel(st, dot)));
    art.appendChild(head);
    if (st.model) art.appendChild(el("span", "model", st.model));
    art.appendChild(storyOf(st));
    if (st.story) art.appendChild(stageOf(st));
    const box = el("p", "linebox");
    if (st.line_kind === "ok" || st.line_kind === "bad") box.appendChild(el("i", "mark mark-" + st.line_kind));
    if (st.text) box.appendChild(el("span", "line", st.text));
    if (dot === "live") box.appendChild(el("span", "caret"));
    art.appendChild(box);
    art.appendChild(el("p", "heard", heard));
    // The alarm, when one is raised for this agent — the desk shows one
    // per agent, the kind that sorts last — as a red line under "last
    // heard", the same markup the floor page renders.
    const al = alarmFor(st.agent_id);
    if (al) art.appendChild(el("p", "desk-alarm", al.text == null ? "" : String(al.text)));
    return art;
  }

  // redesk puts one agent's desk on the floor: rebuilt from its state, or
  // added when it has none.
  function redesk(st) {
    const fresh = buildDesk(st);
    const old = desks.get(st.agent_id);
    if (old) floor.replaceChild(fresh, old);
    else floor.appendChild(fresh);
    desks.set(st.agent_id, fresh);
  }

  // apply puts one agent's state on the floor: its desk is rebuilt, or
  // added when it has none, and an open panel follows it. The lines it
  // carries feed the pulse, and the header's at-work count follows the dot.
  function apply(st) {
    if (!st || typeof st.agent_id !== "string" || !st.agent_id) return;
    states.set(st.agent_id, st);
    notePulse(st, Date.now());
    drawPulse(Date.now());
    refreshAtWork();
    redesk(st);
    followPanel(st);
  }

  // applyAll takes the opening message — every agent's state — as the whole
  // truth: the desks stand on it, and none on anything before it. The
  // alarms go with them: the feed tells of the raised ones right after.
  function applyAll(list) {
    states.clear();
    desks.clear();
    alarms.clear();
    idleAlarms.clear();
    floor.replaceChildren();
    for (const st of list) apply(st);
    if (desks.size === 0) floor.appendChild(el("p", "muted empty-floor", "No agents yet."));
    refreshAtWork();
    refreshAlarms();
  }

  // tick re-reads the desks every second: the heartbeat is the truth, so a
  // dot turns amber on its own, two minutes after the last line, without an
  // event to say so, and the current stage's elapsed time counts up from
  // its start. A desk whose dot changes is rebuilt whole, so the chip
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
      // The current stage's time counts up from the time its first line
      // arrived, so the bar says the same thing a moment after the feed.
      const e = art.querySelector(".elapsed");
      if (e) {
        const at = e.getAttribute("data-since") ? Date.parse(e.getAttribute("data-since")) : NaN;
        if (!isNaN(at)) e.textContent = durText(Math.max(0, now - at));
      }
    }
  }
  setInterval(tick, 1000);

  // Over the shoulder: clicking a desk opens its panel — the agent's work
  // on its story, line by line, oldest at the top and newest at the bottom —
  // and scrolling the panel's lines up to the top loads the earlier page.
  // The panel is the floor page's own, rendered per desk; the script opens
  // it, keeps the chosen desk lifted, reads the earlier lines, and keeps its
  // lines live from the story's lines route (below).
  // The panel's page of lines, as the floor page embeds its first one.
  const SHOULDER_PAGE = 50;
  // How close to the top a scroll must come to load the earlier page.
  const SCROLL_AT = 24;
  let chosen = null; // the agent whose panel is open

  // shoulderFor is the panel the floor page rendered for one agent.
  function shoulderFor(id) {
    return document.querySelector('section.shoulder[data-agent="' + id + '"]');
  }

  function closeShoulder() {
    if (!chosen) return;
    closeLines();
    const sec = shoulderFor(chosen);
    if (sec) sec.hidden = true;
    const art = desks.get(chosen);
    if (art) art.className = art.className.replace(/ selected$/, "");
    chosen = null;
  }

  // The panel's close button shuts it: the click is watched on the
  // document, so the button needs no wiring of its own. The button is a
  // plain type="button" button in the panel's head — never a submit.
  document.addEventListener("click", (e) => {
    const t = e.target;
    if (t && t.classList && t.classList.contains("shoulder-close")) closeShoulder();
  });

  // openShoulder opens the desk's panel and lifts the desk, or closes the
  // panel again when the desk is the one already open. Every desk has a
  // panel: a resting one shows the agent and its recent lines the page
  // rendered, reads nothing more and subscribes to nothing — only a desk
  // holding a story wires earlier-line loading and the lines feed.
  function openShoulder(art) {
    const id = art.getAttribute("data-agent");
    const sec = shoulderFor(id);
    if (!sec) return;
    if (chosen === id) {
      closeShoulder();
      return;
    }
    closeShoulder();
    chosen = id;
    sec.hidden = false;
    art.className += " selected";
    const lines = sec.querySelector(".shoulder-lines");
    if (lines) {
      lines.scrollTop = lines.scrollHeight; // open at the newest line
      if (sec.getAttribute("data-story")) wireEarlier(lines, sec);
    }
    if (sec.getAttribute("data-story")) openLines(sec);
  }

  // wireEarlier loads the earlier page when the panel's lines are scrolled
  // up to the top. One read is in flight at a time, and a page that answers
  // fewer lines than the page size ends the loading: there are none earlier.
  function wireEarlier(lines, sec) {
    if (lines.getAttribute("data-wired")) return;
    lines.setAttribute("data-wired", "1");
    let loading = false;
    let done = countLines(lines) < SHOULDER_PAGE;
    lines.addEventListener("scroll", () => {
      if (loading || done || lines.scrollTop > SCROLL_AT) return;
      loading = true;
      const url = "/w/" + sec.getAttribute("data-ws") + "/stories/" + sec.getAttribute("data-story") +
        "/lines/page?offset=" + countLines(lines) + "&limit=" + SHOULDER_PAGE;
      fetch(url)
        .then((res) => (res.ok ? res.json() : null))
        .then((data) => {
          const older = data && Array.isArray(data.lines) ? data.lines.slice().reverse() : null;
          if (!older || older.length === 0) {
            done = true;
            return;
          }
          const before = lines.scrollHeight;
          // The batch is prepended as a whole, oldest first: each line goes
          // in before the line the batch has not reached yet.
          let i = 0;
          for (const l of older) lines.insertBefore(lineOf(l), lines.children[i++] || null);
          lines.scrollTop += (lines.scrollHeight - before) || 0;
          if (older.length < SHOULDER_PAGE) done = true;
        })
        .catch(() => {}) // the panel keeps the lines it has; the next scroll tries again
        .finally(() => { loading = false; });
    });
  }

  function countLines(lines) {
    let n = 0;
    for (const c of lines.children) {
      if ((c.className || "").split(/\s+/).includes("wl")) n++;
    }
    return n;
  }

  // lineOf is one fetched line, built with textContent so its markup is
  // shown as text, never as markup.
  function lineOf(l) {
    const p = el("p", "wl");
    p.appendChild(el("span", "wl-at", whenAt(l.at)));
    p.appendChild(el("span", "wl-line wl-" + String(l.kind || ""), String(l.text == null ? "" : l.text)));
    return p;
  }

  // whenAt is the line's time as the floor page says it: the UTC date and
  // the minute, or the value itself when it is not a time.
  function whenAt(at) {
    const t = new Date(at);
    if (isNaN(t.getTime())) return String(at == null ? "" : at);
    const p2 = (n) => String(n).padStart(2, "0");
    return t.getUTCFullYear() + "-" + p2(t.getUTCMonth() + 1) + "-" + p2(t.getUTCDate()) +
      " " + p2(t.getUTCHours()) + ":" + p2(t.getUTCMinutes());
  }

  // The live panel: the open desk's panel reads its story's lines route —
  // the Server-Sent Events stream of accepted work lines — and adds each new
  // line at the bottom. The view stays at the bottom as lines arrive, unless
  // the person has scrolled up: the new lines then wait below where they are.
  // The route carries no history and no event ids, and the hub drops a
  // watcher that falls behind; the browser's EventSource reconnects on its
  // own. The reconnect is when the panel fills the gap, from the read route:
  // the newest page, turned oldest first to match the panel, and every line
  // newer than the newest line the panel has is appended. A line's identity
  // is the time to the minute, the kind and the text — a work line has no id
  // of its own, and this is the whole of what the panel shows of it — so a
  // gap of a whole page or more is filled from the newest page only.
  let lineSource = null; // the open panel's subscription to its story's lines
  let lineDropped = false; // the route has dropped since the panel opened

  // closeLines ends the open panel's subscription.
  function closeLines() {
    if (lineSource) lineSource.close();
    lineSource = null;
    lineDropped = false;
  }

  // openLines subscribes the open panel to its story's lines: each new line
  // is added at the bottom, and a reconnect after a drop fills the gap.
  function openLines(sec) {
    closeLines();
    const src = new EventSource(linesUrl(sec) + "/lines");
    lineSource = src;
    src.addEventListener("line", (e) => {
      let l;
      try {
        l = JSON.parse(e.data);
      } catch {
        return; // not an event this page understands
      }
      if (!l || typeof l !== "object") return;
      appendLine(sec, l);
    });
    src.addEventListener("instruction", (e) => {
      let v;
      try {
        v = JSON.parse(e.data);
      } catch {
        return; // not an event this page understands
      }
      if (!v || typeof v !== "object") return;
      renderInstructions(sec, v);
    });
    src.addEventListener("error", () => { lineDropped = true; });
    src.addEventListener("open", () => {
      // The first connect needs no fill: the page's own lines are what the
      // board kept when it rendered. A reconnect may have missed lines.
      if (!lineDropped) return;
      lineDropped = false;
      fillGap(sec);
    });
  }

  // linesUrl is the story's address under /w, the prefix of both its lines
  // routes: the live stream and the paged read.
  function linesUrl(sec) {
    return "/w/" + sec.getAttribute("data-ws") + "/stories/" + sec.getAttribute("data-story");
  }

  // buildLinesArea builds the panel's line area in the place of the "No
  // lines yet." note, for a story the page rendered with no lines: the note
  // goes, the area takes its place, wired for the earlier-lines read. Null
  // when the panel holds no note — a merged story's panel takes no lines.
  function buildLinesArea(sec) {
    const empty = sec.querySelector(".wl-empty");
    if (!empty || !empty.parentNode) return null;
    const lines = document.createElement("div");
    lines.className = "shoulder-lines";
    empty.parentNode.insertBefore(lines, empty);
    empty.remove();
    wireEarlier(lines, sec);
    return lines;
  }

  // appendLine adds one line at the bottom of the panel's lines, and keeps
  // the view at the bottom unless the person has scrolled up. A story the
  // page rendered with no lines has its area built as the first line
  // arrives, and starts at the bottom.
  function appendLine(sec, l) {
    let lines = sec.querySelector(".shoulder-lines");
    if (!lines) lines = buildLinesArea(sec);
    if (!lines) return;
    const wasBottom = atBottom(lines);
    lines.appendChild(lineOf(l));
    if (wasBottom) lines.scrollTop = lines.scrollHeight;
  }

  // renderInstructions rebuilds the panel's instruction area from a view of
  // the story's instructions: the open ones, then the latest outcome. An
  // empty view leaves no area. Every word is set as text only — a nudge's
  // words and a refusal's reason are the poster's, and markup in them is
  // shown as text.
  function renderInstructions(sec, v) {
    const word = (s) => (s == null ? "" : String(s));
    const open = Array.isArray(v.open) ? v.open : [];
    const last = v.last && typeof v.last === "object" ? v.last : null;
    let area = sec.querySelector(".shoulder-instructions");
    if (open.length === 0 && !last) {
      if (area) area.remove();
      return;
    }
    if (!area) {
      area = document.createElement("div");
      area.className = "shoulder-instructions";
      const controls = sec.querySelector(".shoulder-controls");
      if (controls && controls.parentNode) controls.parentNode.insertBefore(area, controls);
      else sec.appendChild(area);
    }
    area.replaceChildren();
    for (const i of open) {
      if (!i || typeof i !== "object") continue;
      const p = document.createElement("p");
      p.className = "instr instr-" + word(i.kind);
      const strong = document.createElement("strong");
      strong.textContent = word(i.kind);
      p.appendChild(strong);
      if (i.text) p.appendChild(document.createTextNode(" — " + word(i.text)));
      if (i.agent) p.appendChild(document.createTextNode(" → " + word(i.agent)));
      area.appendChild(p);
    }
    if (last) {
      const p = document.createElement("p");
      p.className = "instr instr-outcome";
      p.textContent = word(last.kind) +
        (last.done ? " done" : " refused" + (last.reason ? ": " + word(last.reason) : "")) +
        " by " + word(last.by);
      area.appendChild(p);
    }
  }

  // atBottom says whether the view sits at the end of the lines: within
  // SCROLL_AT of the bottom, the same tolerance the earlier-lines pager
  // works with at the top.
  function atBottom(lines) {
    return (lines.scrollHeight || 0) - (lines.scrollTop || 0) - (lines.clientHeight || 0) <= SCROLL_AT;
  }

  // fillGap reads the newest page from the read route and appends the lines
  // newer than the newest line the panel has: the page answers newest first,
  // the panel is oldest first, so it is turned. The panel's newest line is
  // found by its identity; a page that holds no such line holds nothing the
  // panel has, and every line on it is appended. A story the page rendered
  // with no lines has its area built when the page answers — by then a live
  // line may have arrived and built it first, so the area is read again
  // after the fetch and the live line anchors the page.
  function fillGap(sec) {
    fetch(linesUrl(sec) + "/lines/page?offset=0&limit=" + SHOULDER_PAGE)
      .then((res) => (res.ok ? res.json() : null))
      .then((data) => {
        if (!data || !Array.isArray(data.lines) || data.lines.length === 0) return;
        let lines = sec.querySelector(".shoulder-lines");
        if (!lines) lines = buildLinesArea(sec);
        if (!lines) return;
        const fresh = data.lines.slice().reverse();
        const anchor = newestKeyOf(lines);
        let start = 0;
        if (anchor !== null) {
          // The last line of the page that is the panel's newest: everything
          // after it is newer.
          for (let i = fresh.length - 1; i >= 0; i--) {
            if (lineKey(whenAt(fresh[i].at), fresh[i].kind, fresh[i].text) === anchor) {
              start = i + 1;
              break;
            }
          }
        }
        const wasBottom = atBottom(lines);
        for (let i = start; i < fresh.length; i++) lines.appendChild(lineOf(fresh[i]));
        if (wasBottom) lines.scrollTop = lines.scrollHeight;
      })
      .catch(() => {}) // the panel keeps the lines it has; the next drop fills again
  }

  // lineKey is one line's identity: its time as the panel shows it, its kind
  // and its text, joined with a character no kept line can hold.
  function lineKey(at, kind, text) {
    return at + "\u0000" + String(kind == null ? "" : kind) + "\u0000" + String(text == null ? "" : text);
  }

  // newestKeyOf is the identity of the panel's newest line, read from what
  // it shows: the time, the kind and the text of its last line. Null when
  // the panel shows no lines.
  function newestKeyOf(lines) {
    let last = null;
    for (const c of lines.children) {
      if ((c.className || "").split(/\s+/).includes("wl")) last = c;
    }
    if (!last) return null;
    const at = last.querySelector(".wl-at");
    const text = last.querySelector(".wl-line");
    if (!at || !text) return null;
    let kind = "";
    for (const t of String(text.className || "").split(/\s+/)) {
      if (t.indexOf("wl-") === 0 && t !== "wl-line") kind = t.slice(3);
    }
    return lineKey(at.textContent, kind, text.textContent);
  }

  // followPanel keeps the open panel on its agent: when the agent takes
  // another story the panel rebuilds from the new story's first page, and a
  // story that merges while open says it is done, as the page renders it. A
  // closed panel has nothing to follow. An update naming no story keeps the
  // panel as it has — a story-holding one keeps its story — except for a
  // resting panel's, whose header (dot, chip, last-heard) still follows.
  function followPanel(st) {
    if (!chosen || chosen !== st.agent_id) return;
    const sec = shoulderFor(chosen);
    if (!sec) return;
    if (!st.story) {
      if (!sec.getAttribute("data-story")) restHead(sec, st);
      return;
    }
    if (st.merged) {
      followMerge(sec, st);
      return;
    }
    if (sec.getAttribute("data-story") === st.story && sec.getAttribute("data-ws") === st.workspace) return;
    if (!sec.getAttribute("data-story")) {
      followTake(sec, st);
      return;
    }
    followMove(sec, st);
  }

  // restHead refreshes a resting panel's header alone — the dot, the chip
  // and the last-heard — the update names no story and the panel holds
  // none, so its body is what it was.
  function restHead(sec, st) {
    const [dot, heard] = dotFor(st, Date.now());
    const d = sec.querySelector(".dot");
    if (d) {
      d.className = "dot " + dot;
      d.setAttribute("title", heard);
    }
    const chip = sec.querySelector(".chip");
    if (chip) {
      chip.className = "chip " + dot;
      chip.textContent = chipLabel(st, dot);
    }
    const h = sec.querySelector(".heard");
    if (h) h.textContent = heard;
  }

  // giveShoulderStory gives a resting panel the story the agent has taken:
  // the story link and the stage, where the page keeps them, before the
  // controls. It leaves the body to followTake.
  function giveShoulderStory(sec, st) {
    if (!sec.querySelector(".shoulder-story")) {
      const sp = el("p", "shoulder-story");
      const a = el("a", "ws", st.workspace_name || st.workspace);
      a.setAttribute("href", "/w/" + st.workspace);
      sp.appendChild(a);
      sp.appendChild(document.createTextNode(" · "));
      const s = el("a", "story", st.story_title ? st.story + " " + st.story_title : st.story);
      s.setAttribute("href", "/w/" + st.workspace + "/stories/" + st.story);
      sp.appendChild(s);
      insertShoulderNode(sec, sp);
    }
    if (!sec.querySelector(".stage")) insertShoulderNode(sec, stageOf(st));
  }

  // followTake upgrades a resting panel in place when the agent takes a
  // story: the story link and the stage appear, the resting body goes and
  // the new story's first page and feed take its place, as for any move.
  function followTake(sec, st) {
    giveShoulderStory(sec, st);
    followMove(sec, st);
  }

  // insertShoulderNode puts a node where the page keeps it: before the
  // panel's controls, where the lines and the done note sit.
  function insertShoulderNode(sec, node) {
    const controls = sec.querySelector(".shoulder-controls");
    if (controls && controls.parentNode) controls.parentNode.insertBefore(node, controls);
    else sec.appendChild(node);
  }

  // clearShoulderBody takes away what stands for the story's lines and
  // instructions: whichever of the line areas and done note the page
  // rendered — including a resting panel's note — and the instructions
  // when one are open.
  function clearShoulderBody(sec) {
    for (const cls of [".shoulder-lines", ".wl-empty", ".shoulder-done", ".shoulder-instructions",
      ".shoulder-rest", ".shoulder-rest-note"]) {
      const area = sec.querySelector(cls);
      if (area) area.remove();
    }
  }

  // retargetShoulder points the panel at the story the agent holds now: its
  // data attributes, its story link and its stage, and — the forms act on
  // the story — its control forms, re-pointed from the story it stood on.
  function retargetShoulder(sec, st, fromWs, fromStory) {
    sec.setAttribute("data-ws", st.workspace);
    sec.setAttribute("data-story", st.story);
    const sp = sec.querySelector(".shoulder-story");
    if (sp) {
      for (const c of sp.children) {
        if (String(c.tagName || "").toUpperCase() !== "A") continue;
        const cls = String(c.className || "").split(/\s+/);
        if (cls.includes("ws")) {
          c.setAttribute("href", "/w/" + st.workspace);
          c.textContent = st.workspace_name || st.workspace;
        } else if (cls.includes("story")) {
          c.setAttribute("href", "/w/" + st.workspace + "/stories/" + st.story);
          c.textContent = st.story_title ? st.story + " " + st.story_title : st.story;
        }
      }
    }
    const oldStage = sec.querySelector(".stage");
    if (oldStage && oldStage.parentNode) oldStage.parentNode.replaceChild(stageOf(st), oldStage);
    const controls = sec.querySelector(".shoulder-controls");
    if (!controls) return;
    const from = "/w/" + fromWs + "/stories/" + fromStory + "/";
    const to = "/w/" + st.workspace + "/stories/" + st.story + "/";
    for (const c of controls.children) {
      const action = c.getAttribute && c.getAttribute("action");
      if (typeof action === "string" && action.indexOf(from) === 0) {
        c.setAttribute("action", to + action.slice(from.length));
      }
    }
  }

  // followMove rebuilds the open panel for the story the agent takes next:
  // the first page is read and lands oldest first in a fresh area, the
  // lines feed follows to the new story, and a read that answers for the
  // old story lands in the area the panel dropped, on nothing it shows.
  function followMove(sec, st) {
    retargetShoulder(sec, st, sec.getAttribute("data-ws"), sec.getAttribute("data-story"));
    clearShoulderBody(sec);
    closeLines();
    openLines(sec);
    fetch(linesUrl(sec) + "/lines/page?offset=0&limit=" + SHOULDER_PAGE)
      .then((res) => (res.ok ? res.json() : null))
      .then((data) => {
        // The panel has moved on since: this read answers for a story it no
        // longer shows, and lands nowhere.
        if (sec.getAttribute("data-ws") !== st.workspace || sec.getAttribute("data-story") !== st.story) return;
        const rows = data && Array.isArray(data.lines) ? data.lines.slice().reverse() : [];
        let area;
        if (rows.length === 0) area = el("p", "wl-empty muted", "No lines yet.");
        else {
          area = document.createElement("div");
          area.className = "shoulder-lines";
          for (const l of rows) area.appendChild(lineOf(l));
        }
        insertShoulderNode(sec, area);
        const lines = sec.querySelector(".shoulder-lines");
        if (lines) {
          lines.scrollTop = lines.scrollHeight;
          wireEarlier(lines, sec);
        }
      })
      .catch(() => {}); // the story stands; its lines arrive live from the feed
  }

  // followMerge shows a story that merges while its panel is open as the
  // page renders it: it is done, and nothing is read or subscribed. A
  // resting panel that merges the story it took gains the story link and
  // the stage first, so the done note stands where the page would put it.
  function followMerge(sec, st) {
    if (!sec.getAttribute("data-story")) giveShoulderStory(sec, st);
    retargetShoulder(sec, st, sec.getAttribute("data-ws"), sec.getAttribute("data-story"));
    clearShoulderBody(sec);
    closeLines();
    insertShoulderNode(sec, el("p", "shoulder-done", "This story is done."));
  }

  // deskClicked opens the desk's panel, unless the click was on one of the
  // desk's links, which still navigate.
  function deskClicked(e, art) {
    for (let n = e.target; n && n !== art; n = n.parentNode) {
      if (String(n.tagName).toUpperCase() === "A") return;
    }
    openShoulder(art);
  }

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
  // The alarm: one event per alarm raised or cleared, carrying it whole.
  // An agent's shows on its desk in red and in the header's count, and a
  // cleared event takes that kind's alarm only — the kinds the agent still
  // holds stand — and one for an alarm never held finds nothing to remove;
  // an idle alarm has no agent and shows in the header's count alone. An
  // event with neither an agent nor a source is malformed and dropped.
  source.addEventListener("alarm", (e) => {
    let al;
    try {
      al = JSON.parse(e.data);
    } catch {
      return; // not an event this page understands
    }
    if (!al) return;
    if (typeof al.agent_id === "string" && al.agent_id) {
      const k = alarmKey(al);
      if (al.cleared) alarms.delete(k);
      else alarms.set(k, al);
      refreshAlarms();
      const st = states.get(al.agent_id);
      if (st) redesk(st); // the desk is rebuilt, so the red line follows
      return;
    }
    if (typeof al.source !== "string" || !al.source) return; // malformed
    const k = al.actor + "/" + al.source;
    if (al.cleared) idleAlarms.delete(k);
    else idleAlarms.set(k, al);
    refreshAlarms();
  });
  // The company feed's band: the latest notable events across the
  // workspaces, newest first, one row per event. The opening message
  // rebuilds the band whole — a reconnect is told of the list again, and no
  // row is left behind or doubled — and each notable event goes to the top.
  // The band holds the fifty newest, as the tracker caps its list; an
  // event's identity is its workspace and its entry, so a repeated event is
  // skipped. The row is built with textContent, so an event's text is shown
  // as text, never as markup.
  const feedList = document.querySelector(".feed-list");
  const feedEmpty = document.querySelector(".feed-empty");
  const FEED_CAP = 50;
  const seenNotables = new Set(); // workspace + entry id: one row per event

  function feedRow(nt) {
    const li = el("li", "feed-item");
    const time = el("time", "", whenAt(nt.at));
    time.setAttribute("datetime", String(nt.at == null ? "" : nt.at));
    li.appendChild(time);
    if (nt.workspace) {
      const a = el("a", "ws", nt.workspace_name || nt.workspace);
      a.setAttribute("href", "/w/" + nt.workspace);
      li.appendChild(a);
    }
    if (nt.story) {
      const a = el("a", "story", nt.story + (nt.story_title ? " " + nt.story_title : ""));
      a.setAttribute("href", "/w/" + nt.workspace + "/stories/" + nt.story);
      li.appendChild(a);
    }
    li.appendChild(el("span", "feed-text", nt.text == null ? "" : String(nt.text)));
    return li;
  }

  // refreshFeedEmpty shows the empty note when the band holds no rows and
  // hides the band with them, as the page renders them.
  function refreshFeedEmpty() {
    if (!feedList || !feedEmpty) return;
    const empty = feedList.children.length === 0;
    feedList.hidden = empty;
    feedEmpty.hidden = !empty;
  }

  // notableKey is one event's identity: its workspace and its entry.
  function notableKey(nt) {
    return String(nt.workspace == null ? "" : nt.workspace) + "\u0000" +
      String(nt.id == null ? "" : nt.id);
  }

  // trimFeed keeps the fifty newest rows.
  function trimFeed() {
    if (feedList.children.length > FEED_CAP) {
      feedList.replaceChildren(...Array.from(feedList.children).slice(0, FEED_CAP));
    }
  }

  // applyNotables takes the opening message — the whole list — as the whole
  // truth: the band stands on it, and no row on anything before it.
  function applyNotables(list) {
    if (!feedList) return;
    feedList.replaceChildren();
    seenNotables.clear();
    for (const nt of list) {
      if (!nt || typeof nt !== "object" || !nt.workspace || !nt.id) continue;
      if (seenNotables.has(notableKey(nt))) continue;
      seenNotables.add(notableKey(nt));
      feedList.appendChild(feedRow(nt));
    }
    trimFeed();
    refreshFeedEmpty();
  }

  source.addEventListener("notables", (e) => {
    let list;
    try {
      list = JSON.parse(e.data);
    } catch {
      return; // not an event this page understands
    }
    if (Array.isArray(list)) applyNotables(list);
  });
  source.addEventListener("notable", (e) => {
    let nt;
    try {
      nt = JSON.parse(e.data);
    } catch {
      return; // not an event this page understands
    }
    if (!nt || typeof nt !== "object" || !nt.workspace || !nt.id) return;
    const key = notableKey(nt);
    if (seenNotables.has(key)) return;
    seenNotables.add(key);
    if (!feedList) return;
    feedList.insertBefore(feedRow(nt), feedList.firstChild);
    trimFeed();
    refreshFeedEmpty();
  });
  // The company conversation's panel: the company's questions, oldest
  // first. The opening message rebuilds the panel whole — a reconnect is
  // told of the conversation again, with the answer lines kept for each
  // message, and no line is left behind or doubled — each kept message is
  // appended as it arrives, and each accepted batch of answer lines is
  // appended under its message as it arrives. A message's sequence and a
  // line's sequence are their identities, so a repeated message or line is
  // skipped. Everything is set with textContent, so a message or a line is
  // shown as text, never as markup.
  const chatList = document.querySelector("[data-chat-list]");
  const chatEmpty = document.querySelector(".chat-empty");
  const seenChats = new Set(); // sequence numbers: one row per message
  const seenChatLines = new Set(); // line sequence numbers: one row per line

  // chatLineEl is one answer line under its message: the agent that said it
  // and what it said.
  function chatLineEl(l) {
    const s = el("span", "chat-line");
    s.appendChild(el("strong", "chat-line-agent", l.agent_id == null ? "" : String(l.agent_id)));
    s.appendChild(el("span", "chat-line-text", l.text == null ? "" : String(l.text)));
    return s;
  }

  // addChatLines appends the kept answer lines to a message's row, each by
  // its sequence number, so a repeated line is skipped.
  function addChatLines(li, lines) {
    if (!Array.isArray(lines)) return;
    for (const l of lines) {
      if (!l || typeof l !== "object" || typeof l.seq !== "number") continue;
      if (seenChatLines.has(l.seq)) continue;
      seenChatLines.add(l.seq);
      li.appendChild(chatLineEl(l));
    }
  }

  function chatItem(m) {
    const li = el("li", "chat-item");
    li.setAttribute("data-seq", String(m.seq));
    li.appendChild(el("strong", "chat-actor", m.actor == null ? "" : String(m.actor)));
    li.appendChild(el("span", "chat-text", m.text == null ? "" : String(m.text)));
    const time = el("time", "", whenAt(m.at));
    time.setAttribute("datetime", String(m.at == null ? "" : m.at));
    li.appendChild(time);
    addChatLines(li, m.lines);
    return li;
  }

  // refreshChatEmpty shows the empty note when the panel holds no messages
  // and hides the list with them, as the page renders them.
  function refreshChatEmpty() {
    if (!chatList || !chatEmpty) return;
    const empty = chatList.children.length === 0;
    chatList.hidden = empty;
    chatEmpty.hidden = !empty;
  }

  // applyChat takes the opening message — the whole conversation — as the
  // whole truth: the panel stands on it, and no message on anything before it.
  function applyChat(list) {
    if (!chatList) return;
    chatList.replaceChildren();
    seenChats.clear();
    seenChatLines.clear();
    for (const m of list) {
      if (!m || typeof m !== "object" || typeof m.seq !== "number") continue;
      if (seenChats.has(m.seq)) continue;
      seenChats.add(m.seq);
      chatList.appendChild(chatItem(m));
    }
    refreshChatEmpty();
  }

  source.addEventListener("chat", (e) => {
    let list;
    try {
      list = JSON.parse(e.data);
    } catch {
      return; // not an event this page understands
    }
    if (Array.isArray(list)) applyChat(list);
  });
  source.addEventListener("chat-message", (e) => {
    let m;
    try {
      m = JSON.parse(e.data);
    } catch {
      return; // not an event this page understands
    }
    if (!m || typeof m !== "object" || typeof m.seq !== "number") return;
    if (seenChats.has(m.seq)) return;
    seenChats.add(m.seq);
    if (!chatList) return;
    // A message that arrives while the panel is open joins the list at
    // the bottom when the view was there. While the panel is shut the
    // badge counts it, once per message — answer lines never count.
    const wasBottom = chatOpen() && atBottom(chatList);
    chatList.appendChild(chatItem(m));
    refreshChatEmpty();
    if (wasBottom) chatList.scrollTop = chatList.scrollHeight;
    if (!chatOpen()) {
      chatUnread++;
      renderChatBadge();
    }
  });
  source.addEventListener("chat-line", (e) => {
    let m;
    try {
      m = JSON.parse(e.data);
    } catch {
      return; // not an event this page understands
    }
    if (!m || typeof m !== "object" || typeof m.seq !== "number") return;
    if (!chatList) return;
    const li = chatList.querySelector('[data-seq="' + m.seq + '"]');
    if (!li) return; // the message is not on the panel: a reconnect rebuilds it
    addChatLines(li, m.lines);
  });

  // The chat side panel: the toggle at the page's edge opens it over the
  // desks; the badge counts the messages that arrive while it is shut;
  // Escape and the close button shut it again; the open state is kept in
  // the store across reloads. The panel overlays the desks — it never
  // pushes them — and on a narrow screen it is a full-width sheet.
  const chatToggle = document.querySelector("[data-chat-toggle]");
  const chatPanel = document.querySelector("[data-chat-panel]");
  const chatClose = document.querySelector("[data-chat-close]");
  const chatBadge = document.querySelector("[data-chat-badge]");
  const CHAT_OPEN_KEY = "backpack.floor.chat.open";
  // The store may be refused: a page that cannot keep the state simply
  // never remembers it.
  let chatStore = null;
  try {
    chatStore = window.localStorage;
  } catch {
    chatStore = null;
  }
  let chatUnread = 0;

  // chatOpen tells whether the panel carries the open class.
  function chatOpen() {
    return !!chatPanel && chatPanel.classList.contains("open");
  }

  // renderChatBadge shows how many messages arrived while the panel was
  // shut, and hides it over nothing unread.
  function renderChatBadge() {
    if (!chatBadge) return;
    chatBadge.textContent = String(chatUnread);
    chatBadge.hidden = chatUnread === 0;
  }

  // rememberChat keeps whether the panel was open, for the next reload.
  function rememberChat(open) {
    if (!chatStore) return;
    try {
      chatStore.setItem(CHAT_OPEN_KEY, open ? "open" : "closed");
    } catch {
      // the state simply is not remembered
    }
  }

  // rememberedChat is what the store says, null when nothing is kept.
  function rememberedChat() {
    if (!chatStore) return null;
    try {
      return chatStore.getItem(CHAT_OPEN_KEY);
    } catch {
      return null;
    }
  }

  // openChat slides the panel in over the desks: the page is marked so
  // the sheet and the scroll lock live in the styles, the unread count
  // clears, the list scrolls to the latest message, the state is kept,
  // and the conversation is read again so the panel is never stale.
  function openChat() {
    if (!chatPanel) return;
    chatPanel.classList.add("open");
    if (document.body) document.body.classList.add("chat-open");
    chatUnread = 0;
    renderChatBadge();
    if (chatList) chatList.scrollTop = chatList.scrollHeight;
    rememberChat(true);
    refetchChat();
  }

  // closeChat slides the panel out and keeps the state shut. A slide
  // interrupted mid-way settles here: the classes and the stored state
  // follow the last call, never the slide.
  function closeChat() {
    if (!chatPanel) return;
    chatPanel.classList.remove("open");
    if (document.body) document.body.classList.remove("chat-open");
    rememberChat(false);
  }

  // mergeChat takes the conversation the page carries: messages the panel
  // has not seen join it, by their sequence numbers, so a message already
  // on the panel — one that arrived live while the read was in flight —
  // is not doubled. The panel appends, never replaces: a message that
  // arrives between the read starting and landing is kept, not lost.
  function mergeChat(list) {
    if (!chatList) return;
    let added = false;
    for (const m of list) {
      if (!m || typeof m !== "object" || typeof m.seq !== "number") continue;
      if (seenChats.has(m.seq)) continue;
      seenChats.add(m.seq);
      chatList.appendChild(chatItem(m));
      added = true;
    }
    if (!added) return;
    refreshChatEmpty();
    if (chatOpen()) chatList.scrollTop = chatList.scrollHeight;
  }

  // refetchChat reads the conversation again from the page: the JSON in
  // its own script tag carries it. A read that fails, or a page without
  // the tag or with a payload that does not parse, keeps the conversation
  // the panel has.
  function refetchChat() {
    if (!chatList) return;
    fetch("/")
      .then((res) => (res.ok ? res.text() : ""))
      .then((html) => {
        if (!html) return;
        const m = html.match(/<script type="application\/json" id="chat-data">([\s\S]*?)<\/script>/);
        if (!m) return;
        let list;
        try {
          list = JSON.parse(m[1]);
        } catch {
          return; // an unreadable payload keeps the conversation it has
        }
        if (Array.isArray(list)) mergeChat(list);
      })
      .catch(() => {}); // the panel keeps the conversation it has
  }

  if (chatToggle && chatPanel) {
    chatToggle.addEventListener("click", () => {
      if (chatOpen()) closeChat();
      else openChat();
    });
    if (chatClose) chatClose.addEventListener("click", () => closeChat());
    document.addEventListener("keydown", (e) => {
      if (e.key !== "Escape") return;
      // Escape shuts the desk panel when one is open, the chat panel
      // otherwise, and does nothing with neither open.
      if (chosen) closeShoulder();
      else if (chatOpen()) closeChat();
    });
    // A reload that found the panel open restores it: the open re-reads
    // the conversation, so the panel is never stale.
    if (rememberedChat() === "open") openChat();
  }

  // The counts that need the board — stories in flight and what waits for
  // the owner — and the desks' truth are read again from the page itself on
  // a change: the markup the server renders carries their numbers, and the
  // desks ride in the page's JSON script tag. A burst of changes collapses
  // into one read: the read waits a moment after the last change, and a
  // change that lands while a read is in flight waits for it, so at most one
  // read is in flight and the counts may lag a moment.
  const REFETCH_AFTER = 1000;
  let refetchTimer = null;
  // cutLine is text as one line, cut to n characters with an ellipsis, as
  // the server's cut does: runs of whitespace collapse to one space, and
  // a longer text keeps its first n characters and a "…".
  function cutLine(s, n) {
    const one = String(s == null ? "" : s).split(/\s+/).filter((w) => w !== "").join(" ");
    const chars = Array.from(one);
    return chars.length <= n ? one : chars.slice(0, n).join("") + "…";
  }

  // waitingCountEl is the banner's first line: the count in display type
  // and how many stories wait.
  function waitingCountEl(n) {
    const p = el("p", "waiting-count");
    p.appendChild(el("strong", "", String(n)));
    p.appendChild(document.createTextNode(n === 1 ? " story waiting on you" : " stories waiting on you"));
    return p;
  }

  // waitingItemEl is one waiting story: the story by id and title, the
  // agent that asked, the question kept shut until opened — its summary
  // one cut line, its text never injected raw, always textContent — its
  // options, and the way to answer it on the desk.
  function waitingItemEl(it) {
    const ws = it.ws || "";
    const art = el("article", "waiting-item");
    const wsLink = el("a", "ws", it.ws_name || ws);
    wsLink.setAttribute("href", "/w/" + ws);
    art.appendChild(wsLink);
    art.appendChild(document.createTextNode(" · "));
    const storyLink = el("a", "story", (it.story_id || "") + " " + (it.story_title || ""));
    storyLink.setAttribute("href", "/w/" + ws + "/stories/" + (it.story_id || ""));
    art.appendChild(storyLink);
    const asked = el("span", "asked-by");
    asked.appendChild(document.createTextNode("asked by "));
    asked.appendChild(el("span", "asker", it.asked_by || ""));
    art.appendChild(asked);
    const det = el("details", "waiting-question");
    det.appendChild(el("summary", "", cutLine(it.text, 160)));
    det.appendChild(el("p", "text", it.text == null ? "" : String(it.text)));
    const opts = Array.isArray(it.options) ? it.options : [];
    if (opts.length > 0) det.appendChild(el("p", "options", opts.join(" / ")));
    art.appendChild(det);
    const answer = el("a", "answer", "Answer it");
    answer.setAttribute("href", "/desk#q-" + (it.question_id || ""));
    art.appendChild(answer);
    return art;
  }

  // renderWaiting shows the banner whole: the count, the first waiting
  // story — the oldest ask, as the server ordered them — and the way to
  // the desk. Nothing waiting hides it and empties it.
  function renderWaiting(items) {
    if (!waitBanner) return;
    if (!items || items.length === 0) {
      waitBanner.hidden = true;
      waitBanner.replaceChildren();
      return;
    }
    const deskLink = el("a", "waiting-desk", "Open your desk");
    deskLink.setAttribute("href", "/desk");
    waitBanner.hidden = false;
    waitBanner.replaceChildren(waitingCountEl(items.length), waitingItemEl(items[0]), deskLink);
  }

  // applyDesksFrom keeps the desks in step with a re-read floor page: the
  // desks' truth rides in the page's own JSON script tag, in the same shape
  // the feed's agent updates carry, so one builder serves both. It touches
  // the desks only. An unchanged desk keeps its element — rebuilding would
  // flicker its hover — a changed one redraws, an absent agent's desk goes
  // (its open panel stands and keeps working), and an empty roster shows its
  // note again. The alarms, the feed, the chat, the waiting banner and an
  // open panel are none of its business, and the pulse is not fed: a
  // snapshot is not a line arriving. A page without the tag, or with a
  // payload that does not parse or is not a list, keeps the desks it has.
  function applyDesksFrom(html) {
    const m = html.match(/<script type="application\/json" id="desks-data">([\s\S]*?)<\/script>/);
    if (!m) return;
    let list;
    try {
      list = JSON.parse(m[1]);
    } catch (e) {
      return; // an unreadable payload keeps the desks it has
    }
    if (!Array.isArray(list)) return;
    const seen = new Set();
    for (const st of list) {
      if (!st || typeof st.agent_id !== "string" || !st.agent_id) continue;
      seen.add(st.agent_id);
      const prev = states.get(st.agent_id);
      if (prev && JSON.stringify(prev) === JSON.stringify(st)) continue; // unchanged, left alone
      states.set(st.agent_id, st);
      redesk(st);
    }
    for (const id of Array.from(desks.keys())) {
      if (seen.has(id)) continue;
      const art = desks.get(id);
      if (art) art.remove();
      desks.delete(id);
      states.delete(id);
    }
    const note = floor.children.find((c) => (c.className || "").split(/\s+/).includes("empty-floor"));
    if (desks.size === 0) {
      if (!note) floor.appendChild(el("p", "muted empty-floor", "No agents yet."));
    } else if (note) {
      note.remove();
    }
    refreshAtWork();
  }

  // renderWaitingFrom keeps the banner in step with a re-read floor page.
  // The waiting list rides in the page's own JSON script tag; a single
  // item arrives as one object, not an array. A page without the tag, or
  // with a payload that does not parse, keeps the banner it has — only an
  // explicit null, nothing waits, hides it, so a page the floor cannot
  // read never hides a story that waits.
  function renderWaitingFrom(html) {
    if (!waitBanner) return;
    const m = html.match(/<script type="application\/json" id="waiting-data">([\s\S]*?)<\/script>/);
    if (!m) return;
    let data;
    try {
      data = JSON.parse(m[1]);
    } catch (e) {
      return; // an unreadable payload keeps the banner it has
    }
    renderWaiting(data === null ? [] : Array.isArray(data) ? data : [data]);
  }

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
        renderWaitingFrom(html);
        applyDesksFrom(html);
      })
      .catch(() => {}) // the page keeps the counts it has
      .finally(() => { refetching = false; });
  }

  source.addEventListener("change", scheduleRefetch);
});
