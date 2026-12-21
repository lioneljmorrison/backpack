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
        # Over the shoulder: a desk opens its panel on a click and is
        # lifted while it is open, and the open panel paints as a side
        # drawer docked to the window's right edge — full height, over the
        # desks, the desk grid still painting to its left, the page not
        # growing. It shuts by the close button, by Escape, and by the desk
        # toggle again. An empty board has no panels.
        def display_of(sel):
            return page.evaluate(
                "(sel) => getComputedStyle(document.querySelector(sel)).display", sel
            )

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
            sel = "section.shoulder[data-agent='%s']" % agent
            desk = ".desk[data-agent='%s']" % agent
            before_h = page.evaluate("document.documentElement.scrollHeight")
            page.click(desk + " .heard")
            if not page.locator(sel).is_visible():
                fail("clicking the desk did not open its panel")
            if "selected" not in (page.get_attribute(desk, "class") or ""):
                fail("the chosen desk is not lifted")
            # The painted geometry of the open drawer: computed styles and
            # the bounding box, never the attribute.
            geo = page.evaluate(
                """(sel) => {
                    const s = document.querySelector(sel);
                    const r = s.getBoundingClientRect();
                    const f = document.querySelector('.floor').getBoundingClientRect();
                    return { pos: getComputedStyle(s).position,
                             right: r.right, width: r.width, height: r.height,
                             floorRight: f.right,
                             scrollH: document.documentElement.scrollHeight };
                }""",
                sel,
            )
            if geo["pos"] != "fixed":
                fail("the open panel is not docked to the window: position is %s" % geo["pos"])
            if (
                abs(geo["right"] - 1280) > 1
                or abs(geo["width"] - 360) > 1
                or abs(geo["height"] - 900) > 1
            ):
                fail(
                    "the open panel paints at right=%s width=%s height=%s, "
                    "not the window's right edge, 360px wide and full height"
                    % (geo["right"], geo["width"], geo["height"])
                )
            if geo["floorRight"] > geo["right"] + 1:
                fail("the desk grid does not paint to the drawer's left")
            if geo["scrollH"] > before_h + 1:
                fail("opening the panel grew the page by %dpx" % (geo["scrollH"] - before_h))
            # The close button shuts the drawer.
            page.click(sel + " .shoulder-close")
            if display_of(sel) != "none":
                fail("the close button did not shut the drawer")
            # Escape shuts it, with the desk panel open it goes first.
            page.click(desk + " .heard")
            page.keyboard.press("Escape")
            if display_of(sel) != "none":
                fail("Escape did not shut the open drawer")
            # Clicking the open desk again toggles it: reopen, then shut.
            page.click(desk + " .heard")
            if display_of(sel) == "none":
                fail("clicking the desk did not reopen its panel")
            page.click(desk + " .heard")
            if display_of(sel) != "none":
                fail("clicking the open desk again did not toggle it shut")
        # Phone width: the page must not be wider than the viewport, and
        # the open panel is a full-width sheet spanning the window.
        page.set_viewport_size({"width": 390, "height": 844})
        page.wait_for_timeout(300)
        overflow = page.evaluate(
            "document.documentElement.scrollWidth - document.documentElement.clientWidth"
        )
        if overflow > 1:
            fail("the page overflows %dpx at phone width" % overflow)
        if page.locator("section.shoulder").count() > 0:
            agent = page.get_attribute("section.shoulder", "data-agent")
            desk = ".desk[data-agent='%s']" % agent
            page.click(desk + " .heard")
            if not page.locator("section.shoulder[data-agent='%s']" % agent).is_visible():
                fail("clicking the desk did not open its panel at phone width")
            span = page.evaluate(
                """(sel) => { const r = document.querySelector(sel).getBoundingClientRect();
                       return [r.left, r.right, r.width]; }""",
                "section.shoulder[data-agent='%s']" % agent,
            )
            if abs(span[0]) > 1 or abs(span[1] - 390) > 1 or abs(span[2] - 390) > 1:
                fail("the open panel does not span the window at phone width: %s" % span)
            page.click("section.shoulder[data-agent='%s'] .shoulder-close" % agent)
        browser.close()
    print("ok: the floor at desktop and phone width")


if __name__ == "__main__":
    main()