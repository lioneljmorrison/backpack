#!/usr/bin/env python3
"""The models page, painted at desktop and phone width (S-190, S-191, S-194,
S-203, S-204,
S-205).

Run against a throwaway stack with a token of its own: the run sends its own
scorecard and source readings, which replace that token's whole lists, and it
expects no other program to have sent one. Every name in the fixture is invented.

    BACKPACK_URL=http://127.0.0.1:<port> BACKPACK_TOKEN=<token> \
        SHOTS=<folder> python3 deploy/playwright_models.py

It checks what a browser paints: at 1280 px one line per model with its label
at the left, the bar filled to its share, green when asked first and red when
asked last; at 390 px model and label on one line with the bar and details
under them; the fold closed at first; a very long model name wrapping inside
its row; and no sideways scrolling at either width. Then a scorecard that says
where each model comes: the rows painted in that order, each with its place,
its reason and its points unclipped. Last, sources that can't be reached, are
at their stop, are closed or refused the program: the rows painted with "Needs
you" or "Not reachable" and its reason, "Allowance used up", or "Closed" and
any reason, on a line of their own. Then Try again is really pressed for a
refused service: the page says the engine was asked, the run reads the request
off the job stream as the engine would (in a workspace it makes, "painted"),
answers it, and the button is back. SHOTS, when set, gets the screenshots.
"""
import json
import os
import sys
import urllib.error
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

# Sent out of order: the page is to put them in their places. The new model has
# more points than the one after it, because it gets a turn.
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


def check_placed(page, width):
    rows = page.evaluate(PLACED_JS, "Check tests")
    got = [(r["name"], r["place"], r["tag"], r["points"]) for r in rows]
    want = [("model-c", "#1", "Gets a turn", "5 points: risk 3, time 2, cost 0"),
            ("model-b", "#2", "", "2 points: risk 1, time 1, cost 0"),
            ("model-a", "#3", "", "5 points: risk 1, time 2, cost 2"),
            ("model-d", "#4", "Asked last", "5 points: risk 2, time 3, cost 0")]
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
    only = page.evaluate(PLACED_JS, "Decide")
    if [(r["place"], r["tag"], r["points"], r["note"]) for r in only] != [("#1", "", "", "The only one offered.")]:
        fail("%d px: a placed row without points paints as %r" % (width, only))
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
    if "#1" not in spent["label"] or "Gets a turn" not in spent["label"] or not spent["note"]:
        fail("%d px: the mark took the place, tag or note away: %r" % (width, spent))
    # With no place, a marked row does not also say when it is asked.
    for key, label in ((("Write tests", "model-shut"), ""), (("Write tests", "model-quiet"), ""),
                       (("Write tests", "model-drained"), ""), (("Write tests", "model-locked"), ""),
                       (("Write tests", "model-fine"), "Asked first"),
                       (("Write tests", "model-unreported"), "Asked next")):
        if used[key]["label"] != label:
            fail("%d px: %s is labelled %r, want %r" % (width, key[1], used[key]["label"], label))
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


def jobs_request():
    """The requests to try a source in the job list, as the engine reads them."""
    req = urllib.request.Request(URL + "/v1/workspaces/painted/jobs")
    req.add_header("Authorization", "Bearer " + TOKEN)
    with urllib.request.urlopen(req, timeout=10) as resp:
        for line in resp:
            if line.startswith(b"data: "):
                return json.loads(line[6:]).get("try_sources", [])
    fail("the job stream sent no list")


def make_workspace():
    req = urllib.request.Request(URL + "/v1/workspaces", method="POST",
                                 data=json.dumps({"slug": "painted", "name": "Painted"}).encode())
    req.add_header("Authorization", "Bearer " + TOKEN)
    try:
        urllib.request.urlopen(req).close()
    except urllib.error.HTTPError as e:
        if e.code != 409:
            raise


# The refused services' block, as painted.
REFUSED_JS = """() => [...document.querySelectorAll('.refused-source')].map(r => {
    const box = e => { if (!e || !e.checkVisibility()) return null;
        const b = e.getBoundingClientRect();
        return {x: b.left, y: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height}; };
    const button = r.querySelector('button'), tag = r.querySelector('.tag'),
        asked = r.querySelector('.refused-asked');
    return {
        name: r.querySelector('strong').innerText, row: box(r), tag: box(tag),
        tagColor: tag && getComputedStyle(tag).color, button: box(button),
        buttonBg: button && getComputedStyle(button).backgroundColor,
        asked: asked ? asked.innerText.trim() : '', askedBox: box(asked),
        clipped: [...r.querySelectorAll('p')].some(e => e.scrollWidth > e.clientWidth + 1),
    };
})"""


