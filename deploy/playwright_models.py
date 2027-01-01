#!/usr/bin/env python3
"""The models page, painted at desktop and phone width (S-190, S-191, S-194,
S-203, S-204,
S-205, S-192, S-243, S-199).

Run against a throwaway stack with a token of its own: the run sends its own
scorecard, source readings and model lists, which replace that token's whole
lists, and it expects no other program to have sent one. Every name in the fixture is invented.

    BACKPACK_URL=http://127.0.0.1:<port> BACKPACK_TOKEN=<token> \
        BACKPACK_TOKEN_OTHER=<second token> SHOTS=<folder> python3 deploy/playwright_models.py

It checks what a browser paints. The Models page is one grid (S-247): at
1280 px a row per model that is on, grouped by service, each cell standing
under its own job's column header, with a switch or a dash, with eight
services and 13 models over seven jobs in under two screens; at 390 px each
model a block with its jobs listed under it. Results fold under each model,
closed at first: when opened, a line per job with its bar filled to its share,
green when asked first and red when asked last. Then a scorecard that says
where each model comes: each place and reason painted unclipped, under words
that say how the order is made, and no tag but on a failing model. It is sent
twice: with points, as an older engine sends it, and without. Then sources
that are paused, can't be reached, are at their stop, are closed or refused
the program: each model's row marked, with the reason in its results, and a
"Needs you" mark a link to the Services page, where Try again is
(deploy/playwright_services.py). Last of all, as another runner
(BACKPACK_TOKEN_OTHER): a runner with no scorecard, a model just turned on or
off and waiting, one leaving the grid once the engine agrees, and no model on.

Then, on the Services page, each service's whole list of models on its card
(S-245): how many are on and when it was checked, those on first, those past
twelve folded away until opened, the new ones marked, a service that couldn't
be asked with its reason and last list, and one with no list saying its models
are typed in. It is painted with no scorecard and with one, and the Models page
has no whole-model switches.

Then the switches on those cards (S-243): on and off painted beside each name, the warning
for a job's last model, and each switch really pressed, by mouse, by keyboard
and with scripts off: asked with no engine, sent when one holds the job stream
open (in a workspace the run makes, "switched"), still asked of an engine that
ignores it, confirmed by its report, gone from its list, sold by two services,
with only a scorecard, a choice for a service no longer reported, and a press
far down a long list. Choices cannot be cleared, so these run after both
widths, under names of their own.

Last of all, the switches in the grid's cells (S-199), one per model and job:
the warning for a job's last model, a press by keyboard, by mouse and with
scripts off, asked until the scorecard agrees, and a model off for every job.
SHOTS, when set, gets the screenshots.
"""
import http.client
import json
import os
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
OTHER = os.environ.get("BACKPACK_TOKEN_OTHER", "")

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

KNOWN = [("write_tests", "Write tests"), ("check_tests", "Check tests"), ("build", "Build"),
         ("find_defects", "Find defects"), ("decide", "Decide"), ("rescue", "Rescue"),
         ("write_question", "Write a question")]
MUTED = "rgb(169, 178, 195)"  # --muted on the hq look

# The grid as painted: its headers, each service's row, and each model's row
# with its cells.
GRID_JS = """() => {
    const box = e => { if (!e || !e.checkVisibility()) return null;
        const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    const table = document.querySelector('table.mg');
    if (!table) return null;
    const over = e => e.scrollWidth > e.clientWidth + 1;
    return {table: box(table),
        heads: [...table.querySelectorAll('thead th')].map(h =>
            ({name: h.textContent, scope: h.scope, box: box(h), clipped: over(h)})),
        services: [...table.querySelectorAll('.mg-service a')].map(a =>
            ({name: a.textContent, href: a.getAttribute('href'), box: box(a)})),
        models: [...table.querySelectorAll('.mg-model')].map(r => {
            const head = r.querySelector('th'), name = head.querySelector('strong');
            const away = head.querySelector('.mg-away .tag'), waiting = head.querySelector('.mg-waiting');
            const more = r.nextElementSibling && r.nextElementSibling.querySelector('details');
            return {service: r.closest('tbody').querySelector('.mg-service a').textContent,
                name: name.textContent, id: name.title, scope: head.scope, head: box(head), nameBox: box(name),
                away: away ? away.innerText.trim() : '', awayColor: away && getComputedStyle(away).color,
                awayBox: box(away), waiting: waiting ? waiting.innerText.trim() : '', waitingBox: box(waiting),
                clipped: [head, ...r.querySelectorAll('td')].some(over),
                nothing: (r.querySelector('.mg-nothing') || {}).innerText || '',
                results: more && {open: more.open, h: more.getBoundingClientRect().height,
                    summary: box(more.querySelector('summary')), words: more.querySelector('summary').textContent},
                cells: [...r.querySelectorAll('td:not(.mg-nothing)')].map(td => {
                    const st = td.querySelector('.mg-state'), job = td.querySelector('.mg-job');
                    const sw = st.querySelector('button'), track = sw && sw.querySelector('.switch-track');
                    const word = sw ? sw.querySelector('.switch-word') : st;
                    return {job: job.textContent, jobBox: box(job), box: box(td), mark: box(st),
                        state: ['on', 'off', 'none'].find(k => st.classList.contains('mg-' + k)),
                        word: word.innerText.trim(), label: (sw || st).getAttribute('aria-label'),
                        color: getComputedStyle(word).color, button: box(sw), track: box(track),
                        checked: sw && sw.getAttribute('aria-checked'),
                        fill: track && getComputedStyle(track).backgroundColor};
                })};
        })};
}"""


