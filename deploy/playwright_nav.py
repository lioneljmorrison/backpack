#!/usr/bin/env python3
"""One navigation on every page, at desktop and phone width (S-146).

Run against a stack that is up (make up) with a token from
`make token ACTOR=<name>`:

    BACKPACK_URL=http://127.0.0.1:8780 BACKPACK_TOKEN=<token> \
        python3 deploy/playwright_nav.py

It checks every page of the app — sign-in, the floor, projects, the desk,
services, models, the board, phases, a phase, a new story, a story, releases, a
release, ideas and search — at 1280×900 and 390×844:

- one shared navigation: the brand and Projects on every page, the
  workspace's own links only where the page carries a workspace, and
  aria-current on exactly the right link (the brand on the floor, the
  workspace link on the page's own);
- the one look on every page: the body carries the hq class, the surface
  is the HQ near-black, the type is 14px, and Inter leads the font stack;
- the status colours on the dark surface: the twelve overrides resolve,
  are distinct from each other, and read against their backgrounds;
- the back links every page keeps ("← The floor", "← Board", "All
  phases", "← Releases");
- the header is stable across a reload, and no page is wider than the
  viewport at phone width.

The script sets its own fixture so it does not touch real work: it creates
(or reuses) the workspace `pw-nav` with two repositories, a bug card, a
held card, a card carried through to merged and a release cut over it, and
a phase. Give it a dedicated token (`make token ACTOR=playwright-nav`);
the runs post through the API as that token. When the run finishes the bug
and held cards are closed, best effort; the released card and its release
stay behind, because a release cannot be uncut, so each run leaves one
release in `pw-nav`.
"""
import json
import os
import sys
import time
import urllib.error
import urllib.request

from playwright.sync_api import sync_playwright

URL = os.environ.get("BACKPACK_URL", "http://127.0.0.1:8780")
TOKEN = os.environ.get("BACKPACK_TOKEN", "")

WS = "pw-nav"
NAME = "Playwright nav"

# The HQ look's own values, as the settled plan fixes them.
HQ_BG = "rgb(10, 13, 19)"  # --bg #0a0d13
HQ_TYPE = "14px"

# The twelve status colours the dark look overrides, and the pairs that
# must read: a text colour against its background, a repository colour
# against the surface.
STATUS_VARS = ["--warn", "--warn-bg", "--bad", "--bad-bg", "--good", "--good-bg"]
REPO_VARS = ["--repo-0", "--repo-1", "--repo-2", "--repo-3", "--repo-4", "--repo-5"]
TEXT_ON_BG = [("--warn", "--warn-bg"), ("--bad", "--bad-bg"), ("--good", "--good-bg")]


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
    """The run's own board: two repos, a bug card, a held card, a merged
    card under a release, and a phase. Answers their ids."""
    status, _ = api("POST", "/v1/workspaces", {"slug": WS, "name": NAME})
    if status not in (201, 409):  # 409: a previous run left it; reuse it
        fail("creating the workspace answered %d, want 201" % status)
    for repo in ("alpha", "beta"):
        status, _ = api("POST", "/v1/workspaces/%s/repos" % WS, {"name": repo})
        if status not in (201, 409):
            fail("adding the repository %s answered %d, want 201" % (repo, status))

    def add_story(title, **extra):
        extra["title"] = title
        status, story = api("POST", "/v1/workspaces/%s/stories" % WS, extra)
        if status != 201 or not story or "id" not in story:
            fail("adding the story %r answered %d, want 201" % (title, status))
        return story["id"]

    bug_id = add_story("pw-nav bug card", kind="bug", repo="alpha")
    hold_id = add_story("pw-nav held card", repo="beta")
    status, _ = api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, hold_id),
                    {"to": "on_hold", "reason": "the pw-nav run holds it"})
    if status != 200:
        fail("holding the card answered %d, want 200" % status)

    rel_id_story = add_story("pw-nav released card", repo="alpha")
    # A story is created in the backlog (Proposed has no API field), and
    # "take" is for taking a story into automatic building — it needs the
    # story marked for auto-build. The lifecycle moves alone, proven with
    # curl against origin/dev: in_progress, in_review, merged.
    for move in ({"to": "in_progress"}, {"to": "in_review"},
                 {"to": "merged", "commit": "pw1234567"}):
        status, _ = api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, rel_id_story), move)
        if status != 200:
            fail("moving the card to %s answered %d, want 200" % (move["to"], status))

    status, phase = api("POST", "/v1/workspaces/%s/phases" % WS,
                        {"title": "pw-nav phase", "description": "The phase the nav run builds."})
    if status != 201 or not phase or "number" not in phase:
        fail("adding the phase answered %d, want 201" % status)

    version = "pw-%d" % int(time.time())
    status, release = api("POST", "/v1/workspaces/%s/releases" % WS,
                          {"repo": "alpha", "version": version, "tag": version,
                           "notes": "Cut by the pw-nav run."})
    if status != 201 or not release or "id" not in release:
        fail("cutting the release answered %d, want 201" % status)
    return bug_id, hold_id, rel_id_story, phase["number"], release["id"], version


