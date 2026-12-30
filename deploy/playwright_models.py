#!/usr/bin/env python3
"""The models page, painted at desktop and phone width (S-190).

Run against a throwaway stack with a token of its own: the run sends its own
scorecard, which replaces that token's whole list, and it expects no other
program to have sent one. Every name in the fixture is invented.

    BACKPACK_URL=http://127.0.0.1:<port> BACKPACK_TOKEN=<token> \
        SHOTS=<folder> python3 deploy/playwright_models.py

It checks what a browser paints: at 1280 px one line per model with its label
at the left, the bar filled to its share, green when asked first and red when
asked last; at 390 px model and label on one line with the bar and details
under them; the fold closed at first; a very long model name wrapping inside
its row; and no sideways scrolling at either width. SHOTS, when set, gets the
screenshots.
"""
import json
import os
import sys
import urllib.request

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")
SHOTS = os.environ.get("SHOTS", "")

GOOD = "rgb(45, 212, 191)"  # --good #2dd4bf
BAD = "rgb(255, 122, 107)"  # --bad #ff7a6b
EMPTY = "No program has sent its scorecard yet."
LONG = "vendor/" + "model-with-a-very-long-name-" * 4 + "x" * 76 + ":free"  # 200, the most


def fail(msg):
    print("FAIL:", msg)
    sys.exit(1)


def row(job, source, model, recent=(0, 0), group="ok", in_use=True, seconds=0.0):
    usable, tries = recent
    return {
        "job": job, "source": source, "model": model,
        "usable": usable, "tries": tries,
        "recent_usable": usable, "recent_tries": tries,
        "average_seconds": seconds,
        "last_used": "2026-12-29T08:00:00Z" if tries else "",
        "group": group, "in_use": in_use,
    }


SCORES = [
    row("write_tests", "service-a", "model-a", (10, 10), seconds=240),
    row("write_tests", "service-b", "vendor/model-b", (3, 4), seconds=30),
    row("write_tests", "service-c", "model-old", (1, 3), "unreliable", False, 600),
    row("write_tests", "service-c", "model-older", (2, 2), "ok", False, 55),
    row("check_tests", "service-a", "model-a"),
    row("check_tests", "service-c-free", "vendor/model-c:free", group="unproven"),
    row("check_tests", "service-b", "vendor/model-b", (1, 1), seconds=54),
    row("check_tests", "service-d-free", "vendor/model-d-free", (0, 10), "unreliable", seconds=540),
    row("check_tests", "service-e-free", LONG, (1, 4), "unreliable", seconds=57),
    row("build", "service-a", "model-a", (7, 9), "", seconds=400),
    row("build", "service-b", "vendor/model-b", (2, 10), "", seconds=700),
    row("decide", "service-a", "model-old", (2, 3), in_use=False, seconds=12),
    row("an_unknown_job_with_a_very_long_name_xyz", "service-a", "<b>odd & \"model\"", (1, 2), seconds=8),
]

# Every visible row's cells and bar, as painted.
ROWS_JS = """() => [...document.querySelectorAll('.score-row')]
    .filter(r => r.checkVisibility())
    .map(r => {
        const box = e => { const b = e.getBoundingClientRect();
            return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
        const q = s => r.querySelector(s);
        const bar = q('.score-bar'), fill = q('.score-bar span'), when = q('.score-when');
        return {
            job: r.closest('.score-job').querySelector('h2').textContent,
            name: q('.score-model strong').textContent,
            label: when.textContent.trim(), labelColor: getComputedStyle(when).color,
            row: box(r), when: box(when), model: box(q('.score-model')),
            hit: box(q('.score-hit')), rest: box(q('.score-rest')),
            clipped: [...r.querySelectorAll('.score-when,.score-model,.score-hit,.score-rest,.score-n')]
                .some(e => e.scrollWidth > e.clientWidth + 1 && getComputedStyle(e).display !== 'inline'),
            bar: bar && box(bar), fill: fill && box(fill),
            fillColor: fill && getComputedStyle(fill).backgroundColor,
            aria: bar && bar.getAttribute('aria-label'),
        };
    })"""


def send(scores):
    req = urllib.request.Request(URL + "/v1/programs/scorecard", method="PUT",
                                 data=json.dumps({"scores": scores}).encode())
    req.add_header("Authorization", "Bearer " + TOKEN)
    with urllib.request.urlopen(req) as resp:
        if resp.status != 204:
            fail("sending the scorecard answered %d, want 204" % resp.status)


def shot(page, name):
    if SHOTS:
        page.screenshot(path=os.path.join(SHOTS, name + ".png"), full_page=True)


def no_sideways_scroll(page, what):
    over = page.evaluate("() => document.documentElement.scrollWidth - document.documentElement.clientWidth")
    if over > 0:
        fail("%s scrolls sideways by %d px" % (what, over))


def same_line(a, b):
    return min(a["b"], b["b"]) - max(a["y"], b["y"]) > 0