def open_results(page):
    for summary in page.locator(".mg-results > summary, .mg-tried > summary").all():
        summary.click()


def states(scores):
    """What each model's cells are to say, by (service, model), from a scorecard."""
    columns = [j for j, _ in KNOWN] + [j for j in dict.fromkeys(r["job"] for r in scores)
                                       if j not in dict(KNOWN)]
    rows = {}
    for r in scores:
        rows.setdefault((r["source"], r["model"]), {})[r["job"]] = "on" if r["in_use"] else "off"
    return columns, {k: [v.get(c, "none") for c in columns] for k, v in rows.items() if "on" in v.values()}


def check_grid(page, width, scores, what):
    """The grid paints the scorecard's cells, each under its column's header,
    and at a phone's width as a block per model with its jobs under it."""
    who = "%d px, %s" % (width, what)
    columns, want = states(scores)
    got = page.evaluate(GRID_JS)
    if got is None:
        fail(who + ": there is no grid")
    names = [dict(KNOWN).get(c, c) for c in columns]
    if [h["name"] for h in got["heads"]] != ["Model"] + names or any(h["scope"] != "col" for h in got["heads"]):
        fail("%s: the headers are %r" % (who, got["heads"]))
    cells = {(m["service"], m["id"]): [c["state"] for c in m["cells"]] for m in got["models"]}
    if cells != want:
        fail("%s: the cells paint %r, want %r" % (who, cells, want))
    order = list(dict.fromkeys(m["service"] for m in got["models"]))
    if [x["name"] for x in got["services"]] != order or order != sorted(order):
        fail("%s: the services are %r" % (who, got["services"]))
    for x in got["services"]:
        if "&service=" + x["name"] not in x["href"] or not x["box"] or x["box"]["r"] > width:
            fail("%s: a service's name is %r" % (who, x))
    if got["table"]["r"] > width:
        fail("%s: the grid runs off the screen: %r" % (who, got["table"]))
    for i, m in enumerate(got["models"]):
        one = "%s, %s / %s" % (who, m["service"], m["name"][:30])
        if m["scope"] != "row" or m["clipped"] or not m["nameBox"] or m["nameBox"]["x"] < m["head"]["x"] - 0.5 \
                or m["nameBox"]["r"] > m["head"]["r"] + 0.5:
            fail("%s: the name does not paint inside its cell: %r" % (one, m["head"]))
        for j, c in enumerate(m["cells"]):
            at = "%s, %s" % (one, c["job"])
            if c["job"] != names[j] or not c["mark"] or c["mark"]["h"] < 12:
                fail("%s: the cell paints %r" % (at, c))
            # Nobody has switched these: every switch is on, and a model the
            # engine doesn't use at the job says so.
            word = {"on": "On", "off": "Not used"}.get(c["state"])
            if word:
                if (c["word"], c["checked"], c["fill"]) != (word, "true", GOOD) or \
                        (c["state"] == "off" and c["color"] != MUTED):
                    fail("%s: %s paints %r" % (at, c["state"], c))
                if c["label"] != "Use %s from %s for %s" % (m["id"], m["service"], c["job"]):
                    fail("%s: the switch is called %r" % (at, c["label"]))
                b, t = c["button"], c["track"]
                if not b or b["h"] < 44 or b["w"] < 44 or (t["w"], t["h"]) != (36, 20) \
                        or b["x"] < c["box"]["x"] - 0.5 or b["r"] > c["box"]["r"] + 0.5:
                    fail("%s: the switch is painted at %r, track %r, in %r" % (at, b, t, c["box"]))
            if c["state"] == "none" and (c["word"], c["label"], c["color"]) != ("\u2013", "Can\u2019t do this job", MUTED):
                fail("%s: a dash paints %r" % (at, c))
            if width > 760:
                head = got["heads"][j + 1]
                middle = (c["mark"]["x"] + c["mark"]["r"]) / 2
                if not head["box"]["x"] <= middle <= head["box"]["r"] or head["clipped"]:
                    fail("%s: the mark is not under its header: %r %r" % (at, c["mark"], head["box"]))
                if c["jobBox"] or not same_line(m["head"], c["box"]):
                    fail("%s: the cell is not on the model's line" % at)
            else:
                if any(h["box"] for h in got["heads"]):
                    fail("%s: the headers still paint on a phone" % who)
                # The switch or dash is beside its job's name: a switch's track
                # level with the name's first line, a dash with the name.
                mark, job = c["track"] or c["mark"], c["jobBox"]
                level = job and (job["y"] + 10 if c["track"] else (job["y"] + job["b"]) / 2)
                beside = job and job["r"] <= c["mark"]["x"] + 0.5 and abs(level - (mark["y"] + mark["b"]) / 2) <= 6
                if not beside or c["box"]["y"] < m["head"]["b"] - 0.5 or c["box"]["r"] > width:
                    fail("%s: the job is not listed under its model: %r" % (at, c))
        if i and m["head"]["y"] < got["models"][i - 1]["head"]["b"] - 0.5:
            fail("%s: the row is not under the one before it" % one)
    return got


