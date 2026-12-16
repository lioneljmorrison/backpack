#!/usr/bin/env python3
"""Search, the new-story form, attachments and sign-in take the new look (S-149).

Run against a stack that is up with a token from `make token ACTOR=<name>`:

    BACKPACK_URL=http://127.0.0.1:8780 BACKPACK_TOKEN=<token> \
        python3 deploy/playwright_last.py

Set BACKPACK_SHOT_DIR to a directory to save a screenshot of every page at
both widths while it runs (for eyeballing the look; the run does not need it).

It drives the four pages of the sweep at 1280x900 and 390x844, using every
control on each once:

Sign-in:
- the look before signing in (the shared hq class, the dark surface,
  color-scheme dark), the explanation and its code reading on it;
- a wrong token is refused on the page: the error alert arrives and reads at
  least 4.5:1 on its bed;
- the right token signs in once and lands on the board.

New-story form:
- the look: every field reads on the dark surface, the labels at least
  4.5:1;
- every control is there: title, description, goal, plan, the bug check, the
  repository select (two repositories), the phase select and the Place it
  select (both offering the fixture's work);
- the form posts and the story joins the backlog with what was typed into
  it, and lands on its own page.

Search:
- the look: the box and its button read on the dark surface;
- a query finds the fixture's story: the row carries its kind, its id, its
  title and its status tag, every tag at least 4.5:1 on its bed, and the row
  leads to the story;
- a query nothing matches says so;
- at phone width the box is wide enough to type in and nothing overflows.

Attachments (on the fixture's story):
- the look: the file list and the upload panel read on the dark surface;
- the native file control reads on dark (color-scheme dark reaches it);
- a .md file goes up through the UI and joins the list with its name and
  size; an image goes up too and reads as an image;
- the Remove control takes a file back down;
- at phone width the upload panel and its button fit and nothing overflows.

The script sets its own fixture so it does not touch real work: it creates
(or reuses) the workspace `pw-last` with two repositories, one phase and one
story to search for and attach to. Give it a dedicated token
(`make token ACTOR=playwright-last`); the runs post through the API and the
pages as that token. When the run finishes every card it made is closed,
best effort.
"""
import base64
import json
import os
import re
import sys
import tempfile
import time
import urllib.error
import urllib.request

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")
SHOT_DIR = os.environ.get("BACKPACK_SHOT_DIR", "")

WS = "pw-last"
NAME = "PW Last"

# The HQ look's own values, as the settled plan fixes them.
HQ_BG = "rgb(10, 13, 19)"  # --bg #0a0d13
HQ_SURFACE = "rgb(17, 22, 33)"  # --surface #111621
HQ_TEXT = "rgb(231, 234, 240)"  # --text #e7eaf0
HQ_MUTED = "rgb(169, 178, 195)"  # --muted #a9b2c3
HQ_BAD = "rgb(255, 122, 107)"  # --bad #ff7a6b
HQ_BAD_BG = "rgb(58, 27, 24)"  # --bad-bg #3a1b18

PHONE = {"width": 390, "height": 844}
DESKTOP = {"width": 1280, "height": 900}

# The fixture's search bait: the words the search must find.
FINDABLE = "findable"
SEEDED_TITLE = "The %s story the sweep must answer" % FINDABLE
FORM_TITLE = "A story the form added through the page"
FORM_GOAL = "The form carries the goal it was given"

# A one-pixel PNG, invented for the run: the attachment list must read an
# image as an image, and the bytes are this script's own.
PNG_BYTES = base64.b64decode(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk"
    "+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")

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


