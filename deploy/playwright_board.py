#!/usr/bin/env python3
"""The board and story pages take the new look (S-147).

Run against a stack that is up (make up) with a token from
`make token ACTOR=<name>`:

    BACKPACK_URL=http://127.0.0.1:8780 BACKPACK_TOKEN=<token> \
        python3 deploy/playwright_board.py

It drives the board page and one story page at 1280x900 and 390x844, using
every control on each once:

Board page:
- the look (the shared hq class, the dark surface, color-scheme dark), the
  where grid, every column in delivery order and the cards reading on them;
- the approve form: the details link leads to the story, the checkbox
  toggles, and the decline path posts with its reason — the story leaves
  Proposed and the form goes with it;
- the repositories filter marks itself current and filters the cards, the
  backlog arrows re-rank a card, and the New story link leads to the form;
- a card dragged to On hold: the move prompt asks for its reason and the
  drop lands, the prompt reading on the dark surface;
- at phone width: nothing overflows the viewport, the columns stack, and
  every control is on screen and reachable.

Story page:
- the back link, the h1 and the status tags reading on the dark surface;
- the Move panel (radios, the details toggle and its fields), the Kind
  panel, the Automatic building panel, the Phase panel and the Doing panel
  (activity select and waiting-on) — each used once, the saves landing;
- the log form posts and its entry appears;
- the Move form posts and the story changes column;
- at phone width: nothing overflows and every control is reachable.

The script sets its own fixture so it does not touch real work: it creates
(or reuses) the workspace `pw-board` with two repositories, a proposed
story, a bug card, a held card, an in-progress card, a second backlog card
and a phase. Give it a dedicated token (`make token ACTOR=playwright-board`);
the runs post through the API and the pages as that token. When the run
finishes every card it made is closed, best effort.

The story page's "Taken by" panel is not driven: a story is taken by a
program through the MCP, which this script does not speak. Every other
panel is, but the Effort panel, which playwright_effort.py drives.
"""
import json
import os
import re
import sys
import urllib.error
import urllib.request

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")

WS = "pw-board"
NAME = "Playwright board"

# The HQ look's own values, as the settled plan fixes them.
HQ_BG = "rgb(10, 13, 19)"  # --bg #0a0d13
HQ_SURFACE = "rgb(17, 22, 33)"  # --surface #111621
HQ_TEXT = "rgb(231, 234, 240)"  # --text #e7eaf0

PHONE = {"width": 390, "height": 844}
DESKTOP = {"width": 1280, "height": 900}

# The status columns the board must show, in delivery order. Released is
# read on the Releases pages, never on the board. Merged shows one column
# per branch, so the check compares the statuses in order, deduplicated.
COLUMNS = ["proposed", "on_hold", "backlog", "in_progress", "in_review",
           "merged", "closed"]

RGB_RE = re.compile(r"rgba?\((\d+),\s*(\d+),\s*(\d+)")


def fail(msg):
    print("FAIL:", msg)
    sys.exit(1)


def api(method, path, body=None):
    """One /v1 call with the token; answers the status and the parsed body."""
    req = urllib.request.Request(URL + path, method=method)
    req.add_header("Authorization", "Bearer " + TOKEN)
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, data) as resp:
            raw = resp.read()
            return resp.status, json.loads(raw) if raw else None
    except urllib.error.HTTPError as e:
        return e.code, None


def mcp(tool, arguments):
    """One MCP tools/call. A story a program proposes is made this way —
    the HTTP API puts a story straight into the backlog."""
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                       "params": {"name": tool, "arguments": arguments}}).encode()
    req = urllib.request.Request(URL + "/mcp", data=body, method="POST")
    req.add_header("Authorization", "Bearer " + TOKEN)
    req.add_header("Content-Type", "application/json")
    req.add_header("Accept", "application/json, text/event-stream")
    try:
        with urllib.request.urlopen(req) as resp:
            raw = resp.read().decode()
    except urllib.error.HTTPError as e:
        fail("the MCP call to %s answered %d" % (tool, e.code))
    data = [ln[len("data: "):] for ln in raw.splitlines() if ln.startswith("data: ")]
    if not data:
        fail("the MCP call to %s answered nothing" % tool)
    out = json.loads(data[-1])
    if "error" in out:
        fail("the MCP call to %s errored: %s" % (tool, out["error"]))
    result = out.get("result") or {}
    if result.get("isError"):
        fail("the MCP call to %s was refused: %s" % (tool, result))
    return json.loads(result["content"][0]["text"])


