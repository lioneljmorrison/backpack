#!/usr/bin/env python3
"""The Services page, painted at desktop and phone width (S-206, S-207).

Run against a throwaway stack with two tokens of its own, one a program: the
run replaces both programs' whole lists of sources and the first one's
scorecard, and expects no other program to have sent any. Every name in the
fixture is invented.

    BACKPACK_URL=http://127.0.0.1:<port> BACKPACK_TOKEN=<token> \
        BACKPACK_TOKEN_OTHER=<a second actor's token> \
        SHOTS=<folder> python3 deploy/playwright_services.py

It checks what a browser paints: the floor's services link with no count and
with one; a card for every source with each health mark in words and colour,
those that need the person first; long reasons wrapping inside their cards;
many services; bars with their reset times, and none for a window already
reset; two programs' services of one name apart; and no sideways scrolling.
The first program holds a job stream open, as the engine does (in a workspace
the run makes, "painted"), while the other never connects. Try again is really
pressed: the card says the engine was asked, the run reads the request off the
stream and answers it, and the button is back. Then the stream is closed, and
no card of either program says Working. SHOTS, when set, gets the screenshots.

Pause and Start are really pressed too: the card says the engine was asked, the
run reads paused_sources off the stream and confirms, the card and the Models
page say Paused, a paused service is not counted on the floor, and the warning
for the last service of a job or agent paints by the Pause button. A press with
no program connected says it will be sent when it connects. The run starts
everything it paused before it ends.
"""
import http.client
import json
import os
import socket
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timedelta, timezone

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")
OTHER = os.environ.get("BACKPACK_TOKEN_OTHER", "")
SHOTS = os.environ.get("SHOTS", "")

GOOD = "rgb(45, 212, 191)"  # --good #2dd4bf
WARN = "rgb(245, 179, 66)"  # --warn #f5b342
WORD = "unbroken" * 12
LONG = ("Cannot connect: " + WORD + " and then ordinary words " + "to the end " * 14).strip()
LONG_NAME = "a-service-with-a-long-name-" + "x" * 13  # 40, the most
OFF = "emergency use only, and a person has not turned it on"


def fail(msg):
    print("FAIL:", msg)
    sys.exit(1)


def window(name, share, hours):
    reset = datetime.now(timezone.utc) + timedelta(hours=hours)
    return {"name": name, "share": share, "stop": 80, "length": "5h",
            "reset_at": reset.strftime("%Y-%m-%dT%H:%M:%SZ")}


def source(name, state="open", reason="", free=True, windows=(), **flags):
    return dict({"name": name, "state": state, "reason": reason, "free": free,
                 "agents": [], "windows": list(windows)}, **flags)


MINE = [
    source("fine-service", windows=[window("5-hour window", 20, 2), window("weekly window", 55, 40)]),
    source("reset-service", windows=[window("5-hour window", 95, -1)]),
    source("spent-service", free=False, windows=[window("5-hour window", 80, 2)]),
    source("shut-service", "closed", "Switched off for the night."),
    source("unread-service", "standby", "no reading yet"),
    source("spare-service", "standby", OFF, free=False),
    source("local-box", "closed", "The box under the desk is not answering.", unreachable=True),
    source(LONG_NAME, "closed", LONG, unreachable=True),
    source("locked-service", "closed", "Not signed in.", refused=True),
    source("barred-service", "closed", LONG, refused=True, windows=[window("5-hour window", 80, 2)]),
] + [source("zz-service-%02d" % n, windows=[window("5-hour window", n * 5, 2)]) for n in range(1, 15)]

# The other program's: one of the same name as one of the first's.
THEIRS = [source("fine-service", windows=[window("5-hour window", 30, 2)])]

ATTENTION = 4  # two refused, two not reachable

# For the pause: two agents, one with a single service, and a job likewise.
STAFF = [{"id": i, "name": n, "role": "coder", "model": "m", "colour": "#112233", "answers_chat": False}
         for i, n in (("a1", "Ada"), ("a2", "Bo"))]
AGENTS = {"fine-service": ["a1", "a2"], "shut-service": ["a2"]}
USED = [dict(s, agents=AGENTS.get(s["name"], [])) for s in MINE]


