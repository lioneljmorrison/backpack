#!/usr/bin/env python3
"""The phases, phase, ideas, releases and release pages take the new look (S-148).

Run against a stack that is up (make up) with a token from
`make token ACTOR=<name>`:

    BACKPACK_URL=http://127.0.0.1:8780 BACKPACK_TOKEN=<token> \
        python3 deploy/playwright_pages.py

It drives every page in the sweep at 1280x900 and 390x844, using every
control on each once:

Phases list:
- the look (the shared hq class, the dark surface, color-scheme dark), the
  phase cards reading on it and the progress groove reading as a groove;
- the new-phase form posts and its card joins the list;
- a phase card's header link leads to its page.

Phase page:
- the look: the met goal reads met (the good colour on its panel), the
  progress groove reads on the dark surface, the Add stories form reads in
  the same column as every other block, and the stories and their status
  tags carry;
- the edit form saves the description, a goal's text saves, a goal's met
  toggle goes off and on (the panel and its border reading met both ends),
  a new goal goes in;
- approve and build goes in and out: the withdraw panel arrives with the
  approval and leaves with the withdrawal, the approve form offering to
  approve again in between;
- the Add stories form takes the unphased story into the phase;
- closing the phase marks it Closed, says so, and takes its approve and
  add-stories forms away; reopening brings them back.

Ideas page:
- the look: each idea reads as a card on the dark surface;
- the new-idea form posts and its article joins the list; the refine
  control takes the phase-only path (the idea leaves the list, closed);
  the drop control posts its reason and the idea leaves the list.

Releases list and release page:
- the look: the list rows read on the dark surface with their repository
  tag, and the release page's h1, tags and detail read on it — every tag
  at least 4.5:1 on its bed;
- a list row leads to its release, and the back link leads home.

At phone width on every page: nothing overflows the viewport and every
control is on screen and reachable.

The script sets its own fixture so it does not touch real work: it creates
(or reuses) the workspace `pw-pages` with two repositories, a phase with
one goal met and one open, stories in every state the pages show, two
ideas and a release. Give it a dedicated token
(`make token ACTOR=playwright-pages`); the runs post through the API and
the pages as that token. When the run finishes every card it made is
closed and every idea it made is dropped, best effort.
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

WS = "pw-pages"
NAME = "PW Pages"

# The HQ look's own values, as the settled plan fixes them.
HQ_BG = "rgb(10, 13, 19)"  # --bg #0a0d13
HQ_SURFACE = "rgb(17, 22, 33)"  # --surface #111621
HQ_TEXT = "rgb(231, 234, 240)"  # --text #e7eaf0
HQ_GOOD = "rgb(45, 212, 191)"  # --good #2dd4bf
HQ_TRACK = "rgb(35, 43, 58)"  # --track #232b3a

PHONE = {"width": 390, "height": 844}
DESKTOP = {"width": 1280, "height": 900}

# The fixture's phase goals, by their canonical text: the met one stays met
# and the open one stays open across runs, whichever text a run left them.
MET_TEXT = "A goal already met"
OPEN_TEXT = "A goal still open"
REWROTE_TEXT = "A goal the run rewrote"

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


def phase_by_title(title):
    """The number of the phase with this title, or None."""
    status, body = api("GET", "/v1/workspaces/%s/phases" % WS)
    if status != 200:
        fail("listing phases answered %d, want 200" % status)
    for p in (body or {}).get("phases", []):
        if p.get("title") == title:
            return p.get("number")
    return None


def add_phase(title, description):
    status, phase = api("POST", "/v1/workspaces/%s/phases" % WS,
                        {"title": title, "description": description})
    if status != 201 or not phase or "number" not in phase:
        fail("adding the phase %r answered %d, want 201" % (title, status))
    return phase["number"]


def fixture():
    """The run's own board. Answers the ids and numbers the checks drive.
    A previous run may have left work behind; the fixture closes every card
    it finds, drops every open idea, and reuses its two phases by title with
    their goals put back to the canonical met/open pair."""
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
                {"to": "closed", "reason": "the pw-pages run resets its board"})

    # Drop every idea a previous run left open.
    status, body = api("GET", "/v1/workspaces/%s/ideas" % WS)
    if status != 200:
        fail("listing ideas answered %d, want 200" % status)
    for idea in (body or {}).get("ideas", []):
        if idea.get("state") == "open":
            api("POST", "/v1/workspaces/%s/ideas/%s/drop" % (WS, idea.get("id")),
                {"reason": "the pw-pages run resets its ideas"})

    made = []

    def story(title, phase=0):
        status, st = api("POST", "/v1/workspaces/%s/stories" % WS,
                         {"title": title, "repo": "alpha"})
        if status != 201 or not st or "id" not in st:
            fail("adding the story %r answered %d, want 201" % (title, status))
        made.append(st["id"])
        if phase:
            status, _ = api("PATCH", "/v1/workspaces/%s/stories/%s" % (WS, st["id"]),
                            {"phase": phase})
            if status != 200:
                fail("placing %s in phase %d answered %d, want 200"
                     % (st["id"], phase, status))
        return st["id"]

    def to(sid, body):
        status, _ = api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid), body)
        if status != 200:
            fail("moving %s answered %d, want 200" % (sid, status))

    def patch(sid, body):
        status, _ = api("PATCH", "/v1/workspaces/%s/stories/%s" % (WS, sid), body)
        if status != 200:
            fail("patching %s answered %d, want 200" % (sid, status))

    # The phase with the goals, reused by title.
    phase_n = phase_by_title("Seeding phase")
    if phase_n is None:
        phase_n = add_phase("Seeding phase", "The phase the pages run drives.")

    # A failed earlier run may have left its added goal behind, and goals
    # cannot be deleted; it is renamed to an inert text so this run adds the
    # one the page must show, and only one.
    status, body = api("GET", "/v1/workspaces/%s/phases/%d" % (WS, phase_n))
    if status != 200:
        fail("reading phase %d answered %d, want 200" % (phase_n, status))
    for g in (body or {}).get("goals") or []:
        if g.get("text") == "A goal the run adds":
            status, _ = api("PATCH", "/v1/workspaces/%s/goals/%s" % (WS, g["id"]),
                            {"text": "A goal the pw-pages run reset"})
            if status != 200:
                fail("resetting the earlier run's goal answered %d, want 200" % status)

    def put_goal(text, met):
        """The goal with this text, met or not as asked; a run that rewrote
        the met goal's text gets it back first."""
        status, body = api("GET", "/v1/workspaces/%s/phases/%d" % (WS, phase_n))
        if status != 200:
            fail("reading phase %d answered %d, want 200" % (phase_n, status))
        goals = (body or {}).get("goals") or []
        by_text = {g.get("text"): g for g in goals}
        if met and text not in by_text and REWROTE_TEXT in by_text:
            status, _ = api("PATCH", "/v1/workspaces/%s/goals/%s" % (WS, by_text[REWROTE_TEXT]["id"]),
                            {"text": text})
            if status != 200:
                fail("putting the met goal's text back answered %d, want 200" % status)
            goals = by_text.pop(REWROTE_TEXT)
            goals["text"] = text
            by_text[text] = goals
        goal = by_text.get(text)
        if goal is None:
            status, goal = api("POST", "/v1/workspaces/%s/phases/%d/goals" % (WS, phase_n),
                               {"text": text})
            if status not in (200, 201) or not goal or "id" not in goal:
                fail("adding the goal %r answered %d, want 201" % (text, status))
        if bool(goal.get("met")) != met:
            status, _ = api("PATCH", "/v1/workspaces/%s/goals/%s" % (WS, goal["id"]),
                            {"met": met})
            if status != 200:
                fail("marking the goal %r %s answered %d, want 200"
                     % (text, "met" if met else "not met", status))
        return goal["id"]

    put_goal(MET_TEXT, True)
    put_goal(OPEN_TEXT, False)

    # The stories the phase page shows: backlog, blocked, in progress,
    # proposed, merged, plus unphased ones for the Add stories form.
    backlog_id = story("A backlog story in the phase", phase=phase_n)
    dep_id = story("A story that depends on another", phase=phase_n)
    status, _ = api("POST", "/v1/workspaces/%s/stories/%s/dependencies" % (WS, dep_id),
                    {"on": backlog_id})
    if status not in (200, 201):
        fail("adding the dependency answered %d, want 201" % status)
    doing_id = story("An in-progress story", phase=phase_n)
    to(doing_id, {"to": "in_progress", "branch": "alpha/seeding"})
    proposed_id = mcp("add_story", {"workspace": WS, "repo": "alpha",
                                    "title": "A story a program proposed",
                                    "reasoning": "So the phase page's approve form has one."})["id"]
    made.append(proposed_id)
    patch(proposed_id, {"phase": phase_n})
    merged_id = story("A story merged into alpha", phase=phase_n)
    patch(merged_id, {"auto_build": True})
    to(merged_id, {"to": "in_progress", "take": True, "branch": "alpha/merged"})
    to(merged_id, {"to": "in_review"})
    to(merged_id, {"to": "merged", "commit": "aaa1111", "into": "main"})
    unphased_id = story("An unphased backlog story")
    unphased_doing = story("An unphased in-progress story")
    to(unphased_doing, {"to": "in_progress", "branch": "alpha/unphased"})
    unphased_closed = story("An unphased closed story")
    to(unphased_closed, {"to": "closed", "reason": "the pw-pages run resets its board"})

    # The phase the closed-phase check reads, reused by title. Its story goes
    # in while the phase is still open: a story cannot join a closed phase.
    closed_n = phase_by_title("A closed phase")
    if closed_n is None:
        closed_n = add_phase("A closed phase", "The phase the pages run closes.")
    status, body = api("GET", "/v1/workspaces/%s/phases/%d" % (WS, closed_n))
    if status != 200:
        fail("reading phase %d answered %d, want 200" % (closed_n, status))
    if not (body or {}).get("closed"):
        if (body or {}).get("stories_total", 0) == 0:
            story("A story in the closed phase", phase=closed_n)
        status, _ = api("PATCH", "/v1/workspaces/%s/phases/%d" % (WS, closed_n),
                        {"closed": True})
        if status != 200:
            fail("closing phase %d answered %d, want 200" % (closed_n, status))

    # The two ideas the run drives.
    def idea(title, context):
        status, out = api("POST", "/v1/workspaces/%s/ideas" % WS,
                          {"title": title, "context": context})
        if status != 201 or not out or "id" not in out:
            fail("adding the idea %r answered %d, want 201" % (title, status))
        return out["id"]

    idea_a = idea("An idea the run refines", "Context enough to show the idea article.")
    idea_b = idea("An idea the run drops", "")

    # The release the list and the page show. A version is unique per repo,
    # so a previous run's release is reused rather than cut again.
    status, body = api("GET", "/v1/workspaces/%s/releases?repo=alpha" % WS)
    if status != 200:
        fail("listing releases answered %d, want 200" % status)
    releases = (body or {}).get("releases") or []
    if releases:
        release_id, release_version = releases[0]["id"], releases[0]["version"]
    else:
        status, rel = api("POST", "/v1/workspaces/%s/releases" % WS,
                          {"repo": "alpha", "version": "v0.1.0", "tag": "v0.1.0",
                           "commit": "aaa1111", "notes": "The cut the pw-pages run drives."})
        if status not in (200, 201) or not rel or "id" not in rel:
            fail("cutting the release answered %d, want 201" % status)
        release_id, release_version = rel["id"], rel["version"]

    return {"phase_n": phase_n, "closed_n": closed_n,
            "backlog_id": backlog_id, "dep_id": dep_id, "doing_id": doing_id,
            "proposed_id": proposed_id, "merged_id": merged_id,
            "unphased_id": unphased_id, "unphased_doing": unphased_doing,
            "idea_a": idea_a, "idea_b": idea_b,
            "release_id": release_id, "release_version": release_version,
            "made": made}