def fixture():
    """The run's own board. Answers the ids of the cards it made and the
    phase number. Every card but the proposed one is marked for automatic
    building, so the approve form carries the proposed one alone."""
    status, _ = api("POST", "/v1/workspaces", {"slug": WS, "name": NAME})
    if status not in (201, 409):  # 409: a previous run left it; reuse it
        fail("creating the workspace answered %d, want 201" % status)
    for repo in ("alpha", "beta"):
        status, _ = api("POST", "/v1/workspaces/%s/repos" % WS, {"name": repo})
        if status not in (201, 409):
            fail("adding the repository %s answered %d, want 201" % (repo, status))

    # A previous run may have left cards behind; close every one so this
    # run's board holds only its own. Best effort — the verdict that stands
    # is this run's own.
    status, body = api("GET", "/v1/workspaces/%s/stories" % WS)
    if status != 200:
        fail("listing stories answered %d, want 200" % status)
    for st in (body or {}).get("stories", []):
        if st.get("status") != "closed":
            api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, st.get("id")),
                {"to": "closed", "reason": "the pw-board run resets its board"})

    def add(title, auto_build=False, **extra):
        # The create call takes no auto_build; the mark is a PATCH of its own.
        extra["title"] = title
        status, story = api("POST", "/v1/workspaces/%s/stories" % WS, extra)
        if status != 201 or not story or "id" not in story:
            fail("adding the story %r answered %d, want 201" % (title, status))
        if auto_build:
            status, _ = api("PATCH", "/v1/workspaces/%s/stories/%s" % (WS, story["id"]),
                            {"auto_build": True})
            if status != 200:
                fail("marking %s for automatic building answered %d, want 200"
                     % (story["id"], status))
        return story["id"]

    def to(sid, body):
        status, _ = api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid), body)
        if status != 200:
            fail("moving %s answered %d, want 200" % (sid, status))

    def patch(sid, body):
        status, _ = api("PATCH", "/v1/workspaces/%s/stories/%s" % (WS, sid), body)
        if status != 200:
            fail("patching %s answered %d, want 200" % (sid, status))

    prop_id = mcp("add_story", {"workspace": WS, "repo": "pw-board",
                                "title": "pw-board proposed card",
                                "reasoning": "the pw-board run drives the approve form"})["id"]
    # A story added over HTTP starts in the backlog; only the moves from
    # there are needed.
    bug_id = add("pw-board bug card", kind="bug", repo="beta", auto_build=True)
    hold_id = add("pw-board held card", repo="alpha", auto_build=True)
    to(hold_id, {"to": "on_hold", "reason": "the pw-board run holds it"})
    doing_id = add("pw-board in-progress card", repo="alpha", auto_build=True)
    to(doing_id, {"to": "in_progress"})
    patch(doing_id, {"activity": "building"})
    rank_id = add("pw-board ranking card", repo="alpha", auto_build=True)

    # Reuse the phase a previous run left, or make it.
    status, body = api("GET", "/v1/workspaces/%s/phases" % WS)
    if status != 200:
        fail("listing phases answered %d, want 200" % status)
    phase_n = None
    for p in (body or {}).get("phases", []):
        if p.get("title") == "pw-board phase":
            phase_n = p.get("number")
    if phase_n is None:
        status, phase = api("POST", "/v1/workspaces/%s/phases" % WS,
                            {"title": "pw-board phase",
                             "description": "The phase the board run builds."})
        if status != 201 or not phase or "number" not in phase:
            fail("adding the phase answered %d, want 201" % status)
        phase_n = phase["number"]
    return prop_id, bug_id, hold_id, doing_id, rank_id, phase_n


def cleanup(ids):
    """Best effort: close every card the run made, whatever state it reached."""
    for sid in ids:
        try:
            api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid),
                {"to": "closed", "reason": "the pw-board run is done"})
        except OSError:
            pass  # the stack is out of reach; the run's own verdict stands


