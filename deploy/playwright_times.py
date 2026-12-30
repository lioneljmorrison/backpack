#!/usr/bin/env python3
"""Times in the reader's own time zone, painted (S-214).

Run against a throwaway stack with two program tokens of its own: the run
replaces their rosters and sources, makes the workspace "zones" and leaves its
stories in progress. Every name in the fixture is invented.

    BACKPACK_URL=http://127.0.0.1:<port> BACKPACK_TOKEN=<token> \
        BACKPACK_TOKEN_OTHER=<a second actor's token> \
        SHOTS=<folder> python3 deploy/playwright_times.py

The browser reaches the stack through a small relay the run can cut, so a
dropped feed is real. In New York and in Auckland, at desktop and phone width,
every <time> painted must be its instant on that zone's clock, in the floor,
a story, Services and the other pages with times, in lines that arrive on an
open page and after a reconnect, with no frame painted in UTC once the page
has loaded. Without JavaScript the times are UTC and the page says so. SHOTS,
when set, gets the screenshots.
"""
import json
import os
import socket
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timezone
from zoneinfo import ZoneInfo

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")
OTHER = os.environ.get("BACKPACK_TOKEN_OTHER", "")
SHOTS = os.environ.get("SHOTS", "")

WS = "zones"
# Summer in New York, winter in Auckland, and a different day in each.
SUMMER = "2027-07-15T18:50:00Z"
RETRY = "2027-07-16T02:35:00Z"
ZONES = [("new-york", "America/New_York"), ("auckland", "Pacific/Auckland")]


def fail(msg):
    print("FAIL:", msg)
    sys.exit(1)


def api(method, path, body=None, ndjson=None, token=TOKEN):
    data, kind = None, "application/json"
    if ndjson is not None:
        data, kind = ndjson.encode(), "application/x-ndjson"
    elif body is not None:
        data = json.dumps(body).encode()
    req = urllib.request.Request(URL + path, data=data, method=method,
                                 headers={"Authorization": "Bearer " + token, "Content-Type": kind})
    try:
        with urllib.request.urlopen(req, timeout=20) as res:
            raw = res.read()
            return json.loads(raw) if raw else None
    except urllib.error.HTTPError as err:
        fail("%s %s answered %d: %s" % (method, path, err.code, err.read().decode()))


def hold_jobs():
    """Keep the program connected for as long as the script runs."""
    req = urllib.request.Request(URL + "/v1/workspaces/%s/jobs" % WS, headers={"Authorization": "Bearer " + TOKEN})
    res = urllib.request.urlopen(req, timeout=120)

    def read():
        try:
            for _ in res:
                pass
        except OSError:
            pass  # the run is over

    threading.Thread(target=read, daemon=True).start()


class Relay:
    """Passes the browser's connections to the stack, until cut."""

    def __init__(self):
        target = urllib.parse.urlparse(URL)
        self.target = (target.hostname, target.port)
        self.open = []
        self.down = False
        self.server = socket.create_server(("127.0.0.1", 0))
        self.url = "http://127.0.0.1:%d" % self.server.getsockname()[1]
        threading.Thread(target=self.accept, daemon=True).start()

    def accept(self):
        while True:
            client, _ = self.server.accept()
            if self.down:
                client.close()
                continue
            upstream = socket.create_connection(self.target)
            self.open += [client, upstream]
            for a, b in ((client, upstream), (upstream, client)):
                threading.Thread(target=self.pipe, args=(a, b), daemon=True).start()

    @staticmethod
    def pipe(a, b):
        try:
            while True:
                data = a.recv(65536)
                if not data:
                    break
                b.sendall(data)
        except OSError:
            pass
        for s in (a, b):
            try:
                s.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass

    def cut(self):
        self.down = True
        for s in self.open:
            try:
                s.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass
        self.open = []


def patch(sid, body):
    api("PATCH", "/v1/workspaces/%s/stories/%s" % (WS, sid), body)


def status(sid, body):
    api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid), body)


