#!/usr/bin/env python3
"""The models page, painted at desktop and phone width (S-190, S-191, S-194,
S-203, S-204,
S-205, S-192, S-243).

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

Then, on the Services page, each service's whole list of models on its card
(S-245): how many are on and when it was checked, those on first, those past
twelve folded away until opened, the new ones marked, a service that couldn't
be asked with its reason and last list, and one with no list saying its models
are typed in. It is painted with no scorecard and with one, and the Models page
has no switches.

Last, the switches on those cards (S-243): on and off painted beside each name, the warning
for a job's last model, and each switch really pressed, by mouse, by keyboard
and with scripts off: asked with no engine, sent when one holds the job stream
open (in a workspace the run makes, "switched"), still asked of an engine that
ignores it, confirmed by its report, gone from its list, sold by two services,
with only a scorecard, a choice for a service no longer reported, and a press
far down a long list. Choices cannot be cleared, so these run after both
widths, under names of their own. SHOTS, when set, gets the screenshots.
"""
import http.client
import json
import os
import re
import re
import socket
import sys
import threading
import time
import urllib.error
import urllib.parse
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
    intro = page.locator(".services-top + p")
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
    href = links.first.get_attribute("href")
    links.first.click()
    page.wait_for_url(URL + href)
    title = page.locator(".pay-card h2")
    if "&service=" not in href or not title.is_visible() or not href.endswith("=" + title.text_content()):
        fail("%d px: the line leads to %s" % (width, href))


def shot(page, name):
    if SHOTS:
        page.screenshot(path=os.path.join(SHOTS, name + ".png"), full_page=True)


def view_shot(page, name):
    """What is on screen, where the whole page would not show where the person is."""
    if SHOTS:
        page.screenshot(path=os.path.join(SHOTS, name + ".png"))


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


def names_listed(page):
    return page.locator(".sv-row strong").all_text_contents()


def open_service(page, name):
    """Opens the service from its row, where it is not already painted."""
    title = page.locator(".pay-card h2")
    if title.count() == 1 and title.is_visible() and title.text_content() == name:
        return
    row = page.locator(".sv-row").filter(has=page.locator("strong", has_text=re.compile("^%s$" % re.escape(name))))
    page.goto(URL + row.get_attribute("href"))


# The chosen service's card and its models as painted.
CARDS_JS = """() => [...document.querySelectorAll('.pay-card')].filter(c => c.querySelector('.card-models')).map(c => {
    const box = e => { const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    const m = c.querySelector('.card-models'), d = m.querySelector('details');
    const rows = [...m.querySelectorAll('.offer-row')].filter(r => r.checkVisibility()).map(r => {
        const id = r.querySelector('.offer-id'), t = r.querySelector('.tag');
        const sw = r.querySelector('[role=switch]');
        return {id: id.innerText, mark: t ? t.innerText.trim() : '', color: t && getComputedStyle(t).color,
                folded: !!r.closest('details'), row: box(r), idBox: box(id), tagBox: t && box(t),
                sw: box(sw), on: sw.getAttribute('aria-checked') === 'true',
                clipped: id.scrollWidth > id.clientWidth + 1 && getComputedStyle(id).display !== 'inline'};
    });
    const head = m.querySelector('.models-head');
    return {name: c.querySelector('.pay-head h2').innerText, head: head ? head.innerText.trim() : '',
            text: m.innerText, box: box(c), rows,
            fold: d && {h: d.getBoundingClientRect().height,
                        summary: d.querySelector('summary').getBoundingClientRect().height,
                        words: d.querySelector('summary').innerText.trim()}};
})"""


