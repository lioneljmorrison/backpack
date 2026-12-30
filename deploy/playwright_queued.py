#!/usr/bin/env python3
"""The Floor's queued stories, painted at desktop and phone width (S-233).

Run against a throwaway stack: it makes the workspaces "queue" and "second"
and leaves stories in them. Every name in the fixture is invented.

    BACKPACK_URL=http://127.0.0.1:<port> BACKPACK_TOKEN=<token> \
        SHOTS=<folder> python3 deploy/playwright_queued.py

The two pages are never reloaded: each change is painted on the open floor.
SHOTS, when set, gets the screenshots.
"""
import json
import os
import socket
import sys
import threading
import urllib.request
from http.client import HTTPConnection
from urllib.parse import urlparse

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")
SHOTS = os.environ.get("SHOTS", "")
MUTED = "rgb(169, 178, 195)"  # --muted on the floor
LONG = "Export every column of a board as a spreadsheet, with one sheet for each_of_the_columns_it_has_ever_had"

# Records whether a story was ever painted both queued and running.
BOTH = """() => {
  window.both = false;
  new MutationObserver(() => {
    for (const a of document.querySelectorAll('.queued li a[href*="/stories/"]')) {
      const m = a.getAttribute("href").match(/^\\/w\\/([^/]+)\\/stories\\/(.+)$/);
      if (m && document.querySelector('[data-run="' + m[1] + '/' + m[2] + '"]')) window.both = true;
    }
  }).observe(document.querySelector("[data-runs]"), { childList: true, subtree: true });
}"""


def fail(msg):
    print("FAIL:", msg)
    sys.exit(1)