def hex_rgb(value, what):
    """Read a #rrggbb custom property into an (r, g, b) tuple."""
    h = (value or "").strip().lstrip("#")
    if len(h) != 6:
        fail("%s is not a six-digit hex colour: %r" % (what, value))
    try:
        return tuple(int(h[i:i + 2], 16) for i in (0, 2, 4))
    except ValueError:
        fail("%s is not a six-digit hex colour: %r" % (what, value))


def luminance(rgb):
    def channel(c):
        c = c / 255.0
        return c / 12.92 if c <= 0.03928 else ((c + 0.055) / 1.055) ** 2.4
    r, g, b = (channel(c) for c in rgb)
    return 0.2126 * r + 0.7152 * g + 0.0722 * b


def contrast(a, b):
    la, lb = luminance(a), luminance(b)
    hi, lo = max(la, lb), min(la, lb)
    return (hi + 0.05) / (lo + 0.05)


def check_status_colours(page):
    """The twelve dark overrides, read from the body: distinct from each
    other, and readable — a status colour at 4.5:1 on its background, a
    repository colour at 3:1 on the surface."""
    values = page.evaluate(
        """(names) => {
            const s = getComputedStyle(document.body);
            const out = {};
            for (const n of names) out[n] = s.getPropertyValue(n).trim();
            return out;
        }""", STATUS_VARS + REPO_VARS + ["--surface"])
    colours = {}
    for name in STATUS_VARS + REPO_VARS:
        colours[name] = hex_rgb(values.get(name), name)
    seen = {}
    for name, rgb in colours.items():
        if rgb in seen:
            fail("%s and %s are the same colour %r" % (seen[rgb], name, values[name]))
        seen[rgb] = name
    surface = hex_rgb(values.get("--surface"), "--surface")
    for text_var, bg_var in TEXT_ON_BG:
        ratio = contrast(colours[text_var], colours[bg_var])
        if ratio < 4.5:
            fail("%s on %s reads at %.2f:1, want at least 4.5:1"
                 % (text_var, bg_var, ratio))
    for name in REPO_VARS:
        ratio = contrast(colours[name], surface)
        if ratio < 3.0:
            fail("%s reads at %.2f:1 on the surface, want at least 3:1"
                 % (name, ratio))


def check_look(page, path):
    """The one shared look: the hq class, the dark surface, the 14px type,
    Inter leading the stack."""
    body = page.get_attribute("body", "class") or ""
    if "hq" not in body.split():
        fail("%s: the body does not carry the shared hq class (class=%r)" % (path, body))
    st = page.evaluate(
        """() => {
            const s = getComputedStyle(document.body);
            return {bg: s.backgroundColor, size: s.fontSize,
                    scheme: s.colorScheme, family: s.fontFamily};
        }""")
    if st["bg"] != HQ_BG:
        fail("%s: the body is %s, want the HQ surface %s" % (path, st["bg"], HQ_BG))
    if st["size"] != HQ_TYPE:
        fail("%s: the body type is %s, want %s" % (path, st["size"], HQ_TYPE))
    if st["scheme"] != "dark":
        fail("%s: the page's color-scheme is %r, want dark" % (path, st["scheme"]))
    if "Inter" not in st["family"]:
        fail("%s: the font stack does not lead with Inter: %r" % (path, st["family"]))