def check_offer(page, width, opened, scored):
    """Every service's card, opened from the list, service-a's fold pressed
    open when asked."""
    got = []
    for name in names_listed(page):
        open_service(page, name)
        if opened and name == "service-a":
            page.locator(".more-models summary").click()
        shot(page, "offer-%s%s%s-%d" % (name[:12], "-open" if opened else "", "-scored" if scored else "", width))
        got += page.evaluate(CARDS_JS)
    names = [c["name"] for c in got]
    if names != sorted(s["name"] for s in catalogue()):
        fail("%d px: the cards with models paint as %r" % (width, names))
    for c in got:
        if c["box"]["r"] > width:
            fail("%d px: the card of %s paints at %r" % (width, c["name"], c["box"]))
        first = [r["row"] for r in c["rows"][:2]]
        if len(first) == 2 and (first[0]["y"] == first[1]["y"]) != (width > 760):
            fail("%d px: the models of %s are not in the columns wanted: %r" % (width, c["name"], first))
        for r in c["rows"]:
            who = "%d px, %s / %s" % (width, c["name"], r["id"][:30])
            check_switch_box(r, who)
            if r["clipped"] or r["idBox"]["x"] < r["row"]["x"] - 0.5:
                fail("%s: something runs out of its row" % who)
            if r["mark"] and (r["mark"] != "New" or r["color"] != ACCENT or r["on"]
                              or r["idBox"]["r"] > r["tagBox"]["x"] + 0.5):
                fail("%s: the mark paints %r %r" % (who, r["mark"], r["color"]))
    by = {c["name"]: c for c in got}
    a, b = by["service-a"], by["service-b"]
    typed, never = by["service-typed"], by["a-service-with-a-very-long-name-xxxxxxxx"]
    on, total = (4, 47) if scored else (2, 45)
    want = r"Models: %d of %d on \u00b7 checked 12m ago, \d{4}-\d\d-\d\d \d\d:\d\d" % (on, total)
    if not re.fullmatch(want, a["head"]):
        fail("%d px: service-a says %r" % (width, a["head"]))
    if [r["on"] for r in a["rows"]] != [True] * on + [False] * (len(a["rows"]) - on):
        fail("%d px: the models that are on do not come first" % width)
    if not any(r["id"] == BARE_ID and r["idBox"]["h"] >= 40 for r in a["rows"]):
        fail("%d px: a very long id does not wrap" % width)
    folded = [r for r in a["rows"] if r["folded"]]
    if a["fold"]["words"] != "Show all (%d)" % total or a["fold"]["summary"] < 44:
        fail("%d px: the fold says %r" % (width, a["fold"]["words"]))
    if opened:
        if len(a["rows"]) != total or len(folded) != total - 12 or sum(r["mark"] == "New" for r in folded) != 2:
            fail("%d px: the opened fold paints %d rows" % (width, len(folded)))
    elif folded or len(a["rows"]) != 12 or abs(a["fold"]["h"] - a["fold"]["summary"]) > 2:
        fail("%d px: the fold is not closed at first: %d rows, %r" % (width, len(a["rows"]), a["fold"]))
    for part in ("Couldn't be asked", BAD_NEWS, "asked 3h ago", "Showing the last list."):
        if part not in b["head"] + b["text"]:
            fail("%d px: the failed service does not paint %r" % (width, part))
    if [r["id"] for r in b["rows"]] != ["vendor/model-b", "vendor/model-b-old"]:
        fail("%d px: the failed service does not keep its list: %r" % (width, b["rows"]))
    if "gives no list" not in typed["text"] or typed["rows"] or typed["fold"] or "checked" in typed["head"]:
        fail("%d px: the service with no list says %r" % (width, typed["text"]))
    if "There is no list from it yet." not in never["text"] or never["rows"] or never["fold"]:
        fail("%d px: the service never listed says %r" % (width, never["text"]))


def check_switch_box(r, who):
    """The switch is painted, a finger's height, inside its row and clear of
    the name and the mark."""
    sw, left = r["sw"], max(r["idBox"]["r"], r["tagBox"]["r"] if r["tagBox"] else 0)
    if sw["h"] < 44 or sw["w"] < 60 or sw["x"] < left - 0.5 or sw["r"] > r["row"]["r"] + 0.5 or \
            sw["y"] < r["row"]["y"] - 0.5 or sw["b"] > r["row"]["b"] + 0.5:
        fail("%s: the switch is painted at %r in %r" % (who, sw, r["row"]))