def api(method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(URL + path, data=data, method=method,
                                 headers={"Authorization": "Bearer " + TOKEN, "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=30) as res:
        raw = res.read()
        return json.loads(raw) if raw else None


def hold_jobs(ws):
    """Connect an engine to ws; the returned function disconnects it."""
    at = urlparse(URL)
    conn = HTTPConnection(at.hostname, at.port, timeout=600)
    conn.request("GET", "/v1/workspaces/%s/jobs" % ws, headers={"Authorization": "Bearer " + TOKEN})
    sock = conn.sock
    res = conn.getresponse()

    def read():
        try:
            for _ in res:
                pass
        except (OSError, ValueError, AttributeError):
            pass

    threading.Thread(target=read, daemon=True).start()
    return lambda: sock.shutdown(socket.SHUT_RDWR)


def add(ws, title, mark=True):
    sid = api("POST", "/v1/workspaces/%s/stories" % ws, {"title": title})["id"]
    if mark:
        set_mark(ws, sid, True)
    return sid


def set_mark(ws, sid, on):
    api("PATCH", "/v1/workspaces/%s/stories/%s" % (ws, sid), {"auto_build": on})


def take(ws, sid):
    api("POST", "/v1/workspaces/%s/stories/%s/status" % (ws, sid), {"to": "in_progress", "take": True})


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token from `make token ACTOR=<name>`")
    api("POST", "/v1/workspaces", {"slug": "queue", "name": "Queue"})
    disconnect = hold_jobs("queue")
    one = add("queue", "Add a Count helper")
    two = add("queue", "Add a Stats helper")
    take("queue", one)

    with sync_playwright() as p:
        browser = p.chromium.launch()
        errors, pages = [], []
        for width, height in ((1280, 900), (390, 844)):
            page = browser.new_context(viewport={"width": width, "height": height}).new_page()
            page.on("pageerror", lambda e: errors.append(str(e)))
            page.goto(URL + "/")
            page.fill("input[name=token]", TOKEN)
            page.keyboard.press("Enter")
            page.wait_for_selector(".queued")
            page.evaluate(BOTH)
            pages.append((width, page))

        def painted(name, rows, more=None):
            """Both open pages paint exactly these rows; shoot them."""
            for width, page in pages:
                try:
                    page.wait_for_function(
                        """([rows, more]) => {
                          const li = [...document.querySelectorAll(".queued li")].map(e => e.innerText.replace(/\\s+/g, " ").trim());
                          const p = document.querySelector(".queued p");
                          return JSON.stringify(li) === JSON.stringify(rows) && (p ? p.innerText : null) === more;
                        }""", arg=[rows, more], timeout=15000)
                except Exception:
                    fail("%s at %d: want %r %r, page has %r" % (name, width, rows, more,
                         page.locator("[data-runs]").inner_text()))
                if page.evaluate("document.scrollingElement.scrollWidth > document.scrollingElement.clientWidth"):
                    fail("%s at %d scrolls sideways" % (name, width))
                if rows:
                    box = page.locator(".queued").bounding_box()
                    run = page.locator(".run").last.bounding_box()
                    if not box or box["height"] < 40 or box["y"] < run["y"] + run["height"]:
                        fail("%s at %d: the queue is not painted under the runs: %r %r" % (name, width, box, run))
                    for i in range(len(rows)):
                        row = page.locator(".queued li").nth(i).bounding_box()
                        if not row or row["height"] < 20 or row["x"] < 0 or row["x"] + row["width"] > width:
                            fail("%s at %d: row %d is off the page: %r" % (name, width, i, row))
                    style = page.locator(".queued-why").first.evaluate(
                        "e => [getComputedStyle(e).display, getComputedStyle(e).color, getComputedStyle(e.closest('ul')).listStyleType]")
                    if style != ["block", MUTED, "none"]:
                        fail("%s at %d: the row is styled %r" % (name, width, style))
                elif page.locator(".queued").count():
                    fail("%s at %d: an empty queue is painted" % (name, width))
                if SHOTS:
                    page.screenshot(path="%s/%s-%d.png" % (SHOTS, name, width), full_page=True)

        painted("1-running-and-queued", ["Queue · S-2 Add a Stats helper Next in line."])
        take("queue", two)
        for width, page in pages:
            page.wait_for_selector('[data-run="queue/%s"]' % two)
        painted("2-taken", [])
        for width, page in pages:
            if page.evaluate("window.both"):
                fail("at %d a story was painted both queued and running" % width)

        three = add("queue", "Shape the data")
        four = add("queue", "Chart the data")
        api("POST", "/v1/workspaces/queue/stories/%s/dependencies" % four, {"on": three})
        painted("3-blocked", ["Queue · S-3 Shape the data Next in line.",
                              "Queue · S-4 Chart the data Waits for S-3."])
        set_mark("queue", four, False)
        painted("4-mark-taken-back", ["Queue · S-3 Shape the data Next in line."])

        api("POST", "/v1/workspaces", {"slug": "second", "name": "Second project"})
        add("second", LONG)
        for title in ("Name the columns", "Sort the releases", "Tidy the sign-in page", "Count the words", "Fold the panel"):
            add("queue", title)
        painted("5-more-than-shown", [
            "Queue · S-3 Shape the data Next in line.",
            "Second project · S-1 %s Next in line. No engine is connected." % LONG,
            "Queue · S-5 Name the columns After S-3.",
            "Queue · S-6 Sort the releases After S-5.",
            "Queue · S-7 Tidy the sign-in page After S-6.",
        ], "and 2 more queued")

        disconnect()
        painted("6-no-engine", [
            "Queue · S-3 Shape the data Next in line. No engine is connected.",
            "Second project · S-1 %s Next in line. No engine is connected." % LONG,
            "Queue · S-5 Name the columns After S-3. No engine is connected.",
            "Queue · S-6 Sort the releases After S-5. No engine is connected.",
            "Queue · S-7 Tidy the sign-in page After S-6. No engine is connected.",
        ], "and 2 more queued")
        if errors:
            fail("page errors: %r" % errors)
        browser.close()
    print("ok")


if __name__ == "__main__":
    main()