def cleanup(fx):
    """Best effort: close every card the run made and drop every idea it
    made, whatever state they reached."""
    for sid in fx["made"]:
        try:
            api("POST", "/v1/workspaces/%s/stories/%s/status" % (WS, sid),
                {"to": "closed", "reason": "the pw-pages run is done"})
        except OSError:
            pass  # the stack is out of reach; the run's own verdict stands
    for iid in (fx["idea_a"], fx["idea_b"]):
        try:
            api("POST", "/v1/workspaces/%s/ideas/%s/drop" % (WS, iid),
                {"reason": "the pw-pages run is done"})
        except OSError:
            pass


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


def check_groove(page, path):
    """The progress groove reads on the dark surface: its bed is the track
    colour, not the page's own, which would leave it invisible."""
    groove = rgb(page.evaluate(
        "getComputedStyle(document.querySelector('main .progress')).backgroundColor"),
        ".progress background on %s" % path)
    if groove != rgb(HQ_TRACK, "--track"):
        fail("%s: the progress groove is %r, want the track %r so it reads "
             "as a groove on the dark surface" % (path, groove, HQ_TRACK))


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


def phase_url(fx):
    return "/w/%s/phases/%d" % (WS, fx["phase_n"])


def goal_panel(page, text):
    """The one goal panel carrying the goal with this text."""
    p = page.locator("main div.panel.goal").filter(
        has=page.locator('input[name=text][value="%s"]' % text))
    if p.count() != 1:
        fail("the phase page has %d goal panels carrying %r, want 1" % (p.count(), text))
    return p.first