def sources_named(*names):
    put("sources", {"sources": [source(n) for n in names]})


def check_lists(page, width, scores, name):
    send(scores)
    sources_named(*[s["name"] for s in catalogue()])
    put("models", {"services": catalogue()})
    page.goto(URL + "/models")
    if page.get_by_role("switch").count() or page.locator(".offer-row").count():
        fail("%d px: the Models page still has switches" % width)
    page.goto(URL + "/services")
    check_offer(page, width, False, bool(scores))
    no_sideways_scroll(page, "%d px: %s" % (width, name))
    shot(page, "%s-%d" % (name, width))
    page.goto(URL + "/services")
    check_offer(page, width, True, bool(scores))
    no_sideways_scroll(page, "%d px: %s opened" % (width, name))
    shot(page, "%s-open-%d" % (name, width))
    print("ok at %d px: %s" % (width, name))


def check_long_press(page, width):
    """A press far down a long list comes back to it, still open."""
    name = "sw-long-%d" % width
    sources_named(name)
    send([])
    put("models", {"services": [offered(name, models=[model("vendor/m-%02d" % i) for i in range(20)])]})
    # A press of the scorecard's own second to turn one off would be confirmed at once.
    time.sleep(CLOCK)
    page.goto(URL + "/services")
    open_service(page, name)
    page.locator(".more-models summary").click()
    press(page, name, "vendor/m-17")
    r = painted(page, name, "vendor/m-17", "Asked on", True, True,
                notes=["Will be sent when the engine connects."])
    view_shot(page, "long-press-on-%d" % width)
    if not page.locator(".more-models").evaluate("d => d.open") or r["folded"]:
        fail("%d px: the list is not open, or the model turned on is folded" % width)
    press(page, name, "vendor/m-17")
    r = painted(page, name, "vendor/m-17", "Asked off", False, True,
                notes=["Will be sent when the engine connects."])
    # A model a person has switched stays above the fold, on or off.
    if r["folded"] or not page.locator(".more-models").evaluate("d => d.open && d.getBoundingClientRect().height > 100"):
        fail("%d px: turned off again, it is folded away or the list is shut" % width)
    view_shot(page, "long-press-off-%d" % width)

    # Refused: back at the same switch, the list open and the refusal in sight.
    the_switch(page, name, "vendor/m-17").evaluate("b => { b.form.elements.on.value = 'sideways'; }")
    press(page, name, "vendor/m-17")
    error = page.locator("main > .error")
    box, sw = error.bounding_box(), the_switch(page, name, "vendor/m-17").bounding_box()
    if (not box or "on or off" not in error.inner_text() or box["y"] < 0 or box["y"] + box["height"] > sw["y"]
            or not page.locator(".more-models").evaluate("d => d.open")):
        fail("%d px: a refused press paints the refusal at %r, the switch at %r" % (width, box, sw))
    view_shot(page, "long-press-refused-%d" % width)


class Engine:
    """The program's job stream, held open as the engine holds it."""

    def __init__(self):
        try:
            workspace = urllib.request.Request(URL + "/v1/workspaces", method="POST",
                                               data=json.dumps({"slug": "switched", "name": "Switched"}).encode())
            workspace.add_header("Authorization", "Bearer " + TOKEN)
            urllib.request.urlopen(workspace).close()
        except urllib.error.HTTPError as e:
            if e.code != 409:
                raise
        self.off, self.on = None, None
        u = urllib.parse.urlparse(URL)
        self.conn = http.client.HTTPConnection(u.hostname, u.port)
        self.conn.request("GET", "/v1/workspaces/switched/jobs",
                          headers={"Authorization": "Bearer " + TOKEN})
        self.sock = self.conn.sock
        self.resp = self.conn.getresponse()
        self.thread = threading.Thread(target=self.read, daemon=True)
        self.thread.start()
        self.wait(lambda: self.off is not None, "a list on the job stream")

    def read(self):
        try:
            for line in self.resp:
                if line.startswith(b"data: "):
                    got = json.loads(line[6:])
                    self.off, self.on = got.get("models_off"), got.get("models_on")
        except (OSError, ValueError, http.client.HTTPException):
            pass  # closed by the run

    def wait(self, done, what):
        for _ in range(100):
            if done():
                return
            time.sleep(0.1)
        fail("waited for " + what)

    def close(self):
        self.sock.shutdown(socket.SHUT_RDWR)
        self.thread.join(5)