# Each model's line at a job, as painted in its opened results.
PLACED_JS = """job => {
    const box = e => { if (!e || !e.checkVisibility()) return null;
        const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    return [...document.querySelectorAll('.mg-more .score-row')]
        .filter(r => r.querySelector('.score-name').textContent === job).map(r => {
        const q = s => r.querySelector(s), text = s => q(s) ? q(s).innerText.trim() : '';
        const tag = q('.score-when .tag') || (q('.score-when.tag'));
        const model = r.closest('tr').previousElementSibling.querySelector('strong');
        return {
            name: model.textContent, place: text('.score-place'),
            tag: tag ? tag.innerText.trim() : '', tagColor: tag && getComputedStyle(tag).color,
            note: text('.score-note'), points: text('.score-points'),
            row: box(r), model: box(q('.score-name')), when: box(q('.score-when')),
            placeBox: box(q('.score-place')), tagBox: box(tag),
            hit: box(q('.score-hit')), rest: box(q('.score-rest')),
            noteBox: box(q('.score-why')), pointsBox: box(q('.score-points')),
            noteColor: q('.score-note') && getComputedStyle(q('.score-note')).color,
            nameColor: getComputedStyle(q('.score-name')).color,
            clipped: [...r.querySelectorAll('.score-when,.score-why,.score-name')]
                .some(e => e.scrollWidth > e.clientWidth + 1),
        };
    });
}"""


def check_placed(page, width, points):
    page.locator(".mg-how > summary").click()
    intro = page.locator(".mg-order")
    words, box = intro.inner_text(), intro.bounding_box()
    if ORDER_WORDS not in words or "points" in words or "free ones are asked first" in words:
        fail("%d px: the page with places says %r" % (width, words))
    if not intro.is_visible() or box["x"] + box["width"] > width or intro.evaluate("e => e.scrollWidth > e.clientWidth + 1"):
        fail("%d px: the words at the top are not painted whole: %r" % (width, box))
    open_results(page)
    rows = page.evaluate(PLACED_JS, "Check tests")
    got = [(r["name"], r["place"], r["tag"], r["points"]) for r in rows]
    want = [("model-a", "#3", "", "5 points: risk 1, time 2, cost 2"),
            ("model-b", "#2", "", "2 points: risk 1, time 1, cost 0"),
            ("model-c", "#1", "", "5 points: risk 3, time 2, cost 0"),
            ("model-d", "#4", "Asked last", "5 points: risk 2, time 3, cost 0")]
    if not points:
        want = [w[:3] + ("",) for w in want]
    # model-old is tried before, outside the grid.
    if got != want:
        fail("%d px: the placed rows paint as %r, want %r" % (width, got, want))
    for i, r in enumerate(rows):
        who = "%d px, placed row %d" % (width, i + 1)
        if i and r["row"]["y"] < rows[i - 1]["row"]["b"] - 0.5:
            fail("%s is not under the one before it" % who)
        if not r["note"] or not r["noteBox"] or r["noteBox"]["h"] < 15 or r["noteColor"] != r["nameColor"]:
            fail("%s: the reason is not painted as plain text: %r" % (who, r["noteBox"]))
        if r["noteBox"]["r"] > r["row"]["r"] + 0.5 or r["noteBox"]["y"] < max(r["model"]["b"], r["when"]["b"] if width > 640 else r["model"]["b"]) - 0.5:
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

# Each model's mark and, in its opened results, the line with its reason.
AWAY_JS = """() => [...document.querySelectorAll('.mg-model')].map(r => {
    const box = e => { if (!e || !e.checkVisibility()) return null;
        const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    const head = r.querySelector('th'), mark = head.querySelector('.mg-away .tag');
    const more = r.nextElementSibling.querySelector('details');
    const line = more.querySelector(':scope > p .score-away'), reason = line && line.querySelector('.muted');
    return {name: head.querySelector('strong').textContent,
        tag: mark ? mark.innerText.trim() : '', tagColor: mark && getComputedStyle(mark).color,
        markBox: box(mark), head: box(head), nameBox: box(head.querySelector('strong')),
        lineTag: line ? line.querySelector('.tag').innerText.trim() : '',
        reason: reason ? reason.innerText.trim() : '', line: box(line), fold: box(more),
        clipped: !!line && line.parentElement.scrollWidth > line.parentElement.clientWidth + 1,
        jobs: [...more.querySelectorAll('.score-row')].map(s => ({
            job: s.querySelector('.score-name').textContent,
            label: s.querySelector('.score-when').innerText.trim(),
            note: s.querySelector('.score-note') ? s.querySelector('.score-note').innerText.trim() : '',
            why: box(s.querySelector('.score-why'))}))};
})"""


