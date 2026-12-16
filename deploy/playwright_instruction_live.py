#!/usr/bin/env python3
"""Instructions reaching the floor live, and the program answering them (S-114).

Run against a stack that is up (make up) with a token from
`make token ACTOR=<name>`:

    BACKPACK_URL=http://127.0.0.1:8780 BACKPACK_TOKEN=<token> \
        python3 deploy/playwright_instruction_live.py

It signs in and opens the floor, then drives a story's desk panel through the
whole instruction round: a nudge posted through the panel's own form shows as
sent; the holding program acknowledges it done through the API and the panel
shows the outcome without a reload; a pause posted through the form is replaced
by a resume posted through the API, and the pause line disappears live; and an
ack of a stale instruction id is refused without disturbing the panel.

The script sets its own fixture so it does not touch real work: it replaces
the calling program's roster with one test agent, creates (or reuses) the
workspace `pw-instr-live`, adds a story there, takes it and posts one work
line so the story lands on the desk. Give it a dedicated token
(`make token ACTOR=playwright-instr-live`): replacing the roster only
affects the token's own program. When the run finishes the story is closed; a
run cut short can leave it in progress.
"""
import json
import os
import sys
import urllib.error
import urllib.request

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")

WS = "pw-instr-live"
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


def first_job_list():
    """The first jobs event off the holding program's feed, parsed."""
    req = urllib.request.Request(URL + "/v1/workspaces/%s/jobs" % WS)
    req.add_header("Authorization", "Bearer " + TOKEN)
    try:
        with urllib.request.urlopen(req, timeout=10) as resp:
            for raw in resp:
                line = raw.decode().strip()
                if line.startswith("data: "):
                    return json.loads(line[len("data: "):])
    except OSError as e:
        fail("reading the jobs feed: %s" % e)
    fail("the jobs feed sent no event")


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
    status, _ = api("POST", "/v1/workspaces", {"slug": WS, "name": "Playwright instructions live"})
    if status not in (201, 409):  # 409: a previous run left it; reuse it
        fail("creating the workspace answered %d, want 201" % status)
    status, story = api("POST", "/v1/workspaces/%s/stories" % WS, {"title": "Instructed live"})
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

    # One work line: it gives the agent a heartbeat, and the heartbeat is what
    # puts the story on its desk. Without it the desk rests and the panel
    # never renders.
    status, _ = api("POST", "/v1/workspaces/%s/stories/%s/stream" % (WS, sid),
                    ndjson='{"agent_id": "%s", "kind": "step", "text": "Read the plan"}\n' % AGENT)
    if status != 204:
        fail("posting the first line answered %d, want 204" % status)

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
            panel = 'section.shoulder[data-agent="%s"]' % AGENT
            page.wait_for_selector(desk, timeout=5000)

            def open_panel():
                """Open the desk's panel and give its subscription a moment."""
                page.click(desk + " .heard")
                page.wait_for_function(
                    """(sel) => {
                        const s = document.querySelector(sel);
                        return s !== null && !s.hidden;
                    }""",
                    arg=panel, timeout=5000)
                page.wait_for_timeout(1000)  # the panel's subscription to the story

            def post_form(button):
                """Submit one of the panel's instruction forms: the page
                reloads to the floor and the panel closes with it."""
                with page.expect_navigation(wait_until="load"):
                    page.click(button)
                page.wait_for_selector(desk, timeout=5000)
                open_panel()

            def wait_instr(js, what, extra=()):
                """Wait for the open panel to show (or not show) something,
                without any reload having happened. The checks' JS takes the
                panel selector as an array's first element (and any extra
                values after it), so the argument must be an array: a bare
                string would destructure into single characters."""
                page.wait_for_function(js, arg=[panel, *extra], timeout=5000)
                if page.url != URL + "/":
                    fail("the page navigated away while the panel updated")
                print("ok:", what)

            # 1. A nudge posted through the panel's own form shows as sent.
            open_panel()
            nudge_text = "wrap up soon"
            page.fill(panel + ' input[name=text]', nudge_text)
            post_form(panel + ' button[name=kind][value=nudge]')
            wait_instr(
                """([sel, t]) => {
                    const s = document.querySelector(sel);
                    const rows = s ? s.querySelectorAll(".shoulder-instructions .instr-nudge") : [];
                    return rows.length === 1 && (rows[0].textContent || "").includes(t);
                }""",
                "the nudge posted from the form shows as sent", [nudge_text])

            # 2. The holding program acknowledges it done through the API, and
            # the open panel shows the outcome live, without a reload.
            feed = first_job_list()
            nid = ""
            for i in feed.get("instructions", []):
                if i.get("story") == sid and i.get("kind") == "nudge":
                    nid = i["id"]
            if not nid:
                fail("the jobs feed carries no open nudge for the story")
            status, _ = api("POST", "/v1/workspaces/%s/stories/%s/instruction/ack" % (WS, sid),
                            {"id": nid, "done": True})
            if status != 204:
                fail("acknowledging the nudge answered %d, want 204" % status)
            wait_instr(
                """([sel]) => {
                    const s = document.querySelector(sel);
                    const nudge = s ? s.querySelectorAll(".shoulder-instructions .instr-nudge") : [];
                    const out = s ? s.querySelectorAll(".shoulder-instructions .instr-outcome") : [];
                    return nudge.length === 0 && out.length === 1 &&
                        (out[0].textContent || "").includes("nudge done");
                }""",
                "the acknowledged nudge shows done live")

            # 3. A pause posted through the form, then a resume posted through
            # the API: the pause line is replaced live, no reload needed.
            post_form(panel + ' button[name=kind][value=pause]')
            wait_instr(
                """([sel]) => {
                    const s = document.querySelector(sel);
                    return s ? s.querySelectorAll(".shoulder-instructions .instr-pause").length === 1 : false;
                }""",
                "the pause posted from the form shows as sent")
            status, _ = api("POST", "/v1/workspaces/%s/stories/%s/instruction" % (WS, sid),
                            {"kind": "resume"})
            if status != 200:
                fail("posting the resume answered %d, want 200" % status)
            wait_instr(
                """([sel]) => {
                    const s = document.querySelector(sel);
                    const pause = s ? s.querySelectorAll(".shoulder-instructions .instr-pause") : [];
                    const resume = s ? s.querySelectorAll(".shoulder-instructions .instr-resume") : [];
                    return pause.length === 0 && resume.length === 1;
                }""",
                "the API's resume replaced the open pause live")

            # 4. A stale ack is refused, and nothing breaks on the panel: the
            # acknowledged nudge cannot be acknowledged a second time.
            status, _ = api("POST", "/v1/workspaces/%s/stories/%s/instruction/ack" % (WS, sid),
                            {"id": nid, "done": True})
            if status != 409:
                fail("acking the stale instruction answered %d, want 409" % status)
            wait_instr(
                """([sel]) => {
                    const s = document.querySelector(sel);
                    return s ? s.querySelectorAll(".shoulder-instructions .instr-resume").length === 1 : false;
                }""",
                "the stale ack changed nothing on the panel")
            browser.close()
    finally:
        # Best effort: close the story so a finished run leaves the backlog
        # clean. A run cut short can leave it in progress.
        try:
            api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid),
                {"to": "closed", "reason": "the instruction live run is done"})
        except OSError:
            pass  # the stack is out of reach; the run's own verdict stands
    print("ok: instructions reach the panel live and the program's answers show")


if __name__ == "__main__":
    main()