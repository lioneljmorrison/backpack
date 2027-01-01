#!/usr/bin/env python3
"""The Services page, painted at desktop and phone width (S-206 to S-208, S-232, S-241).

Run against a throwaway stack with three tokens of its own, one a program: the
run replaces each program's whole list of sources and the first two's
scorecards, and expects no program to have sent anything yet. The third is of
an actor with a long name. Every name in the
fixture is invented.

    BACKPACK_URL=http://127.0.0.1:<port> BACKPACK_TOKEN=<token> \
        BACKPACK_TOKEN_OTHER=<a second actor's token> \
        BACKPACK_TOKEN_LONG=<a long-named actor's token> \
        SHOTS=<folder> python3 deploy/playwright_services.py

The pages show one runner, as they call a program (S-246). First the picker
at their top is checked: one runner alone only named; two, one connected, and
the other picked, the pick kept by a press and carried to the Models page and
back; both connected; one not picked that needs a person, which the floor's
link opens; none connected; and, last of all, a long name. The checks below are
then of the first program's page.

The page is a list of the services with the chosen one beside it (S-248), and
on a phone the list first. At the end, eight services with one of nine models
chosen fit one screen of 1280 by 900; nothing chosen, one that needs a person,
the phone's list, a service opened from it and the way back are painted.

It checks what a browser paints: the floor's services link with no count and
with one; a row for every source with each health mark in words and colour,
those that need the person first, and its card; long reasons wrapping inside
their cards; many services; bars with their reset times, and none for a window already
reset; two programs' services of one name apart; and no sideways scrolling.
The first program holds a job stream open, as the engine does (in a workspace
the run makes, "painted"), while the other never connects. Try again is really
pressed: the card says the engine was asked, the run reads the request off the
stream and answers it, and the button is back. Then the stream is closed, and
no card of either program says Working. SHOTS, when set, gets the screenshots.

Pause and Start are really pressed too: the card says the engine was asked, the
run reads paused_sources off the stream and confirms, the card and the Models
page say Paused, a paused service is not counted on the floor, and the warning
for the last service of a job or agent paints under the Pause button. A press with
no program connected says it will be sent when it connects. The run starts
everything it paused before it ends.

A service's stop limits are really saved: the run, playing the engine, reads
source_limits off the stream and answers in the list's limits. It checks the
legend's samples against the lines' colours, that no box or Save covers a bar,
that the red line stays put while asked and moves once confirmed, a refusal's
reason, a service not read, one that sends no limits, a value the browser
refuses, and a save with no program connected.

A limit's handle (S-249) is read from the painted pixels: its centre against
the percentage at 1, 50, 90 and 100, also on the white line, over the used
part and on an empty bar. It is really dragged with the mouse, with a finger at
the phone's width (the page must not scroll) and moved by keys; a drag sends
nothing until Save. With no script there is no handle.

Remove is really pressed: the service leaves those in use for a folded list
under theirs, which the run opens; the list says the engine was asked until it confirms; a service
removed while paused is added back and started; a removed service is not
counted on the floor; and the last service of a job warns before either press.
The run adds back everything it removed.

A card ends with its service's models and their switches; the switches
themselves are pressed in deploy/playwright_models.py.

A service is really asked for, from a button above the list: the form is not
there until the program says it can add services, then it is filled in and
sent, and the run reads add_sources off the stream and answers it, refused and
then added with the new card. It checks that a refused form keeps what was
typed and says why where it can be seen, that "Only in an emergency" follows paid and free until it is touched
(and stays ticked without scripts), Cancel and Dismiss, two programs each
adding to its own page, and long text wrapping inside its box. The run
leaves no request waiting or refused.
"""
import base64
import http.client
import json
import math
import os
import re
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
LONG_TOKEN = os.environ.get("BACKPACK_TOKEN_LONG", "")  # of an actor with a long name
# The pages show one runner at a time: these checks are of the first program's.
SERVICES = URL + "/services?runner=painter"
THEIR_SERVICES = URL + "/services?runner=other"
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
    """A program's job stream, the first one's unless told, held open as the
    engine holds it."""

    def __init__(self, token=TOKEN):
        self.asked, self.paused, self.limits, self.lists = [], [], None, 0
        self.refresh = None
        self.adds = []
        u = urllib.parse.urlparse(URL)
        self.conn = http.client.HTTPConnection(u.hostname, u.port)
        self.conn.request("GET", "/v1/workspaces/painted/jobs",
                          headers={"Authorization": "Bearer " + token})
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
                    self.limits = got.get("source_limits")
                    self.adds = got.get("add_sources")
                    self.refresh = got.get("refresh_models")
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


def at(name, program="painter"):
    """The address of a runner's page with a service chosen."""
    return URL + "/services?" + urllib.parse.urlencode([("runner", program), ("service", name)])


def names_listed(page):
    return page.locator(".sv-row strong").all_text_contents()


def open_service(page, name):
    """Opens the service from its row, where it is not already painted."""
    title = page.locator(".pay-card h2")
    if title.count() == 1 and title.is_visible() and title.text_content() == name:
        return
    row = page.locator(".sv-row").filter(has=page.locator("strong", has_text=re.compile("^%s$" % re.escape(name))))
    page.goto(URL + row.get_attribute("href"))


# The chosen service's card as painted.
CARD_JS = """c => {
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
        name: text('.pay-head h2'),
        reason: text('.service-reason'), read: text('.service-read'), asked: text('.refused-asked'),
        card: box(c), button: box(button), pause: box(pause), start: box(start),
        state: text('.pause-state'), warning: text('.pause-warning'),
        warningColor: warning && getComputedStyle(warning).color,
        warningGap: warning && pause ? warning.getBoundingClientRect().top - pause.getBoundingClientRect().bottom : null,
        gap: button && windows ? button.getBoundingClientRect().top - windows.getBoundingClientRect().bottom : null,
        bars: [...c.querySelectorAll('.pay-bar')].map(box),
        resets: [...c.querySelectorAll('.pay-reset')].map(e => e.innerText.trim()),
        windows: [...c.querySelectorAll('.pay-window')].map(e => e.innerText.trim()),
        clipped: [c, ...c.querySelectorAll('*')].some(e => e.clientWidth > 0 && !e.closest('.pay-bar')
            && e.scrollWidth > e.clientWidth + 1),
        out: [...c.querySelectorAll('*')].some(e => e.checkVisibility() && !e.closest('.pay-bar')
            && e.getBoundingClientRect().right > c.getBoundingClientRect().right + 0.5),
    };
}"""


def card(page, width, name, program="painter"):
    """The service's card, opened from the list and checked as painted."""
    open_service(page, name)
    c = page.locator(".pay-card").evaluate(CARD_JS)
    c["program"] = program
    who = "%d px, %s of %s" % (width, c["name"], program)
    if c["name"] != name or c["clipped"] or c["out"] or c["card"]["r"] > width:
        fail("%s: something runs out of the card, or it is another's: %r" % (who, c["name"]))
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
    return c


# The list's rows as painted.
LIST_JS = """() => [...document.querySelectorAll('.sv-row')].map(a => {
    const box = e => { if (!e || !e.checkVisibility()) return null;
        const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    const q = s => a.querySelector(s), health = q('.sv-health'), dot = q('.sv-dot');
    return {name: q('strong').textContent, named: box(q('strong')), box: box(a), dot: box(dot),
        dotColor: getComputedStyle(dot).backgroundColor, back: getComputedStyle(a).backgroundColor,
        edge: getComputedStyle(a).borderLeftColor, current: a.getAttribute('aria-current') === 'true',
        health: health ? health.textContent : '', color: health && getComputedStyle(health).color,
        count: q('.sv-count') ? q('.sv-count').textContent : '', mini: box(q('.sv-mini')),
        fill: box(q('.sv-mini span')),
        clipped: [a, ...a.querySelectorAll('strong, small, .sv-count')].some(
            e => e.clientWidth > 0 && e.scrollWidth > e.clientWidth + 1)};
})"""


def list_rows(page, width):
    """The list, where it is painted: rows under one another, each big enough
    to press, those that need the person marked."""
    rows = page.evaluate(LIST_JS)
    for i, r in enumerate(rows):
        who = "%d px, the row of %s" % (width, r["name"])
        if not r["box"] or r["clipped"] or r["box"]["h"] < 44 or r["box"]["r"] > width:
            fail("%s paints as %r" % (who, r))
        if i and r["box"]["y"] < rows[i - 1]["box"]["b"] - 0.5:
            fail("%s is not under the one before it" % who)
        needs = r["health"] in ("Needs you", "Not reachable")
        if needs != (r["dotColor"] == WARN) or needs != (r["color"] == WARN):
            fail("%s: %r is marked %s, %s" % (who, r["health"], r["dotColor"], r["color"]))
    return rows


def cards(page, width):
    """Every service of the page's runner, its row and then its card, leaving
    the page where it was."""
    start = page.url
    list_url = re.sub(r"[?&]service=[^&#]*", "", start)
    page.goto(list_url)
    runner = urllib.parse.parse_qs(urllib.parse.urlparse(start).query).get("runner", ["painter"])[0]
    names = [r["name"] for r in list_rows(page, width)]
    got = [card(page, width, name, runner) for name in names]
    page.goto(start)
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
    link = page.locator("a.stat[href^='/services']")
    box = link.bounding_box()
    if not link.is_visible() or not box or box["x"] + box["width"] > width or link.inner_text() != want:
        fail("%d px: the floor's link paints %r at %r, want %r" % (width, link.inner_text(), box, want))
    no_sideways_scroll(page, "%d px: the floor" % width)
    return link


def press(page, name):
    open_service(page, name)
    with page.expect_navigation():
        page.get_by_role("button", name="Try %s again" % name).click()
    if page.url != at(name):
        fail("after pressing, the person is at " + page.url)


def choose(page, verb, name, program="painter"):
    one = one_card(page, name)
    with page.expect_navigation():
        one.get_by_role("button", name="%s %s" % (verb, name), exact=True).click()
    if page.url != at(name, program):
        fail("after pressing, the person is at " + page.url)


def paused_as(names):
    return [dict(s, paused=True) if s["name"] in names else s for s in USED]


