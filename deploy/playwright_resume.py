#!/usr/bin/env python3
"""A paused story says so and is resumed from its run, painted (S-228).

Run against a throwaway stack with two tokens of its own: it replaces the
first program's roster, makes the workspace "holds" and leaves stories in
progress. Every name in the fixture is invented.

    BACKPACK_URL=http://127.0.0.1:<port> BACKPACK_TOKEN=<token> \
        BACKPACK_TOKEN_OTHER=<a second actor's token> \
        SHOTS=<folder> python3 deploy/playwright_resume.py

The first token is both the program and the person signed in ("you"). Pause is
pressed on a desk during a step, the step ends, and Resume is pressed on the
floor and on the story's page, at 1280 and 390 px, with no reload between.
SHOTS, when set, gets the screenshots.
"""
import json
import os
import sys
import threading
import urllib.request

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")
OTHER = os.environ.get("BACKPACK_TOKEN_OTHER", "")
SHOTS = os.environ.get("SHOTS", "")

WS = "holds"
jobs = {}  # the program's job list, as last streamed


def fail(msg):
    print("FAIL:", msg)
    sys.exit(1)


def api(method, path, body=None, ndjson=None, token=None):
    data, kind = None, "application/json"
    if ndjson is not None:
        data, kind = ndjson.encode(), "application/x-ndjson"
    elif body is not None:
        data = json.dumps(body).encode()
    req = urllib.request.Request(URL + path, data=data, method=method,
                                 headers={"Authorization": "Bearer " + (token or TOKEN), "Content-Type": kind})
    with urllib.request.urlopen(req, timeout=30) as res:
        raw = res.read()
        return json.loads(raw) if raw else None


def hold_jobs():
    """Keep the program connected and remember its latest job list."""
    req = urllib.request.Request(URL + "/v1/workspaces/%s/jobs" % WS,
                                 headers={"Authorization": "Bearer " + TOKEN})
    res = urllib.request.urlopen(req, timeout=600)

    def read():
        for raw in res:
            if raw.startswith(b"data: "):
                jobs.update({"instructions": []}, **json.loads(raw[6:]))

    threading.Thread(target=read, daemon=True).start()


def story_path(sid, rest=""):
    return "/v1/workspaces/%s/stories/%s%s" % (WS, sid, rest)


def post(sid, *lines):
    out = []
    for agent, kind, text in lines:
        line = {"agent_id": agent, "kind": kind, "text": text}
        if kind == "stage":
            line.update(stage="plan", **{"try": 1})
        out.append(json.dumps(line) + "\n")
    api("POST", story_path(sid, "/stream"), ndjson="".join(out))


def take(title):
    sid = api("POST", "/v1/workspaces/%s/stories" % WS, {"title": title})["id"]
    api("PATCH", story_path(sid), {"auto_build": True})
    api("POST", story_path(sid, "/status"), {"to": "in_progress", "take": True})
    return sid


def step(sid):
    post(sid, ("planner", "stage", "Planning the story, try 1"),
         ("planner", "step", "claude is running the write_tests job on claude-opus-5-5"),
         ("planner", "result", "Wrote the tests in 3 min with claude-opus-5-5"),
         ("checker", "step", "opencode is running the check_tests job on vendor/invented-model"))


def end(sid):
    post(sid, ("checker", "result", "Checked the tests in 4 min with invented-model"))


def acknowledge(sid):
    """The program takes the open pause or resume it was streamed."""
    for _ in range(100):
        for i in jobs.get("instructions") or []:
            if i["story"] == sid and i["kind"] in ("pause", "resume"):
                api("POST", story_path(sid, "/instruction/ack"), {"id": i["id"], "done": True})
                jobs["instructions"] = []
                return
        threading.Event().wait(0.1)
    fail("no pause or resume was streamed for " + sid)