def add(title):
    return api("POST", "/v1/workspaces/%s/stories" % WS, {"title": title})["id"]


def post(sid, *lines):
    api("POST", "/v1/workspaces/%s/stories/%s/stream" % (WS, sid),
        ndjson="".join(json.dumps(line) + "\n" for line in lines))


def line(agent, kind, text, **more):
    return dict({"agent_id": agent, "kind": kind, "text": text}, **more)


def take(title, agent):
    sid = add(title)
    patch(sid, {"auto_build": True})
    status(sid, {"to": "in_progress", "take": True})
    post(sid, line(agent, "stage", "Planning the story, try 1", stage="plan", **{"try": 1}),
         line(agent, "step", "Read the plan"))
    return sid


def seed():
    api("PUT", "/v1/programs/staff", {"staff": [
        {"id": i, "name": n, "role": "agent", "model": "invented", "colour": "#6A38E0", "answers_chat": False}
        for i, n in (("planner", "Planner"), ("checker", "Test Checker"), ("builder", "Builder"),
                     ("resting", "Reviewer"))]})
    api("POST", "/v1/workspaces", {"slug": WS, "name": "Zones"})
    hold_jobs()

    done = take("Show the totals", "resting")
    post(done, line("resting", "result", "Reviewed the build"))
    status(done, {"to": "in_review", "pr_url": "https://example.com/pr/1"})
    status(done, {"to": "merged", "commit": "aaa1111"})
    release = api("POST", "/v1/workspaces/%s/releases" % WS,
                  {"version": "v0.1.0", "tag": "v0.1.0", "commit": "aaa1111"})["id"]
    api("POST", "/v1/workspaces/%s/ideas" % WS, {"title": "Print the totals", "context": "Invented."})

    live = take("Export a board", "planner")
    waits = take("Name the columns", "checker")
    post(waits, line("checker", "result", "Planned the story in 1 min"))
    patch(waits, {"activity": "waiting", "waiting_on": "the next free model", "waiting_until": SUMMER})
    failed = take("Sort the releases", "builder")
    post(failed, line("builder", "failure", "Built the change in 2 min: the checks did not pass"))
    patch(failed, {"activity": "waiting", "waiting_on": "another model to be free", "waiting_until": RETRY})
    asked = add("Tidy the sign-in page")
    status(asked, {"to": "in_progress"})
    api("POST", "/v1/workspaces/%s/stories/%s/question" % (WS, asked),
        {"text": "Which colour should the button be?", "options": ["Teal", "Grey"]})

    api("PUT", "/v1/programs/sources", {"sources": [
        {"name": "invented-service", "state": "open", "reason": "", "free": True, "agents": [], "windows": [
            {"name": "weekly window", "share": 20, "stop": 80, "length": "168h", "reset_at": SUMMER},
            {"name": "5-hour window", "share": 55, "stop": 80, "length": "5h", "reset_at": RETRY}]}]})
    api("PUT", "/v1/programs/pause",
        {"problems": [{"text": "The build tool is not signed in", "fix": "Sign it in"}]}, token=OTHER)
    return live, asked, release


def said(at, form, zone):
    """What the reader of zone is to be shown for the instant at."""
    t = datetime.fromisoformat(at.replace("Z", "+00:00")).astimezone(ZoneInfo(zone))
    hm = t.strftime("%H:%M")
    if form == "hm":
        return hm
    if form == "clock":
        return hm if t.date() == datetime.now(ZoneInfo(zone)).date() else "%d %s %s" % (t.day, t.strftime("%b"), hm)
    return t.strftime("%Y-%m-%d ") + hm


def times(page):
    return page.locator("time[datetime]").evaluate_all(
        "es => es.map(e => ({at: e.getAttribute('datetime'), form: e.getAttribute('data-time') || '',"
        " text: e.textContent, shown: e.getClientRects().length > 0}))")