def score(job, name):
    return {"job": job, "source": name, "model": "invented/model", "usable": 9, "tries": 10,
            "recent_usable": 9, "recent_tries": 10, "average_seconds": 30,
            "last_used": "2026-12-29T08:00:00Z", "group": "ok", "in_use": True}


SCORES = [score("decide", "fine-service"), score("rescue", "shut-service"), score("rescue", "zz-service-01")]


def request(method, path, token, body=None):
    req = urllib.request.Request(URL + path, method=method,
                                 data=None if body is None else json.dumps(body).encode())
    req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=10) as resp:
        return resp.status


def put(what, body, token=TOKEN):
    if request("PUT", "/v1/programs/" + what, token, body) != 204:
        fail("sending the %s was not taken" % what)


def make_workspace():
    try:
        request("POST", "/v1/workspaces", TOKEN, {"slug": "painted", "name": "Painted"})
    except urllib.error.HTTPError as e:
        if e.code != 409:
            raise


class Engine:
    """The first program's job stream, held open as the engine holds it."""

    def __init__(self):
        self.asked, self.paused, self.lists = [], [], 0
        u = urllib.parse.urlparse(URL)
        self.conn = http.client.HTTPConnection(u.hostname, u.port)
        self.conn.request("GET", "/v1/workspaces/painted/jobs",
                          headers={"Authorization": "Bearer " + TOKEN})
        self.sock = self.conn.sock
        self.resp = self.conn.getresponse()
        self.thread = threading.Thread(target=self.read, daemon=True)
        self.thread.start()
        self.wait(lambda: self.lists > 0, "a list on the job stream")

    def read(self):
        try:
            for line in self.resp:
                if line.startswith(b"data: "):
                    got = json.loads(line[6:])
                    self.asked = got.get("try_sources", [])
                    self.paused = got.get("paused_sources", [])
                    self.lists += 1
        except (OSError, ValueError, http.client.HTTPException):
            pass  # closed by the run

    def wait(self, done, what):
        for _ in range(100):
            if done():
                return
            time.sleep(0.1)
        fail("waited for " + what)

    def close(self):
        self.sock.shutdown(socket.SHUT_RDWR)
        self.thread.join(5)


# Every card as painted, top to bottom.
CARDS_JS = """() => [...document.querySelectorAll('.pay-card')].map(c => {
    const box = e => { if (!e || !e.checkVisibility()) return null;
        const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    const q = s => c.querySelector(s), text = s => q(s) ? q(s).innerText.trim() : '';
    const tag = q('.service-health .tag'), button = q('form[action="/programs/try-source"] button');
    const pause = q('form[action="/programs/pause-source"] button');
    const start = q('form[action="/programs/start-source"] button');
    const warning = q('.pause-warning');
    const windows = c.querySelector('.pay-windows');
    return {
        health: text('.service-health'), tagColor: tag && getComputedStyle(tag).color, tag: box(tag),
        name: text('.pay-head strong'), program: text('.service-program'),
        reason: text('.service-reason'), read: text('.service-read'), asked: text('.refused-asked'),
        card: box(c), button: box(button), pause: box(pause), start: box(start),
        state: text('.pause-state'), warning: text('.pause-warning'),
        warningColor: warning && getComputedStyle(warning).color,
        warningGap: warning && pause ? pause.getBoundingClientRect().top - warning.getBoundingClientRect().bottom : null,
        gap: button && windows ? button.getBoundingClientRect().top - windows.getBoundingClientRect().bottom : null,
        bars: [...c.querySelectorAll('.pay-bar')].map(box),
        resets: [...c.querySelectorAll('.pay-reset')].map(e => e.innerText.trim()),
        windows: [...c.querySelectorAll('.pay-window')].map(e => e.innerText.trim()),
        clipped: [c, ...c.querySelectorAll('*')].some(e => e.clientWidth > 0 && !e.closest('.pay-bar')
            && e.scrollWidth > e.clientWidth + 1),
        out: [...c.querySelectorAll('*')].some(e => e.checkVisibility() && !e.closest('.pay-bar')
            && e.getBoundingClientRect().right > c.getBoundingClientRect().right + 0.5),
    };
})"""


