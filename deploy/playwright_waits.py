#!/usr/bin/env python3
"""A run that waits, painted at desktop and phone width (S-211).

Run against a throwaway stack with a program's token of its own: it replaces
that program's roster, makes the workspace "waits" and leaves its stories in
progress. Every name in the fixture is invented.

    BACKPACK_URL=http://127.0.0.1:<port> BACKPACK_TOKEN=<token> \
        SHOTS=<folder> python3 deploy/playwright_waits.py

It takes about two and a half minutes of real time, on pages that are never
reloaded: a wait with no time stays, a wait whose time is two minutes past
turns quiet, a failed try says when it is tried again, and a change to the
wait alone repaints the floor and the story page. SHOTS, when set, gets the
screenshots.
"""
import json
import os
import sys
import threading
import time
import urllib.request
from datetime import datetime, timedelta, timezone

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")
SHOTS = os.environ.get("SHOTS", "")

WS = "waits"
WARN = "rgb(245, 179, 66)"  # --warn #f5b342
BEHIND = "another story that changes the same files: S-9 (Export a board as a spreadsheet, one sheet for each column)"


def fail(msg):
    print("FAIL:", msg)
    sys.exit(1)


def api(method, path, body=None, ndjson=None):
    data, kind = None, "application/json"
    if ndjson is not None:
        data, kind = ndjson.encode(), "application/x-ndjson"
    elif body is not None:
        data = json.dumps(body).encode()
    req = urllib.request.Request(URL + path, data=data, method=method,
                                 headers={"Authorization": "Bearer " + TOKEN, "Content-Type": kind})
    with urllib.request.urlopen(req, timeout=30) as res:
        raw = res.read()
        return json.loads(raw) if raw else None


def hold_jobs():
    """Keep the program connected for as long as the script runs."""
    req = urllib.request.Request(URL + "/v1/workspaces/%s/jobs" % WS,
                                 headers={"Authorization": "Bearer " + TOKEN})
    res = urllib.request.urlopen(req, timeout=600)

    def read():
        for _ in res:
            pass

    threading.Thread(target=read, daemon=True).start()


def patch(sid, body):
    api("PATCH", "/v1/workspaces/%s/stories/%s" % (WS, sid), body)


def take(title, lines=()):
    sid = api("POST", "/v1/workspaces/%s/stories" % WS, {"title": title})["id"]
    patch(sid, {"auto_build": True})
    api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid), {"to": "in_progress", "take": True})
    if lines:
        api("POST", "/v1/workspaces/%s/stories/%s/stream" % (WS, sid),
            ndjson="".join(json.dumps(line) + "\n" for line in lines))
    return sid


def line(agent, kind, text):
    out = {"agent_id": agent, "kind": kind, "text": text}
    if kind == "stage":
        out.update(stage="plan", **{"try": 1})
    return out


PLANNED = [
    line("planner", "stage", "Planning the story, try 1"),
    line("planner", "step", "claude is running the write_tests job on claude-opus-5-5"),
    line("planner", "result", "Wrote the tests in 3 min with claude-opus-5-5"),
]
FAILED = PLANNED + [
    line("checker", "step", "opencode is running the check_tests job on vendor/nemotron-3.5"),
    line("checker", "failure",
         "Checked the tests in 17 min with nemotron-3.5: the answer could not be used (not JSON)"),
]


def stamp(t):
    return t.strftime("%Y-%m-%dT%H:%M:%SZ")


