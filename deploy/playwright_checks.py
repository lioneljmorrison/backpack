#!/usr/bin/env python3
"""A run's list of checks, painted at desktop and phone width (S-238).

Run against a throwaway stack with a program's token of its own: it replaces
that program's roster and makes the workspace "checks" (Tally). Every name in the
fixture is invented.

    BACKPACK_URL=http://127.0.0.1:<port> BACKPACK_TOKEN=<token> \
        SHOTS=<folder> python3 deploy/playwright_checks.py

It holds the program's job stream open, so the runs read as running. Three
stories are worked: one whose checks struggle and then build again, one whose
checks all pass, and one that sends none. The list must arrive on an open page
by itself. SHOTS, when set, gets the screenshots.
"""
import json
import os
import sys
import threading
import urllib.request

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")
SHOTS = os.environ.get("SHOTS", "")
WS = "checks"
LONG = ("the export of an empty board writes nothing at all, so the golden file it is compared with never matches; see "
        "exports/fixtures/invented_board_with_no_columns_and_a_very_long_file_name_that_cannot_wrap.golden.json")


def fail(msg):
    print("FAIL:", msg)
    sys.exit(1)


def request(method, path, body=None, raw=None):
    data = raw.encode() if raw is not None else None if body is None else json.dumps(body).encode()
    kind = "application/x-ndjson" if raw is not None else "application/json"
    req = urllib.request.Request(URL + path, data=data, method=method,
                                 headers={"Authorization": "Bearer " + TOKEN, "Content-Type": kind})
    return urllib.request.urlopen(req, timeout=60)


def api(method, path, body=None, raw=None):
    with request(method, path, body, raw) as res:
        out = res.read()
        return json.loads(out) if out else None


def line(kind, text, stage=None, checks=None):
    out = {"agent_id": "builder", "kind": kind, "text": text}
    if stage:
        out.update(stage=stage, **{"try": 1})
    if checks:
        out["checks"] = checks
    return out


def check(name, *runs, why=None):
    return dict({"name": name, "runs": list(runs)}, **({"why": why} if why else {}))


def post(sid, *lines):
    api("POST", "/v1/workspaces/%s/stories/%s/stream" % (WS, sid), raw="".join(json.dumps(x) + "\n" for x in lines))


def story(title):
    sid = api("POST", "/v1/workspaces/%s/stories" % WS, {"title": title})["id"]
    api("PATCH", "/v1/workspaces/%s/stories/%s" % (WS, sid), {"auto_build": True})
    api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid), {"to": "in_progress", "take": True})
    post(sid, line("stage", "Building the change, try 1", "build"))
    return sid


# What each row must say, in order: name, state, goes and reason.
STRUGGLING = [
    ["api lint Struggling", "Failing", "failed 3 times in a row", "openapi.yaml: the export path has no summary"],
    ["go test Struggling", "Failing", "failed 2 times in a row", LONG],
    ["error check", "Failing", "failed once", "export.go:31: ignored error"],
    ["gofmt", "Passed", "passed first time", ""],
    ["go vet", "Passed", "failed once, then passed", ""],
    ["docs", "Skipped", "", ""],
    ["coverage", "Not reached", "", ""],
]
AGAIN = [STRUGGLING[0], STRUGGLING[1], STRUGGLING[2],
         ["gofmt", "Not checked yet", "", ""],
         ["go vet", "Not checked yet", "failed once before", ""],
         STRUGGLING[5], STRUGGLING[6]]