# Longer than a host's clock steps back when it is set right (some virtual
# machines do by over a second), so that reports and choices keep their order.
CLOCK = 3
NOTHING = "rgba(0, 0, 0, 0)"

# One switch's row as painted.
SWITCH_JS = """button => {
    const box = e => { if (!e || !e.checkVisibility()) return null;
        const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    const r = button.closest('.offer-row'), q = s => r.querySelector(s);
    const track = button.querySelector('.switch-track'), knob = getComputedStyle(track, '::after');
    const id = q('.offer-id'), t = q('.tag'), warn = q('.model-warning');
    return {
        on: button.getAttribute('aria-checked') === 'true', word: button.innerText.trim(),
        fill: getComputedStyle(track).backgroundColor, style: getComputedStyle(track).borderTopStyle,
        knob: parseFloat(knob.left), track: box(track),
        mark: t ? t.innerText.trim() : '', folded: !!r.closest('details'),
        notes: [...r.querySelectorAll('.model-note')].filter(n => n.checkVisibility()).map(n => n.innerText.trim()),
        noteBoxes: [...r.querySelectorAll('.model-note')].map(box),
        warnColor: warn && getComputedStyle(warn).color,
        row: box(r), idBox: box(id), tagBox: box(t), sw: box(button),
        clipped: [id, button, ...r.querySelectorAll('.model-note')].some(e => e.scrollWidth > e.clientWidth + 1
            && getComputedStyle(e).display !== 'inline'),
    };
}"""


def the_switch(page, source, model):
    open_service(page, source)
    return page.get_by_role("switch", name="Use %s from %s" % (model, source), exact=True)


def painted(page, source, model, word, on, asked=False, mark=None, notes=()):
    """Checks a switch's row as painted, and answers it."""
    width = page.viewport_size["width"]
    who = "%d px, %s / %s" % (width, source, model[:30])
    button = the_switch(page, source, model)
    if button.count() != 1 or not button.is_visible():
        fail("%s: the switch is not painted" % who)
    r = button.evaluate(SWITCH_JS)
    if (r["word"], r["on"]) != (word, on):
        fail("%s: the switch says %r, %r, want %r, %r" % (who, r["word"], r["on"], word, on))
    want_fill = GOOD if on and not asked else NOTHING
    if r["fill"] != want_fill or r["style"] != ("dashed" if asked else "solid") or r["knob"] != (18 if on else 2):
        fail("%s: the track paints %r %r knob at %r" % (who, r["fill"], r["style"], r["knob"]))
    if r["track"]["w"] != 36 or r["track"]["h"] != 20:
        fail("%s: the track is %r" % (who, r["track"]))
    if mark is not None and r["mark"] != mark:
        fail("%s: is marked %r, want %r" % (who, r["mark"], mark))
    check_switch_box(r, who)
    if len(r["notes"]) != len(notes) or any(n not in got for n, got in zip(notes, r["notes"])):
        fail("%s: says %r, want %r" % (who, r["notes"], notes))
    for b in r["noteBoxes"]:
        if not b or b["h"] < 15 or b["y"] < r["sw"]["b"] - 0.5 or b["x"] < r["row"]["x"] or b["r"] > r["row"]["r"] + 0.5:
            fail("%s: a note is painted at %r" % (who, b))
    if r["clipped"]:
        fail("%s: something is cut off" % who)
    no_sideways_scroll(page, who)
    return r