def check_rows(rows, width):
    for r in rows:
        who = "%d px, %s / %s" % (width, r["job"], r["name"][:30])
        for cell in ("when", "model", "hit", "rest"):
            c = r[cell]
            if c["w"] and (c["x"] < r["row"]["x"] - 0.5 or c["r"] > r["row"]["r"] + 0.5):
                fail("%s: %s sticks out of its row" % (who, cell))
        if r["clipped"]:
            fail("%s: something is cut off" % who)
        if width > 640:
            for cell in ("when", "hit", "rest"):
                if r[cell]["h"] and not same_line(r["model"], r[cell]):
                    fail("%s: %s is not on the model's line" % (who, cell))
            if not (r["when"]["x"] < r["model"]["x"] < r["hit"]["x"] < r["rest"]["x"]):
                fail("%s: the cells are not left to right" % who)
        else:
            if r["label"]:
                if not same_line(r["model"], r["when"]) or r["when"]["x"] < r["model"]["r"]:
                    fail("%s: the label is not right of the model on its line" % who)
            if r["hit"]["y"] < r["model"]["b"] - 0.5:
                fail("%s: the bar is not under the model" % who)
            if r["rest"]["h"] and r["rest"]["y"] < r["hit"]["b"] - 0.5:
                fail("%s: the details are not under the bar" % who)
        if r["bar"]:
            usable, tries = [int(n) for n in r["aria"].split() if n.isdigit()]
            if r["bar"]["w"] < 60 or r["bar"]["h"] != 8:
                fail("%s: the bar is %r" % (who, r["bar"]))
            if abs(r["fill"]["w"] - r["bar"]["w"] * usable / tries) > 1:
                fail("%s: filled %.1f of %.1f, want %d of %d" % (who, r["fill"]["w"], r["bar"]["w"], usable, tries))
            want = BAD if r["label"] == "Asked last" else GOOD
            if r["fillColor"] != want:
                fail("%s: the bar is %s, want %s" % (who, r["fillColor"], want))
        if r["label"] == "Asked first" and r["labelColor"] != GOOD:
            fail("%s: Asked first is %s" % (who, r["labelColor"]))
        if r["label"] == "Asked last" and r["labelColor"] != BAD:
            fail("%s: Asked last is %s" % (who, r["labelColor"]))
        if r["job"] == "Build" and (r["label"] or r["when"]["h"] > 0 and r["when"]["w"] > 0):
            fail("%s: a build row paints a label" % who)
    # Columns line up across the blocks, the unlabelled Build one included.
    for cell in ("model", "hit") if width > 640 else ("model",):
        xs = {round(r[cell]["x"]) for r in rows}
        if len(xs) != 1:
            fail("%d px: the %s column starts at %s" % (width, cell, sorted(xs)))


def folds(page):
    """Each fold's painted height, its summary's, and how many of its rows paint."""
    return page.evaluate("""() => [...document.querySelectorAll('.score-job details')].map(d => ({
        h: d.getBoundingClientRect().height,
        summary: d.querySelector('summary').getBoundingClientRect().height,
        rows: [...d.querySelectorAll('.score-row')].filter(r => r.checkVisibility()).length,
        all: d.querySelectorAll('.score-row').length }))""")


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token of this run's own")
    with sync_playwright() as p:
        browser = p.chromium.launch()
        for width, height in ((1280, 900), (390, 844)):
            send([])
            page = browser.new_page(viewport={"width": width, "height": height})
            page.goto(URL + "/sign-in")
            page.fill("input[name=token]", TOKEN)
            page.click("button[type=submit]")
            page.wait_for_load_state("load")

            page.goto(URL + "/models")
            if not page.get_by_text(EMPTY).is_visible():
                fail("%d px: an empty page does not say so" % width)
            if page.locator(".score-row").count():
                fail("%d px: an empty page has rows" % width)
            no_sideways_scroll(page, "%d px: the empty page" % width)
            shot(page, "models-empty-%d" % width)

            send(SCORES)
            page.goto(URL + "/")
            link = page.locator("a[href='/models']")
            box = link.bounding_box()
            if not link.is_visible() or not box or box["x"] + box["width"] > width:
                fail("%d px: the floor's models link is not painted on screen" % width)
            no_sideways_scroll(page, "%d px: the floor" % width)
            shot(page, "floor-%d" % width)
            link.click()
            page.wait_for_url(URL + "/models")

            jobs = page.locator(".score-job h2").all_inner_texts()
            want = ["Write tests", "Check tests", "Build", "Decide",
                    "an_unknown_job_with_a_very_long_name_xyz"]
            if jobs != want:
                fail("%d px: the blocks are %r, want %r" % (width, jobs, want))
            for f in folds(page):
                if f["rows"] or abs(f["h"] - f["summary"]) > 1:
                    fail("%d px: a fold is not closed at first: %r" % (width, f))
            rows = page.evaluate(ROWS_JS)
            if len(rows) != 10:
                fail("%d px: %d rows paint with the folds closed, want 10" % (width, len(rows)))
            check_rows(rows, width)
            long_row = [r for r in rows if r["name"].startswith("model-with-a-very-long")]
            if not long_row or long_row[0]["model"]["h"] < 40:
                fail("%d px: the very long name does not wrap" % width)
            no_sideways_scroll(page, "%d px: the page" % width)
            shot(page, "models-%d" % width)

            for summary in page.locator(".score-job summary").all():
                summary.click()
            for f in folds(page):
                if f["rows"] != f["all"] or not f["all"] or f["h"] <= f["summary"] + 20:
                    fail("%d px: a fold does not show its rows when opened: %r" % (width, f))
            rows = page.evaluate(ROWS_JS)
            if len(rows) != len(SCORES):
                fail("%d px: %d rows paint with the folds open, want %d" % (width, len(rows), len(SCORES)))
            check_rows(rows, width)
            no_sideways_scroll(page, "%d px: the opened page" % width)
            shot(page, "models-open-%d" % width)
            print("ok at %d px: %d rows" % (width, len(rows)))
            page.close()
        browser.close()
    print("PASS")


if __name__ == "__main__":
    main()