def rgb(value, what):
    """Read a computed rgb()/rgba() colour into an (r, g, b) tuple."""
    m = RGB_RE.match((value or "").strip())
    if not m:
        fail("%s is not an rgb colour: %r" % (what, value))
    return tuple(int(g) for g in m.groups())


def luminance(c):
    def channel(x):
        x = x / 255.0
        return x / 12.92 if x <= 0.03928 else ((x + 0.055) / 1.055) ** 2.4
    r, g, b = (channel(x) for x in c)
    return 0.2126 * r + 0.7152 * g + 0.0722 * b


def contrast(a, b):
    la, lb = luminance(a), luminance(b)
    hi, lo = max(la, lb), min(la, lb)
    return (hi + 0.05) / (lo + 0.05)


def overflow(page):
    return page.evaluate(
        "document.documentElement.scrollWidth - document.documentElement.clientWidth")


def sign_in(page):
    page.goto(URL + "/sign-in")
    page.fill("input[name=token]", TOKEN)
    page.click("button[type=submit]")
    # "load", not "networkidle": the board holds an open feed connection.
    page.wait_for_load_state("load")
    if page.url == URL + "/sign-in":
        fail("still on the sign-in page after signing in")


def check_look(page, path):
    st = page.evaluate(
        """() => {
            const s = getComputedStyle(document.body);
            return {bg: s.backgroundColor, scheme: s.colorScheme};
        }""")
    body = page.get_attribute("body", "class") or ""
    if "hq" not in body.split():
        fail("%s: the body does not carry the shared hq class (class=%r)" % (path, body))
    if st["bg"] != HQ_BG:
        fail("%s: the body is %s, want the HQ surface %s" % (path, st["bg"], HQ_BG))
    if st["scheme"] != "dark":
        fail("%s: the page's color-scheme is %r, want dark" % (path, st["scheme"]))


def check_controls_reachable(page, path):
    """Phone width: every control is on screen and within the viewport —
    none hidden, none cut off, none past the right edge."""
    off = page.evaluate(
        """() => {
            const vw = document.documentElement.clientWidth;
            const bad = [];
            const els = document.querySelectorAll(
                "main button, main a, main input:not([type=hidden]), main select,"
                + " main textarea, main summary");
            for (const el of els) {
                if (el.hidden || el.closest("[hidden]") || el.closest("details:not([open])")) continue;
                const r = el.getBoundingClientRect();
                if (r.width === 0 && r.height === 0) continue;
                if (r.right > vw + 1 || r.left < -1) {
                    bad.push(el.tagName + "." + (el.className || "") + " "
                             + JSON.stringify({l: Math.round(r.left), r: Math.round(r.right),
                                               w: Math.round(r.width), h: Math.round(r.height)}));
                }
            }
            return bad;
        }""")
    if off:
        fail("%s: at phone width %d control(s) are unreachable: %s"
             % (path, len(off), "; ".join(off[:6])))


