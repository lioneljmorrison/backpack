#!/usr/bin/env python3
"""A finished story's list of tries, painted at desktop and phone width (S-223).

Run against a throwaway stack with a program's token of its own: it replaces
that program's roster and makes the workspace "finished". Every name in the
fixture is invented.

    BACKPACK_URL=http://127.0.0.1:<port> BACKPACK_TOKEN=<token> \
        SHOTS=<folder> python3 deploy/playwright_finished.py

The pages are read the day after, when each row's time carries its date. One
page stays open while its story merges. SHOTS, when set, gets the screenshots.
"""
import json
import os
import sys
import urllib.request
from datetime import datetime, timedelta, timezone

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")
SHOTS = os.environ.get("SHOTS", "")
WS = "finished"
ROWS = ["Wrote the tests", "Checked the tests, first attempt", "Checked the tests, second attempt", "Built the change"]


def fail(msg):
    print("FAIL:", msg)
    sys.exit(1)


def api(method, path, body=None, raw=None):
    data = raw.encode() if raw is not None else json.dumps(body).encode()
    kind = "application/x-ndjson" if raw is not None else "application/json"
    req = urllib.request.Request(URL + path, data=data, method=method,
                                 headers={"Authorization": "Bearer " + TOKEN, "Content-Type": kind})
    with urllib.request.urlopen(req, timeout=30) as res:
        out = res.read()
        return json.loads(out) if out else None


def line(agent, kind, text, stage=None):
    out = {"agent_id": agent, "kind": kind, "text": text}
    return dict(out, stage=stage, **{"try": 1}) if stage else out


LINES = [
    line("planner", "stage", "Planning the story, try 1", "plan"),
    line("planner", "step", "claude is running the write_tests job on claude-opus-5-5"),
    line("planner", "result", "Wrote the tests in 3 min with claude-opus-5-5"),
    line("checker", "step", "opencode is running the check_tests job on vendor/nemotron-3.5"),
    line("checker", "failure",
         "Checked the tests in 17 min with nemotron-3.5: the answer could not be used (not JSON)"),
    line("checker", "step", "Trying another model: gpt-6.2-sol, second attempt"),
    line("checker", "result", "Checked the tests in 2 min with gpt-6.2-sol"),
    line("builder", "stage", "Building the change, try 1", "build"),
    line("builder", "result", "Built the change in 6 min with vendor-coder-2"),
]


def move(sid, **change):
    api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid), change)


def take(title):
    sid = api("POST", "/v1/workspaces/%s/stories" % WS, {"title": title})["id"]
    api("PATCH", "/v1/workspaces/%s/stories/%s" % (WS, sid), {"auto_build": True})
    move(sid, to="in_progress", take=True)
    api("POST", "/v1/workspaces/%s/stories/%s/stream" % (WS, sid), raw="".join(json.dumps(x) + "\n" for x in LINES))
    return sid


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token from `make token ACTOR=<name>`")
    api("PUT", "/v1/programs/staff", {"staff": [
        {"id": i, "name": n, "role": "agent", "model": "invented", "colour": "#6A38E0", "answers_chat": False}
        for i, n in (("planner", "Planner"), ("checker", "Test Checker"), ("builder", "Builder"))]})
    api("POST", "/v1/workspaces", {"slug": WS, "name": "Finished"})
    merged, closed = take("Export a board"), take("Name the columns")
    move(merged, to="in_review")
    move(closed, to="closed", reason="Not needed")

    with sync_playwright() as p:
        browser = p.chromium.launch()
        ctx = browser.new_context(timezone_id="UTC")
        errors = []

        def open_page(path, width=1280, tomorrow=True):
            page = ctx.new_page()
            page.set_viewport_size({"width": width, "height": 900})
            page.on("pageerror", lambda e: errors.append(str(e)))
            if tomorrow:
                page.clock.set_fixed_time(datetime.now(timezone.utc) + timedelta(days=1))
            page.goto(URL + path)
            return page

        sign = open_page("/sign-in", tomorrow=False)
        sign.fill("input[name=token]", TOKEN)
        sign.click("button[type=submit]")
        sign.wait_for_selector(".floor", state="attached")

        def check(page, sid, word, width, name):
            run = page.locator('.run[data-run="%s/%s"]' % (WS, sid))
            run.locator(".run-now", has_text=word).wait_for(state="visible", timeout=10000)
            for row in ROWS:
                run.get_by_text(row).wait_for(state="visible", timeout=5000)
            box = run.bounding_box()
            if page.evaluate("document.documentElement.scrollWidth") > width:
                fail("%s: the page scrolls sideways" % name)
            for li in run.locator(".run-rows li").all():
                cells = [c for c in (s.bounding_box() for s in li.locator("> span").all()) if c and c["width"]]
                for i, a in enumerate(cells):
                    if a["x"] < box["x"] or a["x"] + a["width"] > box["x"] + box["width"] + 1:
                        fail("%s: a cell is painted outside the panel" % name)
                    for b in cells[i + 1:]:
                        if a["x"] < b["x"] + b["width"] and b["x"] < a["x"] + a["width"] and \
                                a["y"] < b["y"] + b["height"] and b["y"] < a["y"] + a["height"]:
                            fail("%s: two cells of a row overlap" % name)
            if SHOTS:
                run.screenshot(path=os.path.join(SHOTS, name + ".png"))

        path = "/w/%s/stories/" % WS
        watching = open_page(path + merged, tomorrow=False)
        watching.get_by_text("Built the change").first.wait_for(state="visible")
        move(merged, to="merged")
        check(watching, merged, "Merged", 1280, "open-while-merging-1280")
        for width in (1280, 390):
            check(open_page(path + merged, width), merged, "Merged", width, "merged-%d" % width)
            check(open_page(path + closed, width), closed, "Closed", width, "closed-%d" % width)
        if errors:
            fail("page errors: %s" % errors)
        browser.close()
    print("ok: finished stories keep their list of tries")


if __name__ == "__main__":
    main()