def check_away(page, width):
    models = {r["name"]: r for r in page.evaluate(AWAY_JS)}
    if set(models) != {name for _, name in MARKS}:
        fail("%d px: the models in the grid are %r" % (width, sorted(models)))
    jobs = {(j["job"], name): j for name, r in models.items() for j in r["jobs"]}
    for (job, name), want in MARKS.items():
        r, who = models[name], "%d px, %s / %s" % (width, job, name)
        if (job, name) not in jobs:
            fail("%s: its results do not have the job: %r" % (who, r["jobs"]))
        if want is None:
            if r["tag"] or r["line"]:
                fail("%s: is marked %r" % (who, r["tag"]))
            continue
        if (r["tag"], r["lineTag"], r["reason"]) != (want[0], want[0], want[1]) or not r["markBox"] \
                or r["markBox"]["h"] < 15 or r["markBox"]["w"] < 40 or not r["line"]:
            fail("%s: paints %r %r, want %r" % (who, r["tag"], (r["lineTag"], r["reason"]), want))
        if r["markBox"]["x"] < r["head"]["x"] - 0.5 or r["markBox"]["r"] > r["head"]["r"] + 0.5 \
                or r["markBox"]["b"] <= r["nameBox"]["y"]:
            fail("%s: the mark runs out of the name's cell: %r" % (who, r["markBox"]))
        if r["clipped"] or r["line"]["x"] < r["fold"]["x"] - 0.5 or r["line"]["r"] > r["fold"]["r"] + 0.5:
            fail("%s: the reason runs out of the results: %r" % (who, r["line"]))
        if (r["tagColor"] == WARN) != (r["tag"] in ("Not reachable", "Needs you")):
            fail("%s: %r is painted %s" % (who, r["tag"], r["tagColor"]))
    # With no place, a marked model does not also say when it is asked.
    for name, label in (("model-shut", ""), ("model-quiet", ""), ("model-drained", ""), ("model-locked", ""),
                        ("model-fine", "Asked first"), ("model-unreported", "Asked next"), ("model-waiting", "")):
        if jobs[("Write tests", name)]["label"] != label:
            fail("%d px: %s is labelled %r, want %r" % (width, name, jobs[("Write tests", name)]["label"], label))
    # The place and the note of a marked model still paint.
    spent = jobs[("Check tests", "model-spent")]
    if spent["label"] != "#1" or not spent["note"]:
        fail("%d px: the mark took the place or note away: %r" % (width, spent))
    waiting = jobs[("Write tests", "model-waiting")]
    if not waiting["note"].startswith("Nothing has been tried yet") or not waiting["why"] or waiting["why"]["h"] < 15:
        fail("%d px: the unplaced model's note is not painted: %r" % (width, waiting))
    # model-old is tried before: it has no row in the grid and no mark.
    old = page.locator(".mg-tried")
    if old.locator(".mg-old").all_inner_texts() != ["model-old local-box"] or old.locator(".tag.warn").count() \
            or old.locator(".score-when").all_inner_texts() != ["Not used"]:
        fail("%d px: the model tried before paints %r" % (width, old.inner_text()))