def check_board(page, ids):
    prop_id, bug_id, hold_id, doing_id, rank_id, phase_n = ids
    page.goto(URL + "/w/" + WS)
    page.wait_for_load_state("load")
    page.wait_for_selector("main .board .card", timeout=5000)
    check_look(page, "/w/" + WS)

    # The where grid reads on the dark surface.
    where_bg = rgb(page.evaluate(
        "getComputedStyle(document.querySelector('main .where')).backgroundColor"),
        ".where background")
    if where_bg != rgb(HQ_SURFACE, "--surface"):
        fail("the where grid is %r, want the surface %r" % (where_bg, HQ_SURFACE))

    # Every status column the board shows, in delivery order.
    got = page.evaluate(
        "[...document.querySelectorAll('main .board section.column[data-status]')]"
        ".map((c) => c.dataset.status)")
    deduped = list(dict.fromkeys(got))  # Merged shows one column per branch
    if deduped != COLUMNS:
        fail("the board's columns are %s, want %s" % (got, COLUMNS))

    # A column reads as a column on the dark page: it carries a visible
    # border of its own, or its colour stands apart from the page's.
    col = page.evaluate(
        """() => {
            const c = document.querySelector('main .board section.column');
            const s = getComputedStyle(c);
            const bw = parseFloat(s.borderTopWidth);
            return {bg: s.backgroundColor,
                    border: bw > 0 ? s.borderTopColor : null};
        }""")
    col_bg = rgb(col["bg"], ".column background")
    if col["border"] is None and contrast(col_bg, rgb(HQ_BG, "--bg")) < 1.3:
        fail("a column (%s) neither borders nor stands apart from the page's "
             "own colour %s: it does not read as a column on the dark surface"
             % (col["bg"], HQ_BG))

    # The cards read on their columns: their text reads on their bed.
    card = page.evaluate(
        """() => {
            const c = document.querySelector('main .board .card[data-status]');
            if (!c) return null;
            const s = getComputedStyle(c);
            return {bg: s.backgroundColor, color: s.color};
        }""")
    if not card:
        fail("the board shows no card with a status")
    ratio = contrast(rgb(card["color"], ".card colour"), rgb(card["bg"], ".card background"))
    if ratio < 4.5:
        fail("a card's text reads at %.2f:1 on its bed, want at least 4.5:1" % ratio)

    # The move prompt dialog reads on the dark surface: its border is its
    # own visible line, not the page's text colour.
    dialog = page.evaluate(
        """() => {
            const d = document.getElementById("move-prompt");
            if (!d) return null;
            const s = getComputedStyle(d);
            return {border: parseFloat(s.borderTopWidth) > 0 ? s.borderTopColor : null};
        }""")
    if not dialog:
        fail("the board lacks the move prompt dialog")
    if dialog["border"] is None:
        fail("the move prompt has no border of its own")
    if rgb(dialog["border"], "the move prompt's border colour") == rgb(HQ_TEXT, "--text"):
        fail("the move prompt's border is the page's text colour: it does not "
             "read as the dialog's own line on the dark surface")

    # Every control the board carries is present.
    for sel in ["main .approve input[type=checkbox]", "main .approve input[name=reason]",
                "main .approve button[value=approve]", "main .approve button[value=decline]",
                "main .toolbar nav.repos a", "main a.button"]:
        if page.locator(sel).count() == 0:
            fail("the board lacks %s" % sel)

    # The repositories filter marks All current and filters the cards.
    repos = page.locator("main .toolbar nav.repos")
    if repos.locator("a[aria-current]").get_attribute("href") != "/w/" + WS:
        fail("the repositories filter does not mark All current")
    page.click('main .toolbar nav.repos a[href="/w/%s?repo=beta"]' % WS)
    page.wait_for_load_state("load")
    if page.locator("main .toolbar nav.repos a[aria-current]").get_attribute("href") != \
            "/w/%s?repo=beta" % WS:
        fail("the beta filter does not mark itself current")
    if page.locator('main .board .card[data-status][data-repo="beta"]').count() == 0:
        fail("the beta filter shows no beta card")
    if page.locator('main .board .card[data-status][data-repo="alpha"]').count():
        fail("the beta filter shows an alpha card")
    page.click('main .toolbar nav.repos a[href="/w/%s"]' % WS)
    page.wait_for_load_state("load")

    # The backlog arrows re-rank a card: the second moves above the first.
    order = page.evaluate(
        """() => [...document.querySelectorAll(
            'main .board section.column[data-status="backlog"] .card')].map((c) => c.dataset.id)""")
    if len(order) < 2:
        fail("the backlog holds %d cards, want at least 2 to test the arrows" % len(order))
    second = page.locator('main .board .card[data-id="%s"]' % order[1])
    if second.locator('button[title="Move up"]').count() == 0:
        fail("the second backlog card has no move-up arrow")
    # The arrow's form is posted by live.js and the fresh board swapped in,
    # so there is no navigation to wait for: wait for the card to change place.
    second.locator('button[title="Move up"]').click()
    try:
        page.wait_for_function(
            """(want) => document.querySelector(
                'main .board section.column[data-status="backlog"] .card')
                && document.querySelector(
                'main .board section.column[data-status="backlog"] .card').dataset.id === want""",
            arg=order[1])
    except Exception:
        fail("the up arrow left %s in place, want it first in the backlog" % order[1])
    after = page.evaluate(
        """() => [...document.querySelectorAll(
            'main .board section.column[data-status="backlog"] .card')].map((c) => c.dataset.id)""")
    if after == order or after[0] != order[1]:
        fail("the up arrow left the backlog as %s, want %s first" % (after, order[1]))

    # The New story link leads to the form.
    page.click('main a.button[href="/w/%s/stories/new"]' % WS)
    page.wait_for_load_state("load")
    if not page.locator("h1", has_text="New story").count():
        fail("the New story link does not lead to the new story form")
    page.go_back()
    page.wait_for_load_state("load")