def check_nav(page, spec):
    """The one navigation: brand and Projects everywhere, the workspace's
    own links only on its pages, aria-current on exactly the right one."""
    path = spec["path"]
    brand = page.locator('header.top a.brand[href="/"]')
    if brand.count() != 1:
        fail("%s: the header lacks the brand link to /" % path)
    projects = page.locator('header.top a[href="/workspaces"]')
    if projects.count() != 1 or (projects.text_content() or "").strip() != "Projects":
        fail("%s: the header lacks the Projects link to /workspaces" % path)
    ws_nav = page.locator('header.top nav[aria-label="%s"]' % NAME)
    if not spec["ws"]:
        if ws_nav.count() != 0:
            fail("%s: a page without a workspace carries the workspace nav" % path)
    else:
        if ws_nav.count() != 1:
            fail("%s: the header lacks the nav for %s" % (path, NAME))
        want = [("/w/" + WS, NAME), ("/w/" + WS + "/phases", "Phases"),
                ("/w/" + WS + "/releases", "Releases"), ("/w/" + WS + "/ideas", "Ideas"),
                ("/w/" + WS + "/search", "Search")]
        for href, text in want:
            link = ws_nav.locator('a[href="%s"]' % href)
            if link.count() != 1:
                fail("%s: the workspace nav lacks %s (%s)" % (path, text, href))
            elif (link.text_content() or "").strip() != text:
                fail("%s: the link to %s reads %r, want %r"
                     % (path, href, (link.text_content() or "").strip(), text))
        marked = ws_nav.locator('a[aria-current="page"]')
        if marked.count() != 1:
            fail("%s: the workspace nav marks %d links current, want exactly one"
                 % (path, marked.count()))
        elif marked.first.get_attribute("href") != "/w/" + WS + spec["current"]:
            fail("%s: the current link is %s, want %s"
                 % (path, marked.first.get_attribute("href"), "/w/" + WS + spec["current"]))
    if path == "/":
        # The floor is the home the brand leads to; Projects is never the
        # page it is on.
        if brand.get_attribute("aria-current") != "page":
            fail("/: the brand is not marked current on the floor")
        if projects.get_attribute("aria-current") is not None:
            fail("/: the Projects link is marked current on the floor")
    if path != "/sign-in" and page.locator("header.top form.who").count() != 1:
        fail("%s: the header lacks the signed-in form" % path)