def check_phases(page, fx):
    page.goto(URL + "/w/" + WS + "/phases")
    page.wait_for_load_state("load")
    page.wait_for_selector("main section.phase", timeout=5000)
    check_look(page, "/w/%s/phases" % WS)

    if page.locator("main section.phase").count() < 2:
        fail("the phases list shows %d phase cards, want at least 2"
             % page.locator("main section.phase").count())

    # Every phase card reads as a card on the dark page.
    card_bg = rgb(page.evaluate(
        "getComputedStyle(document.querySelector('main section.phase')).backgroundColor"),
        ".phase background")
    if card_bg != rgb(HQ_SURFACE, "--surface"):
        fail("a phase card is %r, want the surface %r" % (card_bg, HQ_SURFACE))
    check_groove(page, "/w/%s/phases" % WS)

    # The new-phase form: its controls are all there, and it adds a phase.
    for sel in ['main form[action$="/phases"] input[name=title]',
                'main form[action$="/phases"] textarea[name=description]',
                'main form[action$="/phases"] button[type=submit]']:
        if page.locator(sel).count() == 0:
            fail("the phases list lacks %s" % sel)
    before = page.locator("main section.phase").count()
    page.fill('main form[action$="/phases"] input[name=title]', "pw-pages driven phase")
    page.fill('main form[action$="/phases"] textarea[name=description]',
              "Added by the pw-pages run.")
    page.click('main form[action$="/phases"] button[type=submit]')
    page.wait_for_load_state("load")
    if page.locator("main section.phase").count() != before + 1:
        fail("the new-phase form did not add a phase card")
    if not page.locator("main section.phase h2", has_text="pw-pages driven phase").count():
        fail("the new phase card is not on the list")

    # A phase card's header link leads to its page.
    page.click("main section.phase h2 a")
    page.wait_for_load_state("load")
    if "/phases/" not in page.url:
        fail("the phase card's header link does not lead to the phase page")