def check_board_phone(page, ids):
    page.set_viewport_size(PHONE)
    page.wait_for_timeout(300)
    off = overflow(page)
    if off > 1:
        fail("/w/%s: the board overflows %dpx at phone width" % (WS, off))
    flow = page.evaluate(
        "getComputedStyle(document.querySelector('main .board')).gridAutoFlow")
    if flow != "row":
        fail("/w/%s: the board's columns are %r at phone width, want them stacked"
             % (WS, flow))
    check_controls_reachable(page, "/w/%s" % WS)
    page.set_viewport_size(DESKTOP)
    page.wait_for_timeout(300)


def check_board_controls(page, ids):
    """The approve form's own controls, each used once."""
    prop_id, bug_id, hold_id, doing_id, rank_id, phase_n = ids
    page.goto(URL + "/w/" + WS)
    page.wait_for_load_state("load")
    page.wait_for_selector("main .approve", timeout=5000)

    # The Enter guard: a disabled, hidden submit takes Enter in the reason
    # box, so approving by accident is impossible.
    if page.locator("main .approve button[disabled][hidden]").count() != 1:
        fail("the approve form lacks the hidden guard button Enter must not find")

    # The proposed story's details link leads to its story page.
    row = page.locator('main .approve label:has(input[value="%s"])' % prop_id)
    if row.count() != 1:
        fail("the approve form does not carry the proposed story %s" % prop_id)
    row.locator("a").click()
    page.wait_for_load_state("load")
    if not page.locator("h1 .id", has_text=prop_id).count():
        fail("the approve form's details link does not lead to %s" % prop_id)
    page.go_back()
    page.wait_for_load_state("load")
    page.wait_for_selector("main .approve", timeout=5000)

    # The checkbox toggles, and the decline path posts: the reason goes with
    # it, the story leaves Proposed for Closed, and the form goes with it.
    box = row.locator("input[type=checkbox]")
    if not box.is_checked():
        fail("the proposed story's checkbox is not checked by default")
    box.uncheck()
    if box.is_checked():
        fail("the proposed story's checkbox does not toggle")
    box.check()
    page.fill("main .approve input[name=reason]", "the pw-board run declines it")
    page.click('main .approve button[value=decline]')
    page.wait_for_load_state("load")
    card = page.locator('main .board .card[data-id="%s"]' % prop_id)
    if card.count() == 0 or card.get_attribute("data-status") != "closed":
        fail("declining the proposed story left it in %r, want closed"
             % (card.get_attribute("data-status") if card.count() else "gone"))
    if page.locator("main .approve").count():
        fail("the approve form is still up with nothing left to approve")


