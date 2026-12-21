#!/usr/bin/env python3
"""The floor on the running stack, at desktop and phone width (S-131).

Run against a stack that is up (make up) with a token from
`make token ACTOR=<name>`:

    BACKPACK_URL=http://127.0.0.1:8780 BACKPACK_TOKEN=<token> \
        python3 deploy/playwright_floor.py

It signs in, then checks the home page is the floor: a desk per agent, the
dark look, a desk's panel opening on a click, and no page wider than the
viewport at phone width.
"""
import os
import sys

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")


def fail(msg):
    print("FAIL:", msg)
    sys.exit(1)


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token from `make token ACTOR=<name>`")
    with sync_playwright() as p:
        browser = p.chromium.launch()
        page = browser.new_page(viewport={"width": 1280, "height": 900})
        page.goto(URL + "/sign-in")
        page.fill("input[name=token]", TOKEN)
        page.click("button[type=submit]")
        # "load", not "networkidle": the floor holds an open feed connection,
        # so the network never goes idle there.
        page.wait_for_load_state("load")
        if page.url == URL + "/sign-in":
            fail("still on the sign-in page after signing in")
        page.wait_for_selector("h1", timeout=5000)
        title = page.text_content("h1") or ""
        if "floor" not in title.lower():
            fail("the home page is not the floor: h1 is %r" % title)
        # The dark look: every page carries the shared class.
        if "hq" not in (page.get_attribute("body", "class") or "").split():
            fail("the body lacks the hq class")
        desks = page.locator(".desk").count()
        if desks == 0:
            # An empty board has no agents; the page must still say so.
            body = page.text_content("main") or ""
            if "No agents yet" not in body:
                fail("no desks and no empty message")
        # The workspace list stays a link away.
        if page.locator("a[href='/workspaces']").count() == 0:
            fail("the header lacks the link to the workspace list")
        # Over the shoulder: a desk that holds a story opens its panel on a
        # click and is lifted while it is open. An empty board has no panels.
        if page.locator("section.shoulder").count() > 0:
            # Painted layer, not the attribute: a hidden section must not
            # paint. An author-set display on .shoulder beats the browser's
            # [hidden] rule and stacks every panel down the page, while
            # attribute checks pass on a page that paints them all.
            painted_hidden = page.evaluate(
                """() => [...document.querySelectorAll('section.shoulder[hidden]')]
                        .filter(s => s.getBoundingClientRect().height > 0).length"""
            )
            if painted_hidden:
                fail("%d hidden shoulder sections paint on the floor" % painted_hidden)
            agent = page.get_attribute("section.shoulder", "data-agent")
            desk = ".desk[data-agent='%s']" % agent
            page.click(desk + " .heard")
            if not page.locator("section.shoulder[data-agent='%s']" % agent).is_visible():
                fail("clicking the desk did not open its panel")
            if "selected" not in (page.get_attribute(desk, "class") or ""):
                fail("the chosen desk is not lifted")
        # Phone width, panel open: the page must not be wider than the
        # viewport — the panel's lines scroll inside it.
        page.set_viewport_size({"width": 390, "height": 844})
        page.wait_for_timeout(300)
        overflow = page.evaluate(
            "document.documentElement.scrollWidth - document.documentElement.clientWidth"
        )
        if overflow > 1:
            fail("the page overflows %dpx at phone width" % overflow)
        browser.close()
    print("ok: the floor at desktop and phone width")


if __name__ == "__main__":
    main()