def check_phase_look(page, fx):
    page.goto(URL + phase_url(fx))
    page.wait_for_load_state("load")
    page.wait_for_selector("main .panel.goal", timeout=5000)
    path = phase_url(fx)
    check_look(page, path)

    h1 = page.text_content("main h1") or ""
    if "Seeding phase" not in h1:
        fail("%s: the h1 is %r, want it to carry the phase title" % (path, h1.strip()))

    # The met goal reads met: the good colour on its panel.
    met = goal_panel(page, MET_TEXT)
    border = rgb(met.evaluate("el => getComputedStyle(el).borderTopColor"),
                 "the met goal's border")
    if border != rgb(HQ_GOOD, "--good"):
        fail("%s: the met goal's border is %r, want the good colour %r"
             % (path, border, HQ_GOOD))

    check_groove(page, path)

    # The Add stories form reads in the same 48rem column as every other
    # block. The 14px type scale lives on the body, so rem stays 16px-based:
    # expect 48 x the root font size, not a fixed pixel count.
    root_px = float(page.evaluate(
        "parseFloat(getComputedStyle(document.documentElement).fontSize)"))
    mw = page.evaluate(
        "getComputedStyle(document.querySelector('main .approve.narrow')).maxWidth")
    want = "%gpx" % (48 * root_px)
    if mw != want:
        fail("%s: the Add stories form's max-width is %r, want %r (48rem) so it "
             "reads in the same column as every other block" % (path, mw, want))

    # The stories read, with their status tags whole: the left list carries
    # them and the Next tag marks the one to do.
    rows = page.locator("main .list[data-next] a.row")
    if rows.count() < 3:
        fail("%s: the left list carries %d rows, want at least 3" % (path, rows.count()))
    if not page.locator("main .list[data-next] .tag.good", has_text="Next").count():
        fail("%s: the left list marks no story Next" % path)

    # The approve form carries the approvable stories.
    if page.locator('main form[action$="/approve"] h2', has_text="Approve and build").count() != 1:
        fail("%s: the approve form does not offer to approve and build" % path)
    for sid in (fx["proposed_id"], fx["backlog_id"]):
        if not page.locator('main form[action$="/approve"] input[name=id][value="%s"]' % sid).count():
            fail("%s: the approve form does not carry %s" % (path, sid))