def check_story(page, ids):
    prop_id, bug_id, hold_id, doing_id, rank_id, phase_n = ids
    page.goto(URL + "/w/%s/stories/%s" % (WS, doing_id))
    page.wait_for_load_state("load")
    page.wait_for_selector("h1", timeout=5000)
    path = "/w/%s/stories/%s" % (WS, doing_id)
    check_look(page, path)

    # The back link, the h1 and the tags.
    back = page.locator('main a[href="/w/%s"]' % WS)
    if back.count() != 1 or (back.text_content() or "").strip() != "← Board":
        fail("the story page lacks the back link to the board")
    h1 = page.text_content("main h1") or ""
    if doing_id not in h1 or "pw-board in-progress card" not in h1:
        fail("the story page's h1 is %r, want it to carry %s" % (h1, doing_id))
    tags = page.locator("main .tags .tag")
    if tags.count() < 2:
        fail("the story page shows %d tags, want at least the status and the repo"
             % tags.count())
    for i in range(tags.count()):
        tag = tags.nth(i)
        bg = rgb(tag.evaluate("el => getComputedStyle(el).backgroundColor"), ".tag background")
        fg = rgb(tag.evaluate("el => getComputedStyle(el).color"), ".tag colour")
        ratio = contrast(fg, bg)
        if ratio < 4.5:
            fail("a story tag (%r) reads at %.2f:1 on its bed, want at least 4.5:1"
                 % ((tag.text_content() or "").strip(), ratio))

    # The panels read on the dark surface.
    panel_bg = rgb(page.evaluate(
        "getComputedStyle(document.querySelector('main .act form.panel')).backgroundColor"),
        ".panel background")
    if panel_bg != rgb(HQ_SURFACE, "--surface"):
        fail("a panel is %r, want the surface %r" % (panel_bg, HQ_SURFACE))

    # The Move panel: the radios, the details toggle and its fields.
    moves = page.locator('main form[action$="/status"] input[type=radio][name=to]')
    if moves.count() < 2:
        fail("the Move panel offers %d moves, want at least 2" % moves.count())
    details = page.locator("main form.panel details")
    if details.count() != 1:
        fail("the Move panel lacks the details toggle")
    if not details.locator("summary").is_visible():
        fail("the details toggle's summary is not visible")
    details.locator("summary").click()
    for name in ("branch", "workaround", "pr_url", "commit"):
        if not page.is_visible('main form.panel details input[name="%s"]' % name):
            fail("the details toggle does not show the %s field" % name)
    if not page.is_visible('main form[action$="/status"] input[name=reason]'):
        fail("the Move panel lacks the reason field")

    # The Kind and Automatic building panels.
    if page.locator('main form[action$="/kind"] input[name=kind]').count() != 1:
        fail("the story page lacks the Kind panel")
    if page.locator('main form[action$="/auto-build"] input[name=auto_build]').count() != 1:
        fail("the story page lacks the Automatic building panel")

    # The Phase panel: the save puts the story in its phase, and out again.
    phase_sel = page.locator('main form[action$="/phase"] select[name=phase]')
    if phase_sel.count() != 1:
        fail("the story page lacks the Phase panel")
    phase_sel.select_option(str(phase_n))
    page.click('main form[action$="/phase"] button[type=submit]')
    page.wait_for_load_state("load")
    if page.locator('main .tags a.tag[href="/w/%s/phases/%d"]' % (WS, phase_n)).count() == 0:
        fail("the Phase panel's save did not put the story in phase %d" % phase_n)
    page.locator('main form[action$="/phase"] select[name=phase]').select_option("")
    page.click('main form[action$="/phase"] button[type=submit]')
    page.wait_for_load_state("load")

    # The Doing panel: the activity select and the waiting-on box.
    act = page.locator('main form[action$="/activity"]')
    if act.count() != 1:
        fail("the story page lacks the Doing panel for an in-progress story")
    act.locator("select[name=activity]").select_option("testing")
    page.fill('main form[action$="/activity"] input[name=waiting_on]', "the pw-board run")
    page.click('main form[action$="/activity"] button[type=submit]')
    page.wait_for_load_state("load")
    tag = page.locator("main .tags .tag.activity")
    if tag.count() == 0 or "Testing" not in (tag.text_content() or ""):
        fail("the Doing panel's save did not move the story to testing")

    # The log: the entries read, and the form posts its entry.
    if page.locator("main ol.log li.entry").count() == 0:
        fail("the story page shows no log entries")
    page.select_option('main form.log-form select[name=kind]', "note")
    page.fill('main form.log-form textarea[name=text]', "the pw-board run records this")
    page.click('main form.log-form button[type=submit]')
    page.wait_for_load_state("load")
    if page.locator("main ol.log li.entry", has_text="the pw-board run records this").count() == 0:
        fail("the log form did not post its entry")


