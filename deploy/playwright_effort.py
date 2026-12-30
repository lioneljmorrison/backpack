#!/usr/bin/env python3
"""A story's effort shows wherever a person approves or picks it (S-196).

Run against a stack that is up (make up) with a token from
`make token ACTOR=playwright-effort`:

    BACKPACK_URL=http://127.0.0.1:8780 BACKPACK_TOKEN=<token> \
        SHOTS=<folder for screenshots> python3 deploy/playwright_effort.py

At 1280x900 and 390x844 it paints the board (the approval form and the
cards), a story page, the phase page, the desk and the add form, and checks:

- each number is painted and reads "Effort n"; 8 and 13 also say "should be
  split" and are painted in the warning colour;
- a story with no number paints no effort tag at all;
- the tag stays inside its card or row, the title stays inside too, and no
  page scrolls sideways;
- the add form and the story page's form set the number, and the story
  page's clears it.

It makes its own workspace, `pw-effort`, with invented stories, and closes
whatever a previous run left in it.
"""
import json
import os
import sys
import urllib.error
import urllib.request

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")
SHOTS = os.environ.get("SHOTS", "")

WS = "pw-effort"
SPLIT = ", should be split"
SIZES = {"desktop": {"width": 1280, "height": 900},
         "phone": {"width": 390, "height": 844}}


def fail(msg):
    print("FAIL:", msg)
    sys.exit(1)


def call(path, body, method="POST", accept="application/json"):
    req = urllib.request.Request(URL + path, method=method,
                                 data=None if body is None else json.dumps(body).encode())
    req.add_header("Authorization", "Bearer " + TOKEN)
    req.add_header("Content-Type", "application/json")
    req.add_header("Accept", accept)
    try:
        with urllib.request.urlopen(req) as resp:
            return resp.status, resp.read().decode()
    except urllib.error.HTTPError as e:
        return e.code, ""