def check_phase_controls(page, fx):
    """Every control on the phase page, used once."""
    path = phase_url(fx)
    page.goto(URL + path)
    page.wait_for_load_state("load")
    page.wait_for_selector("main .panel.goal", timeout=5000)

    # The edit form saves the description.
    page.fill('main form[action$="/edit"] textarea[name=description]',
              "Rewritten by the pw-pages run.")
    page.click('main form[action$="/edit"] button[type=submit]')
    page.wait_for_load_state("load")
    got = page.input_value('main form[action$="/edit"] textarea[name=description]')
    if got.strip() != "Rewritten by the pw-pages run.":
        fail("%s: the edit form saved %r, want its description" % (path, got))

    # A goal's text saves.
    goal_panel(page, MET_TEXT).locator('form[action$="/text"] input[name=text]').fill(REWROTE_TEXT)
    goal_panel(page, MET_TEXT).locator('form[action$="/text"] button[type=submit]').click()
    page.wait_for_load_state("load")
    if not page.locator('main input[name=text][value="%s"]' % REWROTE_TEXT).count():
        fail("%s: the goal's text did not save" % path)

    # The met toggle goes off: the panel stops reading met and its border
    # stops being the good colour.
    panel = goal_panel(page, REWROTE_TEXT)
    if panel.locator('form[action$="/met"] button[type=submit]').inner_text().strip() != "Mark not met":
        fail("%s: the met goal's button does not offer to mark it not met" % path)
    panel.locator('form[action$="/met"] button[type=submit]').click()
    page.wait_for_load_state("load")
    panel = goal_panel(page, REWROTE_TEXT)
    if "met" in (panel.get_attribute("class") or "").split():
        fail("%s: the goal still reads met after marking it not met" % path)
    if panel.locator('form[action$="/met"] button[type=submit]').inner_text().strip() != "Mark met":
        fail("%s: the unmet goal's button does not offer to mark it met" % path)
    border = rgb(panel.evaluate("el => getComputedStyle(el).borderTopColor"),
                 "the unmet goal's border")
    if border == rgb(HQ_GOOD, "--good"):
        fail("%s: the unmet goal's border is still the good colour" % path)

    # ...and on again: the panel reads met and the good border returns.
    panel.locator('form[action$="/met"] button[type=submit]').click()
    page.wait_for_load_state("load")
    panel = goal_panel(page, REWROTE_TEXT)
    if "met" not in (panel.get_attribute("class") or "").split():
        fail("%s: marking the goal met did not make the panel read met" % path)
    border = rgb(panel.evaluate("el => getComputedStyle(el).borderTopColor"),
                 "the met goal's border")
    if border != rgb(HQ_GOOD, "--good"):
        fail("%s: the met goal's border is %r, want the good colour %r"
             % (path, border, HQ_GOOD))

    # A new goal goes in.
    before = page.locator("main div.panel.goal").count()
    page.fill('main form[action$="/goals"] input[name=text]', "A goal the run adds")
    page.click('main form[action$="/goals"] button[type=submit]')
    page.wait_for_load_state("load")
    if page.locator("main div.panel.goal").count() != before + 1:
        fail("%s: the new goal did not go in" % path)
    # The goal's text lives in its input's value, not in visible text.
    goal_panel(page, "A goal the run adds")

    # Approve and build goes in: the withdraw panel arrives and the approve
    # form offers to approve again.
    page.fill('main form[action$="/approve"] input[name=follow_up_limit]', "3")
    page.click('main form[action$="/approve"] button[type=submit]')
    page.wait_for_load_state("load")
    if page.locator('main form[action$="/withdraw"]').count() != 1:
        fail("%s: approving left no withdraw panel" % path)
    if not page.locator('main form[action$="/approve"] h2', has_text="Approve again").count():
        fail("%s: the approve form does not offer to approve again" % path)

    # ...and out: the withdraw panel leaves and the form offers to approve
    # and build again.
    page.click('main form[action$="/withdraw"] button[type=submit]')
    page.wait_for_load_state("load")
    if page.locator('main form[action$="/withdraw"]').count():
        fail("%s: withdrawing left the withdraw panel" % path)
    if not page.locator('main form[action$="/approve"] h2', has_text="Approve and build").count():
        fail("%s: the approve form does not offer to approve and build again" % path)

    # The Add stories form takes the unphased story into the phase.
    row = page.locator("main .approve.narrow label.row").filter(
        has=page.locator('input[name=id][value="%s"]' % fx["unphased_id"]))
    if row.count() != 1:
        fail("%s: the Add stories form does not carry %s" % (path, fx["unphased_id"]))
    row.locator("input[type=checkbox]").check()
    page.click('main .approve.narrow button[type=submit]')
    page.wait_for_load_state("load")
    if not page.locator("main .list[data-next] a.row", has_text=fx["unphased_id"]).count():
        fail("%s: the added story is not in What is left" % path)
    if page.locator('main .approve.narrow input[name=id][value="%s"]' % fx["unphased_id"]).count():
        fail("%s: the added story is still offered in Add stories" % path)

    # Closing the phase marks it Closed, says so, and takes its approve and
    # add-stories forms away; reopening brings them back.
    page.click('main form[action$="/closed"] button[type=submit]')
    page.wait_for_load_state("load")
    if not page.locator("main h1 span.tag", has_text="Closed").count():
        fail("%s: closing did not mark the phase Closed" % path)
    if not page.locator("main p", has_text="This phase is closed").count():
        fail("%s: the closed phase does not say so" % path)
    if page.locator('main form[action$="/approve"]').count() or \
            page.locator("main .approve.narrow").count():
        fail("%s: the closed phase still carries its approve or add-stories forms" % path)
    page.click('main form[action$="/closed"] button[type=submit]')
    page.wait_for_load_state("load")
    if page.locator("main h1 span.tag", has_text="Closed").count():
        fail("%s: reopening left the Closed tag" % path)
    if page.locator('main form[action$="/approve"]').count() != 1:
        fail("%s: reopening did not bring the approve form back" % path)


