// The run panels are rendered by the server. This counts their times up once a
// second, and on a story's page puts in place the panel its stream pushes.
document.addEventListener("DOMContentLoaded", () => {
  // span is how long, as the server says it.
  function span(ms) {
    const s = Math.floor(Math.max(0, ms) / 1000);
    if (s < 60) return s + " s";
    if (s < 3600) return Math.floor(s / 60) + " min";
    return Math.floor(s / 3600) + " h " + (Math.floor(s / 60) % 60) + " min";
  }
  setInterval(() => {
    for (const e of document.querySelectorAll(".run [data-since]")) {
      const at = Date.parse(e.getAttribute("data-since"));
      if (!isNaN(at)) e.textContent = span(Date.now() - at);
    }
  }, 1000);

  if (!window.EventSource) return;
  let source = null;
  let watched = "";
  // watch opens the story page's stream, when the page has a run to watch. The
  // page swaps its content as the story changes, so the slot is found afresh.
  function watch() {
    const slot = document.querySelector("[data-run-stream]");
    const url = slot ? slot.getAttribute("data-run-stream") : "";
    if (url === watched) return;
    if (source) source.close();
    watched = url;
    source = url ? new EventSource(url) : null;
    if (!source) return;
    source.addEventListener("run", (e) => {
      let v;
      try {
        v = JSON.parse(e.data);
      } catch {
        return; // not an event this page understands
      }
      const now = document.querySelector("[data-run-stream]");
      if (now && v && typeof v.html === "string") now.innerHTML = v.html;
    });
  }
  watch();
  document.addEventListener("backpack:refreshed", watch);
});