def check(page, zone, what, least=1):
    found = times(page)
    if len(found) < least:
        fail("%s: %d times, want at least %d" % (what, len(found), least))
    for t in found:
        if t["text"] != said(t["at"], t["form"], zone):
            fail("%s in %s: %s %r reads %r, want %r" % (what, zone, t["at"], t["form"], t["text"], said(t["at"], t["form"], zone)))
    wide, width = page.evaluate("[document.documentElement.scrollWidth, window.innerWidth]")
    if wide > width:
        fail("%s: the page is %d wide at %d" % (what, wide, width))
    return found


# Notes every <time> still showing its UTC text at a frame, which is what
# would be painted.
FRAMES = """
window.utcFrames = [];
const loop = () => {
  for (const e of document.querySelectorAll("time[datetime]")) {
    const at = e.getAttribute("datetime");
    if (e.textContent === at.slice(0, 16).replace("T", " ") || e.textContent === at.slice(11, 16))
      window.utcFrames.push([at, e.textContent, document.readyState]);
  }
  requestAnimationFrame(loop);
};
requestAnimationFrame(loop);
"""


def main():
    if not TOKEN or not OTHER:
        fail("set BACKPACK_TOKEN and BACKPACK_TOKEN_OTHER")
    live, asked, release = seed()
    relay = Relay()
    pages = [("floor", "/", 6), ("story", "/w/%s/stories/%s" % (WS, live), 2), ("asked", "/w/%s/stories/%s" % (WS, asked), 2),
             ("services", "/services", 3), ("activity", "/activity", 1), ("releases", "/w/%s/releases" % WS, 1),
             ("release", "/w/%s/releases/%s" % (WS, release), 1), ("ideas", "/w/%s/ideas" % WS, 1), ("desk", "/desk", 1)]
    errors = []

    def shot(page, name, full=True):
        if SHOTS:
            page.screenshot(path=os.path.join(SHOTS, name + ".png"), full_page=full)

    with sync_playwright() as p:
        browser = p.chromium.launch()

        def context(zone, width, **more):
            ctx = browser.new_context(viewport={"width": width, "height": 900 if width > 500 else 844},
                                      timezone_id=zone, **more)
            ctx.add_cookies([{"name": cookie["name"], "value": cookie["value"], "url": relay.url}])
            return ctx

        first = browser.new_context()
        sign = first.new_page()
        sign.goto(relay.url + "/sign-in")
        sign.fill("input[name=token]", TOKEN)
        sign.click("button[type=submit]")
        sign.wait_for_selector(".floor", state="attached")
        cookie = first.cookies()[0]
        first.close()

        for label, zone in ZONES:
            for width in (1280, 390):
                ctx = context(zone, width)
                for name, path, least in pages:
                    page = ctx.new_page()
                    page.on("pageerror", lambda e: errors.append(str(e)))
                    page.add_init_script(FRAMES)
                    page.goto(relay.url + path)
                    check(page, zone, name, least)
                    if name == "floor":
                        until = "Waiting for the next free model, until " + said(SUMMER, "clock", zone)
                        page.get_by_text(until).first.wait_for(state="visible", timeout=2000)
                    late = [f for f in page.evaluate("window.utcFrames") if f[2] == "complete"]
                    if late:
                        fail("%s: painted in UTC after load: %r" % (name, late[:3]))
                    early = page.evaluate("window.utcFrames.length")
                    if early:
                        print("note: %s %s %d: %d UTC readings at frames before load" % (name, label, width, early))
                    if page.locator(".utc-note").count():
                        fail("%s: the UTC note is shown with scripts on" % name)
                    shot(page, "%s-%d-%s" % (label, width, name))
                    page.close()
                ctx.close()

        # Lines arriving on an open page, then a dropped feed and back.
        for label, zone in ZONES:
            for width in (1280, 390):
                relay.down = False
                ctx = context(zone, width)
                page = ctx.new_page()
                page.on("pageerror", lambda e: errors.append(str(e)))
                page.add_init_script(FRAMES)
                page.goto(relay.url + "/")
                page.wait_for_timeout(1500)  # the desks answer clicks once the feed has sent them
                page.locator('.desk[data-agent="planner"] .job').click()
                panel = page.locator('section.shoulder[data-agent="planner"]')
                panel.wait_for(state="visible")
                page.wait_for_timeout(1000)  # the panel's stream is open
                word = "Arrived live in %s at %d" % (label, width)
                post(live, line("planner", "step", word))
                panel.get_by_text(word).wait_for(state="visible", timeout=8000)
                check(page, zone, "a live line", 6)
                shot(page, "%s-%d-live-line" % (label, width), full=False)
                before = panel.locator(".wl").count()

                relay.cut()
                post(live, line("planner", "step", "Missed while away, %s %d" % (label, width)))
                time.sleep(1)
                relay.down = False
                panel.get_by_text("Missed while away, %s %d" % (label, width)).wait_for(state="visible", timeout=20000)
                page.wait_for_timeout(1000)
                after = panel.locator(".wl").count()
                if after != before + 1:
                    fail("the reconnect left %d lines, want %d" % (after, before + 1))
                check(page, zone, "after a reconnect", 6)
                if page.evaluate("window.utcFrames.filter(f => f[2] === 'complete').length"):
                    fail("a frame was painted in UTC: %r" % page.evaluate("window.utcFrames.slice(-5)"))
                shot(page, "%s-%d-after-reconnect" % (label, width), full=False)
                ctx.close()

        # An open activity page is told of a new notable event.
        ctx = context(ZONES[0][1], 1280)
        page = ctx.new_page()
        page.add_init_script(FRAMES)
        page.goto(relay.url + "/activity")
        page.wait_for_timeout(1000)
        sid = add("Watch the activity page")
        status(sid, {"to": "in_progress"})
        status(sid, {"to": "in_review", "pr_url": "https://example.com/pr/2"})
        page.locator(".feed-item", has_text="Watch the activity page").first.wait_for(state="visible", timeout=8000)
        check(page, ZONES[0][1], "a live activity row", 2)
        if page.evaluate("window.utcFrames.filter(f => f[2] === 'complete').length"):
            fail("the activity row was painted in UTC")
        shot(page, "new-york-1280-activity-live", full=False)

        # The floor's chat, a message arriving while it is open.
        page.goto(relay.url + "/")
        page.locator("[data-chat-toggle]").click()
        page.fill(".chat-form input[name=text]", "What shipped today?")
        page.click(".chat-form button[type=submit]")
        page.wait_for_load_state("load")
        if not page.locator(".chat-panel.open").count():
            page.locator("[data-chat-toggle]").click()
        page.locator(".chat-item time").first.wait_for(state="visible", timeout=8000)
        check(page, ZONES[0][1], "the chat", 6)
        shot(page, "new-york-1280-chat", full=False)
        ctx.close()

        # Without JavaScript the times stay UTC, and the page says so.
        for width in (1280, 390):
            ctx = context(ZONES[0][1], width, java_script_enabled=False)
            for name, path, least in pages:
                page = ctx.new_page()
                page.goto(relay.url + path)
                note = page.locator(".utc-note")
                box = note.bounding_box()
                if not note.is_visible() or not box or box["height"] < 10:
                    fail("%s: no UTC note without scripts" % name)
                inset = note.evaluate("e => parseFloat(getComputedStyle(e).paddingLeft) + e.getBoundingClientRect().x")
                if inset < 12:
                    fail("%s at %d: the UTC note sits %d px from the edge" % (name, width, inset))
                for t in times(page):
                    if t["text"] != said(t["at"], t["form"], "UTC"):
                        # The server's own "today" is UTC's, which said() follows.
                        fail("%s without scripts: %s reads %r" % (name, t["at"], t["text"]))
                if name in ("floor", "services", "story"):
                    shot(page, "no-script-%d-%s" % (width, name))
                page.close()
            ctx.close()
        if errors:
            fail("the pages raised errors: %r" % errors)
        browser.close()
    print("ok: times are on the reader's clock, and UTC with a note without scripts")


if __name__ == "__main__":
    main()