def check_closed_phase(page, fx):
    path = "/w/%s/phases/%d" % (WS, fx["closed_n"])
    page.goto(URL + path)
    page.wait_for_load_state("load")
    page.wait_for_selector("main h1", timeout=5000)
    check_look(page, path)
    if not page.locator("main h1 span.tag", has_text="Closed").count():
        fail("%s: the closed phase is not marked Closed" % path)
    if not page.locator("main p", has_text="This phase is closed").count():
        fail("%s: the closed phase does not say so" % path)
    if page.locator('main form[action$="/approve"]').count() or \
            page.locator("main .approve.narrow").count():
        fail("%s: the closed phase still carries its approve or add-stories forms" % path)
    check_phone(page, path)
    back_to_desktop(page)


def check_ideas(page, fx):
    page.goto(URL + "/w/" + WS + "/ideas")
    page.wait_for_load_state("load")
    page.wait_for_selector("article.idea", timeout=5000)
    path = "/w/%s/ideas" % WS
    check_look(page, path)

    # Each idea reads as a card on the dark surface.
    card_bg = rgb(page.evaluate(
        "getComputedStyle(document.querySelector('article.idea')).backgroundColor"),
        ".idea background")
    if card_bg != rgb(HQ_SURFACE, "--surface"):
        fail("%s: an idea card is %r, want the surface %r" % (path, card_bg, HQ_SURFACE))

    for iid in (fx["idea_a"], fx["idea_b"]):
        if not page.locator('article.idea[id="%s"]' % iid).count():
            fail("%s: the ideas list does not carry %s" % (path, iid))

    # The new-idea form posts and its article joins the list.
    added = "An idea the run adds"
    page.fill('main form[action$="/ideas"] input[name=title]', added)
    page.fill('main form[action$="/ideas"] textarea[name=context]',
              "The context the pw-pages run gives it.")
    page.click('main form[action$="/ideas"] button[type=submit]')
    page.wait_for_load_state("load")
    article = page.locator("article.idea").filter(has_text=added)
    if article.count() != 1:
        fail("%s: the new-idea form did not add %r" % (path, added))

    # The drop control posts its reason: the idea leaves the list, closed.
    article.locator("details summary").click()
    article.locator('form[action$="/drop"] input[name=reason]').fill("the pw-pages run drops it")
    article.locator('form[action$="/drop"] button[type=submit]').click()
    page.wait_for_load_state("load")
    if page.locator("article.idea").filter(has_text=added).count():
        fail("%s: the dropped idea is still on the list" % path)

    # The refine control takes the phase-only path: the idea leaves the
    # list, closed, into the phase.
    refine = page.locator('article.idea[id="%s"]' % fx["idea_a"])
    refine.locator("details summary").click()
    refine.locator('form[action$="/refine"] input[name=phase]').fill(str(fx["phase_n"]))
    refine.locator('form[action$="/refine"] button[type=submit]').click()
    page.wait_for_load_state("load")
    if page.locator('article.idea[id="%s"]' % fx["idea_a"]).count():
        fail("%s: the refined idea is still on the list" % path)
    if not page.locator('article.idea[id="%s"]' % fx["idea_b"]).count():
        fail("%s: refining one idea took the other with it" % path)