def clock(t):
    now = datetime.now(timezone.utc)
    return t.strftime("%H:%M") if t.date() == now.date() else "%d %s" % (t.day, t.strftime("%b %H:%M"))


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token from `make token ACTOR=<name>`")
    api("PUT", "/v1/programs/staff", {"staff": [
        {"id": i, "name": n, "role": "agent", "model": "invented", "colour": "#6A38E0", "answers_chat": False}
        for i, n in (("planner", "Planner"), ("checker", "Test Checker"))]})
    api("POST", "/v1/workspaces", {"slug": WS, "name": "Waits"})
    hold_jobs()

    behind = take("Export a board", PLANNED)
    patch(behind, {"activity": "waiting", "waiting_on": BEHIND})
    soon = datetime.now(timezone.utc).replace(microsecond=0) + timedelta(seconds=10)
    past = take("Name the columns", PLANNED)
    patch(past, {"activity": "waiting", "waiting_on": "the next free model", "waiting_until": stamp(soon)})
    later = datetime.now(timezone.utc).replace(microsecond=0) + timedelta(minutes=45)
    failed = take("Sort the releases", FAILED)
    patch(failed, {"activity": "waiting", "waiting_on": "another model to be free", "waiting_until": stamp(later)})
    changed = take("Tidy the sign-in page", PLANNED)

    with sync_playwright() as p:
        browser = p.chromium.launch()
        # clock() below is UTC, and pages show the reader's own zone.
        ctx = browser.new_context(viewport={"width": 1280, "height": 900}, timezone_id="UTC")
        errors = []

        def open_page(path, width=1280, height=900):
            page = ctx.new_page()
            page.set_viewport_size({"width": width, "height": height})
            page.on("pageerror", lambda e: errors.append(str(e)))
            page.goto(URL + path)
            return page

        sign = open_page("/sign-in")
        sign.fill("input[name=token]", TOKEN)
        sign.click("button[type=submit]")
        sign.wait_for_selector(".floor", state="attached")
        sign.close()

        floor = open_page("/")
        phone = open_page("/", 390, 844)
        story = open_page("/w/%s/stories/%s" % (WS, changed))

        def panel(page, sid):
            return page.locator('.run[data-run="%s/%s"]' % (WS, sid))

        def says(page, sid, text, timeout=5000):
            panel(page, sid).get_by_text(text).first.wait_for(state="visible", timeout=timeout)

        def text(page, sid, part):
            return panel(page, sid).locator(part).inner_text()

        def shot(name, page, sid=None):
            if not SHOTS:
                return
            path = os.path.join(SHOTS, name + ".png")
            if sid:
                panel(page, sid).screenshot(path=path)
            else:
                page.screenshot(path=path, full_page=True)

        def painted(page, width):
            """Every panel's words are painted inside it, the page no wider."""
            wide = page.evaluate("document.documentElement.scrollWidth")
            if wide > width:
                fail("the page is %d wide at %d" % (wide, width))
            for run in page.locator(".run").all():
                box = run.bounding_box()
                for part in (".run-now", ".run-detail", ".run-need"):
                    for e in run.locator(part).all():
                        b = e.bounding_box()
                        look = e.evaluate(
                            "e => { const c = getComputedStyle(e); return [c.display, c.visibility, e.scrollWidth - e.clientWidth] }")
                        if (b is None or look[0] == "none" or look[1] != "visible" or b["height"] < 10 or look[2] > 1
                                or b["x"] < box["x"] - 1 or b["x"] + b["width"] > box["x"] + box["width"] + 1
                                or b["y"] < box["y"] or b["y"] + b["height"] > box["y"] + box["height"] + 1):
                            fail("%s is not painted inside its panel at %d: %r in %r, %r" % (part, width, b, box, look))

        def colour(page, sid):
            return panel(page, sid).locator(".run-need").evaluate("e => getComputedStyle(e).color")

        def check(page, width, name):
            says(page, behind, "Waiting for " + BEHIND)
            says(page, past, "Waiting for the next free model, until " + clock(soon))
            says(page, failed, "Checking the tests failed, trying again at " + clock(later))
            says(page, failed, "The answer could not be used (not JSON). Waiting for another model to be free.")
            if colour(page, failed) != WARN or colour(page, behind) == WARN:
                fail("the chips are %s and %s" % (colour(page, failed), colour(page, behind)))
            for sid, label in ((failed, "Trying again"), (behind, "Nothing needs you")):
                if text(page, sid, ".run-need") != label:
                    fail("the chip says %s, not %s" % (text(page, sid, ".run-need"), label))
            painted(page, width)
            shot(name + "-floor", page)
            for sid, label in ((behind, "behind"), (past, "timed"), (failed, "failed")):
                shot("%s-%s" % (name, label), page, sid)

        check(floor, 1280, "1-desktop")
        check(phone, 390, "2-phone")

        # A change to the wait alone repaints both open pages.
        patch(changed, {"activity": "waiting", "waiting_on": "the review agent"})
        says(floor, changed, "Waiting for the review agent")
        says(story, changed, "Waiting for the review agent")
        patch(changed, {"waiting_until": stamp(later)})
        says(story, changed, "Waiting for the review agent, until " + clock(later))
        painted(story, 1280)
        shot("3-desktop-story-page", story)
        story.set_viewport_size({"width": 390, "height": 844})
        painted(story, 390)
        shot("4-phone-story-page", story)

        # Two minutes past its time, and since it was last heard: quiet again.
        print("waiting two minutes for the wait to be long past ...")
        for page, width, name in ((floor, 1280, "5-desktop"), (phone, 390, "6-phone")):
            says(page, past, "Gone quiet", timeout=200000)
            says(page, past, "Nothing heard for")
            says(page, behind, "Waiting for " + BEHIND)
            says(page, failed, "trying again at " + clock(later))
            if "quiet" in panel(page, behind).inner_text().lower():
                fail("the wait with no time is called quiet")
            painted(page, width)
            shot(name + "-floor-later", page)
            shot(name + "-timed-later", page, past)
        if errors:
            fail("the page raised errors: %r" % errors)
        browser.close()
    print("ok: waits are said, not called quiet, at desktop and phone width")


if __name__ == "__main__":
    main()
