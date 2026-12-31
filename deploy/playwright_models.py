#!/usr/bin/env python3
"""The models page, painted at desktop and phone width (S-190, S-191, S-194,
S-203, S-204,
S-205, S-192).

Run against a throwaway stack with a token of its own: the run sends its own
scorecard, source readings and model lists, which replace that token's whole
lists, and it expects no other program to have sent one. Every name in the fixture is invented.

    BACKPACK_URL=http://127.0.0.1:<port> BACKPACK_TOKEN=<token> \
        SHOTS=<folder> python3 deploy/playwright_models.py

It checks what a browser paints: at 1280 px one line per model with its label
at the left, the bar filled to its share, green when asked first and red when
asked last; at 390 px model and label on one line with the bar and details
under them; the fold closed at first; a very long model name wrapping inside
its row; and no sideways scrolling at either width. Then a scorecard that says
where each model comes: the rows painted in that order, each with its place
and reason unclipped, under words that say how the order is made, and no tag
but on a failing model. It is sent twice: with points, as an older engine
sends it, and without. Last, sources that can't be reached, are
at their stop, are closed or refused the program: the rows painted with "Needs
you" or "Not reachable" and its reason, "Allowance used up", or "Closed" and
any reason, on a line of their own. A "Needs you" line is a link to the
Services page, where Try again now is (deploy/playwright_services.py).

Then each service's whole list of models: a section a service, with when it
was checked, the models in use and new marked in their colours, the unused ones
folded away until opened, a service that couldn't be asked with its reason and
last list, and one with no list saying its models are typed in. It is painted
on its own and under a scorecard. SHOTS, when set, gets the screenshots.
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

def placed(job, source, model, place, points, note, **kw):
    r = row(job, source, model, **kw)
    r["place"], r["note"] = place, note
    if points:
        r["risk"], r["time"], r["cost"] = points
    return r


# 200 characters, the most, with a word too long for a phone's line.
NOTE = "A long reason: " + "unbroken" * 12 + " and then ordinary words " + "to the end " * 8
NOTE = NOTE[:200]

# Sent out of order: the page is to put them in their places. It carries the
# points an older engine sends; the new model has more than the one after it,
# because it gets a turn.
PLACED = [
    placed("check_tests", "service-d-free", "vendor/model-d-free", 4, (2, 3, 0),
           "Failing at this job, so it is asked only when nothing else can be.",
           recent=(0, 10), group="unreliable", seconds=540),
    placed("check_tests", "service-b", "vendor/model-b", 2, (1, 1, 0),
           "Free, quick and nearly always usable.", recent=(9, 10), seconds=54),
    placed("check_tests", "service-c-free", "vendor/model-c:free", 1, (3, 2, 0),
           "New here, so it gets a turn before the others.", group="unproven"),
    placed("check_tests", "service-a", "model-a", 3, (1, 2, 2), NOTE, recent=(10, 10), seconds=240),
    row("check_tests", "service-a", "model-old", (1, 3), "unreliable", False, 600),
    placed("decide", "service-a", "model-a", 1, None, "The only one offered.", recent=(4, 4), seconds=20),
    row("build", "service-a", "model-a", (7, 9), "", seconds=400),
]

# The same from an engine that sends no points, with a new model at decide,
# which goes after the proven ones.
AFTER = "Not tried enough at this job to judge, so it goes after the proven models."
NO_POINTS = [{k: v for k, v in r.items() if k not in ("risk", "time", "cost")} for r in PLACED]
NO_POINTS.append(placed("decide", "service-b", "vendor/model-new", 2, None, AFTER, group="unproven"))

ORDER_WORDS = "Where models have a place, they are asked in that order."

# Each used row of a block, as painted, top to bottom.
PLACED_JS = """job => {
    const section = [...document.querySelectorAll('.score-job')]
        .find(s => s.querySelector('h2').textContent === job);
    const box = e => { if (!e || !e.checkVisibility()) return null;
        const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    return [...section.querySelectorAll(':scope > .score-list > .score-row')].map(r => {
        const q = s => r.querySelector(s), text = s => q(s) ? q(s).innerText.trim() : '';
        const tag = q('.score-when .tag') || (q('.score-when.tag'));
        return {
            name: text('.score-model strong'), place: text('.score-place'),
            tag: tag ? tag.innerText.trim() : '', tagColor: tag && getComputedStyle(tag).color,
            note: text('.score-note'), points: text('.score-points'),
            row: box(r), model: box(q('.score-model')), when: box(q('.score-when')),
            placeBox: box(q('.score-place')), tagBox: box(tag),
            hit: box(q('.score-hit')), rest: box(q('.score-rest')),
            noteBox: box(q('.score-why')), pointsBox: box(q('.score-points')),
            noteColor: q('.score-note') && getComputedStyle(q('.score-note')).color,
            nameColor: getComputedStyle(q('.score-model strong')).color,
            clipped: [...r.querySelectorAll('.score-when,.score-why,.score-model')]
                .some(e => e.scrollWidth > e.clientWidth + 1),
        };
    });
}"""


def check_placed(page, width, points):
    intro = page.locator("h1 + p")
    words, box = intro.inner_text(), intro.bounding_box()
    if ORDER_WORDS not in words or "points" in words or "free ones are asked first" in words:
        fail("%d px: the page with places says %r" % (width, words))
    if not intro.is_visible() or box["x"] + box["width"] > width or intro.evaluate("e => e.scrollWidth > e.clientWidth + 1"):
        fail("%d px: the words at the top are not painted whole: %r" % (width, box))
    rows = page.evaluate(PLACED_JS, "Check tests")
    got = [(r["name"], r["place"], r["tag"], r["points"]) for r in rows]
    want = [("model-c", "#1", "", "5 points: risk 3, time 2, cost 0"),
            ("model-b", "#2", "", "2 points: risk 1, time 1, cost 0"),
            ("model-a", "#3", "", "5 points: risk 1, time 2, cost 2"),
            ("model-d", "#4", "Asked last", "5 points: risk 2, time 3, cost 0")]
    if not points:
        want = [w[:3] + ("",) for w in want]
    if got != want:
        fail("%d px: the placed rows paint as %r, want %r" % (width, got, want))
    for i, r in enumerate(rows):
        who = "%d px, placed row %d" % (width, i + 1)
        if i and r["row"]["y"] < rows[i - 1]["row"]["b"] - 0.5:
            fail("%s is not under the one before it" % who)
        if not r["note"] or not r["noteBox"] or r["noteBox"]["h"] < 15 or r["noteColor"] != r["nameColor"]:
            fail("%s: the reason is not painted as plain text: %r" % (who, r["noteBox"]))
        if r["noteBox"]["r"] > r["row"]["r"] + 0.5 or r["noteBox"]["y"] < max(r["model"]["b"], r["when"]["b"] if width > 640 else 0) - 0.5:
            fail("%s: the reason is not on a line of its own inside the row: %r" % (who, r["noteBox"]))
        if width <= 640 and r["noteBox"]["y"] < max(r["hit"]["b"], r["rest"]["b"]) - 0.5:
            fail("%s: the reason is not under the record" % who)
        if r["clipped"]:
            fail("%s: something is wider than its cell" % who)
        for part in ("placeBox", "tagBox"):
            b = r[part]
            if b and (b["x"] < r["when"]["x"] - 0.5 or b["r"] > r["when"]["r"] + 0.5 or
                      (width > 640 and b["r"] > r["model"]["x"])):
                fail("%s: the %s runs out of its column: %r" % (who, part, b))
    if rows[3]["tagColor"] != BAD:
        fail("%d px: the failing model's tag is %s" % (width, rows[3]["tagColor"]))
    decide = page.evaluate(PLACED_JS, "Decide")
    want = [("#1", None, "", "The only one offered.")]
    if not points:
        want.append(("#2", None, "", AFTER))
    if [(r["place"], r["tagBox"], r["points"], r["note"]) for r in decide] != want:
        fail("%d px: the rows at decide paint as %r" % (width, decide))
    build = page.evaluate(PLACED_JS, "Build")
    if len(build) != 1 or build[0]["place"] or build[0]["tag"] or build[0]["noteBox"]:
        fail("%d px: the build block changed: %r" % (width, build))


def source(name, state="open", reason="", unreachable=False, share=None, refused=False):
    windows = []
    if share is not None:
        reset = datetime.now(timezone.utc) + timedelta(hours=2)
        windows = [{"name": "session", "share": share, "stop": 80, "length": "5h",
                    "reset_at": reset.strftime("%Y-%m-%dT%H:%M:%SZ")}]
    s = {"name": name, "state": state, "reason": reason, "free": True,
         "agents": [], "windows": windows}
    if unreachable:
        s["unreachable"] = True
    if refused:
        s["refused"] = True
    return s


OFF = "The box under the desk is not answering."
LONG_REASON = ("Cannot connect: " + "unbroken" * 12 + " and then ordinary words " + "to the end " * 8).strip()

SOURCES = [
    source("local-box", "closed", OFF, unreachable=True),
    source("far-service", "closed", LONG_REASON, unreachable=True),
    source("spent-service", share=80),
    source("shut-service", "closed", "Switched off for the night."),
    source("quiet-service", "closed"),
    source("drained-service", "closed", "Nothing left this session.", share=80),
    source("fine-service", share=20),
    # Refused: the mark comes before "Allowance used up" and "Closed".
    source("locked-service", "closed", "Not signed in.", refused=True),
    source("barred-service", "closed", LONG_REASON, share=80, refused=True),
]

AWAY = [
    row("write_tests", "fine-service", "model-fine", (10, 10), seconds=240),
    row("write_tests", "shut-service", "model-shut", (3, 4), seconds=30),
    row("write_tests", "unreported-service", "model-unreported", group="unproven"),
    # No place and nothing marked away: the note alone says why.
    dict(row("write_tests", "fine-service", "model-waiting", group="unproven"),
         note="Nothing has been tried yet, so models are not compared."),
    row("write_tests", "quiet-service", "model-quiet", (5, 6), seconds=45),
    # No place, with the words a program sends for a source it has closed.
    dict(row("write_tests", "drained-service", "model-drained", (2, 2), seconds=20),
         note="No place: resting until its allowance resets."),
    row("write_tests", "local-box", "model-old", (1, 3), "unreliable", False, 600),
    placed("check_tests", "spent-service", "model-spent", 1, (3, 2, 0),
           "New here, so it gets a turn before the others.", group="unproven"),
    placed("check_tests", "local-box", "model-local", 2, (1, 1, 0),
           "Free, quick and nearly always usable.", recent=(9, 10), seconds=54),
    placed("check_tests", "far-service", "model-far", 3, (2, 3, 0),
           "Failing at this job.", recent=(0, 10), group="unreliable", seconds=540),
    row("write_tests", "locked-service", "model-locked", (4, 5), seconds=40),
    placed("check_tests", "barred-service", "model-barred", 4, (1, 1, 1),
           "Nearly always usable.", recent=(9, 10), seconds=54),
    row("build", "local-box", "model-local", group=""),
    row("build", "fine-service", "model-fine", (7, 9), "", seconds=400),
]

# Each model in use, as (job, name): the tag and reason it paints, or None.
MARKS = {
    ("Write tests", "model-fine"): None,
    ("Write tests", "model-shut"): ("Closed", "Switched off for the night."),
    ("Write tests", "model-quiet"): ("Closed", ""),
    ("Write tests", "model-drained"): ("Allowance used up", ""),
    ("Write tests", "model-unreported"): None,
    ("Write tests", "model-waiting"): None,
    ("Write tests", "model-locked"): ("Needs you", "Not signed in."),
    ("Check tests", "model-barred"): ("Needs you", LONG_REASON),
    ("Check tests", "model-spent"): ("Allowance used up", ""),
    ("Check tests", "model-local"): ("Not reachable", OFF),
    ("Check tests", "model-far"): ("Not reachable", LONG_REASON),
    ("Build", "model-local"): ("Not reachable", OFF),
    ("Build", "model-fine"): None,
}

WARN = "rgb(245, 179, 66)"  # --warn #f5b342

AWAY_JS = """() => [...document.querySelectorAll('.score-row')]
    .filter(r => r.checkVisibility())
    .map(r => {
        const box = e => { if (!e || !e.checkVisibility()) return null;
            const b = e.getBoundingClientRect();
            return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
        const q = s => r.querySelector(s), away = q('.score-away'), tag = q('.score-away .tag');
        const reason = q('.score-away .muted');
        return {
            job: r.closest('.score-job').querySelector('h2').textContent,
            name: q('.score-model strong').textContent,
            folded: !!r.closest('details'),
            tag: tag ? tag.innerText.trim() : '', tagColor: tag && getComputedStyle(tag).color,
            reason: reason ? reason.innerText.trim() : '',
            label: q('.score-when').innerText.trim(), note: q('.score-note') ? q('.score-note').innerText.trim() : '',
            row: box(r), model: box(q('.score-model')), when: box(q('.score-when')),
            hit: box(q('.score-hit')), rest: box(q('.score-rest')), why: box(q('.score-why')),
            away: box(away), tagBox: box(tag),
            clipped: !!away && away.scrollWidth > away.clientWidth + 1,
        };
    })"""


def check_away(page, width):
    rows = page.evaluate(AWAY_JS)
    used = {(r["job"], r["name"]): r for r in rows if not r["folded"]}
    if set(used) != set(MARKS):
        fail("%d px: the rows in use are %r" % (width, sorted(used)))
    for key, want in MARKS.items():
        r, who = used[key], "%d px, %s / %s" % ((width,) + key)
        if want is None:
            if r["away"]:
                fail("%s: is marked %r" % (who, r["tag"]))
            continue
        if (r["tag"], r["reason"]) != want or not r["away"] or r["away"]["h"] < 15 or r["tagBox"]["w"] < 40:
            fail("%s: paints %r, want %r: %r" % (who, (r["tag"], r["reason"]), want, r["away"]))
        if r["clipped"] or r["away"]["x"] < r["row"]["x"] - 0.5 or r["away"]["r"] > r["row"]["r"] + 0.5:
            fail("%s: the line runs out of its row: %r" % (who, r["away"]))
        above = [r["model"], r["hit"], r["rest"]] + ([r["when"]] if width > 640 else [])
        if r["away"]["y"] < max(b["b"] for b in above if b) - 0.5:
            fail("%s: the line is not under the record" % who)
        if width > 640 and abs(r["away"]["x"] - r["model"]["x"]) > 1:
            fail("%s: the line does not start at the model's column" % who)
        if r["why"] and r["why"]["y"] < r["away"]["b"] - 0.5:
            fail("%s: the note is not under the line" % who)
        if (r["tagColor"] == WARN) != (r["tag"] in ("Not reachable", "Needs you")):
            fail("%s: %r is painted %s" % (who, r["tag"], r["tagColor"]))
    # The place, the tag and the note of a marked row still paint.
    spent = used[("Check tests", "model-spent")]
    if spent["label"] != "#1" or not spent["note"]:
        fail("%d px: the mark took the place or note away: %r" % (width, spent))
    # With no place, a marked row does not also say when it is asked.
    for key, label in ((("Write tests", "model-shut"), ""), (("Write tests", "model-quiet"), ""),
                       (("Write tests", "model-drained"), ""), (("Write tests", "model-locked"), ""),
                       (("Write tests", "model-fine"), "Asked first"),
                       (("Write tests", "model-unreported"), "Asked next"),
                       (("Write tests", "model-waiting"), "")):
        if used[key]["label"] != label:
            fail("%d px: %s is labelled %r, want %r" % (width, key[1], used[key]["label"], label))
    waiting = used[("Write tests", "model-waiting")]
    if not waiting["note"].startswith("Nothing has been tried yet") or not waiting["why"] or waiting["why"]["h"] < 15:
        fail("%d px: the unplaced row's note is not painted: %r" % (width, waiting))
    xs = {round(r["model"]["x"]) for r in rows}
    if len(xs) != 1:
        fail("%d px: the model column starts at %s" % (width, sorted(xs)))
    old = [r for r in rows if r["folded"]]
    if [(r["name"], r["label"], r["away"]) for r in old] != [("model-old", "Not used", None)]:
        fail("%d px: the folded row paints %r" % (width, old))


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


def put(what, body):
    req = urllib.request.Request(URL + "/v1/programs/" + what, method="PUT",
                                 data=json.dumps(body).encode())
    req.add_header("Authorization", "Bearer " + TOKEN)
    with urllib.request.urlopen(req) as resp:
        if resp.status != 204:
            fail("sending the %s answered %d, want 204" % (what, resp.status))


def send(scores):
    put("scorecard", {"scores": scores})


def check_needs_you_leads_to_services(page, width):
    """A Needs you line is painted as a link, and pressing it opens Services."""
    links = page.locator(".score-away-link")
    if links.count() != 2:
        fail("%d px: %d lines link to the services, want the two refused" % (width, links.count()))
    for link in links.all():
        tag = link.locator(".tag")
        if tag.inner_text() != "Needs you" or "underline" not in tag.evaluate("e => getComputedStyle(e).textDecorationLine"):
            fail("%d px: the line that needs you is not painted as a link" % width)
    if page.get_by_text("Refused services").count() or page.get_by_role("button", name="Try locked-service again").count():
        fail("%d px: the Models page still lists the refused services" % width)
    links.first.click()
    page.wait_for_url(URL + "/services")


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


ACCENT = "rgb(124, 196, 255)"  # --accent #7cc4ff
BARE_ID = "vendor/" + "y" * 193  # 200, the most, with nowhere to break
BAD_NEWS = ("It did not answer: " + "unbroken" * 20 + " and then ordinary words " + "to the end " * 20)[:500].strip()


def ago(**kw):
    return (datetime.now(timezone.utc) - timedelta(**kw)).strftime("%Y-%m-%dT%H:%M:%SZ")


def offered(name, state="listed", models=(), reason="", checked=None):
    return {"name": name, "state": state, "reason": reason,
            "checked_at": ago(minutes=12) if checked is None else checked, "models": list(models)}


def model(name, first_listed="", jobs=()):
    return {"id": name, "first_listed": first_listed, "jobs": list(jobs)}


def catalogue():
    return [
        offered("service-a", models=[
            model("vendor/unused-%02d:free" % i) for i in range(40)
        ] + [
            model("vendor/model-a", jobs=["build", "decide"]),
            model("vendor/model-new", ago(days=2)),
            model(LONG, ago(days=1)),
            model(BARE_ID, jobs=["build"]),
            model("vendor/" + "long-unused-name-" * 10),
        ]),
        offered("service-b", "failed", [model("vendor/model-b", jobs=["build"]), model("vendor/model-b-old")],
                BAD_NEWS, ago(hours=3)),
        offered("service-typed", "no_list", checked=""),
        offered("a-service-with-a-very-long-name-xxxxxxxx", "failed", reason="Not signed in."),
    ]


# Each service's section as painted.
OFFER_JS = """() => [...document.querySelectorAll('.offer')].map(s => {
    const box = e => { const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    const d = s.querySelector('details'), tag = s.querySelector('.tag.warn');
    const rows = [...s.querySelectorAll('.offer-row')].filter(r => r.checkVisibility()).map(r => {
        const id = r.querySelector('.offer-id'), t = r.querySelector('.tag');
        return {id: id.innerText, mark: t.innerText.trim(), color: getComputedStyle(t).color,
                folded: !!r.closest('details'), row: box(r), idBox: box(id), tagBox: box(t),
                clipped: id.scrollWidth > id.clientWidth + 1 && getComputedStyle(id).display !== 'inline'};
    });
    return {name: s.querySelector('h3').innerText, text: s.innerText, box: box(s), rows,
            problem: tag && tag.checkVisibility() ? tag.innerText.trim() : '',
            fold: d && {h: d.getBoundingClientRect().height,
                        summary: d.querySelector('summary').getBoundingClientRect().height,
                        words: d.querySelector('summary').innerText}};
})"""


def check_offer(page, width, opened):
    sections = page.evaluate(OFFER_JS)
    names = [s["name"] for s in sections]
    want = [s["name"] for s in catalogue()]
    if names != want:
        fail("%d px: the lists paint as %r" % (width, names))
    a, b, typed, never = sections
    for i, s in enumerate(sections):
        if s["box"]["w"] <= 0 or s["box"]["r"] > width or (i and s["box"]["y"] < sections[i - 1]["box"]["b"]):
            fail("%d px: the section of %s paints at %r" % (width, s["name"], s["box"]))
        for r in s["rows"]:
            who = "%d px, %s / %s" % (width, s["name"], r["id"][:30])
            if r["clipped"] or r["idBox"]["x"] < r["row"]["x"] - 0.5 or r["tagBox"]["r"] > r["row"]["r"] + 0.5:
                fail("%s: something runs out of its row" % who)
            if r["idBox"]["r"] > r["tagBox"]["x"] + 0.5 or r["tagBox"]["h"] < 15 or r["tagBox"]["w"] < 30:
                fail("%s: the mark is not painted beside the name: %r %r" % (who, r["idBox"], r["tagBox"]))
            want_color = {"In use": GOOD, "New": ACCENT}.get(r["mark"])
            if want_color and r["color"] != want_color:
                fail("%s: %s is painted %s" % (who, r["mark"], r["color"]))
            if r["mark"] == "Not used" and r["color"] in (GOOD, ACCENT):
                fail("%s: Not used is painted %s" % (who, r["color"]))
    shown = [(r["id"], r["mark"]) for r in a["rows"] if not r["folded"]]
    if shown != [("vendor/model-a", "In use"), ("vendor/model-new", "New"), (LONG, "New"), (BARE_ID, "In use")]:
        fail("%d px: the models showing are %r" % (width, shown))
    long_rows = [r for r in a["rows"] if r["id"] in (LONG, BARE_ID)]
    if any(r["idBox"]["h"] < 40 for r in long_rows):
        fail("%d px: a very long id does not wrap" % width)
    folded = [r for r in a["rows"] if r["folded"]]
    if a["fold"]["words"] != "Not used (41)":
        fail("%d px: the fold says %r" % (width, a["fold"]["words"]))
    if opened:
        if len(folded) != 41 or {r["mark"] for r in folded} != {"Not used"} or a["fold"]["h"] < 41 * 20:
            fail("%d px: the opened fold paints %d rows" % (width, len(folded)))
    elif folded or abs(a["fold"]["h"] - a["fold"]["summary"]) > 1:
        fail("%d px: the fold is not closed at first: %r" % (width, a["fold"]))
    if "Last checked" not in a["text"] or "12m ago" not in a["text"] or a["problem"]:
        fail("%d px: service-a says %r" % (width, a["text"][:200]))
    for part in ("Couldn't be asked", BAD_NEWS, "Last asked", "3h ago", "This is the list from when it last answered."):
        if part not in b["text"]:
            fail("%d px: the failed service does not paint %r" % (width, part))
    if b["problem"] != "Couldn't be asked" or [r["id"] for r in b["rows"] if not r["folded"]] != ["vendor/model-b"]:
        fail("%d px: the failed service does not keep its list: %r" % (width, b["rows"]))
    if "its models are typed in by hand" not in typed["text"] or typed["rows"] or typed["fold"] or "Last " in typed["text"]:
        fail("%d px: the service with no list says %r" % (width, typed["text"]))
    if "There is no list from it yet." not in never["text"] or never["rows"] or never["fold"]:
        fail("%d px: the service never listed says %r" % (width, never["text"]))


def check_lists(page, width, scores, name):
    send(scores)
    put("models", {"services": catalogue()})
    page.goto(URL + "/models")
    if page.get_by_text(EMPTY).count():
        fail("%d px: a page with lists says nothing was sent" % width)
    if not page.get_by_role("heading", name="Models on offer").is_visible():
        fail("%d px: the lists have no heading" % width)
    if bool(scores) != bool(page.locator(".score-job").count()) or (not scores and page.locator(".score-sent").count()):
        fail("%d px: the scorecard part is wrong for %s" % (width, name))
    check_offer(page, width, False)
    no_sideways_scroll(page, "%d px: %s" % (width, name))
    shot(page, "%s-%d" % (name, width))
    page.locator(".offer summary").first.click()
    check_offer(page, width, True)
    no_sideways_scroll(page, "%d px: %s opened" % (width, name))
    shot(page, "%s-open-%d" % (name, width))
    print("ok at %d px: %s" % (width, name))


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token of this run's own")
    with sync_playwright() as p:
        browser = p.chromium.launch()
        for width, height in ((1280, 900), (390, 844)):
            send([])
            put("sources", {"sources": []})
            put("models", {"services": []})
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

            if not page.get_by_text("free ones are asked first").is_visible():
                fail("%d px: the page without places does not say how models are asked" % width)
            for scores, points, name in ((NO_POINTS, False, "models-placed"), (PLACED, True, "models-points")):
                send(scores)
                page.goto(URL + "/models")
                check_placed(page, width, points)
                no_sideways_scroll(page, "%d px: %s" % (width, name))
                shot(page, "%s-%d" % (name, width))
                print("ok at %d px: %s" % (width, name))

            put("sources", {"sources": SOURCES})
            send(AWAY)
            page.goto(URL + "/models")
            for summary in page.locator(".score-job summary").all():
                summary.click()
            check_away(page, width)
            no_sideways_scroll(page, "%d px: the page with sources away" % width)
            shot(page, "models-away-%d" % width)
            print("ok at %d px: the models that are away" % width)
            check_needs_you_leads_to_services(page, width)
            print("ok at %d px: Needs you leads to the services" % width)
            check_lists(page, width, [], "models-lists")
            check_lists(page, width, SCORES, "models-lists-scored")
            page.close()
        browser.close()
    print("PASS")


if __name__ == "__main__":
    main()