def check_ideas_phone(page, fx):
    path = "/w/%s/ideas" % WS
    page.goto(URL + path)
    page.wait_for_load_state("load")
    page.wait_for_selector("article.idea", timeout=5000)
    check_phone(page, path)
    # The refine or drop controls fit once their details are open.
    page.locator("article.idea details summary").first.click()
    off = overflow(page)
    if off > 1:
        fail("%s: the open idea's controls overflow %dpx at phone width" % (path, off))
    check_controls_reachable(page, path)
    back_to_desktop(page)


def check_releases(page, fx):
    page.goto(URL + "/w/" + WS + "/releases")
    page.wait_for_load_state("load")
    page.wait_for_selector("main .list a.row", timeout=5000)
    path = "/w/%s/releases" % WS
    check_look(page, path)

    # The list carries the release, with its repository tag.
    row = page.locator('main .list a.row[href$="/%s"]' % fx["release_id"])
    if row.count() != 1:
        fail("%s: the releases list does not carry %s" % (path, fx["release_id"]))
    if fx["release_version"] not in (row.text_content() or ""):
        fail("%s: the release row does not carry %s" % (path, fx["release_version"]))
    if not row.locator("span.tag").count():
        fail("%s: the release row lacks its repository tag" % path)

    # The row leads to its release, which reads on the dark surface.
    row.click()
    page.wait_for_load_state("load")
    detail = "/w/%s/releases/%s" % (WS, fx["release_id"])
    if not page.url.endswith("/" + fx["release_id"]):
        fail("%s: the release row does not lead to %s" % (path, detail))
    check_look(page, detail)
    if (page.text_content("main h1 span.id") or "").strip() != fx["release_id"]:
        fail("%s: the release page's h1 does not carry %s" % (detail, fx["release_id"]))
    if fx["release_version"] not in (page.text_content("main h1") or ""):
        fail("%s: the release page's h1 does not carry %s" % (detail, fx["release_version"]))

    # Every tag reads at least 4.5:1 on its bed.
    tags = page.locator("main .tags .tag")
    if tags.count() < 2:
        fail("%s: the release page shows %d tags, want at least 2" % (detail, tags.count()))
    for i in range(tags.count()):
        tag = tags.nth(i)
        bg = rgb(tag.evaluate("el => getComputedStyle(el).backgroundColor"), ".tag background")
        fg = rgb(tag.evaluate("el => getComputedStyle(el).color"), ".tag colour")
        ratio = contrast(fg, bg)
        if ratio < 4.5:
            fail("%s: a tag (%r) reads at %.2f:1 on its bed, want at least 4.5:1"
                 % (detail, (tag.text_content() or "").strip(), ratio))

    # The detail carries the notes and the stories.
    if not page.locator("main .detail h2", has_text="Notes").count():
        fail("%s: the release page lacks its notes" % detail)
    if not page.locator("main .detail h2", has_text="Stories").count():
        fail("%s: the release page lacks its stories" % detail)
    if not page.locator("main .detail .list a.row").count():
        fail("%s: the release page shows no story in its release" % detail)

    # The back link leads home.
    back = page.locator('main a[href="/w/%s/releases"]' % WS)
    if back.count() != 1 or "Releases" not in (back.text_content() or ""):
        fail("%s: the release page lacks the back link to the list" % detail)
    back.click()
    page.wait_for_load_state("load")
    if not page.url.endswith("/releases"):
        fail("%s: the back link does not lead to the releases list" % detail)