def mcp(tool, arguments):
    """A proposed story is made over MCP; the HTTP API's go to the backlog."""
    status, raw = call("/mcp", {"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                                "params": {"name": tool, "arguments": arguments}},
                       accept="application/json, text/event-stream")
    data = [ln[len("data: "):] for ln in raw.splitlines() if ln.startswith("data: ")]
    result = json.loads(data[-1]).get("result") or {} if data else {}
    if status != 200 or not result or result.get("isError"):
        fail("the MCP call to %s was refused: %s %s" % (tool, status, raw))
    return json.loads(result["content"][0]["text"])


def fixture():
    status, _ = call("/v1/workspaces", {"slug": WS, "name": "Playwright effort"})
    if status not in (201, 409):
        fail("creating the workspace answered %d" % status)
    _, raw = call("/v1/workspaces/%s/stories" % WS, None, method="GET")
    for st in json.loads(raw).get("stories", []):
        if st.get("status") != "closed":
            call("/v1/workspaces/%s/stories/%s/status" % (WS, st["id"]),
                 {"to": "closed", "reason": "the pw-effort run resets its board"})
    _, raw = call("/v1/workspaces/%s/phases" % WS, None, method="GET")
    phases = [p["number"] for p in json.loads(raw).get("phases", [])]
    if not phases:
        status, raw = call("/v1/workspaces/%s/phases" % WS, {"title": "Invented garden phase"})
        if status != 201:
            fail("adding the phase answered %d" % status)
        phases = [json.loads(raw)["number"]]

    def proposed(title, **extra):
        extra.update(workspace=WS, title=title, reasoning="an invented fixture")
        return mcp("add_story", extra)["id"]

    def backlog(title, **extra):
        extra["title"] = title
        status, raw = call("/v1/workspaces/%s/stories" % WS, extra)
        if status != 201:
            fail("adding %r answered %d" % (title, status))
        return json.loads(raw)["id"]

    stories = {
        "big": proposed("Invented: rebuild the whole greenhouse, its watering lines "
                        "and the seed catalogue in one go", effort=13, kind="bug"),
        "eight": proposed("Invented: repaint the garden shed", effort=8),
        "none": proposed("Invented: label the seed jars"),
        "phased": proposed("Invented: dig the first flower bed", effort=3, phase=phases[0]),
        "ready": backlog("Invented: order more compost", effort=5, phase=phases[0]),
        "bare": backlog("Invented: sweep the path"),
    }
    return stories, phases[0]


def want_text(n):
    return "Effort %d%s" % (n, SPLIT if n >= 8 else "")


def within(inner, outer, what):
    a, b = inner.bounding_box(), outer.bounding_box()
    if not a or not b or a["width"] <= 0 or a["height"] <= 0:
        fail(what + " is not painted")
    if a["x"] < b["x"] - 0.5 or a["x"] + a["width"] > b["x"] + b["width"] + 0.5:
        fail("%s paints outside its box: %s in %s" % (what, a, b))


def tag(box, n, what, title=None):
    """The one effort tag in box reads right, is painted inside it, and (for
    n None) is not there at all."""
    tags = box.locator(".tag.effort")
    if n is None:
        if tags.count() != 0 or "Effort" in box.inner_text():
            fail(what + " shows an effort for a story with none")
        return
    if tags.count() != 1:
        fail("%s has %d effort tags" % (what, tags.count()))
    if not tags.is_visible() or tags.inner_text().strip() != want_text(n):
        fail("%s reads %r, want %r" % (what, tags.inner_text(), want_text(n)))
    within(tags, box, what + "'s effort")
    if title is not None:
        within(title, box, what + "'s title")


def colour(loc):
    return loc.evaluate("e => getComputedStyle(e).color")


def settle(page, path, name, width):
    page.goto(URL + path)
    page.wait_for_load_state("load")
    no_sideways(page, "%s at %s" % (path, width))
    if SHOTS:
        page.screenshot(path=os.path.join(SHOTS, "%s-%s.png" % (name, width)), full_page=True)


def no_sideways(page, what):
    over = page.evaluate("document.documentElement.scrollWidth - document.documentElement.clientWidth")
    if over > 0:
        fail("%s scrolls sideways by %dpx" % (what, over))


def drive(page, width, stories, phase):
    base = "/w/" + WS
    number = {"big": 13, "eight": 8, "none": None, "phased": 3, "ready": 5, "bare": None}

    settle(page, base, "board", width)
    for key, sid in stories.items():
        card = page.locator('.board .card[data-id="%s"]' % sid)
        tag(card, number[key], "%s's card at %s" % (sid, width), card.locator(".card-title"))
    for key in ("big", "eight", "none", "phased"):
        row = page.locator('#approve label.row:has(input[value="%s"])' % stories[key])
        tag(row, number[key], "%s's approval row at %s" % (stories[key], width))
    big = page.locator('.board .card[data-id="%s"] .tag.effort' % stories["big"])
    small = page.locator('.board .card[data-id="%s"] .tag.effort' % stories["ready"])
    if colour(big) == colour(small):
        fail("13 is painted the same colour as 5")

    settle(page, base + "/stories/" + stories["big"], "story", width)
    tag(page.locator("main > .tags"), 13, "the story page at " + width)

    settle(page, "%s/phases/%d" % (base, phase), "phase", width)
    approval = page.locator('form[action$="/approve"]')
    for key in ("phased", "ready"):
        row = approval.locator('p.row:has(input[value="%s"])' % stories[key])
        tag(row, number[key], "%s's phase approval row at %s" % (stories[key], width))
        left = page.locator('.list a.row[href$="/stories/%s"]' % stories[key])
        tag(left, number[key], "%s's what-is-left row at %s" % (stories[key], width))
    for key in ("big", "none"):
        row = page.locator('label.row:has(input[value="%s"])' % stories[key])
        tag(row, number[key], "%s's add-stories row at %s" % (stories[key], width))

    settle(page, "/desk", "desk", width)
    for key in ("big", "eight", "none"):
        item = page.locator('.desk-item:has(a[href="%s#approve"] .id:text-is("%s"))'
                            % (base, stories[key]))
        tag(item, number[key], "%s's desk entry at %s" % (stories[key], width))

    # The add form sets a number, and the story page's form clears and sets it.
    settle(page, base + "/stories/new", "new", width)
    options = page.locator('select[name="effort"] option').all_inner_texts()
    if options != ["None", "1", "2", "3", "5", "8", "13"]:
        fail("the add form offers %s" % options)
    page.fill('input[name="title"]', "Invented: water the tomatoes (%s)" % width)
    page.select_option('select[name="effort"]', "2")
    page.click('button:has-text("Add to the backlog")')
    page.wait_for_load_state("load")
    tags = page.locator("main > .tags")
    tag(tags, 2, "the added story at " + width)
    for value, n in (("", None), ("8", 8)):
        page.select_option('form[action$="/effort"] select', value)
        page.click('form[action$="/effort"] button')
        page.wait_for_load_state("load")
        tag(tags, n, "the story after choosing %r at %s" % (value, width))
        if page.locator('form[action$="/effort"] select').input_value() != value:
            fail("the form does not show the saved choice %r" % value)
        no_sideways(page, "the story page at " + width)
        if SHOTS:
            page.screenshot(path=os.path.join(SHOTS, "story-saved-%s-%s.png" % (n or "none", width)))


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN")
    with sync_playwright() as p:
        browser = p.chromium.launch()
        for width, size in SIZES.items():
            stories, phase = fixture()
            context = browser.new_context(viewport=size)
            page = context.new_page()
            page.goto(URL + "/sign-in")
            page.fill('input[name="token"]', TOKEN)
            page.click('button[type="submit"]')
            page.wait_for_load_state("load")
            drive(page, width, stories, phase)
            context.close()
            print("ok:", width)
        browser.close()
    print("PASS")


if __name__ == "__main__":
    main()
