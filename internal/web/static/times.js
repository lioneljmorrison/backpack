// The server writes every time in UTC, in a <time> element that carries the
// exact instant. This puts each on the reader's own clock, as the page loads
// and as anything is added to it, before it is painted: a pushed panel, a
// refreshed page, a line built by another script. It works from the instant,
// never from the text, and leaves alone what it can't read.
//
// data-time says which form to keep: "hm" the hour and minute alone, "clock"
// the same with the day when that is not the reader's today, and none the
// date and time.
(() => {
  const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
  const INSTANT = /^\d{4}-\d\d-\d\dT\d\d:\d\d(:\d\d(\.\d+)?)?(Z|[+-]\d\d:\d\d)$/;
  const p2 = (n) => String(n).padStart(2, "0");

  function say(t, form) {
    const hm = p2(t.getHours()) + ":" + p2(t.getMinutes());
    if (form === "hm") return hm;
    if (form === "clock") {
      return t.toDateString() === new Date().toDateString() ? hm : t.getDate() + " " + MONTHS[t.getMonth()] + " " + hm;
    }
    return t.getFullYear() + "-" + p2(t.getMonth() + 1) + "-" + p2(t.getDate()) + " " + hm;
  }

  function local(e) {
    const at = e.getAttribute("datetime") || "";
    const t = new Date(at);
    if (!INSTANT.test(at) || isNaN(t.getTime())) return;
    const text = say(t, e.getAttribute("data-time"));
    // Written only when it differs: a write is itself seen by the watcher.
    if (e.textContent !== text) e.textContent = text;
  }

  function all(node) {
    if (node.tagName === "TIME") local(node);
    for (const e of node.querySelectorAll("time[datetime]")) local(e);
  }

  new MutationObserver((records) => {
    for (const r of records) for (const n of r.addedNodes) if (n.nodeType === 1) all(n);
  }).observe(document.documentElement, { childList: true, subtree: true });
  all(document.documentElement);
})();