def fixture():
    """The run's own board: two repositories, one phase, one story to search
    for and attach to. A previous run may have left work behind; the fixture
    closes every card it finds and reuses its phase by title."""
    status, _ = api("POST", "/v1/workspaces", {"slug": WS, "name": NAME})
    if status not in (201, 409):  # 409: a previous run left it; reuse it
        fail("creating the workspace answered %d, want 201" % status)
    for repo in ("alpha", "beta"):
        status, _ = api("POST", "/v1/workspaces/%s/repos" % WS, {"name": repo})
        if status not in (201, 409):
            fail("adding the repository %s answered %d, want 201" % (repo, status))

    # Close every card a previous run left, best effort — the verdict that
    # stands is this run's own.
    status, body = api("GET", "/v1/workspaces/%s/stories" % WS)
    if status != 200:
        fail("listing stories answered %d, want 200" % status)
    for st in (body or {}).get("stories", []):
        if st.get("status") != "closed":
            api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, st.get("id")),
                {"to": "closed", "reason": "the pw-last run resets its board"})

    made = []

    # The phase the new-story form's phase select offers.
    status, phases = api("GET", "/v1/workspaces/%s/phases" % WS)
    if status != 200:
        fail("listing phases answered %d, want 200" % status)
    phase_n = None
    for p in (phases or {}).get("phases", []):
        if p.get("title") == "Seeding phase" and not p.get("closed"):
            phase_n = p.get("number")
            break
    if phase_n is None:
        status, phase = api("POST", "/v1/workspaces/%s/phases" % WS,
                            {"title": "Seeding phase",
                             "description": "The phase the last sweep drives."})
        if status != 201 or not phase or "number" not in phase:
            fail("adding the phase answered %d, want 201" % status)
        phase_n = phase["number"]

    # The story the search finds and the attachments go on.
    status, st = api("POST", "/v1/workspaces/%s/stories" % WS,
                     {"title": SEEDED_TITLE, "repo": "alpha"})
    if status != 201 or not st or "id" not in st:
        fail("adding the seeded story answered %d, want 201" % status)
    sid = st["id"]
    made.append(sid)

    # The index syncs from the board's changes; give it a moment so the
    # search check does not race it.
    for _ in range(20):
        status, body = api("GET", "/v1/workspaces/%s/search?q=%s" % (WS, FINDABLE))
        if status == 200 and (body or {}).get("results"):
            break
        time.sleep(0.5)
    else:
        fail("the search never found %r" % FINDABLE)

    return {"made": made, "seeded": sid, "phase_n": phase_n}


def cleanup(fx):
    """Best effort: close every card the run made, whatever state they
    reached."""
    for sid in fx["made"]:
        try:
            api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid),
                {"to": "closed", "reason": "the pw-last run is done"})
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


def check_reads(page, selector, what, min_ratio=4.5):
    """The element's text colour against its own background (or the page's
    when it is transparent): at least min_ratio:1."""
    got = page.evaluate(
        """(sel) => {
            const el = document.querySelector(sel);
            if (!el) return null;
            const s = getComputedStyle(el);
            let bg = s.backgroundColor;
            let node = el;
            while ((bg === "rgba(0, 0, 0, 0)" || bg === "transparent")
                   && node.parentElement) {
                node = node.parentElement;
                bg = getComputedStyle(node).backgroundColor;
            }
            return {fg: s.color, bg: bg};
        }""", selector)
    if got is None:
        fail("no %s on the page" % what)
    fg, bg = rgb(got["fg"], what + " colour"), rgb(got["bg"], what + " bed")
    ratio = contrast(fg, bg)
    if ratio < min_ratio:
        fail("%s reads at %.2f:1 (%s on %s), want at least %s:1"
             % (what, ratio, got["fg"], got["bg"], min_ratio))


def overflow(page):
    return page.evaluate(
        "document.documentElement.scrollWidth - document.documentElement.clientWidth")


def shot(page, name):
    if SHOT_DIR:
        page.screenshot(path=os.path.join(SHOT_DIR, name + ".png"), full_page=True)


def sign_in(page):
    page.goto(URL + "/sign-in")
    page.fill("input[name=token]", TOKEN)
    page.click("button[type=submit]")
    # "load", not "networkidle": the pages hold an open feed connection.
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


def check_phone(page, path):
    """Phone width on the page as it stands: nothing overflows and every
    control is reachable."""
    page.set_viewport_size(PHONE)
    page.wait_for_timeout(300)
    off = overflow(page)
    if off > 1:
        fail("%s: the page overflows %dpx at phone width" % (path, off))
    check_controls_reachable(page, path)


def back_to_desktop(page):
    page.set_viewport_size(DESKTOP)
    page.wait_for_timeout(300)


