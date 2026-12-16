#!/usr/bin/env python3
"""The floor updating live on the running stack (S-132).

Run against a stack that is up (make up) with a token from
`make token ACTOR=<name>`:

    BACKPACK_URL=http://127.0.0.1:8780 BACKPACK_TOKEN=<token> \
        python3 deploy/playwright_floor_live.py

It signs in and opens the floor, then posts work lines through the API and
checks the agent's desk changes without a reload: the line lands on the desk,
its dot turns green, and the story it holds is named. It then reloads, opens
the desk's panel, and checks the panel updates live too: a third line lands
in the open panel without a reload.

The script sets its own fixture so it does not touch real work: it replaces
the calling program's roster with one test agent, creates (or reuses) the
workspace `pw-floor-live`, adds a story there, takes it and posts its lines.
Give it a dedicated token (`make token ACTOR=playwright-floor-live`):
replacing the roster only affects the token's own program. When the run
finishes the story is closed; a run cut short can leave it in progress.
"""
import json
import os
import sys
import urllib.error
import urllib.request

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")

WS = "pw-floor-live"
AGENT = "pw1"
AGENT_NAME = "Playwright One"


def fail(msg):
    print("FAIL:", msg)
    sys.exit(1)


def api(method, path, body=None, ndjson=None):
    """One /v1 call with the token; answers the status and the parsed body."""
    req = urllib.request.Request(URL + path, method=method)
    req.add_header("Authorization", "Bearer " + TOKEN)
    data = None
    if ndjson is not None:
        data = ndjson.encode()
        req.add_header("Content-Type", "application/x-ndjson")
    elif body is not None:
        data = json.dumps(body).encode()
        req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, data) as resp:
            raw = resp.read()
            return resp.status, json.loads(raw) if raw else None
    except urllib.error.HTTPError as e:
        return e.code, None


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token from `make token ACTOR=<name>`")

    # The fixture: the calling program's own roster, and a workspace of its
    # own with a story it holds. The API's Agent schema requires all six
    # fields; the colour is a six-digit hex so the floor's own validation
    # accepts it on the desk.
    status, _ = api("PUT", "/v1/programs/staff",
                    {"staff": [{"id": AGENT, "name": AGENT_NAME, "role": "agent",
                                "model": "pw-model", "colour": "#6A38E0",
                                "answers_chat": False}]})
    if status != 204:
        fail("setting the test roster answered %d, want 204" % status)
    status, _ = api("POST", "/v1/workspaces", {"slug": WS, "name": "Playwright floor live"})
    if status not in (201, 409):  # 409: a previous run left it; reuse it
        fail("creating the workspace answered %d, want 201" % status)
    status, story = api("POST", "/v1/workspaces/%s/stories" % WS, {"title": "Watched live"})
    if status != 201:
        fail("adding the story answered %d, want 201" % status)
    sid = story["id"]
    status, _ = api("PATCH", "/v1/workspaces/%s/stories/%s" % (WS, sid), {"auto_build": True})
    if status != 200:
        fail("marking the story answered %d, want 200" % status)
    status, _ = api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid),
                    {"to": "in_progress", "take": True})
    if status != 200:
        fail("taking the story answered %d, want 200" % status)

    try:
        with sync_playwright() as p:
            browser = p.chromium.launch()
            page = browser.new_page(viewport={"width": 1280, "height": 900})
            page.goto(URL + "/sign-in")
            page.fill("input[name=token]", TOKEN)
            page.click("button[type=submit]")
            # "load", not "networkidle": the floor holds an open feed
            # connection, so the network never goes idle there.
            page.wait_for_load_state("load")
            if page.url == URL + "/sign-in":
                fail("still on the sign-in page after signing in")
            page.goto(URL + "/")
            desk = '.desk[data-agent="%s"]' % AGENT
            page.wait_for_selector(desk, timeout=5000)

            def wait_line(text):
                """Wait for the desk's line to land, without any reload."""
                page.wait_for_function(
                    """([sel, t]) => {
                        const d = document.querySelector(sel + " .line");
                        return d !== null && d.textContent === t;
                    }""",
                    arg=[desk, text], timeout=5000)
                if page.url != URL + "/":
                    fail("the page navigated away while the desk updated")

            # A kept line lands on the desk: the line, the green dot, the
            # story by name.
            status, _ = api("POST", "/v1/workspaces/%s/stories/%s/stream" % (WS, sid),
                            ndjson='{"agent_id": "%s", "kind": "step", "text": "Read the plan"}\n' % AGENT)
            if status != 204:
                fail("posting the first line answered %d, want 204" % status)
            wait_line("Read the plan")
            dot = page.get_attribute(desk + " .dot", "class") or ""
            if "live" not in dot.split():
                fail("a fresh line shows no green dot, the dot is %r" % dot)
            story_text = page.text_content(desk + " .desk-story") or ""
            if "Watched live" not in story_text:
                fail("the desk does not name the story: %r" % story_text)

            # A second line changes the desk again, still without a reload.
            status, _ = api("POST", "/v1/workspaces/%s/stories/%s/stream" % (WS, sid),
                            ndjson='{"agent_id": "%s", "kind": "step", "text": "Wrote the tests"}\n' % AGENT)
            if status != 204:
                fail("posting the second line answered %d, want 204" % status)
            wait_line("Wrote the tests")

            # The panel updates live too. The page is reloaded first, so the
            # panel renders with the two lines above to append to, and the
            # subscription the opening click makes is given a moment to land
            # before the third line is posted.
            page.goto(URL + "/")
            page.wait_for_selector(desk, timeout=5000)
            panel = 'section.shoulder[data-agent="%s"]' % AGENT
            page.click(desk + " .heard")
            last_panel_line = """([sel, t]) => {
                const s = document.querySelector(sel);
                if (!s || s.hidden) return false;
                const lines = s.querySelectorAll(".shoulder-lines .wl");
                return lines.length > 0 && (lines[lines.length - 1].textContent || "").includes(t);
            }"""
            page.wait_for_function(last_panel_line, arg=[panel, "Wrote the tests"], timeout=5000)
            page.wait_for_timeout(1000)  # the panel's subscription to the story's lines
            status, _ = api("POST", "/v1/workspaces/%s/stories/%s/stream" % (WS, sid),
                            ndjson='{"agent_id": "%s", "kind": "step", "text": "Ran the gates"}\n' % AGENT)
            if status != 204:
                fail("posting the third line answered %d, want 204" % status)
            page.wait_for_function(last_panel_line, arg=[panel, "Ran the gates"], timeout=5000)
            browser.close()
    finally:
        # Best effort: close the story so a finished run leaves the backlog
        # clean. A run cut short can leave it in progress.
        try:
            api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid),
                {"to": "closed", "reason": "the floor live run is done"})
        except OSError:
            pass  # the stack is out of reach; the run's own verdict stands
    print("ok: the floor and its open panel update live as a line is posted")


if __name__ == "__main__":
    main()