def check_refused(page, width, want):
    """want maps each refused source to what its "asked" line says, or None for
    a button to press."""
    rows = {r["name"]: r for r in page.evaluate(REFUSED_JS)}
    if set(rows) != set(want):
        fail("%d px: the refused services are %r, want %r" % (width, sorted(rows), sorted(want)))
    for name, asked in want.items():
        r, who = rows[name], "%d px, refused %s" % (width, name)
        if r["clipped"] or r["row"]["r"] > width or not r["tag"] or r["tagColor"] != WARN:
            fail("%s: paints %r" % (who, r))
        if asked is None:
            b = r["button"]
            if not b or b["h"] < 44 or b["w"] < 60 or b["x"] < r["row"]["x"] or b["r"] > r["row"]["r"] + 0.5 \
                    or r["asked"] or r["buttonBg"] in (None, "rgba(0, 0, 0, 0)"):
                fail("%s: the button paints as %r" % (who, r))
        elif r["button"] or r["asked"] != asked or not r["askedBox"]:
            fail("%s: paints %r, want %r and no button" % (who, r["asked"], asked))


def check_try_again(page, width):
    """Press Try again, answer it as the engine, and see the button come back."""
    make_workspace()
    check_refused(page, width, {"locked-service": None, "barred-service": None})
    above = page.locator(".refused-source").first.bounding_box()["y"]
    if above > page.locator(".score-list .score-row").first.bounding_box()["y"]:
        fail("%d px: the refused services are not above the jobs" % width)
    shot(page, "refused-%d" % width)
    page.get_by_role("button", name="Try locked-service again").click()
    page.wait_for_url(URL + "/models")
    waiting = "Asked the engine to try again: it will when it connects."
    check_refused(page, width, {"locked-service": waiting, "barred-service": None})
    no_sideways_scroll(page, "%d px: the page after a press" % width)
    shot(page, "refused-asked-%d" % width)

    asked = jobs_request()
    if [a["source"] for a in asked] != ["locked-service"]:
        fail("%d px: the engine is handed %r" % (width, asked))
    put("sources", {"sources": SOURCES})  # the minute's resend settles nothing
    page.goto(URL + "/models")
    check_refused(page, width, {"locked-service": waiting, "barred-service": None})
    again = [dict(s, tried=asked[0]["id"], reason="Still not signed in.")
             if s["name"] == "locked-service" else s for s in SOURCES]
    put("sources", {"sources": again})
    page.goto(URL + "/models")
    check_refused(page, width, {"locked-service": None, "barred-service": None})
    if jobs_request():
        fail("%d px: the answered request is still in the job list" % width)
    if not page.get_by_text("Still not signed in.").first.is_visible():
        fail("%d px: the new reason is not painted" % width)
    shot(page, "refused-again-%d" % width)

    # The page is now out of date: the service reopens before the press.
    put("sources", {"sources": [s for s in SOURCES if s["name"] != "locked-service"]
                    + [source("locked-service")]})
    page.get_by_role("button", name="Try locked-service again").click()
    page.wait_for_url(URL + "/models")
    said = page.get_by_text("locked-service is not refused for painter: there is nothing to try")
    if not said.is_visible():
        fail("%d px: a press on an old page says nothing" % width)
    check_refused(page, width, {"barred-service": None})
    no_sideways_scroll(page, "%d px: the page after a press too late" % width)
    shot(page, "refused-late-%d" % width)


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
            put("sources", {"sources": []})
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
            send(PLACED)
            page.goto(URL + "/models")
            if not page.get_by_text("the fewest points goes first").is_visible():
                fail("%d px: the page with places does not say fewest points goes first" % width)
            if page.get_by_text("free ones are asked first").count():
                fail("%d px: the page with places still says the old order" % width)
            check_placed(page, width)
            no_sideways_scroll(page, "%d px: the placed page" % width)
            shot(page, "models-placed-%d" % width)
            print("ok at %d px: the placed page" % width)

            put("sources", {"sources": SOURCES})
            send(AWAY)
            page.goto(URL + "/models")
            for summary in page.locator(".score-job summary").all():
                summary.click()
            check_away(page, width)
            no_sideways_scroll(page, "%d px: the page with sources away" % width)
            shot(page, "models-away-%d" % width)
            print("ok at %d px: the models that are away" % width)
            check_try_again(page, width)
            print("ok at %d px: Try again, pressed" % width)
            page.close()
        browser.close()
    print("PASS")


if __name__ == "__main__":
    main()