def cards(page, width):
    got = page.evaluate(CARDS_JS)
    for i, c in enumerate(got):
        who = "%d px, %s of %s" % (width, c["name"], c["program"])
        if c["clipped"] or c["out"] or c["card"]["r"] > width:
            fail("%s: something runs out of the card" % who)
        if i and c["card"]["y"] < got[i - 1]["card"]["b"] - 0.5:
            fail("%s: is not under the card before it" % who)
        if not c["tag"] or c["tag"]["h"] < 15:
            fail("%s: the mark is not painted" % who)
        want = {"Needs you": WARN, "Not reachable": WARN, "Working": GOOD}.get(c["health"])
        if want and c["tagColor"] != want or not want and c["tagColor"] in (WARN, GOOD):
            fail("%s: %r is painted %s" % (who, c["health"], c["tagColor"]))
        for bar in c["bars"]:
            if not bar or bar["h"] != 8 or bar["w"] < 100:
                fail("%s: a bar paints as %r" % (who, bar))
        chosen = [b for b in (c["pause"], c["start"]) if b]
        if len(chosen) != 1 or chosen[0]["h"] < 44 or chosen[0]["w"] < 44:
            fail("%s: Pause or Start paints as %r, %r" % (who, c["pause"], c["start"]))
        if len(c["resets"]) != len(c["bars"]) or not all(r.startswith("resets 2") for r in c["resets"]):
            fail("%s: the reset times are %r for %d bars" % (who, c["resets"], len(c["bars"])))
    return got


def no_sideways_scroll(page, what):
    over = page.evaluate("() => document.documentElement.scrollWidth - document.documentElement.clientWidth")
    if over > 0:
        fail("%s scrolls sideways by %d px" % (what, over))


def shot(page, name):
    if SHOTS:
        page.screenshot(path=os.path.join(SHOTS, name + ".png"), full_page=True)


def floor_link(page, width, want):
    """The floor's link to the services, painted with the text wanted."""
    page.goto(URL + "/")
    link = page.locator("a[href='/services']")
    box = link.bounding_box()
    if not link.is_visible() or not box or box["x"] + box["width"] > width or link.inner_text() != want:
        fail("%d px: the floor's link paints %r at %r, want %r" % (width, link.inner_text(), box, want))
    no_sideways_scroll(page, "%d px: the floor" % width)
    return link


def press(page, name):
    with page.expect_navigation():
        page.get_by_role("button", name="Try %s again" % name).click()
    if page.url != URL + "/services":
        fail("after pressing, the person is at " + page.url)


def card(page, width, name, program="painter"):
    return [c for c in cards(page, width) if (c["name"], c["program"]) == (name, program)][0]


def choose(page, verb, name, program="painter"):
    one = page.locator(".pay-card").filter(has=page.locator(".service-program", has_text=program))
    with page.expect_navigation():
        one.get_by_role("button", name="%s %s" % (verb, name), exact=True).click()
    if page.url != URL + "/services":
        fail("after pressing, the person is at " + page.url)


def paused_as(names):
    return [dict(s, paused=True) if s["name"] in names else s for s in USED]