def check_pause(page, width, engine):
    put("staff", {"staff": STAFF})
    put("sources", {"sources": USED})
    put("scorecard", {"scores": SCORES})
    page.goto(SERVICES)
    check_card_models(page, width, "fine-service")
    fine = card(page, width, "fine-service")
    want = "Pausing this leaves no unpaused service for the Decide job or Ada."
    if fine["warning"] != want or fine["warningColor"] != WARN or not 0 <= fine["warningGap"] <= 56:
        fail("%d px: the warning paints as %r, %r, %r under the button"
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
    page.goto(SERVICES)
    for name in ("fine-service", "locked-service"):
        c = card(page, width, name)
        if c["health"] != "Paused" or not c["state"].startswith("Paused by painter on 2") or not c["start"]:
            fail("%d px: confirmed, %s paints %r" % (width, name, c))
    locked = card(page, width, "locked-service")
    if locked["reason"] != "Not signed in." or not locked["button"]:
        fail("%d px: a paused refused service paints %r" % (width, locked))
    no_sideways_scroll(page, "%d px: paused services" % width)
    open_service(page, "fine-service")
    shot(page, "pause-paused-%d" % width)
    floor_link(page, width, "services %d need attention" % (ATTENTION - 1))
    shot(page, "pause-floor-%d" % width)

    page.goto(URL + "/models")
    tag = page.locator(".mg-away .tag", has_text="Paused")
    box = tag.first.bounding_box() if tag.count() == 1 else None
    if not box or box["height"] < 15 or box["x"] + box["width"] > width:
        fail("%d px: the Models page paints %d Paused marks, %r" % (width, tag.count(), box))
    no_sideways_scroll(page, "%d px: the models" % width)
    shot(page, "pause-models-%d" % width)

    page.goto(SERVICES)
    choose(page, "Start", "fine-service")
    fine = card(page, width, "fine-service")
    if fine["health"] != "Paused" or fine["state"] != "Asked the engine to start this again." or not fine["pause"]:
        fail("%d px: asked to start, the card paints %r" % (width, fine))
    engine.wait(lambda: engine.paused == ["locked-service"], "the start on the stream")
    shot(page, "pause-starting-%d" % width)
    choose(page, "Start", "locked-service")
    engine.wait(lambda: engine.paused == [], "nothing paused")
    put("sources", {"sources": MINE})
    page.goto(SERVICES)
    if any(c["state"] or c["start"] for c in cards(page, width)):
        fail("%d px: something is still said to be paused" % width)


def check_card_models(page, width, name):
    """A card ends with its models, a switch for each, inside it and under
    its bars."""
    one = one_card(page, name)
    box, head = one.bounding_box(), one.locator(".card-models .models-head")
    switch = one.get_by_role("switch", name="Use invented/model from " + name)
    models, bar, sw = one.locator(".card-models").bounding_box(), one.locator(".pay-bar").last, switch.bounding_box()
    if not head.is_visible() or head.inner_text() != "Models: 1 of 1 on" or not sw \
            or sw["x"] < box["x"] or sw["x"] + sw["width"] > box["x"] + box["width"] or sw["height"] < 44 \
            or models["y"] < bar.bounding_box()["y"] + bar.bounding_box()["height"]:
        fail("%d px: the models of %s paint as %r, %r in %r" % (width, name, head.inner_text(), sw, box))
    if SHOTS:
        one.screenshot(path=os.path.join(SHOTS, "card-models-%d.png" % width))


def check_pause_away(page, width):
    page.goto(SERVICES)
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


# One card's limits and lines as painted.
LIMITS_JS = """card => {
    const box = e => { if (!e) return null; const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    return Object.fromEntries([...card.querySelectorAll('.pay-window')].map(row => {
        const q = s => row.querySelector(s), bar = q('.pay-bar'), stop = q('.pay-stop');
        const input = q('.pay-limit input[type=number]'), state = q('.pay-limit-state'), refused = q('.pay-refused');
        const marks = bar ? [...bar.children].filter(e => !e.matches('.pay-fill')) : [];
        return [q('.pay-window-name').innerText.trim(), {
            bar: box(bar), input: box(input), save: box(q('.pay-limit button')), state: box(state),
            marks: marks.map(box), value: input ? input.value : null,
            text: state ? state.innerText.trim() : '',
            line: stop ? (stop.getBoundingClientRect().left - bar.getBoundingClientRect().left) / bar.clientWidth : null,
            stopColor: stop && getComputedStyle(stop).backgroundColor,
            paceColor: q('.pay-bar .pay-pace') && getComputedStyle(q('.pay-bar .pay-pace')).backgroundColor,
            refusedColor: refused && getComputedStyle(refused).color,
        }];
    }));
}"""


def one_card(page, name):
    open_service(page, name)
    return page.locator(".pay-card")


def card_shot(page, name, file):
    if SHOTS:
        one_card(page, name).screenshot(path=os.path.join(SHOTS, file + ".png"))


def overlap(a, b):
    return a["x"] < b["r"] - 0.5 and b["x"] < a["r"] - 0.5 and a["y"] < b["b"] - 0.5 and b["y"] < a["b"] - 0.5


def limit_rows(page, width, name):
    rows = one_card(page, name).evaluate(LIMITS_JS)
    for window_name, r in rows.items():
        who = "%d px, %s %s" % (width, name, window_name)
        if not r["input"]:
            continue
        if r["input"]["h"] < 44 or r["input"]["w"] < 60 or r["save"]["h"] < 44 or r["save"]["w"] < 44:
            fail("%s: the box and Save paint as %r, %r" % (who, r["input"], r["save"]))
        if overlap(r["input"], r["save"]):
            fail("%s: Save covers the box" % who)
        for part in ([r["bar"]] + r["marks"]) if r["bar"] else []:
            if any(overlap(part, r[k]) for k in ("input", "save", "state")):
                fail("%s: something covers the bar" % who)
    no_sideways_scroll(page, "%d px: the limits of %s" % (width, name))
    return rows


def save(page, name, window_name, value):
    one = one_card(page, name)
    one.get_by_label("Stop at, percent: %s %s" % (name, window_name)).fill(str(value))
    with page.expect_navigation():
        one.get_by_role("button", name="Save the %s limit for %s" % (window_name, name), exact=True).click()
    if page.url != at(name):
        fail("after saving, the person is at " + page.url)


HANDLE_KEY = "Red handle: no new work starts past here. Drag it, then Save."
LINE_KEYS = ["White line: how much of the time has passed.", "Red line: no new work starts past here."]


def legend(page, width, colors):
    """The one legend over the limits, its samples in the marks' colours."""
    keys = page.locator(".pay-legend .pay-key:visible")
    # Where every bar has a handle, the handle's key stands for the red mark.
    if page.locator(".pay-legend").count() != 1 or keys.all_inner_texts() != [LINE_KEYS[0], HANDLE_KEY]:
        fail("%d px: the legend paints %r" % (width, keys.all_inner_texts()))
    for i, want in enumerate(colors):
        got = keys.nth(i).locator("span").evaluate(
            "e => [getComputedStyle(e).backgroundColor, e.getBoundingClientRect().width, e.getBoundingClientRect().height]")
        if got[0] != want or got[1] < 2 or got[2] < 10:
            fail("%d px: the legend's sample %d paints %r, the line is %s" % (width, i, got, want))
    box = page.locator(".pay-legend").bounding_box()
    if box["x"] + box["width"] > width or box["y"] + box["height"] > page.locator(".pay-windows").bounding_box()["y"]:
        fail("%d px: the legend is not over the limits: %r" % (width, box))


def check_limits(page, width, engine):
    # A limit can't be cleared, so each width has services of its own.
    name, unread, old = "limited-%d" % width, "unread-limits-%d" % width, "old-engine-%d" % width

    def fixture(week, used=40, **refusal):
        return [
            source(name, windows=[dict(window("weekly", used, 40), stop=week, length="168h"),
                                  window("5-hour", 20, 2)],
                   limits=[dict({"window": "weekly", "stop": week}, **refusal), {"window": "5-hour", "stop": 80}]),
            source(unread, "standby", "no reading yet", limits=[{"window": "weekly", "stop": 85}]),
            source(old, windows=[window("weekly", 30, 2)]),
        ]

    def mine(source_name):
        return [(l["window"], l["stop"]) for l in engine.limits or [] if l["source"] == source_name]

    def reload():
        page.goto(SERVICES)
        cards(page, width)
        return limit_rows(page, width, name)

    put("sources", {"sources": [source(unread, "standby", "no reading yet",
                                       limits=[{"window": "weekly", "stop": 85}])]})
    put("sources", {"sources": []}, OTHER)
    page.goto(at(unread))
    # With no usage to draw, the legend explains the handle alone.
    if page.locator(".pay-key:visible").all_inner_texts() != [HANDLE_KEY]:
        fail("%d px: a page with no bar paints the legend %r" % (width, page.locator(".pay-key").all_inner_texts()))
    put("sources", {"sources": fixture(90)})
    engine.wait(lambda: isinstance(engine.limits, list), "source_limits on the stream")
    rows = reload()
    week = rows["weekly"]
    legend(page, width, [week["paceColor"], week["stopColor"]])
    if abs(week["line"] - 0.9) > 0.01 or week["value"] != "90" or week["text"] != "In use: stop at 90%.":
        fail("%d px: before a save the week paints %r" % (width, week))
    if limit_rows(page, width, old)["weekly"]["input"]:
        fail("%d px: an engine that sends no limits has a box" % width)
    alone = limit_rows(page, width, unread)["weekly"]
    if alone["bar"] or not alone["input"] or alone["value"] != "85" or alone["text"] != "In use: stop at 85%.":
        fail("%d px: a service not read paints %r" % (width, alone))
    shot(page, "limits-page-%d" % width)
    if SHOTS:
        page.screenshot(path=os.path.join(SHOTS, "limits-top-%d.png" % width))
    card_shot(page, name, "limits-before-%d" % width)
    card_shot(page, old, "limits-old-engine-%d" % width)

    # A value the browser itself refuses is not sent.
    box = one_card(page, name).get_by_label("Stop at, percent: %s weekly" % name)
    for bad in ("150", "0", ""):
        box.fill(bad)
        one_card(page, name).get_by_role("button", name="Save the weekly limit for %s" % name).click()
        if box.evaluate("e => e.validity.valid || !e.matches(':user-invalid')"):
            fail("%d px: %r is not shown as refused" % (width, bad))
    box.fill("150")
    box.blur()
    bad_border = box.evaluate("e => getComputedStyle(e).borderTopColor")
    good = one_card(page, name).get_by_label("Stop at, percent: %s 5-hour" % name)
    if bad_border == good.evaluate("e => getComputedStyle(e).borderTopColor"):
        fail("%d px: a refused value's box paints like any other: %s" % (width, bad_border))
    card_shot(page, name, "limits-invalid-%d" % width)

    page.goto(SERVICES)
    save(page, name, "weekly", 70)
    week = reload()["weekly"]
    if (abs(week["line"] - 0.9) > 0.01 or week["value"] != "70" or "In use: stop at 90%." not in week["text"]
            or "Asked the engine to stop at 70% (by painter, " not in week["text"] or "connects" in week["text"]
            or "Set by" in week["text"]):
        fail("%d px: asked, the week paints %r" % (width, week))
    engine.wait(lambda: mine(name) == [("weekly", 70)], "the limit on the stream")
    card_shot(page, name, "limits-asked-%d" % width)

    put("sources", {"sources": fixture(90, refused_stop=70, refused_reason="This plan allows no less than 75.")})
    week = reload()["weekly"]
    if (abs(week["line"] - 0.9) > 0.01 or week["refusedColor"] != WARN or "Asked" in week["text"]
            or week["value"] != "90"
            or "The engine refused 70%: This plan allows no less than 75." not in week["text"]
            or "In use: stop at 90%." not in week["text"]):
        fail("%d px: refused, the week paints %r" % (width, week))
    card_shot(page, name, "limits-refused-%d" % width)

    save(page, name, "weekly", 75)
    week = reload()["weekly"]
    if "Asked the engine to stop at 75%" not in week["text"] or "refused" in week["text"]:
        fail("%d px: an old refusal shows against a new choice: %r" % (width, week))
    put("sources", {"sources": fixture(75)})
    week = reload()["weekly"]
    if abs(week["line"] - 0.75) > 0.01 or "Set by painter on 2" not in week["text"] or "Asked" in week["text"]:
        fail("%d px: confirmed, the week paints %r" % (width, week))
    card_shot(page, name, "limits-confirmed-%d" % width)

    save(page, name, "weekly", 30)
    if card(page, width, name)["health"] != "Working":
        fail("%d px: an unconfirmed limit changed the mark" % width)
    put("sources", {"sources": fixture(30)})
    week = reload()["weekly"]
    if abs(week["line"] - 0.3) > 0.01 or card(page, width, name)["health"] != "Allowance used up":
        fail("%d px: a limit below what is used paints %r, %r" % (width, week, card(page, width, name)["health"]))
    card_shot(page, name, "limits-used-up-%d" % width)

    save(page, unread, "weekly", 60)
    alone = limit_rows(page, width, unread)["weekly"]
    if alone["bar"] or "Asked the engine to stop at 60%" not in alone["text"]:
        fail("%d px: asked, a service not read paints %r" % (width, alone))
    card_shot(page, unread, "limits-unread-%d" % width)
    put("sources", {"sources": MINE})
    put("sources", {"sources": THEIRS}, OTHER)


def check_limits_away(page, width):
    """A save with no program connected is kept and sent when it connects."""
    name = "away-limits-%d" % width
    put("sources", {"sources": [source(name, windows=[window("weekly", 30, 2)],
                                       limits=[{"window": "weekly", "stop": 80}])]})
    page.goto(SERVICES)
    save(page, name, "weekly", 55)
    week = limit_rows(page, width, name)["weekly"]
    if not week["text"].endswith("). It will be sent when it connects.") or abs(week["line"] - 0.8) > 0.01:
        fail("%d px: a save with no engine paints %r" % (width, week))
    card_shot(page, name, "limits-away-%d" % width)
    engine = Engine()
    engine.wait(lambda: {"source": name, "window": "weekly", "stop": 55} in (engine.limits or []),
                "the kept limit on a new connection")
    engine.close()
    put("sources", {"sources": MINE})


# A limit's row as painted: its track, bar, handle, number, box and words.
ROW_JS = """(card, name) => {
    const row = [...card.querySelectorAll('.pay-window')]
        .find(r => r.querySelector('.pay-window-name').innerText.trim() === name);
    const q = s => row.querySelector(s);
    const box = s => { const e = q(s); if (!e || !e.checkVisibility()) return null;
        const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    return {track: box('.pay-track'), bar: box('.pay-bar'), groove: box('.pay-groove'), fill: box('.pay-fill'),
        slide: box('.pay-slide'), at: box('.pay-at'), stop: box('.pay-stop'), pace: box('.pay-pace'),
        input: box('input[type=number]'), row: {x: row.getBoundingClientRect().left, r: row.getBoundingClientRect().right},
        number: q('.pay-at') ? q('.pay-at').innerText.trim() : '',
        value: q('input[type=number]') && q('input[type=number]').value,
        handle: q('.pay-slide') && q('.pay-slide').value,
        said: q('.pay-slide') && q('.pay-slide').getAttribute('aria-valuetext'),
        words: q('.pay-limit-state') ? q('.pay-limit-state').innerText.trim() : ''};
}"""


def rgb(css):
    return [int(n) for n in re.findall(r"\d+", css)[:3]]


def close_to(a, b, by=45):
    return sum(abs(x - y) for x, y in zip(a, b)) <= by


class Painted:
    """Reads the colours the browser painted, by decoding its own screenshot."""

    def __init__(self, page):
        self.page, self.reader = page, page.context.browser.new_page()

    def line(self, x, y, w):
        """The colours of one painted row of pixels."""
        png = self.page.screenshot(clip={"x": x, "y": y, "width": w, "height": 1})
        return self.reader.evaluate("""async (data) => {
            const img = new Image(); img.src = 'data:image/png;base64,' + data; await img.decode();
            const c = document.createElement('canvas'); c.width = img.width; c.height = 1;
            const g = c.getContext('2d'); g.drawImage(img, 0, 0);
            const d = g.getImageData(0, 0, img.width, 1).data;
            return [...Array(img.width).keys()].map(i => [d[4 * i], d[4 * i + 1], d[4 * i + 2]]);
        }""", base64.b64encode(png).decode())

    def at(self, x, y):
        return self.line(math.floor(x), math.floor(y), 1)[0]

    def handle(self, r, red):
        """The painted handle's centre across the page: the widest red on its row."""
        left = math.floor(r["track"]["x"])
        groups = []
        for i, colour in enumerate(self.line(left, math.floor(r["track"]["y"] + 26), math.ceil(r["track"]["w"]))):
            if close_to(colour, red):
                if groups and i - groups[-1][-1] <= 7:
                    groups[-1].append(i)
                else:
                    groups.append([i])
        widest = max(groups, key=len, default=[])
        if len(widest) < 8:
            fail("no handle is painted: %r" % groups)
        return left + (widest[0] + widest[-1] + 1) / 2

    def close(self):
        self.reader.close()


def slide_row(page, name, window_name="weekly", scroll=True):
    one = one_card(page, name)
    if scroll:
        one.locator(".pay-windows").scroll_into_view_if_needed()
    return one.evaluate(ROW_JS, window_name)


def colours(page):
    knob = page.locator(".pay-knob")
    return (rgb(knob.evaluate("e => getComputedStyle(e).backgroundColor")),
            rgb(page.evaluate("() => getComputedStyle(document.body).color")))


def bar_of(r):
    return r["bar"] or r["groove"]


def over(r, percent):
    """Where a percentage is along a row's bar."""
    b = bar_of(r)
    return b["x"] + b["w"] * percent / 100


def stands_at(page, painted, width, name, percent, what, window_name="weekly"):
    """The handle, its number and the box all say percent, and the handle is painted there."""
    r = slide_row(page, name, window_name)
    red, _ = colours(page)
    who = "%d px, %s" % (width, what)
    got = painted.handle(r, red)
    if abs(got - over(r, percent)) > 1.5:
        fail("%s: the handle is painted at %.1f, %s%% of the bar is %.1f" % (who, got, percent, over(r, percent)))
    at, track = r["at"], r["track"]
    if (r["number"] != "%s%%" % percent or r["said"] != r["number"] or not at
            or at["x"] < track["x"] - 0.5 or at["r"] > track["r"] + 0.5 or at["y"] < track["y"] - 0.5
            or at["b"] > bar_of(r)["y"] or abs((at["x"] + at["r"]) / 2 - over(r, percent)) > 2):
        fail("%s: the number paints %r over %r, %r" % (who, r["number"], track, at))
    if r["slide"]["h"] < 44 or r["track"]["h"] < 44:
        fail("%s: the handle is %r high" % (who, r["slide"]))
    return r


def drag(page, name, percent, window_name="weekly"):
    """Drags the handle with the mouse to a percentage of the bar."""
    r = slide_row(page, name, window_name)
    y = r["track"]["y"] + 26
    page.mouse.move(over(r, int(r["handle"])), y)
    page.mouse.down()
    page.mouse.move(over(r, percent), y, steps=8)
    page.mouse.up()
    return slide_row(page, name, window_name)


def view(page, file):
    if SHOTS:
        page.screenshot(path=os.path.join(SHOTS, file + ".png"))


def check_slider(page, width, engine):
    name, unread, old, reset = ("%s-%d" % (n, width) for n in ("slide", "slide-unread", "slide-plain", "slide-reset"))

    def fixture(stop, **refusal):
        stale = dict(window("weekly", 55, 40), stop=80, reset_at="2020-01-01T00:00:00Z", length="168h")
        return [
            source(name, windows=[dict(window("weekly", 40, 40), stop=stop, length="168h")],
                   limits=[dict({"window": "weekly", "stop": stop}, **refusal)]),
            source(unread, "standby", "no reading yet", limits=[{"window": "weekly", "stop": 90}]),
            source(old, windows=[window("weekly", 30, 2)]),
            source(reset, windows=[stale], limits=[{"window": "weekly", "stop": 80}]),
        ]

    def sent(source_name):
        return [l["stop"] for l in engine.limits or [] if l["source"] == source_name]

    put("sources", {"sources": fixture(90)})
    page.goto(at(name))
    painted = Painted(page)
    red, ink = colours(page)
    r = stands_at(page, painted, width, name, 90, "at rest")
    if r["words"] != "In use: stop at 90%.":
        fail("%d px: at rest the words are %r" % (width, r["words"]))
    card_shot(page, name, "at-rest-%d" % width)
    view(page, "page-at-rest-%d" % width)

    # Typing moves the handle, also at both ends.
    box = page.get_by_label("Stop at, percent: %s weekly" % name)
    for percent in (1, 50, 100):
        box.fill(str(percent))
        stands_at(page, painted, width, name, percent, "typed %d" % percent)
        if percent != 50:
            card_shot(page, name, "at-%d-%d" % (percent, width))
    # What the box refuses leaves the handle where it was, and is not sent.
    box.fill("45")
    for bad in ("150", "0", ""):
        box.fill(bad)
        r = stands_at_number(page, painted, width, name, 45, bad)
        page.get_by_role("button", name="Save the weekly limit for %s" % name).click()
        if page.url != at(name) or box.evaluate("e => e.validity.valid"):
            fail("%d px: %r was sent" % (width, bad))

    # A drag fills the box, says it is not saved, and sends nothing.
    page.goto(at(name))
    r = drag(page, name, 60)
    if r["value"] != "60" or r["words"] != "Not saved. In use: stop at 90%." or abs(
            (r["stop"]["x"] - r["bar"]["x"] - 1) / (r["bar"]["w"] - 2) - 0.9) > 0.01:
        fail("%d px: dragged, the row paints %r" % (width, r))
    stands_at(page, painted, width, name, 60, "dragged")
    time.sleep(0.3)
    if sent(name):
        fail("%d px: a drag was sent: %r" % (width, sent(name)))
    card_shot(page, name, "dragged-unsaved-%d" % width)
    r = drag(page, name, 90)
    if r["value"] != "90" or r["words"] != "In use: stop at 90%.":
        fail("%d px: dragged back, the row paints %r" % (width, r))
    # Past the ends it stops at them.
    if drag(page, name, 130)["value"] != "100" or drag(page, name, -30)["value"] != "1":
        fail("%d px: a drag past an end paints %r" % (width, slide_row(page, name)))

    # Saved, the handle stays at what was asked.
    drag(page, name, 70)
    with page.expect_navigation():
        page.get_by_role("button", name="Save the weekly limit for %s" % name).click()
    engine.wait(lambda: sent(name) == [70], "the dragged limit on the stream")
    r = stands_at(page, painted, width, name, 70, "saved and asked")
    if "Asked the engine to stop at 70%" not in r["words"] or "In use: stop at 90%." not in r["words"] or "Not saved" in r["words"]:
        fail("%d px: asked, the words are %r" % (width, r["words"]))
    # The red line stays on the bar at what is in use.
    if not close_to(painted.at(over(r, 90), r["track"]["y"] + 26), red):
        fail("%d px: asked, no red line is painted at 90%%" % width)
    card_shot(page, name, "saved-asked-%d" % width)

    put("sources", {"sources": fixture(90, refused_stop=70, refused_reason="This plan allows no less than 75.")})
    page.goto(at(name))
    r = stands_at(page, painted, width, name, 90, "refused")
    if r["value"] != "90" or "The engine refused 70%: This plan allows no less than 75." not in r["words"]:
        fail("%d px: refused, the row paints %r" % (width, r))
    card_shot(page, name, "refused-%d" % width)

    put("sources", {"sources": fixture(70)})
    page.goto(at(name))
    r = stands_at(page, painted, width, name, 70, "confirmed")
    if "Set by painter on 2" not in r["words"]:
        fail("%d px: confirmed, the words are %r" % (width, r["words"]))
    card_shot(page, name, "confirmed-%d" % width)

    # The arrow keys, with a focus ring to see.
    box = page.get_by_label("Stop at, percent: %s weekly" % name)
    box.focus()
    page.keyboard.press("Shift+Tab")
    slide = page.get_by_label("Stop slider, percent: %s weekly" % name)
    if not slide.evaluate("e => e === document.activeElement && e.matches(':focus-visible')"):
        fail("%d px: the handle is not reached by keys" % width)
    for key, percent in (("ArrowRight", 71), ("ArrowUp", 72), ("ArrowLeft", 71), ("ArrowDown", 70), ("ArrowLeft", 69)):
        page.keyboard.press(key)
        r = stands_at(page, painted, width, name, percent, "key " + key)
        if r["value"] != str(percent):
            fail("%d px: after %s the box holds %r" % (width, key, r["value"]))
    x, y = over(r, 69), r["track"]["y"] + 26
    ring = painted.line(math.floor(x + 9), math.floor(y), 5)  # radius 10.5 to 12.5
    if not any(close_to(c, ink) for c in ring):
        fail("%d px: no focus ring is painted: %r" % (width, ring))
    card_shot(page, name, "focus-%d" % width)
    page.keyboard.press("End")
    stands_at(page, painted, width, name, 100, "key End")
    page.keyboard.press("Home")
    stands_at(page, painted, width, name, 1, "key Home")

    # On the white line, and over the used part, all three are told apart.
    page.goto(at(name))
    r = slide_row(page, name)
    pace = round((r["pace"]["x"] + 1 - r["bar"]["x"]) / r["bar"]["w"] * 100)
    page.get_by_label("Stop at, percent: %s weekly" % name).fill(str(pace))
    r = slide_row(page, name)
    line, y = r["pace"]["x"] + r["pace"]["w"] / 2, r["track"]["y"] + 26
    # White through the handle and out above it, red on both sides of it.
    # Sampled 10 up: clear of the handle, and below the line's rounded tip.
    got = [painted.at(line, y), painted.at(line, y - 10), painted.at(line - 5, y), painted.at(line + 5, y)]
    if not (close_to(got[0], ink) and close_to(got[1], ink) and close_to(got[2], red) and close_to(got[3], red)):
        fail("%d px: on the white line the handle paints %r (white %r, red %r)" % (width, got, ink, red))
    card_shot(page, name, "on-white-line-%d" % width)
    page.get_by_label("Stop at, percent: %s weekly" % name).fill("40")
    r = slide_row(page, name)
    x, y = over(r, 40), r["track"]["y"] + 26
    used, empty, knob = painted.at(x - 14, y), painted.at(x + 14, y), painted.at(x, y)
    if not close_to(knob, red) or close_to(used, red, 100) or close_to(used, empty, 30):
        fail("%d px: over the used part it paints used %r, handle %r, unused %r" % (width, used, knob, empty))
    card_shot(page, name, "on-used-part-%d" % width)

    # With no reading, and after a reset: an empty bar with a working handle.
    for service, stop, what in ((unread, 90, "unread"), (reset, 80, "reset")):
        page.goto(at(service))
        r = stands_at(page, painted, width, service, stop, what)
        if r["bar"] or r["fill"] or not r["groove"] or page.locator(".pay-key:visible").all_inner_texts() != [HANDLE_KEY]:
            fail("%d px: %s paints %r" % (width, what, r))
        card_shot(page, service, "%s-%d" % (what, width))
        view(page, "page-%s-%d" % (what, width))
        r = drag(page, service, 55)
        if r["value"] != "55" or not r["words"].startswith("Not saved. In use: stop at %d%%." % stop):
            fail("%d px: dragged, %s paints %r" % (width, what, r))

    # A runner that takes no limits keeps its plain red mark.
    page.goto(at(old))
    if page.locator(".pay-slide").count() or page.locator(".pay-knob").count() or not page.locator(".pay-stop").first.is_visible():
        fail("%d px: a service with no limits has a handle, or no red mark" % width)
    if page.locator(".pay-key:visible").all_inner_texts() != LINE_KEYS:
        fail("%d px: with no limits the legend paints %r" % (width, page.locator(".pay-key:visible").all_inner_texts()))
    card_shot(page, old, "no-limits-%d" % width)

    # With no scripts: the plain mark, the box and Save, and no dead slider.
    bare = page.context.browser.new_context(java_script_enabled=False, viewport=page.viewport_size,
                                            storage_state=page.context.storage_state())
    plain = bare.new_page()
    for service, what in ((name, "no-scripts"), (unread, "no-scripts-unread")):
        plain.goto(at(service))
        for part in (".pay-slide", ".pay-at", ".pay-groove", ".pay-knob", ".pay-key-handle"):
            if plain.locator(part + ":visible").count():
                fail("%d px: with no script %s is painted" % (width, part))
        marks = plain.locator(".pay-stop:visible").count()
        if not plain.locator(".pay-limit input[type=number]").is_visible() or (service == name) != bool(marks):
            fail("%d px: with no script, %s paints %d marks" % (width, service, marks))
        if (plain.locator(".pay-legend:visible").count() != (service == name)
                or plain.locator(".pay-key:visible").all_inner_texts() != (LINE_KEYS if service == name else [])):
            fail("%d px: with no script, the legend of %s is wrong" % (width, service))
        if SHOTS:
            plain.locator(".pay-card").screenshot(path=os.path.join(SHOTS, "%s-%d.png" % (what, width)))
    plain.get_by_label("Stop at, percent: %s weekly" % unread).fill("65")
    with plain.expect_navigation():
        plain.get_by_role("button", name="Save the weekly limit for %s" % unread).click()
    engine.wait(lambda: sent(unread) == [65], "a limit saved with no script")
    bare.close()

    if width < 760:
        check_touch(page, width, name)
    painted.close()
    put("sources", {"sources": MINE})


def stands_at_number(page, painted, width, name, percent, bad):
    """A refused value: the handle and its number stay, and it is not saved."""
    r = slide_row(page, name)
    red, _ = colours(page)
    if (r["value"] != bad or r["number"] != "%d%%" % percent or r["handle"] != str(percent)
            or abs(painted.handle(r, red) - over(r, percent)) > 1.5 or not r["words"].startswith("Not saved. ")):
        fail("%d px: with %r in the box, the row paints %r" % (width, bad, r))
    return r


def check_touch(page, width, name):
    """A finger drags the handle and the page stays where it is."""
    phone = page.context.browser.new_context(viewport=page.viewport_size, has_touch=True, is_mobile=True,
                                             storage_state=page.context.storage_state())
    one = phone.new_page()
    one.goto(at(name))
    cdp = phone.new_cdp_session(one)

    def swipe(x0, y0, x1, y1):
        point = lambda i: [{"x": x0 + (x1 - x0) * i / 10, "y": y0 + (y1 - y0) * i / 10}]
        cdp.send("Input.dispatchTouchEvent", {"type": "touchStart", "touchPoints": point(0)})
        for i in range(1, 11):
            cdp.send("Input.dispatchTouchEvent", {"type": "touchMove", "touchPoints": point(i)})
            time.sleep(0.02)
        cdp.send("Input.dispatchTouchEvent", {"type": "touchEnd", "touchPoints": []})
        time.sleep(0.5)

    # Room to scroll whatever the card's height, and a swipe that shows it can.
    one.set_viewport_size({"width": width, "height": 420})
    one.locator(".pay-windows").evaluate("e => window.scrollTo(0, e.getBoundingClientRect().top - 150)")
    r = slide_row(one, name, scroll=False)
    start = one.evaluate("() => scrollY")
    y = r["track"]["y"] + 26
    if start < 50:
        fail("%d px: the page is not scrolled before the drag: %r" % (width, start))
    # Across, drifting down a little, as a thumb does.
    swipe(over(r, int(r["handle"])), y, over(r, 40), y + 14)
    after = slide_row(one, name, scroll=False)
    if abs(int(after["value"]) - 40) > 2 or not after["words"].startswith("Not saved. ") or one.evaluate("() => scrollY") != start:
        fail("%d px: a finger's drag paints %r and scrolls %r to %r" % (width, after, start, one.evaluate("() => scrollY")))
    if SHOTS:
        one.screenshot(path=os.path.join(SHOTS, "touch-dragged-%d.png" % width))
    # Down the page, off the handle: the page is scrolled already, so it can go back.
    swipe(width / 2, 150, width / 2, 350)
    if one.evaluate("() => scrollY") >= start:
        fail("%d px: the page did not scroll to a swipe off the handle, so the drag proved nothing" % width)
    phone.close()


def press_remove(page, name):
    choose(page, "Remove", name)


def add_back(page, name):
    # On a phone the fold is under the list, not beside a service.
    if not page.locator(".removed-services summary").is_visible():
        page.goto(SERVICES)
    if not page.locator(".removed-services li").first.is_visible():
        page.locator(".removed-services summary").click()
    with page.expect_navigation():
        page.get_by_role("button", name="Add back and start " + name, exact=True).click()
    if page.url != at(name):
        fail("after adding back, the person is at " + page.url)


def removed_list(page, width, names, opened):
    """The Removed list as painted: folded, or open with these entries."""
    got = page.evaluate("""() => {
        const d = document.querySelector('.removed-services');
        if (!d) return null;
        const box = e => { const b = e.getBoundingClientRect();
            return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
        const s = d.querySelector('summary');
        return {summary: box(s), height: box(d).h, label: s.innerText.trim(),
            below: [...document.querySelectorAll('.sv-list')].every(l => box(l).b <= box(d).y),
            entries: [...d.querySelectorAll('li')].map(li => ({
                seen: li.checkVisibility(), box: box(li), name: li.querySelector('strong').textContent,
                state: li.querySelector('.removed-state').textContent.replace(/\\s+/g, ' ').trim(),
                button: box(li.querySelector('button')), words: li.querySelector('button').textContent,
                limits: li.querySelectorAll('input[type=number]').length,
                over: li.scrollWidth - li.clientWidth,
            }))};
    }""")
    who = "%d px, the Removed list" % width
    if not got or got["label"] != "Removed (%d)" % len(names) or got["summary"]["h"] < 44 or not got["below"]:
        fail("%s paints as %r" % (who, got))
    if [e["name"] for e in got["entries"]] != names:
        fail("%s holds %r, want %r" % (who, [e["name"] for e in got["entries"]], names))
    for e in got["entries"]:
        if not opened:
            if e["seen"] or got["height"] > got["summary"]["h"] + 1:
                fail("%s is not folded: %r" % (who, got))
            continue
        b = e["button"]
        if (not e["seen"] or e["words"] != "Add back and start" or b["h"] < 44 or b["r"] > width
                or e["box"]["r"] > width or e["over"] > 0 or e["limits"]):
            fail("%s: the entry paints %r" % (who, e))
    no_sideways_scroll(page, who)
    return got["entries"]


def in_use(page):
    return names_listed(page)


def check_remove(page, width, engine):
    # A limit can't be cleared, so each width has a limited service of its own.
    limited = "removable-%d" % width
    # A few services only, so a screenshot shows the cards and the list at once.
    fixture = [s for s in USED if s["name"] in ("fine-service", "shut-service", "locked-service")] + [
        source(limited, windows=[window("weekly", 30, 2)], limits=[{"window": "weekly", "stop": 80}])]
    put("sources", {"sources": []}, OTHER)

    def confirmed():
        return [dict(s, paused=True) if s["name"] in engine.paused else s for s in fixture]

    put("sources", {"sources": fixture})
    floor_link(page, width, "services 1 needs attention")
    shot(page, "remove-floor-before-%d" % width)
    page.goto(SERVICES)
    if page.locator(".removed-services").count():
        fail("%d px: a Removed list with nothing removed" % width)
    open_service(page, "fine-service")
    note = page.locator(".pay-card .remove-note").first
    if not note.is_visible() or note.evaluate("e => getComputedStyle(e).color") != WARN:
        fail("%d px: the warning says nothing of Remove" % width)
    remove_box = one_card(page, "fine-service").get_by_role("button", name="Remove fine-service").bounding_box()
    if remove_box["height"] < 44 or remove_box["x"] + remove_box["width"] > width:
        fail("%d px: Remove paints as %r" % (width, remove_box))
    no_sideways_scroll(page, "%d px: before a removal" % width)
    shot(page, "remove-before-%d" % width)
    card_shot(page, limited, "remove-before-card-%d" % width)
    card_shot(page, "fine-service", "remove-warning-%d" % width)

    # A refused service, removed and not yet confirmed, is not counted.
    press_remove(page, "locked-service")
    press_remove(page, limited)
    if set(in_use(page)) & {"locked-service", limited}:
        fail("%d px: a removed service still has a card" % width)
    engine.wait(lambda: engine.paused == ["locked-service", limited], "the removals on the stream")
    removed_list(page, width, ["locked-service", limited], False)
    shot(page, "remove-asked-folded-%d" % width)
    page.locator(".removed-services summary").click()
    for e in removed_list(page, width, ["locked-service", limited], True):
        if (not e["state"].startswith("Removed by painter on 2")
                or not e["state"].endswith(". Asked the engine to pause it.")):
            fail("%d px: asked, the entry says %r" % (width, e["state"]))
    shot(page, "remove-asked-open-%d" % width)
    floor_link(page, width, "services")
    shot(page, "remove-floor-%d" % width)

    put("sources", {"sources": confirmed()})
    page.goto(SERVICES)
    removed_list(page, width, ["locked-service", limited], False)
    shot(page, "remove-folded-%d" % width)
    page.locator(".removed-services summary").click()
    if any("Asked" in e["state"] for e in removed_list(page, width, ["locked-service", limited], True)):
        fail("%d px: confirmed, something is still asked" % width)
    shot(page, "remove-open-%d" % width)

    # A service already paused, then removed: adding it back starts it.
    page.goto(SERVICES)
    add_back(page, "locked-service")
    add_back(page, limited)
    engine.wait(lambda: engine.paused == [], "both added back")
    put("sources", {"sources": fixture})
    page.goto(SERVICES)
    choose(page, "Pause", limited)
    engine.wait(lambda: engine.paused == [limited], "the pause on the stream")
    put("sources", {"sources": confirmed()})
    page.goto(SERVICES)
    card_shot(page, limited, "remove-paused-card-%d" % width)
    press_remove(page, limited)
    page.locator(".removed-services summary").click()
    removed_list(page, width, [limited], True)
    shot(page, "remove-was-paused-%d" % width)
    add_back(page, limited)
    engine.wait(lambda: engine.paused == [], "the start on the stream")
    put("sources", {"sources": fixture})
    page.goto(SERVICES)
    back = card(page, width, limited)
    if page.locator(".removed-services").count() or back["health"] != "Working" or not back["pause"]:
        fail("%d px: added back, the card paints %r" % (width, back))
    if limit_rows(page, width, limited)["weekly"]["value"] != "80":
        fail("%d px: added back, the limit box is gone" % width)
    shot(page, "remove-added-back-%d" % width)
    card_shot(page, limited, "remove-added-back-card-%d" % width)

    # Every service removed: the page says so, and not that none was reported.
    put("sources", {"sources": [source("only-service")]})
    page.goto(SERVICES)
    press_remove(page, "only-service")
    if (not page.get_by_text("No service is in use.").is_visible() or page.locator(".pay-card").count()
            or page.locator(".pay-legend").count() or page.get_by_text("No program has reported").count()):
        fail("%d px: with every service removed the page is wrong" % width)
    no_sideways_scroll(page, "%d px: nothing in use" % width)
    shot(page, "remove-none-in-use-%d" % width)
    add_back(page, "only-service")
    engine.wait(lambda: engine.paused == [], "added back")
    put("sources", {"sources": MINE})
    put("sources", {"sources": THEIRS}, OTHER)


# The requests' lines and the form, as painted.
ADDS_JS = """() => {
    const box = e => { const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    const seen = e => e.checkVisibility();
    const d = document.querySelector('.add-service');
    return {
        lines: [...document.querySelectorAll('.add-line')].map(l => ({
            text: l.querySelector('p').innerText.trim(), box: box(l),
            button: box(l.querySelector('button')), words: l.querySelector('button').innerText.trim(),
            over: l.scrollWidth - l.clientWidth,
            border: getComputedStyle(l).borderTopStyle})),
        form: d && {open: d.open, summary: box(d.querySelector('summary')),
            label: d.querySelector('summary').innerText.trim(),
            controls: [...d.querySelectorAll('input:not([type=hidden]), select, textarea, button, label.check, .choices label')]
                .filter(seen).filter(e => !e.matches('input[type=radio], input[type=checkbox]'))
                .map(e => ({what: e.name || e.innerText.trim(), box: box(e)})),
            over: d.scrollWidth - d.clientWidth},
    };
}"""


def adds(page, width, what):
    """The lines and the form, inside the page and big enough to press."""
    got = page.evaluate(ADDS_JS)
    who = "%d px, %s" % (width, what)
    for l in got["lines"]:
        if (l["over"] > 0 or l["box"]["r"] > width or l["button"]["r"] > l["box"]["r"]
                or l["button"]["h"] < 44 or l["button"]["w"] < 44 or l["border"] != "solid"):
            fail("%s: a request's line paints as %r" % (who, l))
    form = got["form"]
    if form:
        if form["label"] != "Add a service" or form["summary"]["h"] < 44 or form["over"] > 0:
            fail("%s: the form paints as %r" % (who, form))
        for c in form["controls"]:
            if c["box"]["h"] < 44 or c["box"]["x"] < 0 or c["box"]["r"] > width:
                fail("%s: %r paints as %r" % (who, c["what"], c["box"]))
    no_sideways_scroll(page, who)
    return got


def in_view(page, width, locator, what):
    box = locator.bounding_box()
    height = page.viewport_size["height"]
    if not box or box["y"] < 0 or box["y"] + min(box["height"], 44) > height:
        fail("%d px: %s is not on screen: %r" % (width, what, box))


def view_shot(page, name):
    if SHOTS:
        page.screenshot(path=os.path.join(SHOTS, name + ".png"))


def fill_add(page, name, url="https://api.example.com/v1", models="large-1"):
    page.get_by_label("Name", exact=True).fill(name)
    page.get_by_label("Address (URL)").fill(url)
    page.get_by_role("textbox", name="Models", exact=True).fill(models)


def send_add(page):
    with page.expect_navigation():
        page.get_by_role("button", name="Add service", exact=True).click()


def open_add(page):
    page.goto(SERVICES)
    page.locator(".add-service summary").click()


def press_line(page, verb):
    with page.expect_navigation():
        page.locator(".add-line button", has_text=verb).click()
    if page.url != SERVICES + "#add-service":
        fail("after %s, the person is at %s" % (verb, page.url))


def check_add(page, width, engine):
    name = "acme-%d" % width
    few = [s for s in MINE if s["name"] in ("fine-service", "shut-service")]

    def report(sources, answers=()):
        put("sources", {"sources": sources, "adds": list(answers)})

    put("sources", {"sources": few})
    put("sources", {"sources": []}, OTHER)
    page.goto(SERVICES)
    if adds(page, width, "no program that adds")["form"] or page.get_by_text("Add a service").count():
        fail("%d px: a form with no program that can add services" % width)
    said = page.get_by_text("painter can't take a new service yet.")
    if not said.is_visible() or said.bounding_box()["y"] > page.locator(".sv-grid").bounding_box()["y"]:
        fail("%d px: with no program that can add, the page does not say so above the cards" % width)
    shot(page, "add-none-%d" % width)

    report(few)
    page.goto(SERVICES)
    folded = adds(page, width, "the form folded")["form"]
    if folded["open"] or page.get_by_label("Name", exact=True).is_visible():
        fail("%d px: the form is not folded" % width)
    if folded["summary"]["b"] > page.locator(".sv-grid").bounding_box()["y"]:
        fail("%d px: Add a service is not above the list: %r" % (width, folded["summary"]))
    shot(page, "add-closed-%d" % width)
    page.locator(".add-service summary").click()
    adds(page, width, "the form open")
    if not page.get_by_text("Adds to painter.").is_visible() or page.locator(".add-service select[name=program]").count():
        fail("%d px: one program is not simply named" % width)
    paid, free = page.get_by_role("radio", name="Paid"), page.get_by_role("radio", name="Free")
    emergency = page.get_by_label("Only in an emergency")
    if not paid.is_checked() or not emergency.is_checked():
        fail("%d px: the form does not start paid and for emergencies" % width)
    shot(page, "add-open-%d" % width)
    free.check()
    if emergency.is_checked():
        fail("%d px: the box did not follow free" % width)
    paid.check()
    if not emergency.is_checked():
        fail("%d px: the box did not follow paid" % width)
    emergency.uncheck()
    free.check()
    paid.check()
    if emergency.is_checked():
        fail("%d px: a box a person unticked moved again" % width)

    # An address the board refuses: the message, and nothing typed is lost.
    free.check()
    emergency.check()
    fill_add(page, name, "https://api.example.com/v1?x=1", "large-1\nvendor/small:free")
    send_add(page)
    adds(page, width, "a refused form")
    alert = page.locator(".add-service [role=alert]")
    if (not alert.is_visible() or "url must be" not in alert.inner_text()
            or alert.evaluate("e => getComputedStyle(e).backgroundColor") in ("rgba(0, 0, 0, 0)", "transparent")):
        fail("%d px: a refused form says nothing that shows" % width)
    in_view(page, width, alert, "the refusal")
    kept = [page.get_by_label("Name", exact=True).input_value(), page.get_by_label("Address (URL)").input_value(),
            page.get_by_role("textbox", name="Models", exact=True).input_value(), free.is_checked(), emergency.is_checked()]
    if kept != [name, "https://api.example.com/v1?x=1", "large-1\nvendor/small:free", True, True]:
        fail("%d px: the refused form kept %r" % (width, kept))
    view_shot(page, "add-wrong-%d" % width)
    paid.check()
    free.check()
    if not emergency.is_checked():
        fail("%d px: after a refusal the box a person ticked moved" % width)

    page.get_by_label("Address (URL)").fill("https://api.example.com/v1/")
    send_add(page)
    if page.url != SERVICES + "#add-service":
        fail("after sending, the person is at " + page.url)
    got = adds(page, width, "asked")
    want = "Asked painter to add %s at https://api.example.com/v1 (by painter, " % name
    if len(got["lines"]) != 1 or not got["lines"][0]["text"].startswith(want) or "connects" in got["lines"][0]["text"] \
            or got["lines"][0]["words"] != "Cancel" or got["form"]["open"]:
        fail("%d px: asked, the page paints %r" % (width, got))
    in_view(page, width, page.locator(".add-line"), "what was asked")
    engine.wait(lambda: len(engine.adds) == 1, "the request on the stream")
    sent = dict(engine.adds[0])
    first = sent.pop("id")
    if sent != {"name": name, "url": "https://api.example.com/v1", "type": "openai",
                "models": ["large-1", "vendor/small:free"], "free": True, "emergency": True}:
        fail("%d px: the program was sent %r" % (width, sent))
    view_shot(page, "add-asked-%d" % width)

    report(few, [{"id": first, "state": "refused", "reason": LONG}])
    page.goto(SERVICES)
    line = adds(page, width, "refused")["lines"][0]
    if not line["text"].startswith("painter did not add %s: %s" % (name, LONG)) or line["words"] != "Dismiss":
        fail("%d px: refused, the line paints %r" % (width, line))
    shot(page, "add-refused-%d" % width)
    press_line(page, "Dismiss")
    if adds(page, width, "dismissed")["lines"]:
        fail("%d px: a dismissed refusal stays" % width)

    open_add(page)
    fill_add(page, name)
    page.get_by_label("Type").select_option(label="Anthropic style")
    send_add(page)
    engine.wait(lambda: len(engine.adds) == 1 and engine.adds[0]["type"] == "anthropic", "the second request")
    report(few, [{"id": engine.adds[0]["id"], "state": "refused", "reason": "sk-" + "a" * 40}])
    page.goto(SERVICES)
    line = adds(page, width, "refused without a reason")["lines"][0]
    if not line["text"].startswith("painter did not add %s, and gave no reason to show." % name):
        fail("%d px: a refusal with no reason paints %r" % (width, line))
    view_shot(page, "add-no-reason-%d" % width)

    # Asked again after the refusal, and added: the line goes, the card is there.
    open_add(page)
    fill_add(page, name)
    send_add(page)
    engine.wait(lambda: len(engine.adds) == 1, "the third request")
    how = "No key yet. Save it with: runner key " + name
    new = few + [source(name, "closed", how, free=False, unreachable=True)]
    report(new, [{"id": engine.adds[0]["id"], "state": "added"}])
    engine.wait(lambda: engine.adds == [], "the answered request leaving the list")
    page.goto(SERVICES)
    if adds(page, width, "added")["lines"]:
        fail("%d px: an added service still has a line" % width)
    c = card(page, width, name)
    if c["health"] != "Not reachable" or c["reason"] != how:
        fail("%d px: the new card paints %r" % (width, c))
    shot(page, "add-added-%d" % width)
    card_shot(page, name, "add-card-%d" % width)

    # The longest name and a long address and model wrap; Cancel withdraws.
    longest = "acme-" + "x" * 25
    address = "https://api.example.com/" + "unbroken" * 20
    open_add(page)
    fill_add(page, longest, address, "vendor/" + "unbroken" * 17)
    adds(page, width, "long text in the form")
    view_shot(page, "add-long-form-%d" % width)
    send_add(page)
    line = adds(page, width, "a long request")["lines"][0]
    if longest not in line["text"] or address not in line["text"]:
        fail("%d px: a long request paints %r" % (width, line))
    view_shot(page, "add-long-asked-%d" % width)
    engine.wait(lambda: len(engine.adds) == 1, "the long request")
    press_line(page, "Cancel")
    engine.wait(lambda: engine.adds == [], "the cancel on the stream")
    if adds(page, width, "cancelled")["lines"]:
        fail("%d px: a cancelled request stays" % width)

    # Two programs: the form adds to the runner picked, and asks for none.
    put("sources", {"sources": [], "adds": []}, OTHER)
    open_add(page)
    if page.locator(".add-service select[name=program]").count() or not page.get_by_text("Adds to painter.").is_visible():
        fail("%d px: with two programs the form is not the picked one's" % width)
    with page.expect_navigation():
        page.locator(".runners a", has_text="other").click()
    if page.url != THEIR_SERVICES:
        fail("picking the other runner leads to " + page.url)
    # Away or not, the button is on the title's line where there is room.
    button, bar = page.locator(".add-service summary").bounding_box(), page.locator(".runners").bounding_box()
    away = page.locator(".runner-away").bounding_box()
    if width > 760 and (button["y"] > bar["y"] + bar["height"] or away["y"] < button["y"] + button["height"]):
        fail("%d px: with a runner away the button paints at %r, beside %r over %r" % (width, button, bar, away))
    shot(page, "runner-away-add-%d" % width)
    page.locator(".add-service summary").click()
    if not page.get_by_text("Adds to other.").is_visible():
        fail("%d px: the other runner's form does not say it is its own" % width)
    adds(page, width, "the other runner's form")
    # Refused: the page stays on that runner, with what was typed.
    fill_add(page, name + "-eu", "https://api.example.com/v1?x=1")
    send_add(page)
    alert = page.locator(".add-service [role=alert]")
    picked_link = page.locator(".runners a[aria-current]")
    if (not alert.is_visible() or "other" not in picked_link.inner_text() or not page.get_by_text("Adds to other.").is_visible()
            or page.get_by_label("Name", exact=True).input_value() != name + "-eu"):
        fail("%d px: a refused form left its runner" % width)
    no_sideways_scroll(page, "%d px: a refused form of the other runner" % width)
    shot(page, "runner-refused-add-%d" % width)
    page.get_by_label("Address (URL)").fill("https://api.example.com/v1")
    send_add(page)
    if page.url != THEIR_SERVICES + "#add-service":
        fail("after sending, the person is at " + page.url)
    line = adds(page, width, "asked of a program away")["lines"][0]
    if not line["text"].startswith("Asked other to add %s-eu " % name) \
            or not line["text"].endswith("). It will be sent when it connects."):
        fail("%d px: a request with no program there paints %r" % (width, line))
    view_shot(page, "add-away-%d" % width)
    with page.expect_navigation():
        page.locator(".add-line button", has_text="Cancel").click()
    if page.url != THEIR_SERVICES + "#add-service":
        fail("after Cancel, the person is at " + page.url)

    # With no scripts, choosing free leaves the box ticked, and the hint.
    bare = page.context.browser.new_context(java_script_enabled=False, viewport=page.viewport_size,
                                            storage_state=page.context.storage_state())
    plain = bare.new_page()
    open_add(plain)
    plain.get_by_role("radio", name="Free").check()
    if not plain.get_by_label("Only in an emergency").is_checked() \
            or not plain.get_by_text("Untick it for everyday use.").is_visible():
        fail("%d px: with no scripts the box or its hint is wrong" % width)
    adds(plain, width, "the form with no scripts")
    bare.close()

    put("sources", {"sources": MINE})
    put("sources", {"sources": THEIRS}, OTHER)


# The picker as painted.
PICKER_JS = """() => {
    const box = e => { const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    const bar = document.querySelector('.runners'), only = document.querySelector('.runner-only');
    const away = document.querySelector('.runner-away');
    const one = a => { const dot = a.querySelector('.runner-dot'), s = getComputedStyle(dot);
        const seen = a.querySelector('.runner-seen'), tag = a.querySelector('.tag');
        const name = a.querySelector('.runner-name');
        return {name: name.innerText.trim(), named: box(name), box: box(a), dot: box(dot),
            fill: s.backgroundColor, ring: s.borderTopStyle,
            seen: seen ? seen.innerText.trim() : '', tag: tag ? tag.innerText.trim() : '',
            tagColor: tag && getComputedStyle(tag).color, picked: a.getAttribute('aria-current') === 'page',
            back: getComputedStyle(a).backgroundColor, colour: getComputedStyle(a).color,
            clipped: a.scrollWidth > a.clientWidth + 1}; };
    return {bar: bar && box(bar), links: bar ? [...bar.querySelectorAll('a')].map(one) : [],
        only: only && one(only), away: away && away.checkVisibility() ? away.innerText.trim() : '',
        card: document.querySelector('.sv-grid, table.mg')
            && box(document.querySelector('.sv-grid, table.mg'))};
}"""


def picker(page, width, what):
    """The picker, inside the page, under the title's top and above what it
    chooses, each runner's link big enough to press."""
    got = page.evaluate(PICKER_JS)
    who = "%d px, %s" % (width, what)
    for l in got["links"] + ([got["only"]] if got["only"] else []):
        if (l["clipped"] or l["box"]["x"] < 0 or l["box"]["r"] > width or l["box"]["h"] < 44
                or l["dot"]["w"] != 8 or l["dot"]["h"] != 8):
            fail("%s: a runner paints as %r" % (who, l))
        dot, name = l["dot"], l["named"]
        if dot["r"] > name["x"] + 0.5 or dot["y"] < name["y"] - 0.5 or dot["b"] > name["b"] + 0.5:
            fail("%s: the dot is not beside its name: %r" % (who, l))
        away = l["ring"] == "solid" and l["fill"] == "rgba(0, 0, 0, 0)"
        if not away and l["fill"] != GOOD:
            fail("%s: the dot paints as %r" % (who, l))
        l["connected"] = not away
    for l in got["links"]:
        if bool(l["seen"]) == l["connected"]:
            fail("%s: a runner's dot and words disagree: %r" % (who, l))
        if l["tag"] and l["tagColor"] != WARN:
            fail("%s: the tag paints %r" % (who, l))
    if got["links"]:
        chosen = [l for l in got["links"] if l["picked"]]
        rest = [l for l in got["links"] if not l["picked"]]
        if len(chosen) != 1 or any(l["back"] == chosen[0]["back"] or l["colour"] == chosen[0]["colour"] for l in rest):
            fail("%s: the picked runner does not stand out: %r" % (who, got["links"]))
        if got["bar"]["r"] > width or got["card"] and got["bar"]["b"] > got["card"]["y"]:
            fail("%s: the picker paints at %r over %r" % (who, got["bar"], got["card"]))
    no_sideways_scroll(page, who)
    return got


def runners(got):
    return [(l["name"], l["connected"], l["picked"], l["tag"]) for l in got["links"]]


def until(page, url, done, what):
    for _ in range(50):
        page.goto(url)
        if done(page.evaluate(PICKER_JS)):
            return
        time.sleep(0.1)
    fail("waited for " + what)


ALONE = [source("fine-service", windows=[window("5-hour window", 20, 2)])]


def check_alone(page, width):
    """One runner: only its name, and whether it is away. Run before any other
    program has reported."""
    put("sources", {"sources": ALONE})
    page.goto(URL + "/services")
    got = picker(page, width, "one runner alone, away")
    if (got["links"] or got["bar"] or not got["only"] or got["only"]["name"] != "painter"
            or got["only"]["connected"] or not got["away"].startswith("painter is not connected: ")):
        fail("%d px: one runner alone paints %r" % (width, got))
    shot(page, "runner-alone-away-%d" % width)
    engine = Engine()
    page.goto(URL + "/services")
    got = picker(page, width, "one runner alone")
    if got["links"] or not got["only"] or not got["only"]["connected"] or got["away"]:
        fail("%d px: one connected runner paints %r" % (width, got))
    shot(page, "runner-alone-%d" % width)
    engine.close()
    until(page, URL + "/services", lambda g: g["away"], "the runner going away")


def check_runners(page, width):
    """Two runners: which one is shown, and that the pick is kept."""
    put("sources", {"sources": ALONE})
    put("sources", {"sources": [source("their-service")]}, OTHER)
    put("scorecard", {"scores": SCORES})
    put("scorecard", {"scores": [score("decide", "their-service")]}, OTHER)
    engine = Engine()
    page.goto(URL + "/services")
    got = picker(page, width, "two runners, one connected")
    if runners(got) != [("painter", True, True, ""), ("other", False, False, "")] or got["away"] \
            or not got["links"][1]["seen"].startswith("last seen "):
        fail("%d px: with one connected the picker paints %r" % (width, got))
    shot(page, "runners-one-connected-%d" % width)

    with page.expect_navigation():
        page.locator(".runners a", has_text="other").click()
    got = picker(page, width, "the other picked")
    names = [c["name"] for c in cards(page, width)]
    if runners(got) != [("painter", True, False, ""), ("other", False, True, "")] \
            or not got["away"].startswith("other is not connected: ") or names != ["their-service"]:
        fail("%d px: the other picked paints %r, %r" % (width, got, names))
    shot(page, "runners-other-picked-%d" % width)

    # The pick is kept by a press, and carries to the Models page and back.
    choose(page, "Pause", "their-service", "other")
    choose(page, "Start", "their-service", "other")
    page.goto(THEIR_SERVICES)
    with page.expect_navigation():
        page.get_by_role("link", name="Models", exact=True).click()
    got = picker(page, width, "the Models page")
    if page.url != URL + "/models?runner=other" or runners(got)[1] != ("other", False, True, "") \
            or page.locator(".mg-model").count() != 1:
        fail("%d px: the Models page is at %s, with %r" % (width, page.url, got))
    shot(page, "runners-models-other-%d" % width)
    with page.expect_navigation():
        page.get_by_role("link", name="Services", exact=True).click()
    if page.url != THEIR_SERVICES:
        fail("back from Models is " + page.url)
    page.goto(URL + "/models")
    got = picker(page, width, "the Models page, no pick")
    if runners(got)[0] != ("painter", True, True, "") or page.locator(".mg-model").count() != len(SCORES):
        fail("%d px: the Models page with no pick paints %r" % (width, got))
    shot(page, "runners-models-%d" % width)

    # Both connected: the first by name.
    theirs = Engine(OTHER)
    until(page, URL + "/services", lambda g: all(not l["seen"] for l in g["links"]), "both connected")
    got = picker(page, width, "both connected")
    if runners(got) != [("other", True, True, ""), ("painter", True, False, "")] or got["away"]:
        fail("%d px: both connected paint %r" % (width, got))
    shot(page, "runners-both-connected-%d" % width)
    theirs.close()

    # One not picked needs a person.
    put("sources", {"sources": [source("locked-service", "closed", "Not signed in.", refused=True)]}, OTHER)
    until(page, URL + "/services", lambda g: g["links"] and g["links"][0]["name"] == "painter", "the other going away")
    got = picker(page, width, "a runner not picked needs a person")
    if runners(got) != [("painter", True, True, ""), ("other", False, False, "1 needs attention")]:
        fail("%d px: the picker does not say who needs a person: %r" % (width, got))
    shot(page, "runners-attention-%d" % width)
    floor_link(page, width, "services 1 needs attention").click()
    page.wait_for_url(at("locked-service", "other"))

    engine.close()
    until(page, URL + "/services", lambda g: g["away"], "both away")
    got = picker(page, width, "none connected")
    last = got["links"][0]
    if last["name"] != "other" or not last["picked"] or not got["away"].startswith("other is not connected: "):
        fail("%d px: with none connected the last to report is not shown: %r" % (width, got))
    shot(page, "runners-none-connected-%d" % width)


def check_long_runner(page, width):
    """A long name among several wraps, and nothing scrolls sideways. Run last:
    a runner that has reported stays."""
    put("sources", {"sources": [source("locked-service", "closed", "Not signed in.", refused=True)]}, LONG_TOKEN)
    for what, path in (("services", "/services?runner=painter"), ("long-picked", "/services"), ("models", "/models?runner=painter")):
        page.goto(URL + path)
        got = picker(page, width, "a long name, " + what)
        longest = max(got["links"], key=lambda l: len(l["name"]))
        if len(got["links"]) != 3 or len(longest["name"]) < 50 or width < 500 and longest["box"]["h"] <= 44:
            fail("%d px: a long name paints %r" % (width, got))
        shot(page, "runners-long-%s-%d" % (what, width))


EIGHT = ["amber", "birch", "cedar", "dune", "ember", "fjord", "grove", "heath"]
NINE = ["invented/model-%d" % n for n in range(1, 10)]


def eight(refused=False):
    """Eight services, one with two limits, a reason, agents and nine models."""
    limits = [{"window": w, "stop": 80} for w in ("5-hour", "weekly")]
    out = []
    for i, name in enumerate(EIGHT):
        extra = {}
        if name == "cedar":
            extra = {"limits": limits, "reason": "In use."}
        windows = [window("5-hour", 31, 2), window("weekly", 22, 40)] if name == "cedar" else \
            [window("5-hour", 10 * i + 5, 2)] if i % 3 else []
        one = source(name, windows=windows, free=bool(i % 2), **extra)
        one["agents"] = ["a1", "a2"] if name == "cedar" else []
        if refused and name == "heath":
            one.update(state="closed", reason="Not signed in.", refused=True)
        out.append(one)
    return out


def check_list(page, width):
    put("staff", {"staff": STAFF})
    put("sources", {"sources": eight()})
    put("sources", {"sources": []}, OTHER)
    put("scorecard", {"scores": [dict(score("decide", "cedar"), model=NINE[0])]})
    put("models", {"services": [{"name": n, "state": "listed", "reason": "", "checked_at": "2026-12-29T08:00:00Z",
                                 "models": [{"id": m, "first_listed": "", "jobs": []}
                                            for m in (NINE if n == "cedar" else NINE[:1])]} for n in EIGHT]})
    engine = Engine()
    phone = width <= 760

    page.goto(SERVICES)
    rows = list_rows(page, width)
    if [r["name"] for r in rows] != EIGHT or rows[2]["count"] != "1 of 9 on" or rows[0]["mini"] or not rows[2]["mini"] \
            or abs(rows[2]["fill"]["w"] / (rows[2]["mini"]["w"] - 2) - 0.31) > 0.03:
        fail("%d px: the list paints %r" % (width, rows[:3]))
    detail = page.locator(".sv-detail")
    highlighted = rows[0]["back"] != rows[1]["back"]
    if detail.is_visible() == phone or highlighted == phone:
        fail("%d px: nothing chosen paints the wrong side: %r, highlighted %r" % (width, detail.is_visible(), highlighted))
    view_shot(page, "list-nothing-chosen-%d" % width)

    row = page.locator(".sv-row", has_text="cedar")
    with page.expect_navigation():
        row.click()
    if page.url != at("cedar"):
        fail("%d px: the row leads to %s" % (width, page.url))
    c = card(page, width, "cedar")
    side, back = page.locator(".sv-side"), page.locator(".sv-back")
    if side.is_visible() == phone or back.is_visible() != phone or page.locator(".services-top").is_visible() == phone:
        fail("%d px: a chosen service paints list %r, back %r" % (width, side.is_visible(), back.is_visible()))
    names = page.locator(".offer-id").all_text_contents()
    boxes = [e.bounding_box() for e in page.locator(".offer-row").all()]
    if names != NINE:
        fail("%d px: the models are %r" % (width, names))
    if phone:
        if len({b["x"] for b in boxes}) != 1 or any(b["y"] <= a["y"] for a, b in zip(boxes, boxes[1:])):
            fail("%d px: the models are not one column: %r" % (width, boxes))
        # Pause and Remove start under the name, at its left.
        title = page.locator(".pay-card h2").bounding_box()
        if abs(c["pause"]["x"] - title["x"]) > 1:
            fail("%d px: Pause paints at %r, the name at %r" % (width, c["pause"], title))
        box = back.bounding_box()
        if box["height"] < 44 or box["y"] + box["height"] > c["card"]["y"] + 0.5:
            fail("%d px: All services paints at %r" % (width, box))
    else:
        # Read across: pairs side by side, each pair under the last.
        for i in range(0, 8, 2):
            if boxes[i]["y"] != boxes[i + 1]["y"] or boxes[i + 1]["x"] <= boxes[i]["x"] + boxes[i]["width"] \
                    or i and boxes[i]["y"] <= boxes[i - 1]["y"]:
                fail("%d px: the models do not read across in two columns: %r" % (width, boxes))
        view_shot(page, "list-eight-chosen-%d" % width)
        rows = list_rows(page, width)
        marked = [r["name"] for r in rows if r["current"] and r["back"] != rows[0]["back"]]
        height = page.evaluate("() => document.documentElement.scrollHeight")
        bottom = max(rows[-1]["box"]["b"], max(b["y"] + b["height"] for b in boxes))
        if marked != ["cedar"] or bottom > 900 or height > 900 or c["card"]["x"] <= rows[0]["box"]["r"]:
            fail("%d px: not on one screen beside the list: marked %r, bottom %r, page %r" % (width, marked, bottom, height))
    if phone:
        view_shot(page, "list-eight-chosen-%d" % width)
        shot(page, "list-eight-chosen-full-%d" % width)
        with page.expect_navigation():
            back.click()
        if page.url != SERVICES or not side.is_visible() or detail.is_visible():
            fail("%d px: All services leads to %s" % (width, page.url))
        view_shot(page, "list-back-%d" % width)
    else:
        # The pane is narrowest beside the list just above a phone's width.
        page.set_viewport_size({"width": 800, "height": 900})
        card(page, 800, "cedar")
        no_sideways_scroll(page, "800 px: a chosen service")
        view_shot(page, "list-eight-chosen-800")
        page.set_viewport_size({"width": width, "height": 900})

    put("sources", {"sources": eight(refused=True)})
    page.goto(SERVICES)
    rows = list_rows(page, width)
    if rows[0]["name"] != "heath" or rows[0]["health"] != "Needs you" or rows[0]["current"] is False:
        fail("%d px: the one that needs a person paints %r" % (width, rows[0]))
    if not phone and page.locator(".pay-card h2").text_content() != "heath":
        fail("%d px: it is not the one shown" % width)
    view_shot(page, "list-needs-you-%d" % width)

    engine.close()
    put("models", {"services": []})
    put("scorecard", {"scores": []})
    put("sources", {"sources": MINE})
    put("sources", {"sources": THEIRS}, OTHER)


ASKING = "Asking the engine for its list."
ASKING_AWAY = ASKING + " It will be sent when the engine connects."

# The line saying when the list was checked, its button and what stands there
# instead, as painted.
REFRESH_JS = """card => {
    const box = e => { if (!e || !e.checkVisibility()) return null;
        const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    const q = s => card.querySelector(s), top = q('.models-top'), button = q('.models-top button');
    const head = q('.models-head'), asking = q('.models-asking');
    return {card: box(card), head: box(head), said: head.innerText.trim(), button: box(button),
        label: button ? button.innerText.trim() : '', asking: asking ? asking.innerText.trim() : '',
        askingBox: box(asking), layout: getComputedStyle(top).display, view: innerHeight,
        top: top.getBoundingClientRect().top,
        over: [...top.querySelectorAll('*')].some(e => e.checkVisibility()
            && e.getBoundingClientRect().right > card.getBoundingClientRect().right + 0.5)};
}"""


def check_refresh(page, width):
    """Refresh models on a card (S-198): at rest, asking, asking with no
    engine, answered with a failure, and the services with no button."""
    def models(state="listed", refreshed="", checked="2026-12-29T08:00:00Z"):
        listed = {"name": "ash", "state": state, "reason": "", "checked_at": checked,
                  "models": [{"id": m, "first_listed": "", "jobs": []} for m in NINE[:2]]}
        if state == "failed":
            listed["reason"] = "It answered with an error."
        if refreshed:
            listed["refreshed"] = refreshed
        put("models", {"services": [listed, {"name": "typed", "state": "no_list", "reason": "",
                                             "checked_at": "", "models": []}]})

    def read():
        got = page.locator(".pay-card").evaluate(REFRESH_JS)
        if got["over"] or got["layout"] != "flex" or got["card"]["r"] > width:
            fail("%d px: the models line runs out of its card: %r" % (width, got))
        no_sideways_scroll(page, "%d px: refresh" % width)
        return got

    def picture(name):
        if SHOTS:
            page.locator(".pay-card").screenshot(path=os.path.join(SHOTS, "refresh-%s-%d.png" % (name, width)))

    def button(on=page):
        return on.get_by_role("button", name="Refresh models from ash", exact=True)

    def press_by_keyboard():
        page.goto(at("ash"))
        page.get_by_role("button", name="Remove ash", exact=True).focus()
        for _ in range(4):
            page.keyboard.press("Tab")
            if button().evaluate("b => b === document.activeElement"):
                break
        else:
            fail("%d px: Tab does not reach Refresh models" % width)
        ring = button().evaluate("b => [getComputedStyle(b).outlineStyle, getComputedStyle(b).outlineWidth]")
        if ring[0] == "none" or ring[1] == "0px":
            fail("%d px: the focused button has no ring: %r" % (width, ring))
        picture("focus")
        with page.expect_navigation():
            page.keyboard.press("Enter")

    put("sources", {"sources": [source("ash", windows=[window("5-hour", 31, 2)]), source("typed"), source("unsent")]})
    put("sources", {"sources": []}, OTHER)
    models()
    engine = Engine()
    if engine.refresh != []:
        fail("%d px: before a press the job list has %r" % (width, engine.refresh))

    page.goto(at("ash"))
    rest = read()
    b, head = rest["button"], rest["head"]
    if rest["label"] != "Refresh models" or not b or b["h"] < 44 or b["w"] < 100 or rest["asking"] \
            or "checked" not in rest["said"] or button().count() != 1:
        fail("%d px: at rest the card paints %r" % (width, rest))
    # Beside the line where there is room, and else just under it.
    beside = b["x"] >= head["r"] and b["y"] < head["b"] and b["b"] > head["y"]
    under = b["y"] >= head["b"] - 0.5 and b["y"] - head["b"] < 16 and abs(b["x"] - head["x"]) < 1
    if not (beside if width > 760 else beside or under):
        fail("%d px: the button is not by the checked line: %r, %r" % (width, b, head))
    picture("rest")

    stale = page.context.browser.new_page(viewport=page.viewport_size, storage_state=page.context.storage_state())
    stale.goto(at("ash"))
    press_by_keyboard()
    asked = read()
    if asked["asking"] != ASKING or asked["button"] or not 0 <= asked["top"] < asked["view"] \
            or not page.url.startswith(at("ash") + "#l-"):
        fail("%d px: after a press the card paints %r at %s" % (width, asked, page.url))
    engine.wait(lambda: [r["source"] for r in engine.refresh] == ["ash"], "the request")
    first = engine.refresh[0]["id"]
    picture("asking")
    view_shot(page, "refresh-asking-view-%d" % width)

    # Pressed again, on a page from before.
    with stale.expect_navigation():
        button(stale).click()
    told = stale.get_by_text("painter was already asked for ash's models")
    if not told.is_visible() or not 0 <= told.bounding_box()["y"] < stale.viewport_size["height"]:
        fail("%d px: a second press says nothing in sight" % width)
    view_shot(stale, "refresh-twice-%d" % width)
    stale.close()
    if [r["id"] for r in engine.refresh] != [first]:
        fail("%d px: two presses are %r" % (width, engine.refresh))

    models(checked="2026-12-29T09:00:00Z")  # an older list, on its way
    page.goto(at("ash"))
    if read()["asking"] != ASKING:
        fail("%d px: a list without the id cleared the request" % width)

    models("failed", first)
    page.goto(at("ash"))
    failed = read()
    tag = page.locator(".card-models .tag.warn")
    if failed["asking"] or not failed["button"] or tag.inner_text().lower() != "couldn't be asked" \
            or not page.get_by_text("It answered with an error.").is_visible():
        fail("%d px: after a failed answer the card paints %r" % (width, page.locator(".card-models").inner_text()))
    engine.wait(lambda: engine.refresh == [], "the request settled")
    picture("failed")

    engine.close()
    for _ in range(50):
        page.goto(at("ash"))
        if "is not connected" in page.locator(".service-read").inner_text():
            break
        time.sleep(0.1)
    press_by_keyboard()
    away = read()
    if away["asking"] != ASKING_AWAY or away["button"] or away["askingBox"]["h"] < 15:
        fail("%d px: asking with no engine paints %r" % (width, away))
    picture("away")
    engine = Engine()
    engine.wait(lambda: [r["source"] for r in engine.refresh or []] == ["ash"], "the kept request")
    models(refreshed=engine.refresh[0]["id"])
    engine.wait(lambda: engine.refresh == [], "the request settled")
    engine.close()

    for name, says in (("typed", "Typed in by hand"), ("unsent", "Models: no list sent.")):
        page.goto(at(name))
        shown = page.locator(".pay-card")
        if says not in shown.inner_text() or shown.get_by_role("button", name=re.compile("Refresh")).count():
            fail("%d px: %s paints %r" % (width, name, shown.inner_text()))
        picture("none-" + name)

    put("models", {"services": []})
    put("sources", {"sources": MINE})
    put("sources", {"sources": THEIRS}, OTHER)


def check(page, width):
    put("sources", {"sources": []})
    put("sources", {"sources": []}, OTHER)
    floor_link(page, width, "services")
    shot(page, "floor-none-%d" % width)
    page.goto(SERVICES)
    if not page.get_by_text("No program has reported").is_visible():
        fail("%d px: an empty page does not say so" % width)
    shot(page, "services-empty-%d" % width)

    engine = Engine()
    put("sources", {"sources": MINE})
    put("sources", {"sources": THEIRS}, OTHER)
    link = floor_link(page, width, "services %d need attention" % ATTENTION)
    shot(page, "floor-count-%d" % width)
    link.click()
    # The link opens the first that needs a person, of the runner that has them.
    page.wait_for_url(at("barred-service"))
    page.goto(SERVICES)

    got = cards(page, width)
    want = ([("Needs you", "barred-service"), ("Needs you", "locked-service"),
             ("Not reachable", LONG_NAME), ("Not reachable", "local-box"),
             ("Allowance used up", "spent-service"), ("Closed", "shut-service"),
             ("Working", "fine-service"), ("Working", "reset-service")]
            + [("Working", "zz-service-%02d" % n) for n in range(1, 15)]
            + [("On standby", "spare-service"),
               ("Not checked yet", "unread-service")])
    painted = [("Last read" if c["health"].startswith("Last read ") else c["health"], c["name"]) for c in got]
    if painted != want:
        fail("%d px: the cards paint as %r, want %r" % (width, painted, want))
    if len(card(page, width, "barred-service")["reason"]) != len(LONG):
        fail("%d px: the long reason is not all painted" % width)
    reset = card(page, width, "reset-service")
    if reset["bars"] or "already reset" not in reset["windows"][0]:
        fail("%d px: a window already reset paints %r" % (width, reset))
    page.goto(THEIR_SERVICES)
    theirs = cards(page, width)
    if ([(c["name"], c["program"]) for c in theirs] != [("fine-service", "other")]
            or not theirs[0]["health"].startswith("Last read ")
            or "other is not connected: this is its reading from" not in theirs[0]["read"]):
        fail("%d px: the other program's page paints %r" % (width, theirs))
    page.goto(SERVICES)
    for c in got:
        if c["health"] == "Needs you":
            b = c["button"]
            if not b or b["h"] < 44 or b["w"] < 60 or c["gap"] is not None and c["gap"] < 6:
                fail("%d px: %s has no button to press: %r" % (width, c["name"], b))
        elif c["button"]:
            fail("%d px: %s offers a button" % (width, c["name"]))
    no_sideways_scroll(page, "%d px: the services" % width)
    shot(page, "services-%d" % width)
    for name in ("reset-service", LONG_NAME):
        open_service(page, name)
        shot(page, "service-%s-%d" % ("reset" if name == "reset-service" else "long-name", width))
    page.goto(SERVICES)

    press(page, "locked-service")
    locked = card(page, width, "locked-service")
    if locked["button"] or locked["asked"] != "Asked the engine to try again.":
        fail("%d px: after a press the card paints %r" % (width, locked))
    engine.wait(lambda: [a["source"] for a in engine.asked] == ["locked-service"], "the request")
    no_sideways_scroll(page, "%d px: after a press" % width)
    shot(page, "services-asked-%d" % width)

    put("sources", {"sources": [dict(s, tried=engine.asked[0]["id"], reason="Still not signed in.")
                                if s["name"] == "locked-service" else s for s in MINE]})
    page.goto(SERVICES)
    locked = card(page, width, "locked-service")
    if not locked["button"] or locked["asked"] or locked["reason"] != "Still not signed in.":
        fail("%d px: after the answer the card paints %r" % (width, locked))
    shot(page, "services-again-%d" % width)

    check_limits(page, width, engine)
    check_slider(page, width, engine)
    check_pause(page, width, engine)
    check_remove(page, width, engine)
    check_add(page, width, engine)

    engine.close()
    for _ in range(50):
        page.goto(SERVICES)
        if "Working" not in page.locator(".sv-health").all_text_contents():
            break
        time.sleep(0.1)
    for c in cards(page, width):
        if c["health"] == "Working" or " is not connected: this is its reading from " not in c["read"]:
            fail("%d px: with no program, %s paints %r, %r" % (width, c["name"], c["health"], c["read"]))
    press(page, "locked-service")
    if card(page, width, "locked-service")["asked"] != "Asked the engine to try again: it will when it connects.":
        fail("%d px: a press with no engine paints %r" % (width, card(page, width, "locked-service")))
    no_sideways_scroll(page, "%d px: the services with no program" % width)
    shot(page, "services-away-%d" % width)
    check_pause_away(page, width)
    check_limits_away(page, width)

    # The page is out of date: the service reopens before the press.
    put("sources", {"sources": MINE})
    page.goto(SERVICES)
    put("sources", {"sources": [source("locked-service") if s["name"] == "locked-service" else s for s in MINE]})
    press(page, "barred-service")
    put("sources", {"sources": MINE})
    page.goto(at("locked-service"))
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
    if not TOKEN or not OTHER or not LONG_TOKEN:
        fail("set BACKPACK_TOKEN, BACKPACK_TOKEN_OTHER and BACKPACK_TOKEN_LONG to tokens of this run's own")
    make_workspace()
    with sync_playwright() as p:
        browser = p.chromium.launch()

        def each_width(run):
            for width, height in ((1280, 900), (390, 844)):
                page = browser.new_page(viewport={"width": width, "height": height})
                page.goto(URL + "/sign-in")
                page.fill("input[name=token]", TOKEN)
                page.click("button[type=submit]")
                page.wait_for_load_state("load")
                run(page, width)
                print("ok at %d px: %s" % (width, run.__name__))
                page.close()

        # In this order: one runner alone is only so before another reports.
        each_width(check_alone)
        each_width(check_runners)
        each_width(check)
        each_width(check_list)
        each_width(check_refresh)
        each_width(check_long_runner)
        browser.close()
    print("PASS")


if __name__ == "__main__":
    main()