def check_signin(page):
    """The sign-in page, before the one real sign-in the run does."""
    page.goto(URL + "/sign-in")
    page.wait_for_load_state("load")
    path = "/sign-in"
    check_look(page, path)
    if (page.text_content("main h1") or "").strip() != "Sign in":
        fail("%s: the heading is not 'Sign in'" % path)
    shot(page, "signin-desktop")

    # The explanation and its code read on the dark surface.
    check_reads(page, "main .signin p", "the sign-in explanation")
    check_reads(page, "main .signin code", "the make token code")

    # A wrong token is refused on the page: the alert arrives and reads.
    page.fill("input[name=token]", "not-a-real-token")
    page.click("button[type=submit]")
    page.wait_for_load_state("load")
    if page.url != URL + "/sign-in":
        fail("%s: a wrong token left the sign-in page (%s)" % (path, page.url))
    alert = page.locator("main .error")
    if alert.count() != 1:
        fail("%s: a wrong token shows %d error alerts, want 1" % (path, alert.count()))
    if "not recognised" not in (alert.text_content() or ""):
        fail("%s: the error does not say the token was not recognised: %r"
             % (path, (alert.text_content() or "").strip()))
    check_reads(page, "main .error", "the sign-in error")
    shot(page, "signin-error-desktop")

    # The box and the button reach at phone width.
    check_phone(page, path)
    shot(page, "signin-error-phone")
    back_to_desktop(page)

    # The one real sign-in of the run: the throwaway token lands on the
    # board, signed in.
    sign_in(page)
    if page.url != URL + "/":
        fail("signing in landed on %s, want the board" % page.url)
    if page.locator("main").count() != 1:
        fail("the board did not load after signing in")


def check_newstory(page, fx):
    """The new-story form: every control there, the look reads, the form
    posts and the story joins the backlog with what was typed."""
    path = "/w/%s/stories/new" % WS
    page.goto(URL + path)
    page.wait_for_load_state("load")
    check_look(page, path)
    shot(page, "newstory-desktop")

    form = page.locator("main form.panel.story-form")
    if form.count() != 1:
        fail("%s: %d story forms, want 1" % (path, form.count()))

    # Every control the form carries, with the fixture's work in its lists.
    for sel, what in [("input[name=title]", "the title box"),
                      ("textarea[name=description]", "the description"),
                      ("textarea[name=goal]", "the goal"),
                      ("textarea[name=plan]", "the plan"),
                      ("input[type=checkbox][name=kind]", "the bug check"),
                      ("select[name=repo]", "the repository select"),
                      ("select[name=phase]", "the phase select"),
                      ("select[name=after]", "the Place it select"),
                      ("button[type=submit]", "the submit button")]:
        if form.locator(sel).count() != 1:
            fail("%s: the form lacks %s" % (path, what))
    repos = form.locator("select[name=repo] option").all_text_contents()
    if "alpha" not in repos or "beta" not in repos:
        fail("%s: the repository select offers %r, want alpha and beta" % (path, repos))
    phase_opts = form.locator("select[name=phase] option").all_text_contents()
    if not any(o.startswith("%d. Seeding phase" % fx["phase_n"]) for o in phase_opts):
        fail("%s: the phase select offers %r, want the fixture's phase" % (path, phase_opts))
    after_opts = form.locator("select[name=after] option").all_text_contents()
    if not any(fx["seeded"] in o for o in after_opts):
        fail("%s: the Place it select offers %r, want the fixture's story" % (path, after_opts))

    # The labels read on the dark surface.
    check_reads(page, "main .panel label", "a form label")
    check_reads(page, "main input[name=title]", "the title box")
    check_reads(page, "main .panel label.check", "the bug label")

    # The form posts: every field carries its part, and the story lands on
    # its own page, in the backlog.
    form.locator("input[name=title]").fill(FORM_TITLE)
    form.locator("textarea[name=description]").fill("The description the form was given.")
    form.locator("textarea[name=goal]").fill(FORM_GOAL)
    form.locator("textarea[name=plan]").fill("The plan the form was given.")
    form.locator("input[type=checkbox][name=kind]").check()
    form.locator("select[name=repo]").select_option("alpha")
    form.locator("select[name=phase]").select_option("")
    form.locator("select[name=after]").select_option("")
    form.locator("button[type=submit]").click()
    page.wait_for_load_state("load")

    m = re.search(r"/stories/([^/?#]+)$", page.url)
    if not m:
        fail("%s: posting the form landed on %s, want the story's page" % (path, page.url))
    added = m.group(1)
    fx["added"] = added
    fx["made"].append(added)

    status, st = api("GET", "/v1/workspaces/%s/stories/%s" % (WS, added))
    if status != 200:
        fail("reading the story the form added answered %d, want 200" % status)
    st = st or {}
    if st.get("title") != FORM_TITLE:
        fail("the story the form added is titled %r, want %r" % (st.get("title"), FORM_TITLE))
    if st.get("status") != "backlog":
        fail("the story the form added is %r, want backlog" % st.get("status"))
    if st.get("repo") != "alpha":
        fail("the story the form added is in %r, want alpha" % st.get("repo"))
    if st.get("kind") != "bug":
        fail("the story the form added is kind %r, want bug" % st.get("kind"))
    if st.get("goal") != FORM_GOAL:
        fail("the story the form added carries goal %r, want %r" % (st.get("goal"), FORM_GOAL))
    if st.get("description") != "The description the form was given.":
        fail("the story the form added carries the wrong description")
    if st.get("plan") != "The plan the form was given.":
        fail("the story the form added carries the wrong plan")

    # At phone width every field fits and stays reachable.
    page.goto(URL + path)
    page.wait_for_load_state("load")
    check_phone(page, path)
    shot(page, "newstory-phone")
    back_to_desktop(page)