def check(page, spec):
    path = spec["path"]
    page.goto(URL + path)
    page.wait_for_load_state("load")
    page.wait_for_selector("header.top", timeout=5000)
    if spec.get("h1"):
        page.wait_for_selector("h1", timeout=5000)
        text = page.text_content("h1") or ""
        if spec["h1"] not in text:
            fail("%s: the h1 is %r, want it to carry %r" % (path, text, spec["h1"]))
    check_look(page, path)
    check_nav(page, spec)
    for selector, want in spec.get("links", []):
        loc = page.locator("main " + selector)
        if loc.count() == 0:
            fail("%s: the page lacks %s" % (path, selector))
        elif (loc.first.text_content() or "").strip() != want:
            fail("%s: %s reads %r, want %r"
                 % (path, selector, (loc.first.text_content() or "").strip(), want))
    # Determinism: the shared header renders the same across a reload.
    before = page.evaluate("document.querySelector('header.top').outerHTML")
    page.reload()
    page.wait_for_load_state("load")
    after = page.evaluate("document.querySelector('header.top').outerHTML")
    if before != after:
        fail("%s: the header changed across a reload" % path)
    # Phone width: the navigation wraps, and nothing runs wider than the
    # viewport.
    page.set_viewport_size({"width": 390, "height": 844})
    page.wait_for_timeout(300)
    overflow = page.evaluate(
        "document.documentElement.scrollWidth - document.documentElement.clientWidth")
    if overflow > 1:
        fail("%s: the page overflows %dpx at phone width" % (path, overflow))
    page.set_viewport_size({"width": 1280, "height": 900})


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token from `make token ACTOR=<name>`")
    bug_id, hold_id, rel_story_id, phase_n, release_id, version = fixture()
    try:
        with sync_playwright() as p:
            browser = p.chromium.launch()
            # The sign-in page, before anyone is signed in: a fresh context,
            # so no cookie redirects it away.
            anon = browser.new_context(viewport={"width": 1280, "height": 900})
            sp = anon.new_page()
            sp.goto(URL + "/sign-in")
            sp.wait_for_load_state("load")
            sp.wait_for_selector("h1", timeout=5000)
            if (sp.text_content("h1") or "").strip() != "Sign in":
                fail("/sign-in: the h1 is not Sign in")
            check_look(sp, "/sign-in")
            check_nav(sp, {"path": "/sign-in", "ws": False})
            if sp.locator("input[name=token]").count() != 1:
                fail("/sign-in: the page lacks the token input")
            anon.close()

            page = browser.new_page(viewport={"width": 1280, "height": 900})
            page.goto(URL + "/sign-in")
            page.fill("input[name=token]", TOKEN)
            page.click("button[type=submit]")
            # "load", not "networkidle": the floor holds an open feed
            # connection, so the network never goes idle there.
            page.wait_for_load_state("load")
            if page.url == URL + "/sign-in":
                fail("still on the sign-in page after signing in")

            specs = [
                {"path": "/", "h1": "The floor", "ws": False},
                {"path": "/workspaces", "h1": "Projects", "ws": False},
                {"path": "/desk", "h1": "Your desk", "ws": False,
                 "links": [('a[href="/"]', "← The floor")]},
                {"path": "/services", "h1": "Services", "ws": False,
                 "links": [('a[href="/"]', "← The floor")]},
                {"path": "/models", "h1": "Models", "ws": False,
                 "links": [('a[href="/"]', "← The floor")]},
                {"path": "/w/" + WS, "ws": True, "current": ""},
                {"path": "/w/" + WS + "/phases", "h1": "Phases", "ws": True,
                 "current": "/phases"},
                {"path": "/w/" + WS + "/phases/%d" % phase_n, "h1": "pw-nav phase",
                 "ws": True, "current": "/phases",
                 "links": [('a[href="/w/%s/phases"]' % WS, "All phases")]},
                {"path": "/w/" + WS + "/stories/new", "h1": "New story", "ws": True,
                 "current": "", "links": [('a[href="/w/%s"]' % WS, "← Board")]},
                {"path": "/w/" + WS + "/stories/" + bug_id, "h1": "pw-nav bug card",
                 "ws": True, "current": "",
                 "links": [('a[href="/w/%s"]' % WS, "← Board")]},
                {"path": "/w/" + WS + "/releases", "h1": "Releases", "ws": True,
                 "current": "/releases"},
                {"path": "/w/" + WS + "/releases/" + release_id, "h1": version,
                 "ws": True, "current": "/releases",
                 "links": [('a[href="/w/%s/releases"]' % WS, "← Releases")]},
                {"path": "/w/" + WS + "/ideas", "h1": "Ideas", "ws": True,
                 "current": "/ideas"},
                {"path": "/w/" + WS + "/search", "h1": "Search", "ws": True,
                 "current": "/search"},
            ]
            for spec in specs:
                check(page, spec)
            # The status colours on the board, where the tags live.
            page.goto(URL + "/w/" + WS)
            page.wait_for_load_state("load")
            check_status_colours(page)
            browser.close()
    finally:
        # Best effort: close the run's cards so a finished run leaves the
        # board clean. The released card cannot close; it stays with its
        # release. A run cut short can leave the others where they were.
        for sid in (bug_id, hold_id):
            try:
                api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid),
                    {"to": "closed", "reason": "the pw-nav run is done"})
            except OSError:
                pass  # the stack is out of reach; the run's own verdict stands
    print("ok: every page carries one navigation, the one look, and fits the phone")


if __name__ == "__main__":
    main()