def press(page, source, model, key=None):
    """Presses a switch and checks the person is left at it."""
    button = the_switch(page, source, model)
    with page.expect_navigation():
        if key:
            button.press(key)
        else:
            button.click()
    if not page.url.startswith(URL + "/services?runner=ui-check&service=%s&open=1#m-" % source):
        fail("after pressing, the person is at " + page.url)
    box = the_switch(page, source, model).bounding_box()
    if not box or box["y"] < -1 or box["y"] + box["height"] > page.viewport_size["height"] + 1:
        fail("after pressing, the switch of %s is not on screen: %r" % (model, box))


def check_switches(page, width, plain):
    one, two, typed = "sw-one-%d" % width, "sw-two-%d" % width, "sw-typed-%d" % width
    used, listed, shared = "vendor/used-%d" % width, "vendor/listed-%d" % width, "vendor/shared-%d" % width
    long = ("vendor/%d-" % width + "long-switched-name-" * 9 + "z" * 30)[:200]

    def report(used_jobs=("write_tests",), listed_jobs=(), drop=(), ignore=()):
        """The engine's list and scorecard: each model with the jobs it uses it for."""
        jobs = {(one, used): used_jobs, (one, listed): listed_jobs, (one, shared): ("decide",),
                (two, shared): ("decide",), (one, long): ("build",), (typed, "typed-%d" % width): ("decide",)}
        for gone in ignore:
            jobs[gone] = ()
        send([row(job, source, model, group="ok" if job != "build" else "")
              for (source, model), on in jobs.items() if (source, model) not in drop for job in on])
        put("models", {"services": [offered(name, models=[
            model(m, jobs=list(on)) for (source, m), on in jobs.items()
            if source == name and (source, m) not in drop]) for name in (one, two)]})

    sources_named(one, two, typed)
    report()
    page.goto(URL + "/services")
    warning = "Turning this off leaves no model for the Write tests job."
    r = painted(page, one, used, "On", True, mark="", notes=[warning])
    if r["warnColor"] != WARN:
        fail("%d px: the warning is painted %s" % (width, r["warnColor"]))
    painted(page, one, listed, "Off", False, mark="")
    painted(page, one, shared, "On", True, notes=["Also on at %s." % two])
    built = "Turning this off leaves no model for the Build job."
    r = painted(page, one, long, "On", True, notes=[built])
    if r["idBox"]["h"] < 40:
        fail("%d px: the long name does not wrap" % width)
    painted(page, typed, "typed-%d" % width, "On", True, mark="")
    shot(page, "switch-default-%d" % width)

    # No engine: pressed, kept and said to be sent.
    press(page, one, used)
    asked = "Asked by ui-check, "
    r = painted(page, one, used, "Asked off", False, True, "", [asked])
    if "Will be sent when the engine connects." not in r["notes"][0]:
        fail("%d px: offline, says %r" % (width, r["notes"]))
    shot(page, "switch-offline-%d" % width)

    engine = Engine()
    ref = {"source": one, "model": used}
    engine.wait(lambda: ref in engine.off, "the kept choice on a new connection")
    page.goto(URL + "/services")
    r = painted(page, one, used, "Asked off", False, True, "", [asked])
    if "connects" in r["notes"][0]:
        fail("%d px: connected, says %r" % (width, r["notes"]))
    report()  # an engine that ignores the choice
    page.goto(URL + "/services")
    painted(page, one, used, "Asked off", False, True, "", [asked])
    shot(page, "switch-asked-%d" % width)
    time.sleep(CLOCK)
    report(used_jobs=())
    page.goto(URL + "/services")
    painted(page, one, used, "Off", False)
    if the_switch(page, one, used).evaluate("e => !!e.closest('details')"):
        fail("%d px: the model turned off is folded away" % width)
    shot(page, "switch-confirmed-%d" % width)

    # A listed one turned on, by the keyboard.
    press(page, one, listed, "Space")
    engine.wait(lambda: {"source": one, "model": listed} in engine.on, "the turn on on the stream")
    painted(page, one, listed, "Asked on", True, True, "", ["Asked by ui-check, "])
    shot(page, "switch-asked-on-%d" % width)
    report(used_jobs=(), listed_jobs=("decide",))
    page.goto(URL + "/services")
    painted(page, one, listed, "On", True)
    shot(page, "switch-on-%d" % width)

    # Sold by two services: off at one says it is still on at the other.
    press(page, one, shared)
    painted(page, two, shared, "On", True, notes=["Also on at %s." % one])
    painted(page, one, shared, "Asked off", False, True, "", [asked, "Also on at %s." % two])
    time.sleep(CLOCK)
    report(used_jobs=(), listed_jobs=("decide",), ignore=[(one, shared)])
    page.goto(URL + "/services")
    painted(page, two, shared, "On", True)
    painted(page, one, shared, "Off", False, notes=["Also on at %s." % two])
    shot(page, "switch-two-services-%d" % width)

    # Gone from its list, and still to be changed.
    report(used_jobs=(), listed_jobs=("decide",), ignore=[(one, shared)], drop=[(one, used)])
    page.goto(URL + "/services")
    painted(page, one, used, "Off", False, notes=["Gone: %s no longer lists it." % one])
    shot(page, "switch-gone-%d" % width)
    engine.close()
    page.goto(URL + "/services")
    press(page, one, used)
    painted(page, one, used, "Asked on", True, True, "",
            ["Will be sent when the engine connects.", "Gone: %s no longer lists it." % one])

    # Scripts off: the same press works. The model is in no scorecard now, so
    # one of the press's own second would confirm it: the last one is made older.
    time.sleep(CLOCK)
    plain.goto(URL + "/services")
    press(plain, one, used)
    painted(plain, one, used, "Asked off", False, True,
            notes=[asked, "Gone: %s no longer lists it." % one])

    # Only a scorecard: switches, with no list claimed.
    report(used_jobs=("write_tests",))
    put("models", {"services": []})
    page.goto(URL + "/services")
    open_service(page, one)
    if not page.get_by_text("No list sent: these are the ones it has used.").is_visible():
        fail("%d px: with only a scorecard a card does not say so" % width)
    painted(page, typed, "typed-%d" % width, "On", True, mark="")
    painted(page, one, long, "On", True, mark="", notes=[built])
    shot(page, "switch-scorecard-only-%d" % width)
    # A service no longer reported keeps its choices in sight.
    sources_named(two)
    page.goto(URL + "/services")
    open_service(page, one)
    if not page.get_by_text("ui-check does not report this service. Your choice is kept.").is_visible() \
            or not the_switch(page, one, used).is_visible():
        fail("%d px: a choice for a service with no card is out of sight" % width)
    no_sideways_scroll(page, "%d px: choices with no card" % width)
    shot(page, "switch-no-card-%d" % width)
    check_long_press(page, width)
    print("ok at %d px: the switches" % width)


def sign_in(page):
    page.goto(URL + "/sign-in")
    page.fill("input[name=token]", TOKEN)
    page.click("button[type=submit]")
    page.wait_for_load_state("load")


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
            sign_in(page)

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
            # One runner: only its name, above the jobs, and no picker.
            only = page.locator(".runner-only")
            box, job = only.bounding_box(), page.locator(".score-job").first.bounding_box()
            if (page.locator(".runners").count() or not only.is_visible() or only.inner_text() != "ui-check"
                    or box["y"] + box["height"] > job["y"]):
                fail("%d px: a lone runner paints %r" % (width, box))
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
            check_lists(page, width, [], "services-lists")
            check_lists(page, width, SCORES, "services-lists-scored")
            page.close()
        for width, height in ((1280, 900), (390, 844)):
            page = browser.new_page(viewport={"width": width, "height": height})
            plain = browser.new_page(viewport={"width": width, "height": height}, java_script_enabled=False)
            sign_in(page)
            sign_in(plain)
            check_switches(page, width, plain)
            page.close()
            plain.close()
        browser.close()
    print("PASS")


if __name__ == "__main__":
    main()