def check_search(page, fx):
    """The search page: the box works, the results read on the dark surface,
    and at phone width the box stays usable."""
    path = "/w/%s/search" % WS
    page.goto(URL + "/w/%s/search?q=%s" % (WS, FINDABLE))
    page.wait_for_load_state("load")
    check_look(page, path)
    shot(page, "search-desktop")

    # The box and its button read on the dark surface.
    check_reads(page, "main .search input", "the search box")
    check_reads(page, "main .search button", "the search button")

    # The fixture's story comes back as a row: kind, id, title, status.
    row = page.locator('main .list a.row[href$="/stories/%s"]' % fx["seeded"])
    if row.count() != 1:
        fail("%s: the search found %d rows for %s, want 1"
             % (path, row.count(), fx["seeded"]))
    text = row.text_content() or ""
    for part in ("story", fx["seeded"], SEEDED_TITLE):
        if part not in text:
            fail("%s: the result row does not carry %r: %r" % (path, part, text.strip()))
    if not row.locator("span.tag.status").count():
        fail("%s: the result row lacks its status tag" % path)

    # Every part of the row reads at least 4.5:1 on its bed.
    check_reads(page, "main .list a.row", "a result row")
    check_reads(page, "main .list a.row .kind", "the kind tag")
    check_reads(page, "main .list a.row .id", "the id")
    check_reads(page, "main .list a.row .tag.status", "the status tag")

    # The row leads to its story.
    row.click()
    page.wait_for_load_state("load")
    if not page.url.endswith("/stories/" + fx["seeded"]):
        fail("%s: the result row does not lead to its story (%s)" % (path, page.url))

    # A query nothing matches says so, and the box takes a new query.
    page.goto(URL + path)
    page.wait_for_load_state("load")
    page.fill("main .search input", "zzz-no-such-thing")
    page.click("main .search button[type=submit]")
    page.wait_for_load_state("load")
    if "Nothing matches" not in (page.text_content("main") or ""):
        fail("%s: a query nothing matches does not say so" % path)

    # At phone width: nothing overflows, every control is reachable, and
    # the box is wide enough to type in.
    check_phone(page, path)
    width = page.evaluate(
        "document.querySelector('main .search input').getBoundingClientRect().width")
    if width < 100:
        fail("%s: the search box is %dpx wide at phone width, want at least 100"
             % (path, width))
    shot(page, "search-phone")
    back_to_desktop(page)