ALL_PASSED = [["gofmt", "Passed", "passed first time", ""], ["go vet", "Passed", "passed first time", ""],
              ["go test", "Passed", "passed all 2 times", ""]]


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token from `make token ACTOR=<name>`")
    api("PUT", "/v1/programs/staff", {"staff": [
        {"id": "builder", "name": "Builder", "role": "agent", "model": "invented", "colour": "#6A38E0",
         "answers_chat": False}]})
    api("POST", "/v1/workspaces", {"slug": WS, "name": "Tally"})
    # The program is connected while this stream is read.
    stream = request("GET", "/v1/workspaces/%s/jobs" % WS)
    threading.Thread(target=lambda: [None for _ in stream], daemon=True).start()
    bad, good, none = story("Export a board"), story("Remember the filter"), story("Sort the columns")

    with sync_playwright() as p:
        browser = p.chromium.launch()
        ctx = browser.new_context(timezone_id="UTC")
        errors = []

        def open_page(path, width, context=ctx):
            page = context.new_page()
            page.set_viewport_size({"width": width, "height": 900})
            page.on("pageerror", lambda e: errors.append(str(e)))
            page.goto(URL + path)
            return page

        sign = open_page("/sign-in", 1400)
        sign.fill("input[name=token]", TOKEN)
        sign.click("button[type=submit]")
        sign.wait_for_selector(".floor", state="attached")
        sign.close()

        def panel(page, sid):
            run = page.locator('.run[data-run="%s/%s"]' % (WS, sid))
            run.wait_for(state="visible", timeout=10000)
            return run

        def look(page, sid, name, width, rows):
            """Checks the painted list against rows, and shoots its panel."""
            run = panel(page, sid)
            run.locator(".run-checks li", has_text=rows[-1][1]).first.wait_for(state="visible", timeout=10000)
            if page.evaluate("document.documentElement.scrollWidth") > width:
                fail("%s: the page scrolls sideways" % name)
            box = run.bounding_box()
            steps, listed, tries = (run.locator(s).bounding_box() for s in (".run-steps", ".run-checks", ".run-rows"))
            if not (steps["y"] + steps["height"] <= listed["y"] and listed["y"] + listed["height"] <= tries["y"]):
                fail("%s: the list is not between the bar and the attempts" % name)
            if run.locator('ul[aria-label="Checks"]').count() != 1:
                fail("%s: the list has no label" % name)
            items = run.locator(".run-checks li").all()
            if len(items) != len(rows):
                fail("%s: %d rows, want %d" % (name, len(items), len(rows)))
            below = 0
            for li, want in zip(items, rows):
                got = [li.locator(s).inner_text().strip() if li.locator(s).count() else ""
                       for s in (".run-check", ".run-state", ".run-goes", ".run-why")]
                if got != want:
                    fail("%s: a row reads %r, not %r" % (name, got, want))
                mine = li.bounding_box()
                if mine["y"] < below - 0.5:
                    fail("%s: two rows overlap" % name)
                below = mine["y"] + mine["height"]
                cells = []
                for span in li.locator(":scope > span").all():
                    b = span.bounding_box()
                    if not b or not b["width"] or not b["height"]:
                        continue
                    if b["x"] < box["x"] or b["x"] + b["width"] > box["x"] + box["width"] + 1 or \
                            span.evaluate("e => e.scrollWidth - e.clientWidth") > 1:
                        fail("%s: %r is painted past its box" % (name, span.inner_text()))
                    for a in cells:
                        if a["x"] < b["x"] + b["width"] - 0.5 and b["x"] < a["x"] + a["width"] - 0.5 and \
                                a["y"] < b["y"] + b["height"] - 0.5 and b["y"] < a["y"] + a["height"] - 0.5:
                            fail("%s: two cells of a row overlap: %r" % (name, got))
                    cells.append(b)
                var = "--bad" if want[1] == "Failing" else "--teal" if want[1] == "Passed" else "--muted"
                for part in (".run-mark", ".run-state"):
                    colour, wanted = li.locator(part).evaluate("""(e, v) => {
                        const probe = document.createElement('i');
                        probe.style.color = 'var(' + v + ')';
                        e.closest('li').append(probe);
                        const wanted = getComputedStyle(probe).color;
                        probe.remove();
                        return [getComputedStyle(e).color, wanted];
                    }""", var)
                    if colour != wanted:
                        fail("%s: %s of %r is painted %s, not %s" % (name, part, want[0], colour, wanted))
            print("%s: %d rows ok, list %dx%d" % (name, len(items), listed["width"], listed["height"]))
            if SHOTS:
                run.screenshot(path=os.path.join(SHOTS, name + ".png"))

        # Pages left open before anything is reported: the list must come by
        # itself.
        floor = open_page("/", 1400)
        own = open_page("/w/%s/stories/%s" % (WS, bad), 390)
        for page in (floor, own):
            panel(page, bad)
            if page.locator(".run-checks").count():
                fail("a list before any check was sent")

        post(bad, line("failure", "Building the change failed after 6 min with m: the checks did not pass", checks=[
            check("gofmt", "passed"), check("go vet", "failed", "passed", why="export.go:12: unreachable code"),
            check("error check", "not_reached", "failed", why="export.go:31: ignored error"),
            check("docs", "skipped"), check("coverage", "not_reached"),
            check("api lint", "failed", "failed", "failed", why="openapi.yaml: the export path has no summary"),
            check("go test", "failed", "failed", why=LONG)]))
        post(good, line("result", "Building the change, try 1 finished", checks=[
            check("gofmt", "passed"), check("go vet", "passed"), check("go test", "passed", "passed")]))
        post(none, line("result", "Building the change, try 1 finished"))

        look(floor, bad, "struggling-1400", 1400, STRUGGLING)
        look(own, bad, "struggling-story-390", 390, STRUGGLING)
        floor.close()
        own.close()
        for width in (1400, 390):
            page = open_page("/", width)
            if width == 390:
                look(page, bad, "struggling-390", width, STRUGGLING)
            look(page, good, "passed-%d" % width, width, ALL_PASSED)
            run = panel(page, none)
            if run.locator(".run-checks").count() or run.get_by_text("Checks", exact=True).count():
                fail("%d: a list with no checks sent" % width)
            if SHOTS:
                run.screenshot(path=os.path.join(SHOTS, "none-%d.png" % width))
            page.close()

        post(bad, line("stage", "Building the change, try 2", "build"))
        for width in (1400, 390):
            page = open_page("/", width)
            look(page, bad, "again-%d" % width, width, AGAIN)
            if SHOTS and width == 1400:
                page.screenshot(path=os.path.join(SHOTS, "floor-1400.png"), full_page=True)
            page.close()

        # The look is dark whatever the browser prefers: there is no light one.
        light = browser.new_context(timezone_id="UTC", color_scheme="light", storage_state=ctx.storage_state())
        page = open_page("/", 1400, light)
        look(page, bad, "again-light-preference", 1400, AGAIN)
        if errors:
            fail("page errors: %s" % errors)
        browser.close()
    print("ok: the run lists its checks")


if __name__ == "__main__":
    main()