def check_pause(page, width, engine):
    put("staff", {"staff": STAFF})
    put("sources", {"sources": USED})
    put("scorecard", {"scores": SCORES})
    page.goto(URL + "/services")
    fine = card(page, width, "fine-service")
    want = "Pausing this leaves no unpaused service for the Decide job or Ada."
    if fine["warning"] != want or fine["warningColor"] != WARN or not 0 <= fine["warningGap"] <= 24:
        fail("%d px: the warning paints as %r, %r, %r by the button"
             % (width, fine["warning"], fine["warningColor"], fine["warningGap"]))
    if card(page, width, "shut-service")["warning"]:
        fail("%d px: a service with others beside it warns" % width)
    shot(page, "pause-warning-%d" % width)

    choose(page, "Pause", "fine-service")
    fine = card(page, width, "fine-service")
    if (fine["health"] != "Working" or not fine["start"] or fine["warning"]
            or not fine["state"].startswith("Asked the engine to pause this (by painter, ")
            or "connects" in fine["state"]):
        fail("%d px: asked to pause, the card paints %r" % (width, fine))
    engine.wait(lambda: engine.paused == ["fine-service"], "the pause on the stream")
    shot(page, "pause-asked-%d" % width)

    choose(page, "Pause", "locked-service")
    engine.wait(lambda: engine.paused == ["fine-service", "locked-service"], "both on the stream")
    put("sources", {"sources": paused_as(engine.paused)})
    page.goto(URL + "/services")
    for name in ("fine-service", "locked-service"):
        c = card(page, width, name)
        if c["health"] != "Paused" or not c["state"].startswith("Paused by painter on 2") or not c["start"]:
            fail("%d px: confirmed, %s paints %r" % (width, name, c))
    locked = card(page, width, "locked-service")
    if locked["reason"] != "Not signed in." or not locked["button"]:
        fail("%d px: a paused refused service paints %r" % (width, locked))
    no_sideways_scroll(page, "%d px: paused services" % width)
    shot(page, "pause-paused-%d" % width)
    floor_link(page, width, "services %d need attention" % (ATTENTION - 1))
    shot(page, "pause-floor-%d" % width)

    page.goto(URL + "/models")
    tag = page.locator(".score-away .tag", has_text="Paused")
    box = tag.first.bounding_box() if tag.count() == 1 else None
    if not box or box["height"] < 15 or box["x"] + box["width"] > width:
        fail("%d px: the Models page paints %d Paused marks, %r" % (width, tag.count(), box))
    no_sideways_scroll(page, "%d px: the models" % width)
    shot(page, "pause-models-%d" % width)

    page.goto(URL + "/services")
    choose(page, "Start", "fine-service")
    fine = card(page, width, "fine-service")
    if fine["health"] != "Paused" or fine["state"] != "Asked the engine to start this again." or not fine["pause"]:
        fail("%d px: asked to start, the card paints %r" % (width, fine))
    engine.wait(lambda: engine.paused == ["locked-service"], "the start on the stream")
    shot(page, "pause-starting-%d" % width)
    choose(page, "Start", "locked-service")
    engine.wait(lambda: engine.paused == [], "nothing paused")
    put("sources", {"sources": MINE})
    page.goto(URL + "/services")
    if any(c["state"] or c["start"] for c in cards(page, width)):
        fail("%d px: something is still said to be paused" % width)


def check_pause_away(page, width):
    page.goto(URL + "/services")
    choose(page, "Pause", LONG_NAME)
    c = card(page, width, LONG_NAME)
    if c["health"] != "Not reachable" or not c["state"].endswith("). It will when it connects."):
        fail("%d px: a pause with no engine paints %r" % (width, c))
    no_sideways_scroll(page, "%d px: a pause with no engine" % width)
    shot(page, "pause-away-%d" % width)
    engine = Engine()
    engine.wait(lambda: engine.paused == [LONG_NAME], "the kept pause on a new connection")
    engine.close()
    choose(page, "Start", LONG_NAME)


