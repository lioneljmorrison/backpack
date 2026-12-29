#!/usr/bin/env python3
"""The paused banner on the running stack, at desktop and phone width (S-170).

Run against a stack that is up (make up), never one whose programs are at
work: this script reports a pause as the token's actor, and clears it.

    BACKPACK_URL=http://127.0.0.1:8780 BACKPACK_TOKEN=<token> SHOTS=<dir> \
        python3 deploy/playwright_paused.py

It plays the paused program: it reports problems, holds a job stream open,
and answers Try again, while a real page is watched without a reload.
"""
import json
import os
import sys
import threading
import time
import urllib.request

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")
SHOTS = os.environ.get("SHOTS", "")

PROBLEMS = [
    {"text": "The build tool is not signed in", "fix": "Sign it in on the build host"},
    {"text": "The merge check is off for the shop repository", "fix": "Turn on auto-merge in its settings"},
]


def fail(msg):
    print("FAIL:", msg)
    sys.exit(1)


def request(method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(URL + path, data=data, method=method, headers={"Authorization": "Bearer " + TOKEN})
    return urllib.request.urlopen(req, timeout=60)


def report(problems):
    with request("PUT", "/v1/programs/pause", {"problems": problems}) as res:
        if res.status != 204:
            fail("reporting the pause answered %d" % res.status)


class Stream:
    """The program's job stream: it keeps the newest list."""

    def __init__(self, workspace):
        self.res = request("GET", "/v1/workspaces/%s/jobs" % workspace)
        self.last = None
        threading.Thread(target=self.read, daemon=True).start()

    def read(self):
        try:
            for line in self.res:
                if line.startswith(b"data: "):
                    self.last = json.loads(line[6:])
        except Exception:
            pass  # closed

    def wait_try_again(self, want):
        end = time.time() + 5
        while time.time() < end:
            if self.last is not None and self.last.get("try_again", False) == want:
                return
            time.sleep(0.05)
        fail("the job list's try_again is not %s: %r" % (want, self.last))

    def close(self):
        self.res.fp.raw._sock.shutdown(2)


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token from `make token ACTOR=<name>`")
    with request("GET", "/v1/workspaces") as res:
        workspace = json.load(res)["workspaces"][0]["slug"]
    report([])
    with sync_playwright() as p:
        browser = p.chromium.launch()
        ctx = browser.new_context(viewport={"width": 1280, "height": 900})
        page = ctx.new_page()
        errors = []
        page.on("pageerror", lambda e: errors.append(str(e)))
        page.goto(URL + "/sign-in")
        page.fill("input[name=token]", TOKEN)
        page.click("button[type=submit]")
        page.wait_for_selector(".floor", state="attached")
        banner = page.locator(".paused-banner")

        def shot(name, pg=page):
            if SHOTS:
                pg.screenshot(path=os.path.join(SHOTS, name + ".png"))

        def says(text):
            banner.get_by_text(text).first.wait_for(state="visible", timeout=5000)

        def alarms():
            return int(page.text_content("[data-stat=alarms] strong"))

        def alarms_are(n, when):
            end = time.time() + 5
            while alarms() != n:
                if time.time() > end:
                    fail("%s the header counts %d alarms, want %d" % (when, alarms(), n))
                page.wait_for_timeout(50)

        if banner.bounding_box() is not None:
            fail("the banner paints with nothing paused")
        base = alarms()
        shot("1-working")

        # The program pauses: the open page shows it without a reload.
        stream = Stream(workspace)
        stream.wait_try_again(False)
        report(PROBLEMS)
        says(PROBLEMS[1]["fix"])
        alarms_are(base + 1, "paused,")
        if "not connected" in banner.inner_text():
            fail("a connected program reads as not connected")
        look = banner.evaluate("e => { const c = getComputedStyle(e); return [c.backgroundColor, c.borderTopColor, c.display] }")
        if look[0] in ("rgba(0, 0, 0, 0)", "transparent") or look[2] == "none":
            fail("the banner has no surface of its own: %r" % look)
        box, floor = banner.bounding_box(), page.locator(".floor").bounding_box()
        if box["y"] + box["height"] > floor["y"] or box["x"] < 0 or box["x"] + box["width"] > 1280:
            fail("the banner is not above the desks: %r, desks %r" % (box, floor))
        text, fix = banner.locator(".paused-text").first.bounding_box(), banner.locator(".paused-fix").first.bounding_box()
        if fix["y"] < text["y"] + text["height"] - 1:
            fail("the fix runs on from the problem: %r, %r" % (text, fix))
        shot("2-paused")

        # Try again reaches the program, and its answer reaches the page.
        page.click(".paused-try button")
        says("Checking again")
        stream.wait_try_again(True)
        if page.locator(".paused-try").count():
            fail("Try again can be pressed while the program is checking")
        shot("3-checking")
        report(PROBLEMS)
        says("still paused")
        stream.wait_try_again(False)
        shot("4-still-paused")

        # The program goes away, and is asked while it is gone.
        stream.close()
        says("not connected")
        page.click(".paused-try button")
        says("when it connects")
        shot("5-not-connected")
        stream = Stream(workspace)
        stream.wait_try_again(True)
        says("Checking again")

        # A page that is out of date is refused in words.
        report(PROBLEMS)
        old = ctx.new_page()
        old.add_init_script("delete window.EventSource")
        old.goto(URL + "/")
        report([])
        report(PROBLEMS[:1])
        old.click(".paused-try button")
        old.get_by_text("has paused again since").first.wait_for(state="visible", timeout=5000)
        shot("6-out-of-date", old)
        old.close()
        stream.wait_try_again(False)

        # Phone width, with the longest words a problem may hold.
        page.set_viewport_size({"width": 390, "height": 844})
        report([PROBLEMS[0], {"text": "x" * 500, "fix": "<b>Not</b> markup"}])
        says("<b>Not</b> markup")
        box = banner.bounding_box()
        wide = page.evaluate("document.documentElement.scrollWidth")
        if wide > 390 or box["x"] < 0 or box["x"] + box["width"] > 390:
            fail("the page is %d wide at phone width, the banner %r" % (wide, box))
        shot("7-phone-long")
        report(PROBLEMS)
        says(PROBLEMS[1]["fix"])
        page.wait_for_timeout(100)
        shot("8-phone")

        # It carries on: the banner goes by itself.
        report([])
        banner.wait_for(state="hidden", timeout=5000)
        alarms_are(base, "carrying on,")
        page.set_viewport_size({"width": 1280, "height": 900})
        shot("9-carried-on")
        stream.close()
        if errors:
            fail("the page raised errors: %r" % errors)
        browser.close()
    print("ok: the paused banner paints, asks and clears at desktop and phone width")


if __name__ == "__main__":
    try:
        main()
    finally:
        if TOKEN:
            report([])