# Every visible line of the opened results in the grid, and its bar.
ROWS_JS = """() => [...document.querySelectorAll('.mg-more .score-row')]
    .filter(r => r.checkVisibility())
    .map(r => {
        const box = e => { const b = e.getBoundingClientRect();
            return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
        const q = s => r.querySelector(s);
        const bar = q('.score-bar'), fill = q('.score-bar span'), when = q('.score-when');
        return {
            job: q('.score-name').textContent,
            name: r.closest('tr').previousElementSibling.querySelector('strong').textContent,
            label: when.textContent.trim(), labelColor: getComputedStyle(when).color,
            row: box(r), when: box(when), model: box(q('.score-name')),
            hit: box(q('.score-hit')), rest: box(q('.score-rest')),
            clipped: [...r.querySelectorAll('.score-when,.score-name,.score-hit,.score-rest,.score-n')]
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
    links = page.locator(".mg-away .score-away-link")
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
                    fail("%s: %s is not on the job's line" % (who, cell))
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
        # A line not used says so, at Build too.
        if r["job"] == "Build" and r["label"] != "Not used" and (r["label"] or r["when"]["h"] > 0 and r["when"]["w"] > 0):
            fail("%s: a build row paints a label" % who)
    # Columns line up across the blocks, the unlabelled Build one included.
    for cell in ("model", "hit") if width > 640 else ("model",):
        xs = {round(r[cell]["x"]) for r in rows}
        if len(xs) != 1:
            fail("%d px: the %s column starts at %s" % (width, cell, sorted(xs)))


def folds(page):
    """Each fold's painted height, its summary's, and how many of its lines paint."""
    return page.evaluate("""() => [...document.querySelectorAll('.mg-results, .mg-tried')].map(d => ({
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
    if page.locator("form[action='/models/switch']").count() or page.locator(".offer-row").count():
        fail("%d px: the Models page has whole-model switches" % width)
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
        self.off, self.on, self.jobs = None, None, None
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
                    self.jobs = got.get("models_off_jobs")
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


# One cell's switch as painted, with what is said under it.
CELL_JS = """button => {
    const box = e => { if (!e || !e.checkVisibility()) return null;
        const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    const cell = button.closest('td'), track = button.querySelector('.switch-track');
    const notes = [...cell.querySelectorAll('.model-note')];
    const warn = cell.querySelector('.model-warning'), by = button.getAttribute('aria-describedby');
    const time = cell.querySelector('time');
    return {on: button.getAttribute('aria-checked') === 'true', word: button.innerText.trim(),
        fill: getComputedStyle(track).backgroundColor, style: getComputedStyle(track).borderTopStyle,
        knob: parseFloat(getComputedStyle(track, '::after').left),
        notes: notes.filter(n => n.checkVisibility()).map(n => n.innerText.replace(/\\s+/g, ' ').trim()),
        noteBoxes: notes.map(box), warnColor: warn && getComputedStyle(warn).color,
        described: by ? document.getElementById(by).innerText : '',
        timeLines: time ? time.getClientRects().length : 1,
        cell: box(cell), button: box(button),
        clipped: [cell, button, ...notes].some(e => e.scrollWidth > e.clientWidth + 1
            && getComputedStyle(e).display !== 'inline')};
}"""


def cell_switch(page, source, model, job):
    return page.get_by_role("switch", name="Use %s from %s for %s" % (model, source, job), exact=True)


def painted_cell(page, source, model, job, word, on, asked=False, notes=()):
    """Checks a cell's switch as painted."""
    width = page.viewport_size["width"]
    who = "%d px, %s / %s at %s" % (width, source, model, job)
    button = cell_switch(page, source, model, job)
    if button.count() != 1 or not button.is_visible():
        fail("%s: the switch is not painted" % who)
    r = button.evaluate(CELL_JS)
    if (r["word"], r["on"]) != (word, on):
        fail("%s: the switch says %r, %r, want %r, %r" % (who, r["word"], r["on"], word, on))
    want_fill = GOOD if on and not asked else NOTHING
    if r["fill"] != want_fill or r["style"] != ("dashed" if asked else "solid") or r["knob"] != (18 if on else 2):
        fail("%s: the track paints %r %r knob at %r" % (who, r["fill"], r["style"], r["knob"]))
    if r["button"]["h"] < 44 or r["button"]["w"] < 44 or r["button"]["x"] < r["cell"]["x"] - 0.5 \
            or r["button"]["r"] > r["cell"]["r"] + 0.5:
        fail("%s: the switch is painted at %r in %r" % (who, r["button"], r["cell"]))
    if len(r["notes"]) != len(notes) or any(not got.startswith(n) for n, got in zip(notes, r["notes"])):
        fail("%s: says %r, want %r" % (who, r["notes"], notes))
    for b in r["noteBoxes"]:
        if not b or b["h"] < 12 or b["y"] < r["button"]["b"] - 0.5 or b["x"] < r["cell"]["x"] - 0.5 \
                or b["r"] > r["cell"]["r"] + 0.5:
            fail("%s: a note is painted at %r in %r" % (who, b, r["cell"]))
    if any(n not in " ".join(r["described"].split()) for n in notes):
        fail("%s: the switch is described as %r" % (who, r["described"]))
    if r["clipped"] or r["timeLines"] != 1:
        fail("%s: something is cut off, or the time is broken over %d lines" % (who, r["timeLines"]))
    no_sideways_scroll(page, who)
    return r


def press_cell(page, source, model, job, key=None):
    """Presses a cell's switch and checks the person is left at it."""
    button = cell_switch(page, source, model, job)
    with page.expect_navigation():
        if key:
            button.focus()
            page.keyboard.press(key)
        else:
            button.click()
    if not page.url.startswith(URL + "/models?runner=ui-check#mj-"):
        fail("after pressing, the person is at " + page.url)
    box = cell_switch(page, source, model, job).bounding_box()
    if not box or box["y"] < -1 or box["y"] + box["height"] > page.viewport_size["height"] + 1:
        fail("after pressing, the switch of %s at %s is not on screen: %r" % (model, job, box))


def check_job_switches(page, width, plain):
    one, two = "jobs-one-%d" % width, "jobs-two-%d" % width
    a, b = "job-a-%d" % width, "job-b-%d" % width

    def report(off=()):
        """The engine's scorecard: a row kept for a switched-off cell, not in use."""
        rows = [("decide", one, a), ("decide", two, b), ("rescue", one, a), ("write_tests", two, b)]
        send([row(*r, recent=(4, 5), in_use=r not in off) for r in rows])

    put("models", {"services": []})
    sources_named(one, two)
    report()
    page.goto(URL + "/models")
    last = "Only model for Rescue"
    r = painted_cell(page, one, a, "Rescue", "On", True, notes=[last])
    if r["warnColor"] != WARN:
        fail("%d px: the warning is painted %s" % (width, r["warnColor"]))
    painted_cell(page, one, a, "Decide", "On", True)
    painted_cell(page, two, b, "Write tests", "On", True, notes=["Only model for Write tests"])
    if page.locator("table.mg .mg-none:visible").count() != 2 * 7 - 4:
        fail("%d px: the jobs a model can't do are not dashes" % width)
    shot(page, "job-grid-%d" % width)
    cell_switch(page, one, a, "Rescue").scroll_into_view_if_needed()
    view_shot(page, "job-last-model-warning-%d" % width)

    # By the keyboard, with an engine on the job stream: asked, and the other
    # model is now the last one for the job.
    engine = Engine()
    press_cell(page, one, a, "Decide", "Space")
    ref = {"job": "decide", "source": one, "model": a}
    engine.wait(lambda: ref in engine.jobs, "the job switched off on the stream")
    asked = "by ui-check, "
    painted_cell(page, one, a, "Decide", "Asked off", False, True, [asked])
    painted_cell(page, two, b, "Decide", "On", True, notes=["Only model for Decide"])
    view_shot(page, "job-asked-off-%d" % width)
    shot(page, "job-asked-off-full-%d" % width)
    report()  # an engine that ignores the choice
    page.goto(URL + "/models")
    painted_cell(page, one, a, "Decide", "Asked off", False, True, [asked])
    time.sleep(CLOCK)
    off = [("decide", one, a)]
    report(off)
    page.goto(URL + "/models")
    painted_cell(page, one, a, "Decide", "Off", False)
    shot(page, "job-confirmed-off-%d" % width)

    # Off for every job: still in the grid, and its card does not wait.
    press_cell(page, one, a, "Rescue")
    time.sleep(CLOCK)
    off.append(("rescue", one, a))
    report(off)
    page.goto(URL + "/models")
    painted_cell(page, one, a, "Decide", "Off", False)
    painted_cell(page, one, a, "Rescue", "Off", False)
    shot(page, "job-all-off-%d" % width)
    page.goto(URL + "/services")
    painted(page, one, a, "On", True)
    shot(page, "job-all-off-services-%d" % width)

    # Back on, with scripts off: asked until the scorecard uses it.
    time.sleep(CLOCK)
    plain.goto(URL + "/models")
    press_cell(plain, one, a, "Rescue")
    painted_cell(plain, one, a, "Rescue", "Asked on", True, True, [asked])
    engine.wait(lambda: {"job": "rescue", "source": one, "model": a} not in engine.jobs, "the job back on")
    shot(plain, "job-asked-on-%d" % width)
    report(off[:1])
    page.goto(URL + "/models")
    painted_cell(page, one, a, "Rescue", "On", True, notes=[last])
    engine.close()

    # Refused: back at the same cell, the refusal in sight.
    cell_switch(page, one, a, "Rescue").evaluate("e => { e.form.elements.allowed.value = 'sideways'; }")
    press_cell(page, one, a, "Rescue")
    error = page.locator("main > .error")
    box, sw = error.bounding_box(), cell_switch(page, one, a, "Rescue").bounding_box()
    if not box or "may do the job" not in error.inner_text() or box["y"] < 0 or box["y"] + box["height"] > sw["y"]:
        fail("%d px: a refused press paints the refusal at %r, the switch at %r" % (width, box, sw))
    view_shot(page, "job-refused-%d" % width)
    print("ok at %d px: the job switches" % width)


EIGHT = ["amber", "birch", "cedar", "dune", "ember", "fjord", "grove", "heath"]
LONG_SERVICE = "a-service-with-a-very-long-name-xxxxxxxx"


def thirteen():
    """13 invented models over eight services and seven jobs, with on, off and
    dashes, a paused, a refused and a used-up service, and one tried before."""
    per = {"amber": 3, "birch": 2, "cedar": 2, "dune": 2, "ember": 1, "fjord": 1, "grove": 1, "heath": 1}
    scores, n = [], 0
    for name in EIGHT:
        for _ in range(per[name]):
            n += 1
            model = "invented/model-%d" % n
            for i, (job, _) in enumerate(KNOWN):
                if (n + i) % 5 == 0:
                    continue
                # A model not used at a job has no place in its order.
                used = (n * 3 + i) % 7 != 0
                one = row(job, name, model, (9, 10), "" if job == "build" else "ok", used, 40)
                if used and job != "build":
                    one.update(place=n, note="Quick and free.")
                scores.append(one)
    scores.append(row("decide", "amber", "invented/model-old", (2, 3), in_use=False, seconds=12))
    sources = [source(n) for n in EIGHT]
    sources[1] = dict(source("birch", "closed", "Paused by a person."), paused=True)
    sources[3] = source("dune", "closed", "Not signed in.", refused=True)
    sources[5] = source("fjord", share=80)
    return sources, scores


def check_thirteen(page, width):
    sources, scores = thirteen()
    put("sources", {"sources": sources})
    send(scores)
    page.goto(URL + "/models")
    got = check_grid(page, width, scores, "13 models")
    if len(got["models"]) != 13 or len(got["services"]) != 8:
        fail("%d px: %d models of %d services paint" % (width, len(got["models"]), len(got["services"])))
    for m in got["models"]:
        want = {"birch": "Paused", "dune": "Needs you", "fjord": "Allowance used up"}.get(m["service"], "")
        if m["away"] != want:
            fail("%d px: %s / %s is marked %r, want %r" % (width, m["service"], m["name"], m["away"], want))
        r = m["results"]
        if r["open"] or abs(r["h"] - r["summary"]["h"]) > 1 or r["summary"]["h"] < (32 if width > 760 else 44) \
                or not re.search(r"Results for %s from %s: 9 of last 10 usable, #\d+ for " % (m["name"], m["service"]), r["words"]):
            fail("%d px: the results of %s are %r" % (width, m["name"], r))
    if page.locator(".mg-how").evaluate("d => d.open") or page.locator(".mg-about").bounding_box()["height"] > (45 if width > 640 else 70):
        fail("%d px: the words at the top are not short and folded" % width)
    about, table = page.locator(".mg-about").bounding_box(), got["table"]
    title, head = page.locator("h1").bounding_box(), page.locator(".services-top").bounding_box()
    if title["y"] > about["y"] or about["y"] > table["y"] or head["x"] != table["x"]:
        fail("%d px: the top is not in order: %r %r %r" % (width, head, about, table))
    if width > 760 and table["w"] != 1100:
        fail("%d px: the grid is %r wide, want the Services page's 1100" % (width, table["w"]))
    height = page.evaluate("() => document.documentElement.scrollHeight")
    print("   %d px: 13 models, results folded, %d px tall" % (width, height))
    if width > 760 and height > 1800:
        fail("%d px: the folded page is %d px tall, want two screens at most" % (width, height))
    no_sideways_scroll(page, "%d px: 13 models" % width)
    shot(page, "grid-folded-%d" % width)
    view_shot(page, "grid-first-screen-%d" % width)
    open_results(page)
    for f in folds(page):
        if f["rows"] != f["all"] or not f["all"] or f["h"] <= f["summary"] + 20:
            fail("%d px: a fold does not show its lines when opened: %r" % (width, f))
    rows = page.evaluate(ROWS_JS)
    check_rows(rows, width)
    no_sideways_scroll(page, "%d px: 13 models, opened" % width)
    shot(page, "grid-open-%d" % width)
    print("ok at %d px: eight services, 13 models" % width)


def check_removed(page, width):
    """A removed service's models are painted nowhere, a paused one's stay, and
    one added back returns. Removed with no other, no model is on."""
    sources, scores = thirteen()
    put("sources", {"sources": sources})
    send(scores)

    def choose(service, button):
        page.goto(URL + "/services?runner=ui-check&service=" + service)
        if button.startswith("Add back"):
            page.locator(".removed-services > summary").click()
        with page.expect_navigation():
            page.get_by_role("button", name=button, exact=True).click()
        page.goto(URL + "/models")

    def services():
        got = page.evaluate(GRID_JS)
        return {m["service"] for m in got["models"]} if got else set()

    choose("amber", "Remove amber")
    if services() != set(EIGHT) - {"amber"} or page.locator(".mg-tried").count() \
            or page.get_by_text("model-old").count() or page.locator("a[href*='service=amber']").count():
        fail("%d px: a removed service paints %r" % (width, sorted(services())))
    no_sideways_scroll(page, "%d px: a service removed" % width)
    shot(page, "grid-removed-%d" % width)
    choose("amber", "Add back and start amber")
    if services() != set(EIGHT) or page.locator(".mg-tried").count() != 1:
        fail("%d px: added back, the grid holds %r" % (width, sorted(services())))
    choose("amber", "Pause amber")
    if "amber" not in services():
        fail("%d px: a paused service has left the grid" % width)
    choose("amber", "Start amber")

    put("sources", {"sources": sources[:1]})
    send([r for r in scores if r["source"] == "amber"])
    choose("amber", "Remove amber")
    link = page.get_by_role("link", name="Turn one on under Services")
    box = link.bounding_box() if link.count() == 1 else None
    if not box or not page.get_by_text("No model is on.").is_visible() or page.locator("table.mg").count():
        fail("%d px: with the only service removed the page says %r" % (width, page.locator("main").inner_text()))
    shot(page, "grid-only-service-removed-%d" % width)
    choose("amber", "Add back and start amber")
    print("ok at %d px: a removed service" % width)


def check_long_names(page, width):
    """A long service, model and job name wrap inside the grid, which holds."""
    job = "an_unknown_job_with_a_very_long_name_xyz"
    scores = [row("decide", LONG_SERVICE, BARE_ID), row(job, LONG_SERVICE, LONG, (1, 2), in_use=True),
              row(job, "service-a", "model-a", in_use=False), row("decide", "service-a", "model-a")]
    put("sources", {"sources": [source(LONG_SERVICE, "closed", LONG_REASON, refused=True)]})
    send(scores)
    page.goto(URL + "/models")
    got = check_grid(page, width, scores, "long names")
    if not all(m["nameBox"]["h"] >= 40 for m in got["models"] if m["service"] == LONG_SERVICE):
        fail("%d px: a very long name does not wrap" % width)
    no_sideways_scroll(page, "%d px: long names" % width)
    shot(page, "grid-long-names-%d" % width)
    open_results(page)
    no_sideways_scroll(page, "%d px: long names, opened" % width)
    shot(page, "grid-long-names-open-%d" % width)


def check_choices(browser):
    """As another runner, whose choices cannot be cleared: no scorecard yet,
    then a model turned on and one turned off, waiting; then the engine agrees,
    and then no model is on."""
    global TOKEN
    send(SCORES)  # another runner has sent one
    mine, TOKEN = TOKEN, OTHER
    pages = []
    for width, height in ((1280, 900), (390, 844)):
        page = browser.new_page(viewport={"width": width, "height": height})
        sign_in(page)
        pages.append((width, page))

    def look(name, check):
        for width, page in pages:
            page.goto(URL + "/models?runner=other")
            if page.locator(".runners a[aria-current]").inner_text().split()[0] != "other":
                fail("%d px: the runner picked is not other" % width)
            check(page, width)
            no_sideways_scroll(page, "%d px: %s" % (width, name))
            shot(page, "%s-%d" % (name, width))
        print("ok: " + name)

    lists = [offered("service-x", models=[model("invented/used", jobs=["decide"]), model("invented/idle")])]
    sources_named("service-x")
    put("models", {"services": []})

    def none(page, width):
        said = page.get_by_text("other has sent no scorecard yet.")
        if not said.is_visible() or page.locator("table.mg").count():
            fail("%d px: a runner with no scorecard paints %r" % (width, page.locator("main").inner_text()))

    look("runner-no-scorecard", none)

    put("models", {"services": lists})
    send([row("decide", "service-x", "invented/used")])
    time.sleep(CLOCK)
    page = pages[0][1]
    for name in ("idle", "used"):
        page.goto(URL + "/services?runner=other&service=service-x")
        with page.expect_navigation():
            page.get_by_role("switch", name="Use invented/%s from service-x" % name).click()

    def waiting(page, width):
        got = page.evaluate(GRID_JS)
        by = {m["name"]: m for m in got["models"]}
        if set(by) != {"idle", "used"}:
            fail("%d px: the grid holds %r" % (width, sorted(by)))
        for name, words in (("idle", "Turned on: waiting for the engine."),
                            ("used", "Turned off: waiting for the engine.")):
            m = by[name]
            if not m["waiting"].startswith(words) or "It will be sent when the engine connects." not in m["waiting"] \
                    or not m["waitingBox"] or m["waitingBox"]["r"] > m["head"]["r"] + 0.5 \
                    or m["waitingBox"]["y"] < m["nameBox"]["b"] - 1:
                fail("%d px: %s waiting paints %r %r" % (width, name, m["waiting"], m["waitingBox"]))
        if by["idle"]["cells"] or by["idle"]["nothing"] != "No results yet" or by["idle"]["results"]:
            fail("%d px: a model with no results paints %r" % (width, by["idle"]))
        if [c["state"] for c in by["used"]["cells"]] != ["none"] * 4 + ["on"] + ["none"] * 2:
            fail("%d px: a model asked off says %r" % (width, by["used"]["cells"]))

    look("grid-waiting", waiting)

    # The engine agrees to both: one joins, the other leaves.
    time.sleep(CLOCK)
    lists[0]["models"] = [model("invented/used"), model("invented/idle", jobs=["rescue"])]
    put("models", {"services": lists})
    agreed = [row("decide", "service-x", "invented/used", (2, 3), in_use=False),
              row("rescue", "service-x", "invented/idle")]
    send(agreed)

    def left(page, width):
        got = check_grid(page, width, agreed, "the engine agreed")
        if [(m["name"], m["waiting"]) for m in got["models"]] != [("idle", "")]:
            fail("%d px: the grid holds %r" % (width, got["models"]))
        fold = page.locator(".mg-tried")
        if fold.evaluate("d => d.open") or fold.locator("summary").inner_text() != "Tried before, not used now (1)":
            fail("%d px: the fold is %r" % (width, fold.inner_text()))
        fold.locator("summary").click()
        if fold.locator(".mg-old").inner_text() != "used service-x" or not fold.locator(".score-row").is_visible():
            fail("%d px: the opened fold is %r" % (width, fold.inner_text()))

    look("grid-tried-before", left)

    time.sleep(CLOCK)
    page.goto(URL + "/services?runner=other&service=service-x")
    with page.expect_navigation():
        page.get_by_role("switch", name="Use invented/idle from service-x").click()
    time.sleep(CLOCK)
    lists[0]["models"] = [model("invented/used"), model("invented/idle")]
    put("models", {"services": lists})
    send([dict(r, in_use=False) for r in agreed])

    def nothing(page, width):
        link = page.get_by_role("link", name="Turn one on under Services")
        box = link.bounding_box() if link.count() == 1 else None
        if not box or not page.get_by_text("No model is on.").is_visible() or page.locator("table.mg").count() \
                or link.get_attribute("href") != "/services?runner=other":
            fail("%d px: with no model on the page says %r" % (width, page.locator("main").inner_text()))

    look("grid-no-model-on", nothing)
    for _, page in pages:
        page.close()
    TOKEN = mine


def sign_in(page):
    page.goto(URL + "/sign-in")
    page.fill("input[name=token]", TOKEN)
    page.click("button[type=submit]")
    page.wait_for_load_state("load")


def main():
    if not TOKEN or not OTHER:
        fail("set BACKPACK_TOKEN and BACKPACK_TOKEN_OTHER to tokens of this run's own")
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
            if page.locator(".score-row, table.mg").count():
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

            check_grid(page, width, SCORES, "the first scorecard")
            for f in folds(page):
                if f["rows"] or abs(f["h"] - f["summary"]) > 1:
                    fail("%d px: a fold is not closed at first: %r" % (width, f))
            no_sideways_scroll(page, "%d px: the page" % width)
            # One runner: only its name, above the grid, and no picker.
            only = page.locator(".runner-only")
            box, grid = only.bounding_box(), page.locator("table.mg").bounding_box()
            if (page.locator(".runners").count() or not only.is_visible() or only.inner_text() != "ui-check"
                    or box["y"] + box["height"] > grid["y"]):
                fail("%d px: a lone runner paints %r" % (width, box))
            shot(page, "models-%d" % width)

            open_results(page)
            for f in folds(page):
                if f["rows"] != f["all"] or not f["all"] or f["h"] <= f["summary"] + 20:
                    fail("%d px: a fold does not show its lines when opened: %r" % (width, f))
            rows = page.evaluate(ROWS_JS)
            # The three tried before are listed under the grid.
            if len(rows) != len(SCORES) - 3 or page.locator(".mg-tried .score-row:visible").count() != 3:
                fail("%d px: %d lines paint with the folds open" % (width, len(rows)))
            check_rows(rows, width)
            if page.locator(".mg-more .score-row:visible").count() != len(rows):
                fail("%d px: a line is out of sight" % width)
            no_sideways_scroll(page, "%d px: the opened page" % width)
            shot(page, "models-open-%d" % width)
            print("ok at %d px: %d lines" % (width, len(rows)))

            page.locator(".mg-how > summary").click()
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
            open_results(page)
            check_away(page, width)
            no_sideways_scroll(page, "%d px: the page with sources away" % width)
            shot(page, "models-away-%d" % width)
            print("ok at %d px: the models that are away" % width)
            check_needs_you_leads_to_services(page, width)
            print("ok at %d px: Needs you leads to the services" % width)
            check_lists(page, width, [], "services-lists")
            check_lists(page, width, SCORES, "services-lists-scored")
            put("models", {"services": []})
            check_thirteen(page, width)
            check_long_names(page, width)
            check_removed(page, width)
            page.close()
        for width, height in ((1280, 900), (390, 844)):
            page = browser.new_page(viewport={"width": width, "height": height})
            plain = browser.new_page(viewport={"width": width, "height": height}, java_script_enabled=False)
            sign_in(page)
            sign_in(plain)
            check_switches(page, width, plain)
            page.close()
            plain.close()
        check_choices(browser)
        for width, height in ((1280, 900), (390, 844)):
            page = browser.new_page(viewport={"width": width, "height": height})
            plain = browser.new_page(viewport={"width": width, "height": height}, java_script_enabled=False)
            sign_in(page)
            sign_in(plain)
            check_job_switches(page, width, plain)
            page.close()
            plain.close()
        browser.close()
    print("PASS")


if __name__ == "__main__":
    main()