def check(page, width):
    put("sources", {"sources": []})
    put("sources", {"sources": []}, OTHER)
    floor_link(page, width, "services")
    shot(page, "floor-none-%d" % width)
    page.goto(URL + "/services")
    if not page.get_by_text("No program has reported").is_visible():
        fail("%d px: an empty page does not say so" % width)
    shot(page, "services-empty-%d" % width)

    engine = Engine()
    put("sources", {"sources": MINE})
    put("sources", {"sources": THEIRS}, OTHER)
    link = floor_link(page, width, "services %d need attention" % ATTENTION)
    shot(page, "floor-count-%d" % width)
    link.click()
    page.wait_for_url(URL + "/services")

    got = cards(page, width)
    want = ([("Needs you", "barred-service"), ("Needs you", "locked-service"),
             ("Not reachable", LONG_NAME), ("Not reachable", "local-box"),
             ("Allowance used up", "spent-service"), ("Closed", "shut-service"),
             ("Working", "fine-service"), ("Working", "reset-service")]
            + [("Working", "zz-service-%02d" % n) for n in range(1, 15)]
            + [("Last read", "fine-service"), ("On standby", "spare-service"),
               ("Not checked yet", "unread-service")])
    painted = [("Last read" if c["health"].startswith("Last read ") else c["health"], c["name"]) for c in got]
    if painted != want:
        fail("%d px: the cards paint as %r, want %r" % (width, painted, want))
    if len(card(page, width, "barred-service")["reason"]) != len(LONG):
        fail("%d px: the long reason is not all painted" % width)
    reset = card(page, width, "reset-service")
    if reset["bars"] or "already reset" not in reset["windows"][0]:
        fail("%d px: a window already reset paints %r" % (width, reset))
    theirs = card(page, width, "fine-service", "other")
    if "other is not connected: this is its reading from" not in theirs["read"]:
        fail("%d px: the other program's card says %r" % (width, theirs["read"]))
    for c in got:
        if c["health"] == "Needs you":
            b = c["button"]
            if not b or b["h"] < 44 or b["w"] < 60 or c["gap"] is not None and c["gap"] < 6:
                fail("%d px: %s has no button to press: %r" % (width, c["name"], b))
        elif c["button"]:
            fail("%d px: %s offers a button" % (width, c["name"]))
    no_sideways_scroll(page, "%d px: the services" % width)
    shot(page, "services-%d" % width)

    press(page, "locked-service")
    locked = card(page, width, "locked-service")
    if locked["button"] or locked["asked"] != "Asked the engine to try again.":
        fail("%d px: after a press the card paints %r" % (width, locked))
    engine.wait(lambda: [a["source"] for a in engine.asked] == ["locked-service"], "the request")
    no_sideways_scroll(page, "%d px: after a press" % width)
    shot(page, "services-asked-%d" % width)

    put("sources", {"sources": [dict(s, tried=engine.asked[0]["id"], reason="Still not signed in.")
                                if s["name"] == "locked-service" else s for s in MINE]})
    page.goto(URL + "/services")
    locked = card(page, width, "locked-service")
    if not locked["button"] or locked["asked"] or locked["reason"] != "Still not signed in.":
        fail("%d px: after the answer the card paints %r" % (width, locked))
    shot(page, "services-again-%d" % width)

    check_pause(page, width, engine)

    engine.close()
    for _ in range(50):
        page.goto(URL + "/services")
        got = cards(page, width)
        if not any(c["health"] == "Working" for c in got):
            break
        time.sleep(0.1)
    for c in got:
        if c["health"] == "Working" or " is not connected: this is its reading from " not in c["read"]:
            fail("%d px: with no program, %s paints %r, %r" % (width, c["name"], c["health"], c["read"]))
    press(page, "locked-service")
    if card(page, width, "locked-service")["asked"] != "Asked the engine to try again: it will when it connects.":
        fail("%d px: a press with no engine paints %r" % (width, card(page, width, "locked-service")))
    no_sideways_scroll(page, "%d px: the services with no program" % width)
    shot(page, "services-away-%d" % width)
    check_pause_away(page, width)

    # The page is out of date: the service reopens before the press.
    put("sources", {"sources": MINE})
    page.goto(URL + "/services")
    put("sources", {"sources": [source("locked-service") if s["name"] == "locked-service" else s for s in MINE]})
    press(page, "barred-service")
    put("sources", {"sources": MINE})
    page.goto(URL + "/services")
    put("sources", {"sources": [source("locked-service") if s["name"] == "locked-service" else s for s in MINE]})
    press(page, "locked-service")
    if not page.get_by_text("locked-service is not refused for painter: there is nothing to try").is_visible():
        fail("%d px: a press on an old page says nothing" % width)
    no_sideways_scroll(page, "%d px: after a press too late" % width)
    shot(page, "services-late-%d" % width)

    page.goto(URL + "/payroll")
    if page.url != URL + "/services" or page.locator("h1").inner_text() != "Services":
        fail("%d px: the old address leads to %s" % (width, page.url))


def main():
    if not TOKEN or not OTHER:
        fail("set BACKPACK_TOKEN and BACKPACK_TOKEN_OTHER to tokens of this run's own")
    make_workspace()
    with sync_playwright() as p:
        browser = p.chromium.launch()
        for width, height in ((1280, 900), (390, 844)):
            page = browser.new_page(viewport={"width": width, "height": height})
            page.goto(URL + "/sign-in")
            page.fill("input[name=token]", TOKEN)
            page.click("button[type=submit]")
            page.wait_for_load_state("load")
            check(page, width)
            print("ok at %d px" % width)
            page.close()
        browser.close()
    print("PASS")


if __name__ == "__main__":
    main()
