#!/usr/bin/env python3
"""A check that turned the tests down, painted at desktop and phone width (S-237).

Run against a throwaway stack with a program's token of its own: it replaces
that program's roster and makes the workspace "refused". Every name in the
fixture is invented.

    BACKPACK_URL=http://127.0.0.1:<port> BACKPACK_TOKEN=<token> \
        SHOTS=<folder> python3 deploy/playwright_refused.py

It holds the program's job stream open, so the run reads as running. The reason
is long and holds one unbroken path. SHOTS, when set, gets the screenshots;
BEFORE=1 takes them without checking, to show an older Backpack.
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
BEFORE = os.environ.get("BEFORE", "") != ""
WS = "refused"
REASON = ("no test covers an export of an empty board, and the two that claim to only check that the call "
          "returns, so they would pass with nothing written; see "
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


def line(agent, kind, text, stage=None):
    out = {"agent_id": agent, "kind": kind, "text": text}
    return dict(out, stage=stage, **{"try": 1}) if stage else out


def post(sid, *lines):
    api("POST", "/v1/workspaces/%s/stories/%s/stream" % (WS, sid), raw="".join(json.dumps(x) + "\n" for x in lines))


def move(sid, **change):
    api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid), change)


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token from `make token ACTOR=<name>`")
    api("PUT", "/v1/programs/staff", {"staff": [
        {"id": i, "name": n, "role": "agent", "model": "invented", "colour": "#6A38E0", "answers_chat": False}
        for i, n in (("planner", "Planner"), ("checker", "Test Checker"))]})
    api("POST", "/v1/workspaces", {"slug": WS, "name": "Refused"})
    sid = api("POST", "/v1/workspaces/%s/stories" % WS, {"title": "Export a board"})["id"]
    api("PATCH", "/v1/workspaces/%s/stories/%s" % (WS, sid), {"auto_build": True})
    move(sid, to="in_progress", take=True)

    # The program is connected while this stream is read.
    stream = request("GET", "/v1/workspaces/%s/jobs" % WS)
    threading.Thread(target=lambda: [None for _ in stream], daemon=True).start()

    write = [line("planner", "step", "claude is running the write_tests job on claude-opus-5-5"),
             line("planner", "result", "Wrote the tests in 3 min with claude-opus-5-5")]
    check = line("checker", "step", "claude is running the check_tests job on gpt-6.2-sol")

    with sync_playwright() as p:
        browser = p.chromium.launch()
        ctx = browser.new_context(timezone_id="UTC")
        errors = []

        def open_page(path, width):
            for old in ctx.pages:
                old.close()  # each holds a live feed; a browser allows six
            page = ctx.new_page()
            page.set_viewport_size({"width": width, "height": 900})
            page.on("pageerror", lambda e: errors.append(str(e)))
            page.goto(URL + path)
            return page

        sign = open_page("/sign-in", 1400)
        sign.fill("input[name=token]", TOKEN)
        sign.click("button[type=submit]")
        sign.wait_for_selector(".floor", state="attached")

        def panel(page, name, width, wants, results):
            """Checks the painted run panel, and shoots it."""
            run = page.locator('.run[data-run="%s/%s"]' % (WS, sid))
            run.wait_for(state="visible", timeout=10000)
            if not BEFORE:
                for want in wants:
                    run.get_by_text(want).first.wait_for(state="visible", timeout=5000)
                if page.evaluate("document.documentElement.scrollWidth") > width:
                    fail("%s: the page scrolls sideways" % name)
                box = run.bounding_box()
                for li in run.locator(".run-rows li").all():
                    cells = [c for c in (s.bounding_box() for s in li.locator("> span").all()) if c and c["width"]]
                    for i, a in enumerate(cells):
                        if a["x"] < box["x"] or a["x"] + a["width"] > box["x"] + box["width"] + 1:
                            fail("%s: a cell is painted outside the panel" % name)
                        for b in cells[i + 1:]:
                            if a["x"] < b["x"] + b["width"] and b["x"] < a["x"] + a["width"] and \
                                    a["y"] < b["y"] + b["height"] and b["y"] < a["y"] + a["height"]:
                                fail("%s: two cells of a row overlap" % name)
                got = []
                for span in run.locator(".run-result", has_text="Refused").all():
                    colour, over, warn = span.evaluate("""e => {
                        const probe = document.createElement('i');
                        probe.style.color = 'var(--warn)';
                        e.append(probe);
                        const warn = getComputedStyle(probe).color;
                        probe.remove();
                        return [getComputedStyle(e).color, e.scrollWidth - e.clientWidth, warn];
                    }""")
                    if colour != warn:
                        fail("%s: the refusal is painted %s, not the warning colour %s" % (name, colour, warn))
                    b = span.bounding_box()
                    if over > 1 or b["x"] + b["width"] > box["x"] + box["width"] + 1:
                        fail("%s: the reason runs past its box by %s" % (name, over))
                    got.append(span.inner_text())
                    print("%s: refusal %s, box %s" % (name, colour, b))
                if got != results:
                    fail("%s: the refusals read %r, not %r" % (name, got, results))
            if SHOTS:
                run.screenshot(path=os.path.join(SHOTS, name + ".png"))

        refused = "Refused: " + REASON + "."
        post(sid, *write, check,
             line("checker", "result", "Refused the tests in 2 min with gpt-6.2-sol: " + REASON))
        for width in (1400, 390):
            page = open_page("/", width)
            panel(page, "refused-%d" % width, width,
                  ["Checked the tests", "Nothing needs you", "Waiting for the next step"], [refused])
            desk = page.locator(".last-job", has_text="the tests for")
            if not BEFORE:
                desk.filter(has_text="Last: refused the tests for " + sid).wait_for(state="visible", timeout=5000)
            if SHOTS:
                desk.first.locator("xpath=..").screenshot(path=os.path.join(SHOTS, "desk-%d.png" % width))

        post(sid, *write, check)
        for width in (1400, 390):
            panel(open_page("/", width), "again-%d" % width, width,
                  ["Wrote the tests", "Checking the tests", "Nothing needs you"], [refused])

        post(sid, line("checker", "result", "Refused the tests in 40 s with gpt-6.2-sol"))
        move(sid, to="in_review")
        move(sid, to="merged")
        for width in (1400, 390):
            panel(open_page("/w/%s/stories/%s" % (WS, sid), width), "finished-%d" % width, width,
                  ["Merged", "Wrote the tests"], ["Refused", refused])
        if errors:
            fail("page errors: %s" % errors)
        browser.close()
    print("before shots taken" if BEFORE else "ok: a refused check says so, and why")


if __name__ == "__main__":
    main()