def check_attachments(page, fx):
    """The attachments on the fixture's story: the list and the upload panel
    read on the dark surface, a file goes up through the UI, the image
    reads as an image, and Remove takes a file back down."""
    path = "/w/%s/stories/%s" % (WS, fx["seeded"])
    page.goto(URL + path)
    page.wait_for_load_state("load")
    check_look(page, path)
    shot(page, "story-desktop")

    section = page.locator("main section.attachments")
    if section.count() != 1:
        fail("%s: %d attachments sections, want 1" % (path, section.count()))

    # The list and the upload panel read on the dark surface.
    check_reads(page, "main section.attachments h2", "the attachments heading")
    check_reads(page, "main section.attachments .panel label", "the upload label")

    # The names carry "s149-note" / "s149-img" so the list can be matched
    # by text; NamedTemporaryFile's own random names would not.
    with tempfile.NamedTemporaryFile(prefix="s149-note-", suffix=".md", delete=False) as md:
        md.write(b"# A note the run attached\n\nInvented bytes for the S-149 run.\n")
        md_path = md.name
    with tempfile.NamedTemporaryFile(prefix="s149-img-", suffix=".png", delete=False) as png:
        png.write(PNG_BYTES)
        png_path = png.name
    try:
        # A .md file goes up through the UI and joins the list.
        page.set_input_files("main section.attachments input[type=file][name=file]", md_path)
        page.click("main section.attachments .panel button[type=submit]")
        page.wait_for_load_state("load")
        if not page.url.endswith("/stories/" + fx["seeded"]):
            fail("%s: uploading a file landed on %s, want the story's page" % (path, page.url))
        item = page.locator("main ul.files li", has_text="s149-note")
        if item.count() != 1:
            fail("%s: the uploaded .md did not join the list" % path)
        if "bytes" not in (item.text_content() or ""):
            fail("%s: the uploaded .md lacks its size" % path)

        # An image goes up too and reads as an image.
        page.set_input_files("main section.attachments input[type=file][name=file]", png_path)
        page.click("main section.attachments .panel button[type=submit]")
        page.wait_for_load_state("load")
        img = page.locator('main ul.files li img[alt$=".png"]')
        if img.count() != 1:
            fail("%s: the uploaded image does not read as an image" % path)
        box = img.bounding_box()
        if not box or box["width"] < 1 or box["height"] < 1:
            fail("%s: the uploaded image has no box" % path)

        # The native file control reads on dark: the dark color-scheme
        # reaches it and the box sits on the panel's surface.
        got = page.evaluate(
            """() => {
                const el = document.querySelector('main section.attachments input[type=file]');
                const s = getComputedStyle(el);
                return {scheme: s.colorScheme, bg: s.backgroundColor};
            }""")
        if got["scheme"] != "dark":
            fail("%s: the file control's color-scheme is %r, want dark" % (path, got["scheme"]))
        if got["bg"] != HQ_SURFACE:
            fail("%s: the file control is %s, want the surface %s" % (path, got["bg"], HQ_SURFACE))

        # The Remove control takes the .md back down.
        page.locator("main ul.files li", has_text="s149-note").locator(
            "form button[type=submit]").click()
        page.wait_for_load_state("load")
        if page.locator("main ul.files li", has_text="s149-note").count():
            fail("%s: the removed .md is still in the list" % path)
        if page.locator('main ul.files li img[alt$=".png"]').count() != 1:
            fail("%s: removing the .md took the image with it" % path)

        # Take the image back down too, so the story is as the run found it
        # and the sweep can run again.
        page.locator("main ul.files li", has_text="s149-img").locator(
            "form button[type=submit]").click()
        page.wait_for_load_state("load")
        if page.locator('main ul.files li img[alt$=".png"]').count():
            fail("%s: the removed image is still in the list" % path)
    finally:
        for tmp in (md_path, png_path):
            try:
                os.unlink(tmp)
            except OSError:
                pass

    # At phone width the upload panel and its controls fit.
    check_phone(page, path)
    shot(page, "story-phone")
    back_to_desktop(page)


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token from `make token ACTOR=<name>`")
    fx = fixture()
    try:
        with sync_playwright() as p:
            browser = p.chromium.launch()
            page = browser.new_page(viewport=DESKTOP)
            check_signin(page)
            check_newstory(page, fx)
            check_search(page, fx)
            check_attachments(page, fx)
            browser.close()
    finally:
        cleanup(fx)
    print("ok: search, the new-story form, attachments and sign-in take the new "
          "look, at desktop and phone width")


if __name__ == "__main__":
    main()