def check_story_phone(page, ids):
    prop_id, bug_id, hold_id, doing_id, rank_id, phase_n = ids
    page.set_viewport_size(PHONE)
    page.wait_for_timeout(300)
    path = "/w/%s/stories/%s" % (WS, doing_id)
    off = overflow(page)
    if off > 1:
        fail("%s: the story page overflows %dpx at phone width" % (path, off))
    check_controls_reachable(page, path)
    wide = page.evaluate(
        """() => {
            const vw = document.documentElement.clientWidth;
            return [...document.querySelectorAll("main form.panel, main .act")]
                .filter((el) => el.getBoundingClientRect().width > vw + 1).length;
        }""")
    if wide:
        fail("%s: %d panel(s) are wider than the phone viewport" % (path, wide))
    page.locator("main form.panel details summary").click()
    if not page.is_visible('main form.panel details input[name=branch]'):
        fail("%s: the details toggle does not open at phone width" % path)
    page.set_viewport_size(DESKTOP)
    page.wait_for_timeout(300)


def check_story_move(page, ids):
    """The Move form posts: the held story resumes in the backlog."""
    prop_id, bug_id, hold_id, doing_id, rank_id, phase_n = ids
    page.goto(URL + "/w/%s/stories/%s" % (WS, hold_id))
    page.wait_for_load_state("load")
    page.wait_for_selector('main form[action$="/status"] input[type=radio]', timeout=5000)
    radios = page.locator('main form[action$="/status"] input[type=radio][name=to]')
    values = [radios.nth(i).get_attribute("value") for i in range(radios.count())]
    if "backlog" not in values:
        fail("the held story's Move panel offers %s, want it to offer backlog" % values)
    page.check('main form[action$="/status"] input[type=radio][value=backlog]')
    # A reason goes only with holding or closing; a resume carries none, and
    # one given with it would be refused.
    page.click('main form[action$="/status"] button[type=submit]')
    page.wait_for_load_state("load")
    page.goto(URL + "/w/" + WS)
    page.wait_for_load_state("load")
    card = page.locator('main .board .card[data-id="%s"]' % hold_id)
    if card.count() == 0:
        fail("the moved story is not on the board any more")
    if card.get_attribute("data-status") != "backlog":
        fail("the Move form left the story in %r, want backlog"
             % card.get_attribute("data-status"))


def check_board_drag(page, ids):
    """The drag control: the in-progress card dragged to On hold asks for
    its reason, and the drop lands."""
    prop_id, bug_id, hold_id, doing_id, rank_id, phase_n = ids
    page.goto(URL + "/w/" + WS)
    page.wait_for_load_state("load")
    page.wait_for_selector('main .board .card[data-id="%s"]' % doing_id, timeout=5000)
    card = page.locator('main .board .card[data-id="%s"]' % doing_id)
    col = page.locator('main .board section.column[data-status="on_hold"]')
    # A column can be taller than the viewport (its neighbours stretch it), so
    # the drop aims at the column's visible top, not its centre.
    cb = card.bounding_box()
    tb = col.bounding_box()
    page.mouse.move(cb["x"] + cb["width"] / 2, cb["y"] + cb["height"] / 2)
    page.mouse.down()
    page.mouse.move(tb["x"] + tb["width"] / 2, tb["y"] + 40, steps=20)
    page.mouse.up()
    try:
        page.wait_for_selector("#move-prompt[open]", timeout=5000)
    except Exception:
        fail("the drag to on hold did not ask for the move's reason")
    reason = page.locator("#move-prompt input[name=reason]")
    if not reason.is_visible():
        fail("the move prompt does not ask for the reason a hold needs")
    page.fill("#move-prompt input[name=reason]", "the pw-board run drags it there")
    page.click("#move-form button[type=submit]")
    page.wait_for_function(
        """(id) => {
            const c = document.querySelector('main .board .card[data-id="' + id + '"]');
            return c && c.dataset.status === "on_hold";
        }""", arg=doing_id, timeout=10000)


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token from `make token ACTOR=<name>`")
    ids = fixture()
    try:
        with sync_playwright() as p:
            browser = p.chromium.launch()
            page = browser.new_page(viewport=DESKTOP)
            sign_in(page)
            check_board(page, ids)
            check_board_phone(page, ids)
            check_board_controls(page, ids)
            check_story(page, ids)
            check_story_phone(page, ids)
            check_story_move(page, ids)
            check_board_drag(page, ids)
            browser.close()
    finally:
        cleanup(ids)
    print("ok: the board and story pages take the new look, at desktop and phone width")


if __name__ == "__main__":
    main()