def check_releases_phone(page, fx):
    path = "/w/%s/releases" % WS
    page.goto(URL + path)
    page.wait_for_load_state("load")
    page.wait_for_selector("main .list a.row", timeout=5000)
    check_phone(page, path)
    page.locator('main .list a.row[href$="/%s"]' % fx["release_id"]).click()
    page.wait_for_load_state("load")
    detail = "/w/%s/releases/%s" % (WS, fx["release_id"])
    check_phone(page, detail)
    page.go_back()
    page.wait_for_load_state("load")
    back_to_desktop(page)


def main():
    if not TOKEN:
        fail("set BACKPACK_TOKEN to a token from `make token ACTOR=<name>`")
    fx = fixture()
    try:
        with sync_playwright() as p:
            browser = p.chromium.launch()
            page = browser.new_page(viewport=DESKTOP)
            sign_in(page)
            check_phases(page, fx)
            check_phone(page, "/w/%s/phases" % WS)
            back_to_desktop(page)
            check_phase_look(page, fx)
            check_phase_controls(page, fx)
            check_phone(page, phase_url(fx))
            back_to_desktop(page)
            check_closed_phase(page, fx)
            check_ideas(page, fx)
            check_ideas_phone(page, fx)
            check_releases(page, fx)
            check_releases_phone(page, fx)
            browser.close()
    finally:
        cleanup(fx)
    print("ok: the phases, phase, ideas, releases and release pages take the new "
          "look, at desktop and phone width")


if __name__ == "__main__":
    main()