def main():
    if not TOKEN or not OTHER:
        fail("set BACKPACK_TOKEN and BACKPACK_TOKEN_OTHER to two actors' tokens")
    api("PUT", "/v1/programs/staff", {"staff": [
        {"id": i, "name": n, "role": "agent", "model": "invented", "colour": "#6A38E0", "answers_chat": False}
        for i, n in (("planner", "Planner"), ("checker", "Test Checker"))]})
    api("POST", "/v1/workspaces", {"slug": WS, "name": "Holds"})
    hold_jobs()
    sid = take("Export a board as a spreadsheet, one sheet for each column of the board")
    step(sid)

    with sync_playwright() as p:
        browser = p.chromium.launch()
        errors = []

        def context(width, height, **kwargs):
            ctx = browser.new_context(viewport={"width": width, "height": height}, **kwargs)
            ctx.on("weberror", lambda e: errors.append(str(e.error)))
            sign = ctx.new_page()
            sign.goto(URL + "/sign-in")
            sign.fill("input[name=token]", TOKEN)
            sign.click("button[type=submit]")
            sign.wait_for_selector(".floor", state="attached")
            sign.close()
            return ctx

        def open_page(ctx, path):
            page = ctx.new_page()
            page.on("pageerror", lambda e: errors.append(str(e)))
            page.on("console", lambda m: m.type == "error" and errors.append(m.text))
            page.goto(URL + path)
            return page

        desk_ctx, phone_ctx = context(1280, 900), context(390, 844)
        floor, phone = open_page(desk_ctx, "/"), open_page(phone_ctx, "/")
        story_url = "/w/%s/stories/%s" % (WS, sid)
        story, story_phone = open_page(desk_ctx, story_url), open_page(phone_ctx, story_url)
        every = ((floor, 1280, "floor-1280"), (phone, 390, "floor-390"),
                 (story, 1280, "story-1280"), (story_phone, 390, "story-390"))

        def panel(page):
            return page.locator('.run[data-run="%s/%s"]' % (WS, sid))

        def says(page, text):
            panel(page).get_by_text(text).first.wait_for(state="visible", timeout=8000)

        def heading(page, want):
            page.wait_for_function(
                "want => document.querySelector('[data-run-sentence]').textContent === want", arg=want, timeout=8000)

        def resume(page):
            return panel(page).locator(".run-resume button")

        def painted(page, width, offered):
            """The panel's words and button are painted inside it, the page no wider."""
            wide = page.evaluate("document.documentElement.scrollWidth")
            if wide > width:
                fail("the page is %d wide at %d" % (wide, width))
            box = panel(page).bounding_box()
            parts = [".run-now", ".run-detail", ".run-need"] + ([".run-resume button"] if offered else [])
            if not offered and resume(page).count():
                fail("Resume is offered")
            for part in parts:
                for e in panel(page).locator(part).all():
                    b = e.bounding_box()
                    look = e.evaluate("e => { const c = getComputedStyle(e);"
                                      " return [c.display, c.visibility, c.opacity, e.scrollWidth - e.clientWidth] }")
                    if (b is None or look[0] == "none" or look[1] != "visible" or look[2] != "1" or look[3] > 1
                            or b["height"] < 10 or b["x"] < box["x"] - 1 or b["x"] + b["width"] > box["x"] + box["width"] + 1
                            or b["y"] < box["y"] - 1 or b["y"] + b["height"] > box["y"] + box["height"] + 1):
                        fail("%s is not painted inside its panel at %d: %r in %r, %r" % (part, width, b, box, look))
                    if part.endswith("button") and b["height"] < 44:
                        fail("Resume is %d high" % b["height"])

        def shot(name, page):
            if SHOTS:
                page.screenshot(path=os.path.join(SHOTS, name + ".png"), full_page=False)

        def look(name, offered):
            for page, width, where in every:
                painted(page, width, offered)
                panel(page).scroll_into_view_if_needed()
                shot("%s-%s" % (name, where), page)

        def pause_on_the_desk():
            floor.locator('.desk[data-agent="checker"] .desk-head').click()
            floor.locator('section.shoulder[data-agent="checker"] form[data-act="pause"] button').click()
            floor.wait_for_load_state()

        # Pause pressed on the checker's desk while it works.
        pause_on_the_desk()
        for page, _, _ in every:
            says(page, "Pausing after this step")
            says(page, "Paused by you")
        shot("0-pressed-on-the-desk", floor)
        if floor.locator("section.shoulder:not([hidden])").count():
            floor.locator("section.shoulder:not([hidden]) .shoulder-close").click()
        heading(floor, "1 story running, 1 paused by you")
        look("1-pausing", True)

        # The program takes the pause and the step ends: no desk holds the story.
        acknowledge(sid)
        end(sid)
        for page, _, _ in every:
            says(page, "The next step waits until you resume it.")
        for page in (floor, phone):
            heading(page, "1 story running, 1 paused by you")
        look("2-paused", True)

        # Resume from the run: the other open pages follow without a reload.
        resume(floor).click()
        floor.wait_for_load_state()
        if floor.url != URL + "/":
            fail("Resume on the floor went to " + floor.url)
        for page, _, _ in every:
            says(page, "Waiting for the next step")
            resume(page).wait_for(state="detached", timeout=8000)
        heading(phone, "1 story running, nothing needs you")
        look("3-resumed", False)

        # Paused again, resumed from the story page, which it stays on.
        acknowledge(sid)
        api("POST", story_path(sid, "/instruction"), {"kind": "pause"})
        acknowledge(sid)
        says(story, "Paused by you")
        says(story_phone, "Paused by you")
        # A page that cannot hear the change keeps the button: the stale press.
        stale_ctx = context(390, 844, java_script_enabled=False)
        stale = open_page(stale_ctx, "/")
        for page, width in ((story, 1280), (story_phone, 390)):
            if width == 390:
                api("POST", story_path(sid, "/instruction"), {"kind": "pause"})
                acknowledge(sid)
                says(page, "Paused by you")
            resume(page).click()
            page.wait_for_load_state()
            if page.url != URL + story_url:
                fail("Resume on the story page went to " + page.url)
            says(page, "Waiting for the next step")
            painted(page, width, False)
            shot("4-resumed-from-the-story-%d" % width, page)
            acknowledge(sid)
        resume(stale).click()
        stale.wait_for_load_state()
        alert = stale.get_by_role("alert")
        alert.wait_for(state="visible")
        if "Nothing was resumed: %s is not paused" % sid not in alert.inner_text():
            fail("the stale press says " + alert.inner_text())
        painted(stale, 390, False)
        shot("5-stale-press-390", stale)

        # Someone else paused it.
        api("POST", story_path(sid, "/instruction"), {"kind": "pause"}, token=OTHER)
        acknowledge(sid)
        for page, _, _ in every:
            says(page, "The next step waits until it is resumed.")
        heading(floor, "1 story running, 1 paused")
        look("6-paused-by-someone-else", True)
        api("POST", story_path(sid, "/instruction"), {"kind": "resume"})
        acknowledge(sid)
        for page, _, _ in every:
            resume(page).wait_for(state="detached", timeout=8000)

        # A question asked before the pause was confirmed stays first.
        step(sid)
        api("POST", story_path(sid, "/instruction"), {"kind": "pause"})
        api("POST", story_path(sid, "/question"), {"text": "Include closed stories?", "options": ["Leave them out", "Include them"]})
        for page, _, _ in every:
            says(page, "Waiting for your answer")
            says(page, "You also asked to pause it.")
        heading(floor, "1 story running, 1 needs your answer")
        look("7-question", False)

        if errors:
            fail("the pages raised errors: %r" % errors)
        browser.close()
    print("ok: a paused story says so and is resumed from its run, at desktop and phone width")


if __name__ == "__main__":
    main()
