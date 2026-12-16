// Keep the projects page's cards current. The page reads the company feed
// and, on a change, reads the page again — at most about one read a second:
// a burst of changes collapses into one read, and a change that lands while
// a read is in flight waits for it, so at most one read is in flight. The
// fresh page's numbers go on the cards the page rendered, and their bars
// with them. The cards are fixed when the page renders: an event updates
// the card for its workspace and never adds one, and a workspace the fresh
// page no longer has keeps the card and the numbers it has.
document.addEventListener("DOMContentLoaded", () => {
  const list = document.querySelector(".projects");
  if (!list || !window.EventSource) return;

  // The numbers a card carries, by the column they count. The questions
  // line is not one of them: it is rebuilt whole below, plural and all.
  const COLS = ["backlog", "progress", "review", "merged"];
  // The bar's segments, by the column they colour.
  const SEGS = ["backlog", "progress", "review", "merged"];
  const REFETCH_AFTER = 1000;
  let timer = null;
  let fetching = false;

  // schedule waits a moment after the last change, so a burst of changes
  // collapses into one read.
  function schedule() {
    if (timer) clearTimeout(timer);
    timer = setTimeout(refresh, REFETCH_AFTER);
  }

  function refresh() {
    if (fetching) {
      schedule(); // the read in flight is followed by this one
      return;
    }
    fetching = true;
    fetch("/workspaces")
      .then((res) => (res.ok ? res.text() : ""))
      .then((html) => {
        if (html) apply(html);
      })
      .catch(() => {}) // the cards keep the numbers they have
      .finally(() => {
        fetching = false;
      });
  }

  // apply puts the fresh numbers on the cards the page rendered.
  function apply(html) {
    for (const card of list.querySelectorAll("[data-ws]")) {
      const fresh = cardOf(html, card.getAttribute("data-ws"));
      if (fresh === null) continue; // no card for it in the fresh page
      for (const col of COLS) {
        const n = numOf(fresh, col);
        const e = card.querySelector('[data-col="' + col + '"]');
        if (n !== null && e) e.textContent = n;
      }
      for (const col of SEGS) {
        const n = numOf(fresh, col);
        const seg = card.querySelector(".pj-" + col);
        if (n !== null && seg) seg.setAttribute("style", "flex-grow: " + n);
      }
      questions(card, fresh);
    }
  }

  // questions keeps the card's questions line in step with the fresh page's
  // number: the line is rebuilt whole, plural and all, so the word follows
  // the number. The line grows when the fresh card has one and this card
  // has none — in the template's place, a waiting line after the counts —
  // and goes when the fresh card has none, the waiting line with it when
  // nothing else waits in it. The held lines are never touched: the on-hold
  // list stays as the page rendered it.
  function questions(card, fresh) {
    const m = /class="pj-q">([0-9]+)/.exec(fresh);
    let e = card.querySelector(".pj-q");
    if (!m) {
      if (!e) return;
      e.remove();
      const w = card.querySelector(".pj-wait");
      if (w && !w.textContent.trim() && !w.children.length) w.remove();
      return;
    }
    const text = m[1] + (m[1] === "1" ? " question open" : " questions open");
    if (e) {
      e.textContent = text;
      return;
    }
    e = document.createElement("span");
    e.className = "pj-q";
    e.textContent = text;
    let w = card.querySelector(".pj-wait");
    if (!w) {
      w = document.createElement("p");
      w.className = "pj-wait";
      const counts = card.querySelector(".pj-counts");
      if (counts) counts.after(w);
      else card.appendChild(w);
    }
    w.appendChild(e); // after any held lines, as the template orders them
  }

  // cardOf is one workspace's card in the fetched page's markup, or null
  // when the fresh page has none for it.
  function cardOf(html, ws) {
    const start = html.indexOf('<article class="project" data-ws="' + ws + '"');
    if (start < 0) return null;
    const end = html.indexOf("</article>", start);
    return end < 0 ? html.slice(start) : html.slice(start, end);
  }

  // numOf is one of a card's numbers, or null when its markup lacks it.
  function numOf(card, col) {
    const m = new RegExp('data-col="' + col + '">([0-9]+)').exec(card);
    return m ? m[1] : null;
  }

  const source = new EventSource("/events");
  source.addEventListener("change", schedule);
});