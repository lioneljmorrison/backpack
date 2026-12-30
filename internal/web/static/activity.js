// Keep the activity page's list of notable events current. The page opens
// one feed of its own: the opening notables message rebuilds the list of
// notable events whole — a reconnect is told of the list again, and no row
// is left behind or doubled — and each notable event goes to the top, the
// list holding the fifty newest. An event's identity is its workspace and
// its entry, so a repeated event is skipped. The row is built with
// textContent, so an event's text is shown as text, never as markup.
document.addEventListener("DOMContentLoaded", () => {
  const feedList = document.querySelector(".feed-list");
  const feedEmpty = document.querySelector(".feed-empty");
  if (!feedList || !feedEmpty || !window.EventSource) return;

  // The company feed: the one address that carries every notable event,
  // whatever workspace it happened in.
  const FEED = "/events";
  const FEED_CAP = 50;
  const seenNotables = new Set(); // workspace + entry id: one row per event

  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  }

  // whenAt is the event's time as the server writes it: the UTC date and the
  // minute, or the value itself when it is not a time. times.js puts what is
  // painted on the reader's clock.
  function whenAt(at) {
    const t = new Date(at);
    if (isNaN(t.getTime())) return String(at == null ? "" : at);
    const p2 = (n) => String(n).padStart(2, "0");
    return t.getUTCFullYear() + "-" + p2(t.getUTCMonth() + 1) + "-" + p2(t.getUTCDate()) +
      " " + p2(t.getUTCHours()) + ":" + p2(t.getUTCMinutes());
  }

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

  // refreshFeedEmpty shows the empty note when the list holds no rows and
  // hides the list with them, as the page renders them.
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
  // truth: the list stands on it, and no row on anything before it.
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

  const source = new EventSource(FEED);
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
});