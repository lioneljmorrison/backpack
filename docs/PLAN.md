# Backpack — Plan

**Status:** Approved 2026-10-10. Slices 1–6 merged; slice 7 (search) in review.
**Last updated:** 2026-10-13
**Integration branch:** `dev` (merged into `main`, the release branch)

**Backpack now tracks itself** in its own workspace, `backpack`, at
`https://backpack.eldernerds.us`. This file is the design record: how the board
works, why, and what was settled. It is no longer the tracker. Status, what's
next and open questions about remaining work live on the stories.

## Progress (until Backpack took over)

| Slice | State |
|---|---|
| 1. The empty service | Merged (PR #3) |
| 2. The board | Merged (PR #4) |
| 3. Work moving across the board | Merged (PR #5) |
| 4. The MCP server | Merged (PR #7) |
| 5–7 | In Backpack: S-1, S-2, S-3 |

---

## The problem

**What's wrong.** Agent-driven projects commonly track their delivery in a
document kept in the code repository, which agents read at the start of every
session and update at the end of every task. Over time it grows to hundreds of
lines, its "where are we" paragraph becomes a chain of "before that…" history,
and the answer to "what is happening now" gets hard to find. A large share of
the project's commits end up doing nothing but updating it.

**Why it happens.** A document can't answer a question; it can only be read.
To find the next task, an agent reads the whole thing. It can't enforce its own
rules (what comes before what, what is blocked), and every change to it is a
commit.

**How we'll fix it.** Backpack is a Kanban board for agentic projects, built as
a service. Each project has its own workspace. Agents ask it "what's next" or
"where are we" and get a short, direct answer. People and a future UI use the
same board through an API.

## How the board works

**Workspaces.** Every project gets its own workspace, and nothing crosses
between workspaces.

**Ideas.** Everything starts as an idea: a rough thought with little context
and no sense yet of where it fits. An agent breaks an idea into stories, and a
phase if needed, itself (2026-10-31, S-50): it proposes the stories (a qualifying
bug goes straight in through `add_bug_fix`), adds any phase and goals, which
take effect at once, and refines the idea right after. Once
refined, an idea is **closed**, keeping links to the stories or phase it became.

**Phases.** A phase is a large body of work (an epic), with its own
description, goals and stories. Phases are numbered in order.
- A phase is **complete when all its stories are complete.**
- Its goals are listed alongside, each marked as met when it is. If every goal
  is met while stories are still open, Backpack flags the phase: something may
  have gone sideways.
- A phase can be **closed** (and reopened) when it will not be finished: it
  takes no new stories and is skipped when choosing the current phase.
- A story can be moved into, between or out of phases.

**Stories.** Each story has:
- a description, a goal and a plan;
- a status;
- the branch and pull request it lives in;
- its own log.

A story may belong to a phase, or sit directly in the backlog.

**One backlog, in delivery order.** Each workspace has one ranked backlog. The
top story is the next to be delivered. Rank is order, not urgency.

**Dependencies are different from order.**
- "A comes before B" is just rank.
- "B can't be done until A is complete" is a dependency. It is recorded once
  and read from both ends: A *blocks* B, and B is *blocked by* A.
- A story must rank below everything it depends on.
- A dependency can only point to the same or an earlier phase, never across
  workspaces, and never in a circle.
- Both ends show only current dependencies. *Blocked by* lists the
  dependencies that are not yet complete (merged or released). *Blocks* lists
  the stories that are not closed and depend on this one, and is empty once
  this one is complete. Finished dependencies stay recorded in the graph; they
  are only left out of the story reads (2026-10-31, S-63). `get_context` reads
  them from the links and lists them (see "A story's context in one call").
- Backpack refuses any change that breaks these rules.

**Placing new work.** An agent proposes where a new story belongs, with its
reasoning; a person confirms it or picks another spot. The dependency rules
narrow the choice: the story must go below everything it depends on and above
everything that depends on it. A proposed story sits in **Proposed**, ahead of
Backlog, at the spot the agent chose, with the reasoning as the first entry in
its log. Approving moves it to Backlog; declining closes it with a reason.

**Bugs.** A story can be marked as a bug (`kind: bug`) when it is added, and
the mark can be changed or cleared later with an edit. Bug is the only kind;
a story of no kind is an ordinary story. The mark shows on the story's reads,
in search and as a badge on the web card. It changes nothing about rank or
status.

**Effort.** A story can carry a Planning Poker number, `effort`: 1, 2, 3, 5,
8 or 13, set when it is added or with an edit, where 0 clears it. Anything else
is refused, and a story with none shows none. Backpack stores the number and
never refuses a big one, since a person may keep a story whole; the planning
rules carry the limit: 1 to 3 is the target, 5 is allowed when the plan says
why it can't be smaller, and 8 or 13 is split before it is proposed into slices
that each work and can be tested alone. Changing it marks no dependent as
upstream changed, and a new goal or plan leaves it as it was.

The pages show the number wherever a person approves or picks a story (S-196):
the board's cards and its approval list, a story's page, every story row on a
phase's page (the approval list among them) and a proposal in no phase on the
desk. It reads "Effort 3", and an 8 or a 13 reads "Effort 8, should be split",
in the warning colour, so the colour is never the only sign. A story with no
number shows nothing. A person sets or clears it on the add form and on the
story's page, choosing none or one of the six numbers. Search results and the
floor don't show it.

**Found in.** When building one story turns up another, the new story can
name the story it was found in (stories only, not ideas), as `found_in` on
add. The link is made when the story is created, an unknown story is refused,
and so is a closed one. A story read shows both ways: where it was found, and
what was found while building it. The link is never edited.

**Straight in** (2026-10-31, owner decision). A bug with a clear answer and no
chain reaction may skip approval. It is its own on-request change,
`add_bug_fix`, run through `batch` and described by `actions`, so the menu
does not grow; `add_story` is unchanged and always proposes. `add_bug_fix`
takes `add_story`'s fields plus `fix` (a sentence) and three yes/no claims,
`no_design_choice`, `no_contract_change` and `nothing_else`, all required,
and calls the same single board operation. Every check must hold, in the same
query as the write, or the request is refused, never downgraded to a
proposal: the story is marked bug; it names a found-in story that exists and
is not closed; the fix is stated; all three claims are true; it has no
dependencies (a new story cannot have any); its phase is none or the
found-in story's phase, and that phase is not complete; and it is placed
`before` or `after` a story with `reasoning`. On success the story goes into
Backlog with `straight_in: true`, the `FOUND_IN` edge, and one decision entry
(the next log id) holding the fix, the claims word for word, the reasoning
and the actor. Where are we lists straight-in bugs not yet started, with the
story each was found in, and flags one that has since gained a dependency
(either way) or lost its bug mark; that is worked out on read, so a later
dependency is flagged, not refused. The web card shows a badge. A person
undoes it with close, hold or move; there is no move back to Proposed. The
phase-complete check is the rule in `internal/board/phase.go` (the part that
can apply: the found-in story is open and in the phase, so it has stories).
Over HTTP a story is already added straight to Backlog, so the request is
MCP only.

**Statuses.**

| Column | Meaning | In this repo |
|---|---|---|
| Proposed | Added by an agent, waiting for a person to approve it | |
| Backlog | Ranked, not started | |
| In progress | Being worked on | task branch |
| In review | Pull request open | PR into `dev` |
| Merged (*branch*) | In that branch — **complete**. One column per branch, in merge order, each named by its branch (for example Merged (dev), Merged (main)) | merged to `dev`, then `dev` merged to `main` |
| Released | In an official release (R-n) — the last step | a release cut from `main` |

The web board has no Released column (2026-10-13): it ends at the last Merged
column, then Closed, so cutting a release takes its stories off the board. They
are read on the Releases pages. The API and MCP board listings keep their
released list, and a released story's page and search still work.

The Merged columns come from the workspace's branches, not from a switch (see
"Branches and releases", 2026-10-13). A workspace with one branch has one
Merged column. Before 2026-10-13 the board had a fixed Released column that
meant "merged into `main`", skipped by workspaces without a release stage, and
Deployed as the last step. Both are replaced: Released now means an official
release, and Deployed is gone.

**What an in-progress story is doing:** Planning, Building, Testing, or Waiting
on agents. "Blocked" is never set by hand; it is calculated from dependencies.

**Story logs.** Every story keeps a short log. Each entry records who wrote it
(person or agent), when, and what kind it is: a note, a decision and its
reason, a commit (with its id), a pull request (with its link), a status
change, or a correction. Entries are never edited or deleted. A mistake is
fixed with a correction that points to the entry it corrects. That lets an
agent see what was done in which commit, and what was later found wrong.

**Two quick reads.**
- **What's next:** the top backlog story whose dependencies are all complete,
  with its description, goal and plan: the top one in the current phase if it
  has one, otherwise the highest-ranked in the backlog ("Next follows the
  current phase" below). With
  a `repo` (MCP `whats_next`, `GET .../next?repo=`) it is the top ready story
  in that repository, even when another repository's story ranks higher; a
  story blocked by unfinished work in another repository is still blocked, and
  an unknown repository is a 404. With no `repo` it is the whole workspace's,
  even with several repositories.
- **Where are we:**
  - the current phase and how far along it is;
  - what is in progress and what each story is doing;
  - what is in review;
  - the next three in the backlog, the current phase's ready stories first;
  - what is merged into the release branch and waiting for a release. The
    text shows one line, the count and the latest three (last in delivery
    order), for example `Merged, waiting for a release: 12 (latest: S-9 …,
    S-10 …, S-11 …)`, so the line stays short however long the wait. The
    JSON keeps the full `unreleased` list. With several repositories (S-72)
    each story line carries its repository, `S-9 [api] Title — building`, and
    the waiting line becomes one per repository that has any, in name order,
    `Merged, waiting for a release in api: 3 (latest: …)`. With one repository
    the text is byte for byte what it was.

  `where_are_we` (MCP) and `GET .../status` take an optional `repo`
  (`?repo=`), which narrows only the next three, by the rule `whats_next`
  uses with a repo (blocked stories still show, as they always do there).
  Everything else stays the whole workspace's. An unknown repository is 404.
  The events list names the repository in a merge line only when there are
  several, `merged into api/main (abc1234)`; it is worked out from the story's
  repository when read, so no log entry changes.

  - the stories marked "upstream changed", one line each, for example
    `S-9 Title — after S-4`. The JSON keeps them as `upstream_changed`.

  The session-start hook shows this.

**A changed plan flags what depends on it (2026-10-31, S-56).** A story's plan
or goal is what the stories below it were planned against. When `update_story`
sets a goal or plan to a value different from the stored one, every open story
that depends on it, directly or further down, is marked "upstream changed".
A story is open when it is not Merged, Released or Closed; the chain stops at a
story that is complete or closed, so what lies only behind it is not marked.
Changing only the title, description, activity, branch or pull request marks
nothing, and neither does setting the same text again. A mark records the
upstream story's id and the time; a story already marked takes the newer
change (the most recent upstream story and time), and each change leaves a
`note` on the marked story's log naming the story and whether its goal or
plan changed. The mark shows in every story read (`upstream_changed`: `story`
and `at`, absent when there is none) and in where are we. It clears when the
marked story's own goal or plan is updated (which, being a plan change, marks
its own dependents in turn), or when `mark_reviewed` says it was looked at:
a reason is required, logged as a note, and a story that is not marked is
refused (409). A story that becomes Merged (by `set_status`, or moved on by
`merge_branch`), Released (`cut_release`) or Closed drops its mark too, in the
same query as the move and with no log entry beyond the status entry; a story
moved to in review or on hold keeps it. Everything happens in the same query as
the update, review or move.

**Search.** Ideas, phases, stories and logs can be searched by meaning as well
as by keyword, for example "do we already have a story about this?"

**Live updates.** The board page and a story's page update on their own when
the board changes, whoever changed it, so a person watching sees an agent's
move within a moment. Every board change sends a notice naming only what
changed; a change to the branches (added, renamed, aliased, re-pointed or
removed) sends a branch notice, which the board and a story's page redraw
on and search ignores. A hub inside Backpack passes it to each page watching that
workspace, and the page fetches itself again. One feed carries the whole
company (S-128): `GET /events`, for a signed-in page, watches every workspace
the board lists when the page connects, and each notice names the workspace
its change came from. A workspace created while a page is connected joins it
after reconnecting, and a page that falls behind is dropped, as a workspace's
feed drops it, so it never holds another page up. The same feed carries the
agents (S-129): it opens with every agent's state — the staff details, the
story, stage and try each is on, its latest line and the time that line was
kept — and then one update per agent for each accepted batch of work lines,
counting the batch's lines that were the agent's, one update per agent for
each staff change, and one update per agent for a question asked or answered
on the story it holds. Only the latest line travels, never the whole stream,
so the page is not flooded. An agent whose story is in a workspace the
connection does not carry — one created after the page connected, say — is
shown without naming the story. A page that falls behind on agent updates is
dropped like the rest, and reconnects to read the states again. An agent state
also carries the names a floor desk shows — the workspace by name and the held
story by title, and whether it has merged (S-132) or been taken — and the
agent's job: what it is, when it began, whether it has ended and, once it has,
the words for what the agent did last (S-175), so a page rebuilds a desk from
the feed alone. A page
watching one story hears its work lines too, as they are kept (S-130): a
stream per story carries each accepted line of that one story, in order and
with its secrets already cut, so a line of another story never arrives on
it. History is not streamed: a page reads it from the work-lines read route,
and one that falls behind reconnects and catches up from there. A story that
completes simply hears no more lines, none being accepted for it. Nothing is sent through an
outside service: Backpack is one process, and board content stays on the
host. A page never replaces something a person is typing or choosing; it
says the page has changed instead. It also waits for a drag to finish. On
the board, a card that moves slides to its new place (except one the person
just dropped, which appears where they put it), a new card fades in and
a card that leaves fades out, all over the same half second; with reduced
motion asked for, the board redraws without animation. A person's own moves
on the board (a drop, the move prompt, a card's arrows) redraw in place too:
the page sends the move in the background and swaps in the board the server
returns, so the page does not reload. If something is typed on the page, or
the reply is not the board (signed out), it falls back to a plain form post.

**Attachments.** A story, an idea or a phase can carry files: images (PNG,
JPEG, GIF, WebP) and markdown (`.md`) files, such as a screenshot of a bug or
a design note too long for a description. Each is at most 10 MiB, and any
other type, SVG included, is refused (SVG can run script when a browser
opens it). The type is read from the file's bytes, never from its name or from
what the sender claims; a markdown file must be valid text with none of the
control characters other text refuses. A file's name is plain text of at most
255 bytes with no `/` or `\`. Over HTTP the upload's file name loses any folder part first
(Go's multipart reader keeps only the last element), so `dir/a.png` is stored
as `a.png`; a name sent through MCP is checked as given.

Adding a file to a story or a phase writes a log line saying who attached
what, and removing one writes a line saying who removed which file name (never
the content). An idea has no log, so it gets none. Reads of the story, idea
or phase list its attachments (`id`, `name`, `type`, `size`), and leave the
list out when there are none, like every other empty field in an agent's
answer. Removing an attachment deletes its bytes for good: only the log keeps
a trace. Joining workspaces carries the attachments and renumbers their
`A-n` ids like any other id; the files themselves are shared, so none moves.

Files are served only to a signed-in caller, with headers that keep a
browser from running them (`X-Content-Type-Options: nosniff`, and
`Content-Security-Policy: default-src 'none'; sandbox`) and every cache from
keeping them (`Cache-Control: private, no-store`). No address ends in a file
extension, because the service sits behind Cloudflare, which caches by
extension. A markdown file is also sent as a download
(`Content-Disposition: attachment`).

On the web pages (S-87), the story, idea and phase pages each have an
Attachments section: a file picker to attach, images shown as thumbnails that
open full size, markdown files as download links (markdown is not rendered),
and a Remove button on each. The pages fetch a file from
`GET /w/{ws}/attachments/{aid}`, which reads the sign-in cookie (an `<img>`
cannot send a bearer header) and sends the same locked-down headers as the
API. Attach and remove are form posts to `/w/{ws}/{stories|ideas|phases}/{id}/attachments`
and `.../attachments/{aid}/remove`, under the same 10 MiB limit and longer
deadline, behind the same cross-site protection as every other form. A refusal
shows at the top of the page like any other action's. The code that reads the
file part and sends the headers is shared with the API (`internal/transfer`).
The Ideas page does not update live on its own (it never has); the story and
phase pages do.

Over MCP (S-88), `get_attachment {workspace, id}` is a menu tool: it answers
with the file itself, markdown as text and an image as MCP image content the
agent can look at (it builds its own result, since the other tools answer with
one text block of JSON). `attach_markdown {item, name, text}` and
`remove_attachment {id}` are on-request changes, run through `batch`. `item` is
`S-n`, `I-n` or a bare phase number, and both call the same board functions as
the API, so the type rules and the one-query write are the same. An agent
cannot send an image over MCP (bytes as JSON text would be clumsy), so an image
is uploaded to the HTTP route with a token (`docs/ADOPTING.md`). A note is JSON
in the request, and JSON can double its size, so the MCP handler's body limit
is raised from the library's 4 MiB to twice the largest attachment plus 1 MiB.

Known limits: 10 MiB a file; only the four image types and `.md`; no
renaming or replacing (remove and attach again); removing deletes the bytes
and cannot be undone; an upload or download has five minutes, longer than the
server's usual 30 seconds; the files volume is not in the search index.

### Programs and jobs

A person can mark a story **Build automatically** (the story page, or `PATCH`
`auto_build`). The mark means a program may take the story and build it. It is
set by a person, or by a phase a person approved (below): adding a story, a
straight-in bug included, never marks it, and an agent over MCP never can. MCP
is unchanged here (the mark and the holder are readable in `get_story`, and the
mark can be set through the API or the page).

**Approving a phase (S-98).** Approving every story and marking each to build
made the person the bottleneck, and every problem found while building would
add to it. A person approves a *phase* once, with `POST .../phases/{n}/approve`
(or the phase page's "Approve and build"), sending the ids of the stories they
were shown and an optional `follow_up_limit` (default 10, 0 to 100). In one
query: every named story must belong to the phase and be Proposed or Backlog,
or the whole request is refused (409, naming them) and nothing changes;
Proposed ones move to Backlog (the ordinary status entry, ranks and
dependencies untouched, as any approval) and all named get the `auto_build`
mark; the phase records `approved_by`, `approved_at`, `follow_up_limit` and a
count `follow_ups` of 0, and gets a note in its log. A closed or complete phase
is refused. Approving again (new stories, or the limit was reached) starts the
count afresh; an empty list approves for follow-ups only. `POST
.../phases/{n}/withdraw` removes the approval at any time: no more follow-ups
go ahead, and stories already marked keep their mark. Both are HTTP and page
only, like the mark; the HTTP `batch` route passes them on as the caller (a
person's own token), and the MCP has no tool or action for them.

A **follow-up** is a story found while building, added over HTTP by a program
with `found_in` and `follow_up_reason`. In one query that also counts it: when
the found-in story is in an approved, open phase whose count is under its
limit, the story goes into that phase straight into the Backlog, marked, and
the count rises (so two at once cannot both take the last place); the reason
is logged as a decision by the caller. Otherwise (not approved, withdrawn,
limit reached, phase since closed) it is added Proposed, as an agent's story
is, in the phase the caller named or else the found-in story's phase when that is open (so it shows in the phase page's approval list, and approving again
sends it ahead), and its reason is logged; it is never refused for that or lost, and the
answer's `status` says which. A story with no `follow_up_reason` is added as
before. The reason without `found_in` is a 400. It ranks right after the story
it was found in unless `before` or `after` is given: it is the work found
while building that story, so it is next to it, and a new story has no
dependencies to break the ordering rule. The MCP's `add_story` does not accept
the field (its schema refuses it, and so does `batch`); an agent over MCP keeps
proposing. A story that becomes ready this way reaches the job stream like any
other, because every change to the workspace makes it look again.

A program **takes** a story with the ordinary status route:
`POST .../stories/{id}/status {"to": "in_progress", "take": true}`. The take
and the move to In progress are one query, so when several programs ask at once
one wins and the rest get a 409 (not marked, not waiting in the backlog, blocked,
or already taken). A take never carries a workaround, so a blocked story is
never taken. The winner is recorded as `taken_by` and the move is one ordinary
status entry in the log. A story started any other way has no holder.

The holder is cleared by every move out of In progress (review, back to the
backlog, hold, close). While a story is taken, only its holder can send it to
review; anyone can put it on hold or close it. Sending it back to the backlog
by the holder keeps the mark, so it can be taken again; by anyone else clears
the mark as well, so a person's take-back stops a program from picking the
story up again until the mark is set anew. (Backpack's own return of a
vanished program's story, below, keeps the mark.) The story page shows "Taken by"
and a "Take back" button, and Where are we names the holder.

A program is told of work by **`GET /v1/workspaces/{ws}/jobs`**, a
Server-Sent Events stream (a program opens one connection for each workspace it works in; bearer token). It gets
the whole list at once and a fresh whole list whenever it changes. `build`
lists stories marked and waiting, with blocked stories left out, in delivery
order. `taken` lists the stories the program already holds. `review` lists
stories this program sent to review, in rank order. `instructions` lists the
open instructions for the stories this program holds — a nudge, a pause, a
resume or a reassign — in post order. Each review entry carries
the story id and, after a failed run, the latest `checks_failed` note. The same
text is readable on the story and clears on leaving review. A story gone from
`review` has merged or been moved: read it to see which. All four lists are
present even when empty. Migration 12 recovers the sender of each story
already in review from its latest logged move into review; a story with no such
log entry is left as it was. The list is worked out
from the board each time, and Backpack looks again after any change to the
workspace, so no route to ready can be missed (an approval, a mark, a
dependency finishing or removed, a story back from hold or from its holder).
The first list on reconnecting shows the board's current state. The client
still takes the story, and a 409 means someone else won. It
reconnects when the stream ends (it falls behind, its token is revoked, the
server restarts) and treats a long silence, pings included (one every 25
seconds, whatever else is sent), as a dead connection. `make join` runs in
another process, so a program connected to a workspace that gets joined is not
told: it points at the new workspace and restarts.

**Instructions (S-114).** A person sends a story that is In progress and held
a **nudge** (up to 1,000 characters of text), a **pause**, a **resume** or a
**reassign** to another agent of the program holding it — from the desk (the
panel's controls), or over HTTP (`POST .../stories/{id}/instruction`; the MCP
has no tool). A story with no holder is refused: an instruction for it would
never reach anyone. Any caller authenticated for the workspace may post one —
the page and the API are the same board action — and the log always names the
actor, so accountability comes from the log. Each post is logged as a note
("Nudged: X", "Paused", "Resumed", "Reassigned to X") and stays open until
the holding program acknowledges it: done, or refused with a reason
(`POST .../stories/{id}/instruction/ack`, HTTP only; a refusal must carry a
reason, and only the program holding the story may acknowledge, by the
instruction's id — a stale or unknown id is refused by name). A newer pause
or resume replaces an unacknowledged older one in the same query, so a
program never sits on a contradictory pair; nudges and reassigns stack in
post order. A reassign changes nothing in the board — how a program hands
work between its own agents is the program's business — but the board checks
the id is one of the holding program's roster agents before the post, so a
typo dies at post time. There is no expiry: an instruction stays open until
acknowledged, refused or replaced, and the person's remedy already exists —
take the story back (the feed lists instructions only for stories the program
still holds) or post a replacement pause or resume. Instructions are not
dropped when a story moves out of In progress: delivery and acknowledgement
are both gated on the current holder, so a stray instruction is invisible
and unusable, and a re-taken story legitimately still owes an unacknowledged
nudge. The latest outcome is kept on the story (done or refused, with reason,
actor and time) and logged as a note by the acknowledging program. The desk
panel shows what is sent and the last outcome — right on every page load, and
live while the panel is open: the story's own lines stream also sends an
`instruction` event carrying the story's current view whenever a change to
the story leaves that view different from the last sent, so no new push
machinery exists. A stream opened on a story already told something starts
with that view, so a panel rendered earlier catches up.

**Pause or Resume (S-216).** The desk offers one of the two: Pause while the
story runs, Resume once a pause was asked. An open pause or resume says which
was last asked; when the program takes one, the story keeps it
(`instr_paused`), so a refusal needs nothing put back. Leaving In progress
(a move, a question, a give-back) forgets it. A pause taken before the story
kept this shows Pause.

**A paused run (S-228).** The story also keeps who asked (`instr_paused_by`,
set and cleared with `instr_paused`; the name on the instruction is the
person's, the one on its outcome the program's). While a story in progress is
paused, its run says "Paused by you" (or by whom), asks for the person, offers
**Resume** and is counted in the floor's sentence as paused, not as waiting for
an answer. While a step still runs, or before the program confirms, it says
"Pausing after this step". A held story is never called quiet; a running step
that goes quiet still is. A question, a program that cannot work and lost
contact keep the lead, with the pause said beside them. A question clears the
kept pause, so only a pause not yet confirmed stands beside one, with no Resume
to offer. A resume from the pages is refused, in the same query, on a story
not paused; the API's is taken as before.

**A program that vanishes.** Backpack counts a program as present while it has
a jobs connection open on the workspace (one name may have several). When its
last one closes, one 15-minute timer starts (no polling: the timer is the only
mechanism); connecting again cancels it. Taking a story while the program has
no connection open starts the same timer, if none is running, and after a
Backpack restart each program holding a story gets a fresh 15 minutes, because
no stream is open yet. When a timer fires, every story the program holds in
that workspace goes back to the backlog in one query: still marked for
automatic building, branch and pull request kept, holder, activity and
workaround cleared as for any move back to the backlog, ranks untouched, and
one status entry each. The entry's actor is `backpack`, the name Backpack
itself acts under (the owner agreed to it; the GitHub webhook, decision 4
above, is the other time), and its reason names the program ("prog-a has been gone
for 15 minutes"). Blocked or not makes no difference. If giving back fails, it
is tried again after another 15 minutes, and a stopping server gives nothing
back, because its streams ending is not a program leaving.

A machine that loses power or network closes nothing, so Backpack counts it as
connected until the operating system gives up on the connection, and its 15
minutes start then; the program's own 10-minute rule is what prevents double
building meanwhile.

The program does its part: it stops building after 10 minutes without hearing
anything (pings included) but keeps its work. Every list it receives, the first
after a reconnect included, is the truth about what it holds: a story it is
building that is not in `taken` (given back, or taken back, held or closed by a
person, even while connected) is no longer its own, so it stops, keeps the
work and does not report it. If the story is in `build` again it may take it
and carry on from the kept branch; otherwise it leaves it. A late holder cannot report the story to review,
because only the current holder may. These rules are in the API contract
(`stream_jobs`). The 15 minutes is fixed, not configurable.

**Questions for a person (S-99).** A decision that is a person's, not a
program's, used to stop the story with nothing to say who was needed. Now
whoever is building it **asks**: `POST .../stories/{id}/question {text,
options}` (HTTP only; the MCP shows the question in `get_story` and "where are
we" but has no tool to ask or answer). Two to eight options, each one line of
at most 60 characters, all different; the text at most 1000, in plain words —
a whole text that is a serialised JSON object or array is refused at ask time
(with a 400), so no program can store a malformed blob as a question; question
text stored before this stays as history. It is allowed on
a story in the Backlog or In progress, and a story a program holds can be
asked on only by that program (as with review). In one query the story goes
On hold with the question as the reason (`held_from` says where it was), its
holder and activity are cleared, its branch and `auto_build` mark are kept,
and a status entry is logged. Any other status, or a story with a question
already open, is a 409.

A person **answers** with `POST .../stories/{id}/answer`, with an `option`
(counted from 0) or free text (at most 1000 characters, plain text), from the
story page (a button per option and a text box), from the desk (below), or,
when set up, Telegram (below). In one query: a decision is logged ("question →
answer", its reason saying how it was given: over the API, on the story page,
on the desk, or by a button or reply in Telegram), the question closes, and the story returns to the Backlog
with its mark and branch, so the job stream shows it again. An answer to a
question that is not open is a 409, so of two answers at once one wins. Every
answer can name the question's id; the page and Telegram always do, so a
stale page or button for an older question on the same story is refused
instead of answering the newer one.

What a story's question is is kept on the story itself (`q_*` properties), not
as nodes: one question is open at a time and the older ones live on in the
log, so nothing needs a new node, edge or index (looking a question up by its
id or Telegram message scans the stories, which is cheap at this size). So no
migration. A join copies the properties with the story.

**A question left open when a person moves the story.** The one other way out
of hold is `set_status` (resume or close), and it now **withdraws** the open
question in the same query: its state becomes `withdrawn`, a note says so in
the log, and it can no longer be answered (409). Resuming or closing a story
that is on hold for another reason is unchanged. A withdrawn question stays
shown on the story page as no longer needed.

"Where are we" gains a list of open questions, ahead of everything else that
waits on a person; those stories are listed there and not again under On hold.

**Telegram (S-99).** A question that waits only on the story page waits until
the person looks, so it can also reach them in Telegram (Google Chat was ruled
out: its webhooks only send, and replies need a paid Workspace plus a billed
cloud project). It lives in its own small package, `internal/telegram`, with the
standard library only, and is **off** unless `BACKPACK_TELEGRAM_BOT_TOKEN` and
`BACKPACK_TELEGRAM_USER_ID` are both set; then `BACKPACK_PUBLIC_URL` (https, no
credentials or query) is required, and a missing or malformed one stops Backpack
at start with a message naming it. The person creates the bot and sets the
values (README); nothing else is configured by hand.

- **Webhook.** At start, in the background, Backpack calls `setWebhook` with
  `<public url>/v1/telegram`, a secret and `allowed_updates` of `message` and
  `callback_query`, retrying with a wait that grows from 1 s to 5 minutes; it
  serves normally while Telegram is down. The secret is the hex HMAC-SHA256 of a
  fixed label under the token, so there is nothing to keep or lose.
- **Sending.** When a question is asked, the story's change event wakes the
  sender (event-driven and timers only: no polling of the board). It sends the
  story's **title, the question and one button per option** to the person's
  chat, with no other board content and no formatting. A button's data is the
  question's random id and the option's number (at most 64 bytes, never names).
  Sending happens after the change and never inside or delaying the request.
  The message's number is stored with the question; a question with no message
  yet is *unsent* on the board, is retried with the growing wait (a `retry_after`
  from Telegram is honoured, a refusal Telegram would repeat, such as a blocked
  bot, is logged and left) and is sent after a restart, which looks for
  every unsent question once. A question already answered is never sent.
- **Receiving.** `POST /v1/telegram` is outside the bearer token. In order: off
  is 404; the body is capped at 256 KiB; `X-Telegram-Bot-Api-Secret-Token` is
  compared in constant time before anything is parsed (401); then only an
  update whose sender is the configured user *and* whose chat is that user's
  private chat counts, and anything else (another user, a group the bot was
  added to) is a 2xx that changes nothing. A button press answers that question
  with that option; a **reply to the question's message** answers it in free
  text; any other message from the person becomes a message in the company
  conversation (below, S-116), and one the board refuses (too long, or
  characters it does not store) gets a one-line hint at most. Every press is answered
  to Telegram, so the button stops spinning. An answer goes through the board
  like any other, so a repeated or racing update answers once and the rest are
  told it is no longer open (2xx). A failing database is a 5xx, so Telegram
  sends the update again.
- **The actor.** The person Telegram is set up for has no Backpack name there,
  so the log names the channel: the actor is `telegram` (the second exception
  to "every change names its actor", beside `backpack`; the standard says so),
  and the decision's reason says whether it was a button or a reply.
- **Once answered anywhere** (here, on the page, or withdrawn because the story
  was moved) the sender edits the message to show the answer, or that it is no
  longer needed, and removes the buttons. A failed edit is tried a few times,
  then logged and dropped (the board remembers it was given up on).
- **Alarms (S-139).** Telegram carries alarms and chat, so board content may
  pass through it (owner agreed, 2026-12-13). Each alarm raised on
  the floor — silent, loop, overrun — reaches the owner once: the story's
  title, the agent and what is wrong (the silence alarm's own words name the
  agent), sent in the background so the alarm on
  the page is never held up, and the message is edited to show when the alarm
  clears. The sender rules are the questions': a growing wait between retries
  while Telegram is down, a refusal Telegram would repeat logged and left,
  and an alarm that clears before it was sent is not sent. With Telegram off,
  alarms raise and clear on the page exactly as before.
- **Paused programs (S-171).** A program that says it cannot work (see "A
  program says it cannot work") is one message per pause: each problem, its fix
  and a **Try again** button. The `ProgramPause` node keeps which pause the
  message is about, its number and the text it shows, and what is due is the
  difference between that and the pause: not sent yet, sent; reading
  differently, edited; about a pause that is over, edited to say the program is
  working again, and then forgotten. So a restart sends nothing twice, a pause
  that ends before it was sent is never sent, and one that ends while Telegram
  is down is edited when it is back, however long that takes. The button names
  the pause, so one from a pause that is over reaches nothing; a second press
  is told the program is already checking. Problems that do not fit in the
  message are counted.
- **The token is a secret.** Telegram's URL contains it and Go's `net/http` puts
  the URL in its errors, so requests are made in one place, which drops the URL
  from every error and cuts the token out of what is left, follows no redirect,
  and never echoes a response's body. The token is not on a command line and
  is never logged, shown on a page or put in an answer. Text from outside (an
  update's data, a description from Telegram) is logged quoted.

Known limits: one person, one chat; a question or a pause sent twice if Backpack stops
between Telegram accepting it and the board recording its message number; a
reply must be to the question's own message to answer it; an answer in
Telegram cannot use characters the board does not store (a hint says so); the
hint sends nothing to anyone but the configured person; a conversation message
from Telegram and its answer in Telegram both pass through Telegram's servers
(owner agreed, 2026-12-13), so chat content is not kept off Telegram's side;
a chat message's typing and delivery are watched in memory, so if Backpack
stops before the answer is written the message stays in the conversation and
the answer is read on the page. `make join` runs in another
process and announces nothing to a running Backpack, so a question a join
brought over before it was sent goes out at the next start.

Not built yet: review and planning jobs.

**A program's staff (S-105).** Backpack knew a program only by its token's
actor, so no page could show the agents working inside it. A program now sends
its whole roster with `PUT /v1/programs/staff {staff: [...]}` and its own
token; each agent has an `id`, `name`, `role`, `model`, `colour` (`#RRGGBB`)
and `answers_chat` (whether it answers chat, for phase 10). Sending again
replaces the list, and an agent left out is gone; an empty list is kept, and the
program is still listed. `GET /v1/programs/staff` lists every program's roster
for the pages. It is HTTP only: no MCP tool, so the fixed tool set stays as it
is. Limits: at most 32 agents; `id`, `name` and `role` nonempty, one line, at
most 40 characters; `model` at most 60; ids unique in the roster; text plain
(the board's rule) and kept as supplied, so pages escape it. A missing, null or
unknown field, a repeated member name, text that is not valid UTF-8 (or an
unpaired `\u` surrogate escape), and anything after the object are all refused
with a 400 naming the field where there is one, and the saved roster is left as
it was. Each program's roster is one node in the system graph, under its
actor, so it survives a restart and spans workspaces.

**A program's work lines (S-122).** A program's work was invisible until it
moved the story: while it built, the board said nothing about what it was
doing. A program now posts lines of its work with `POST .../stories/{id}/stream`,
newline-delimited JSON — several lines in a request, at most 256 KiB, answered
204. Each line is one piece of work by one of the program's staff agents
(`agent_id`, an id on its roster): a `kind` (`step`, `command`, `output`,
`result`, `failure`, `stage`, `still_running` or `reasoning`) and one line of
`text`. A `stage` line also says which stage it is on (`plan`, `tests`,
`build`, `check`, `review` or `pr`) and which `try` (from 1); `stage` and
`try` are given only on a stage line. A stage line may also say the pieces of
its step (`pieces`, `pieces_done` and `pieces_working`, which means 1 when
left out), and a stage or failure line the tries of the step
(`tries_allowed` and `tries_left`); all are optional, numbers that make no
sense refuse the line, and they are kept with the line (S-184). A result or
failure line may carry `checks`, how each check of the work came out on each
try (S-238): from 1 to 30, each a `name` (80 characters, not repeated), `runs`
(1 to 20 of `passed`, `failed`, `skipped`, `not_reached`, oldest first) and
optionally `why` (300 characters). A bad one refuses the line, naming the
field, and secrets are cut from names and reasons as from text. In a build made
of pieces the last piece is the check of everything together. Backpack adds the program (the token's
actor) and the time, and appends the batch to the story's file on the files
volume — one file per story, oldest line first. Only a story the program
holds, or sent to review, takes lines, so the refusals come in order: an
unknown workspace or story is a 404, a story the program doesn't hold is a
409, then a bad batch is a 400 naming the line and the field, never the
text. One bad line refuses the whole batch and keeps nothing. Two batches
at once are each kept whole, in their own order; a write that failed
part-way fails the request, and its half-written last line is skipped when
the lines are read. A story's file is kept to its latest 1 MiB (S-124):
when a batch pushes it past 1 MiB, the oldest whole lines are dropped
first, so a long build cannot fill the disk with one story's lines. The
trimmed copy is written to a temporary file and renamed over the old one,
so the file is always whole and never starts with a partial line, and a
half-written last line is never kept; a trim that fails leaves the old
file whole and fails the request. Before a line is kept its text has the
known secret shapes cut from it — a credential after a Bearer scheme (in
any case), the configured Telegram bot token wherever it appears, and
key-shaped strings (`bp_`, `sk-`, `ghp_` or `github_pat_` followed by at
least 16 letters, digits, underscores or dashes) — and is then cut to
2,000 characters at a character boundary. The runner strips secrets before
it sends; this is the second line of defence, so no known secret shape is
ever written to a story's lines and the text around it survives. A story's
lines can be read back (S-125): any signed-in caller pages through them
newest first with `GET` on the same path, `offset` and `limit` choosing the
page (a whole number, in range, given at most once; otherwise a 400). A
story with no lines, a page past the end and a completed story all answer an
empty list, and a line a write left half-written is skipped. Every kept
line is also a heartbeat for its agent (S-126): the board remembers, in
memory only, for every agent of every program, when it last sent a line,
what it said, and the story, stage and try it is on. A stage line sets the
stage and the try, and a line about a different story starts them empty;
`still_running` counts as a line and changes nothing else. A refused
batch keeps nothing, touches no heartbeat and announces nothing, and posting
lines never moves the board. The heartbeats are empty after a restart until
an agent's next line, and the board answers every agent's state — its
program's roster details with its heartbeat — with a read (no route) for the
live feed (S-129), so a page can tell a working agent from a hung one. A
page watching one story also hears its lines as they are kept (S-130): the
story's own stream carries each accepted line, in order, with its secrets
already cut; the history is what the read route answers. A finished story's work is summarised in its log, and its lines
removed (S-127): when a story first reaches merged or closed and has
lines, its log gains one note by Backpack, written in the same query as
the move, counting the lines kept and the total posted with the drops the
cap made — from a small record kept beside the lines and updated with each
batch, so it counts the lines written before a restart too — the time from
the first to the last line, the tries and real time of each stage — each
stage line measured from its start to the end its agent reported, or when cut
short to the next stage line, or to the story's last line when no stage line
follows, and a stage is marked unfinished only when its last run has no end,
with the runs of the stage added up — every attempt's job, model, time and
outcome, read the way the run view reads them, without the failure's reason,
and the agents that worked. One exception: a stage's failure added after
other agents did its work is timed from the stage line to the failure, unlike
in the run view, where it is a moment with no length. The summary says
models are not recorded on work lines only when no attempt names one; a
record that is missing or broken never stops a story completing: the summary
then says so. The same query keeps the run's list of tries on the story
(S-223), as the run view reads it: each try's agent, job, model, times and
outcome, with the failure's reason, the newest 200, marked incomplete when
older ones or older lines were dropped. The finished story's page shows that
list; a story finished before it was kept points to its log instead. While a
story finishes no batch of its lines is accepted, so a late one is in what is
kept or refused with a 409, never lost. The story's
files are then removed; a removal that fails is left for the next start,
which removes the files of every completed story. The lines are kept
through a hold and a return to the backlog, and a later merge into main
or a release brings no second summary. Work lines are for watching; the
board and the log are the record.

**A program says it cannot work, and a person tells it to try again**
(2026-12-28, S-170). A program that hits a problem no story caused — a setting
that is wrong, a login that expired — sends `PUT /v1/programs/pause
{problems: [{text, fix}]}` with its own token: what is wrong and what a person
should do about each. The whole list is replaced each time, and an empty list
says it is working again. The floor then shows one banner naming the program,
since when, every problem and its fix, and whether the program is connected;
the header counts it as an alarm. A pause belongs to the program, not to a
story: no story moves and nothing is logged on one. It is kept in the system
graph, so it survives a restart of Backpack.

**Try again** on the banner asks the program to check now. The request is a
state, not an event: the program's job list carries `try_again: true` until the
program next sends its problems, so a request made while it is away is there
when it connects. The banner says "Checking again…" meanwhile, and then either
goes or says when it was checked and that it is still paused. A press on a page
that is out of date — the program has carried on, has paused again since, or is
already checking — is refused in words and changes nothing. Pages follow live:
the company feed sends the whole list of pauses (`pauses`) whenever one
changes or a paused program connects or goes. Problems are at most 16, each
text and fix one line of at most 500 characters, and the known secret shapes
are cut before anything is kept. The banner has no dismiss: a program that is
gone for good keeps its banner until its own token sends an empty list.

**Programs report what each source has left** (2026-12-16, S-143). A program
now sends its whole current list of sources with `PUT /v1/programs/sources
{sources: [...]}` and its own token; each source has a `name`, a `state`
(`open`, `closed` or `standby`), a one-line `reason`, whether it is `free`,
the `agents` watching it and its `windows` — each window a `name`, a `share`,
a `reset_at`, a `length` and a `stop`. A closed source may also say it is
`unreachable` (S-194, optional, false when absent): the program can't get to it
at all. `true` with any other state is refused. Or it may say it is `refused`
(S-203, optional, false when absent): the service turned the program away
(signed out, key rejected, use not allowed) and a person is needed. `true` with
any other state, or together with `unreachable`, is refused with a 400, and the
known secret shapes are cut from a refused source's reason before it is kept
(the line is then held to 2000 characters, like a work line). Sending again replaces the whole list,
and a source left out is gone; an empty list is kept, and the program is
still listed. Validation: names nonempty, one line, at most 40 characters and
unique; agents must be ids on the program's current staff roster — an absent
or empty roster refuses any named agent, the same rule the work lines use —
and membership is checked at receipt only, so stored readings are never
revalidated when the roster changes later; share and stop run 0 to 100;
`reset_at` is RFC 3339; `length` is a positive duration. A missing, null or
unknown member, a repeated member name, text that is not valid UTF-8 (or an
unpaired `\u` surrogate escape) and anything after the object are refused
with a 400 naming the field where there is one, and the saved list is left
as it was.
The board sets the time read from its own clock, and a client-sent `read_at`
or `actor` is refused. Each program's readings are one node in the system
graph, under its actor, so they survive a restart and span workspaces. It is
HTTP only: no MCP tool, and no read-back route yet — the readings are read
board-side. These sources are the program's own, not the sources a workspace
join merges. Pace, the per-source card page (S-144, below) and the
idle-capacity alarm (S-145, below) are built.

**Programs report their scorecard of models by job** (2026-12-29, S-190). A
program sends its whole list with `PUT /v1/programs/scorecard {scores: [...]}`
and its own token, and a new list replaces the old one. Each row is a `job`, a
`source` and a `model`, with `usable` of `tries` in all, `recent_usable` of
`recent_tries` (the latest, at most 10), `average_seconds` (0 is not timed),
`last_used` (empty exactly when never tried), the `group` it is asked in
(`ok`, `unproven`, `unreliable`, or empty where the scorecard does not choose)
and whether it is `in_use`. A row may also carry what the program's order makes
of it (S-191): its `place` in the job (1 first, only when in use, one row to a
place), its points for `risk`, `time` and `cost` (0 to 9, all three or none)
and a `note` saying why (one line, at most 200 characters). It is as strict as
the sources route: every other member is required, unknown, null and repeated
ones are refused, the same job, source and model twice is refused, and so are
counts that cannot be true. A refusal
leaves the saved list as it was. Jobs and models are not checked against
anything. Each program's list is one node in the system graph; HTTP only, no
MCP tool and no read-back route.

**Programs report every model each service offers** (2026-12-31, S-192). The
scorecard holds only what the engine uses, so a program also sends each
service's whole list with `PUT /v1/programs/models {services: [...]}`: a
service's `name` (the source name of the sources route and the scorecard, so a
model is one `source` and `model` everywhere), `state` (`listed`, `no_list` or
`failed`), `reason`, `checked_at` (when last asked, answered or not) and its
`models` (`id`, `first_listed`, empty for the first scan, and the `jobs` it is
offered for now). A new list replaces the old one whole, so the program resends
a failed service's last models with `failed` and the reason. It is as strict as
the scorecard, and a refusal leaves the saved list as it was. Each model is
shown on its service's card on the Services page (S-245), marked **New** when
it is not in use (it has no jobs, and the program's scorecard does not have it
in use from that service) and was first listed no more than 7 days before
`checked_at`.
Each program's list is one node in the system graph; HTTP only, no MCP tool and
no read-back route.

**A person asks a service for its models now** (2026-12-31, S-198). A program
asks weekly, so a card can be a week behind. Beside "checked ... ago" is
**Refresh models**, a web action only (`POST /models/refresh`: program,
source), on a card whose last list says the service has one to give (`listed`
or `failed`). It follows **Try again** for a refused source: one request a
program and service, each with an id, kept on the program's catalogue node, so
it survives a restart and waits for a program that is away. The job list
carries `refresh_models: [{source, id}]`, always present, oldest first, the
same in every workspace's list. The card says it is asking in place of the
button. Only the service sent with `refreshed` set to that exact id settles the
request, in the query that replaces the list: a list already on its way has no
id, or an older one the program goes on sending, and clears nothing. A failed
answer settles it too, and the card says why as it does for any failed service.
A service left out of the list takes its request with it, as nothing could
answer. A list kept from before this has no button until the program sends its
list again. A program that sends lists but does not know the field never
answers: the card stays asking until the program is updated.

**A person turns a model on or off for the whole engine** (2026-12-31, S-243).
Each model on a Services page card has a switch. **Off** means never used for any
job, models built into the engine included, and wins over an order set by hand.
A model nobody switched keeps its default: on if the engine uses it, off if it
is only listed. Like **Pause** it is a web action only: a signed-in browser
posts `POST /models/switch` (program, source, model, on); no API route or MCP
tool.

The choice (on or off, who, when) is one node in the system graph per program,
source and model, apart from the program's reports. The press and its rules are
one query: the last choice stands, repeating it keeps the first who and when,
and only a model the program reported, on its scorecard or in its lists, or one
already chosen for, is taken. Both reports are kept as JSON text, so the query
searches the text for the name as it would be written.

Every job list carries `models_off` and `models_on`, sorted by source then
model and always present: their absence tells the engine this server cannot
switch models. They hold a person's choices only, never defaults, and a change
is pushed over the open job stream. The engine sends nothing new back: **off**
is confirmed by a scorecard received at or after the choice with the model in
use for no job, **on** by a row in use or a job in the list. A confirmed off
shows as not in use even while an older list still gives it a job. Until then
the switch reads "Asked off" or "Asked on". Times are whole seconds, and the
engine answers a choice with one scorecard, often within that second, so a
scorecard of the same second counts.

The switches are on each service's card on the Services page (S-245; they were
first under the scorecard on the Models page, which now holds only the
scorecard), for every model of the lists, the scorecard and the choices made,
so no engine need send lists. The card says how many are on and when the
service was checked. Models on come first, then those turned off, then the
rest as listed; past 12 the rest fold under **Show all**, and neither of the
first two groups is ever folded. A press, refused or not, returns to that switch
with the card's fold open (S-248). A switched model that leaves its service's list is marked
gone and can still be changed. A removed service's models are not shown, and a
choice for a service with no card has a row of its own at the end of the list
of services (S-248). Beside a switch
that is on, the row names each job it would leave with no model; where the same
model name is on at another service, it says which.

## How it will be built

- **A Go service with three ways in:** an **MCP server** for AI agents, an
  **HTTP API** for scripts and other tools, and **web pages** for people. All
  three call the same operations underneath.
- **FalkorDB** is the board's store, as a graph: workspace, phase, story, idea,
  dependency and log entry. Each workspace is its own graph, so workspaces never
  hold each other up. Every board action is one query, so it either happens
  completely or not at all. FalkorDB saves every write to disk before
  confirming it, and takes regular snapshots for backup.
- **Typesense** provides search. It creates the embeddings itself with a
  built-in model running on our own machine, so no project's content is sent to
  an outside service. It is only an index built from FalkorDB, and can be
  rebuilt from it at any time.
- **Files:** attachment bytes live on disk in their own Docker volume
  (`backpack-files`), one file per attachment under a random key; the graph
  holds the names and links. A story's work-line file (one per story, named
  after it), and the small record of its work kept beside it for the
  story's summary, live in the same volume. A backup of the board is
  FalkorDB's data **and** that volume.
- **Access:** every request carries a token. Each token belongs to an actor, a
  person or an agent, and every change records its actor. There is one person
  today. Logins for more people can be added later without changing the
  record.
- **Where it runs:** in Docker, on any host. The dev instance runs on a
  separate Docker host on the LAN and is reached through a Cloudflare tunnel.

## Delivery, in slices

Each slice is its own branch and pull request into `dev`.

1. **The empty service.** The service, FalkorDB and Typesense run together
   locally. The service answers a health check, refuses requests without a
   token, and can create tokens. Tests and gates run on every pull request.
2. **The board.** Workspaces, phases (with goals) and stories, the ranked
   backlog, dependencies and the ordering rules, over the HTTP API.
3. **Work moving across the board.** Statuses, what an in-progress story is
   doing, story logs with corrections, phase completion and the goals-met
   flag, **what's next** and **where are we**.
4. **The MCP server.** The same operations as tools for agents.
5. **Live, with the session hook.** Reachable through the tunnel, with a drop-in hook and a short "how this project tracks"
   section any project can copy into its CLAUDE.md. **From here Backpack tracks
   itself** and this file stops being the tracker. The remaining slices go in
   as Backpack's own stories.
6. **Ideas and placement proposals.** Ideas, refining them into stories or a
   phase and closing them, and the propose-then-confirm placement of new
   stories. Until this lands, a person places new stories directly. Split in
   Backpack into S-2 (placement proposals) and S-4 (ideas).
7. **Search.** Typesense indexing and hybrid search by meaning and keyword.
8. **The UI.** Web pages served by Backpack itself: sign in with a token,
   see the board, then act on it. Tracked in Backpack as the Visual UI phase.

**Next follows the current phase** (2026-11-26, S-85). Rank is still the order
inside a phase, and only dependencies constrain rank across phases (a later
phase's story may rank above earlier ones). But what is *next* now prefers the
current phase: `Next` (`whats_next`, `GET /next`, the board header) is the top
ready backlog story (nothing blocking it) in the current phase, the first phase
that is neither complete nor closed. With no ready story there, or no current
phase (including every phase closed), it falls back to the top ready story in
the whole backlog. "Where are we" lists the current phase's ready stories first
in rank order, then fills up to three from the backlog by rank, blocked stories
included, without repeats. The phase page's own "next" mark is unchanged.

**The phase page** (2026-11-26, S-84). `/w/{ws}/phases` is an index: each
phase's number, title, tags (Complete, Goals met, Closed), progress and a link,
and a form to create a phase. `/w/{ws}/phases/{n}` is the phase itself: edit
its title and description, add and edit goals and mark them met, close or
reopen it, see **what is left** (its stories that are not complete or closed,
in delivery order, each with its status and the stories blocking it, and the
next ready backlog story marked: the same "blocked" the board uses), see what
is done, and add stories with a checklist of the open stories that have no
phase. The checklist moves each story through the board's phase move (one
query each); a move the board refuses (the dependency rule, a closed phase)
is reported and does not stop the rest, as with approving proposals. Both
pages refresh live. `GET /v1/workspaces/{ws}/phases/{n}` reads one phase.

**The floor** (2026-12-15, S-131; a relay since 2026-12-29, S-175). The home
page is the floor: the runs (below), then under "Agents" a desk for every agent
of every program's roster, as it stands when the page loads. Each desk shows the agent — its initials in its
own colour with a heartbeat dot on it, its name and role, a status chip
(Working, Silent, Waiting for your answer, Paused or Free) and its model in
mono. **A desk shows a story only while the agent is working on it**: the
story and workspace, the job in plain words (planning the story, checking the
tests, building the change), the try when over one, the time on the job,
counting up, and the latest line with a typing caret while lines arrive. How
long it has been quiet shows only once it has gone quiet ("Nothing heard for
3 min").

**A job ends** when the agent's last line is a result or a failure — one rule
(`board.EndsJob`) for the desk, the count and the alarms. A later line of
another kind starts a new job; another agent's line ends nobody's. A finished
agent lets go of the story at once and is free, "Waiting for the next story",
keeping one small line: what it
did last, on which story, how long it took and when — or that it failed,
and that the reason is on the story. A second end, as the planner sends after
the checker has run, changes nothing but to remember a failure. The job's
start is the first line after the last end, on a new story, or of a new stage
or try, or the program's "is running the job" line, which goes out as a job
begins; when the board cannot know it (first heard part-way, as after a
restart) no time is shown. A desk also rests when its story has merged, released or
closed, or gone back to the backlog. A story waiting on a question is shown,
"Waiting for your answer", on the desk of the agent that spoke last on it (the
one that asked) even though its job has ended. The dot is teal while a job's
lines arrive, amber when it has gone quiet or waits for your answer, grey
while free, paused or not heard from yet. The story's own progress bar is
not on the desks: it is on the story's run panel. A legend under the grid says what the dots mean. The page is
in the HQ look: a near-black page, desk cards and one blue accent, and it
works at phone width. The fonts are Inter, Space Grotesk and JetBrains Mono
where installed, with a system stack behind them — the service loads none of
them from a CDN, so the floor renders the same on a machine that never reaches
the internet.

A known limit: a job that sends no end line — OpenCode jobs today — stays
Working until it falls quiet and then turns Silent; the engine's story about
reporting how every model job ended closes it.

**The floor updates live** (2026-12-15, S-132). The floor reads the company
feed: each agent's update rebuilds its desk, and an update for an agent with
no desk adds one. The opening message — every agent's state, which a
reconnect takes too — rebuilds the desks whole, so a feed that drops repairs
itself on reconnecting. The dot turns amber two minutes after a running job's
last line, worked out on the page from the heartbeat time, so a desk goes
quiet on its own, without an event to say so. A story's merge is not announced: the desk
learns its story has finished from the agent's next update, or when the page
is loaded.

**A run is told in one place** (2026-12-29, S-176). People follow a story, not
an agent. Above the desks, each story a program is working has one panel: its
title, one status line with how long, a plain sub-line, whether it needs the
person, when it started, one bar (Plan, Check tests, Build, Review, Pull
request, Merged) and every attempt below it, newest first, with the job, the
agent and model, when it began, how long it took and how it ended. The same
panel is on the story's page. A run is a story in progress that a program
took, one a program sent to review (it has lines from that program), or one
put on hold out of either; a story a person works has none. The panel is built
from the story and its kept lines alone, never the heartbeats, so it reads the
same after a restart. Attempts follow the desks' rule for where a job starts
and ends. A stage that opens and closes is an attempt, unless other agents'
work in between was what it did (the plan's stage round the check of the
tests): then only that work is listed. A still-working line from an agent whose job has
ended, while another agent is at work, is the program's beat for that stage and
starts no attempt. A check that turns the tests down ends with a result,
"Refused the tests in 2 min with M: why" (2026-12-31, S-237): its row says
"Checked the tests" and "Refused: why" (only "Refused" with no reason) in the
warning colour, the desk says "refused the tests" and the finished summary
"refused". The agent did its job, so it is not a failure: nothing asks for the
person, and it ends a count of goes as a success does. A job that ended well,
or refused, and was then followed by its stage failing keeps its outcome, and
the failure is a row of its own under the agent that opened the stage. A try that only sends a task already written and checked is
named "Sending the task to the builder" ("Sent" once over), on its row, the
status line, the desk and the finished summary, as is a send that fails after a
check that passed; any other planning failure keeps its name. It is
one attempt from where the send is said to the stage's end, and the bar stays
on Check tests, where the planning stage's still-working line, under any agent,
is no job; writing the tests again takes it back to Plan. Any other step said
while the send is open, such as why it is being sent again, is part of that one
attempt and is the note under the status. A go is numbered (second attempt, and
so on) only when the one before it at the same job, or the same piece, did not
end well; goes that only stopped (every service paused or full) used no try and
are passed over. A model reading a builder's claim that the tests cannot be
passed is a row of its own, "Checking the builder's claim", under whoever does
it, with the bar still on Build. When the lines name pieces (S-184), the step they are on has a
segment for each in place of its one bar, teal when done, blue while worked
and amber when the run has stopped or gone quiet, with "2 of 4" under it; the
status line and the rows name the task, then "Checking everything together".
When they give tries, hearts beside the status show those left on the step;
with none left the panel says "No tries left", and says it needs the person
only when something already does (a question, a hold). Both belong to one bar
step and are not carried to the next (but Plan and Check tests are one stage
with one count of tries), and with neither the panel shows no
segments or hearts: it makes up no number. When result or failure lines carry
checks (S-238), a "Checks" list sits between the bar and the attempts: each
check's name, where it stands ("Passed", "Failing", "Skipped", "Not reached" or
"Not checked yet"), its goes in words and, while it is failing, why. A check
that failed its last two goes or more, counted across lines and past skipped
and not-reached tries until a pass, is marked "Struggling", keeps its reason and
comes first; other failing checks come next, then the rest as last reported. It
is the current state, not a history: a check the newest line with checks left
out reads "Not checked yet", and so does every pass once a new build starts or
the tests are written again. A review or publishing leaves them, as does a
line trailing a build that ended well. With dropped
lines it claims no counts. It asks nothing of the person, and a finished story,
whose lines are gone, has none. A desk names the piece in place of
its job while the job is part of the build. Nothing is shown as
running unless it is the newest attempt, has no end, has been heard from in
the last two minutes, and its program is connected and not paused. Otherwise
the status line says what is so: nothing heard, contact lost, paused, waiting
for your answer (with the question's buttons), on hold, checks failed, or the
pull request waiting. A story that says what it waits for is never called
quiet (2026-12-30, S-211): with no job running the panel says "Waiting for"
and the engine's words, with "until" and the time when there is one. If the last
try failed it says what failed, why and "trying again at" the time, in the
warning colour with the label "Trying again", without asking for the person. A wait with no time stands as
long as the story says so and its program is connected and not paused; one
with a time falls back to the quiet rule two minutes after it. A job that
posts lines is running work and is shown instead. Failed checks ask nothing of the person while the program
is connected and not paused, since its job list tells it of them; otherwise the
panel needs you and says nobody is fixing it. When the size limit has dropped lines the panel says the
history is incomplete and shows no start time; a story whose lines cannot be
read says so and the rest of the page loads. A completed story's lines are
removed, so its page says only that it merged or closed. With no run the floor
says "All quiet" and names the last story that merged.

The panels are rendered by the server with one template, for the page and for
the updates: the floor's feed (`/events?runs=1`) and the story's line stream
(`…/lines?run=1`) push them as lines, changes, pauses and a program coming or
going alter them, at most once a second, and once more when a quiet run turns
silent or a wait's time is two minutes past. Nothing is polled; the page only counts the times up.

**What is queued is listed under the runs** (2026-12-30, S-233). A story set to
build automatically had nowhere to show until a program took it, so the second
of two requests looked lost. The floor now lists the backlog stories marked to
build, by the same rule as a program's job list, so the two cannot disagree,
with the blocked ones after them. Each says one thing: "Next in line.", "After
S-2." or "Waits for S-3.", and "No engine is connected." when no program has a
jobs connection to its workspace. The order is one workspace's, so each has its
own next, and every next is listed before any second. Five show, then how many
more. The list is part of the pushed panels and is read with them in one read
of each workspace, so a story taken leaves it in the push that brings its run.
The answer of "where are we" is unchanged.

**Times on the pages** (2026-12-30, S-214) are on the reader's own clock. The
server writes each in UTC inside a `<time datetime>` that carries the exact
instant, and one script (`times.js`) rewrites it in the browser's zone as the
page loads and as anything is added to it, keeping the form: date and time, the
hour and minute alone, or, on a run's rows, the hour and minute with the day
when that is not the reader's today. Without scripts the page says its times
are UTC. Times inside text a program or a person wrote stay as written, as
does Backpack's own stored work summary.

**The floor's header** (2026-12-15, S-133). Above the desks the floor carries
the company pulse — the lines per minute over the last minute, drawn as a
line from the line counts the agent updates carry — a sentence saying how many
runs are going and what needs the person now ("2 stories running, nothing
needs you", "1 story running, 1 needs your answer"; since S-176) and, apart
from that, the counts: how many
agents are at work (those with a job running: the desks whose dot is teal) and
how many proposals wait for approval (phases
holding proposed stories, and proposed stories in no phase) — that
count is the doorway to the desk
(S-141, below). The counts update live from the company feed: at
work is worked out from the desks' dots, the sentence comes with the panels,
and the approval count is read
again from the page when the board changes, at most about once a second: a
burst of changes collapses into one read, and at most one read is in flight.
The pulse window starts empty on page load — a snapshot carries no lines —
and fills as lines arrive. A
workspace being joined into another is left out of every count, and never
fails the page. The alarm when an agent goes silent comes with its own
story, not this one.

**Over the shoulder** (2026-12-15, S-134). Clicking a desk opens its
panel: the agent — its initials, name and role, its model and its state —
with the story and workspace it works, its job (or the piece of the build) and the try it is on, and its
work lines read
from the board's paged read, oldest at the top
and newest at the bottom, each kind styled apart — reasoning in italic
muted, commands prefixed with $, results in teal, failures in red. The
lines are the first page the floor page embeds; scrolling the line area up
to its top reads the earlier page from the story's line read under the
browser's cookie (`GET /w/{ws}/stories/{id}/lines/page`), one read at a
time, ending when a page answers fewer lines than the page size. A story
with no lines says so, and a story the agent has taken carries Take back — the story page's own form to the
backlog. The click opens the panel from the desk's body; the desk's story
and workspace links still navigate. Markup in a line is shown as text. The
panel does not update from the company feed — the desks do — it reads the
story's own lines stream, which is its own story, next.

**Over the shoulder updates live** (2026-12-15, S-135). An open panel
subscribes to its story's lines stream — the one that carries each accepted
work line, in order — and adds every new line at the bottom, so the panel
shows the agent's work as it happens. The view stays at the bottom while
lines arrive, unless the reader has scrolled up: a reader scrolled up is
left where they are, and the new lines wait below them. The subscription
lives and dies with the panel — closing it, or choosing another desk, ends
it. The stream carries no history and drops a watcher that falls behind, and
the browser reconnects on its own; the reconnect is when the panel fills the
gap, from the paged read: the newest page is turned oldest first to match
the panel, and every line newer than the panel's newest line is appended. A
work line has no id of its own, so the panel knows its newest line by what
it shows — the time to the minute, the kind and the text — and a gap of a
whole page or more is filled from the newest page only; the lines below it
wait for a reload. Two limits come with the page as it renders: a panel
opened on a story with no lines has no line area for them yet, and its first
lines wait for a reload.

**The alarm when an agent goes silent** (2026-12-15, S-136). An agent that
holds a story in progress and goes silent — no work line for two minutes —
raises an alarm, unless its last line ended its job (S-175): a finished agent
is free, not silent, and the end also clears a raised silent or overrun alarm.
The alarm names the agent and the job in plain words, how long it has been
quiet and whether you need to act: "The Test Checker has gone quiet while
checking the tests: nothing for over 2 minutes. Nothing for you to do unless
it lasts." The alarm is held in the server's memory only: one timer per
agent, reared by each kept work line and fired two minutes after the last,
the same shape as the fifteen-minute give-back timer, with no polling. When
it fires, the board is read for the story's status: the alarm raises only
while the story is in progress. The desk shows the alarm as a red line at its
foot, the header counts the alarms, and the company feed carries
them: a new `alarm` event, one per alarm raised or cleared, carrying the
alarm whole — kind, agent, workspace, story, when the silence began and its
words — and the opening message carries the alarms raised now, so a page
that loads or reconnects while one stands is told of it. The alarm clears
itself: a work line arriving clears it and rears the timer again, and so
does the story leaving in progress — to review, back to the backlog by a
take back or a give-back, or completed — read from the board's change. An
agent with no story never alarms, and one agent never has two alarms of the
same kind. The alarm is a different thing from the silent dot: the dot turns
amber two minutes into a silence whatever the story's status, while the
alarm requires the story to be in progress and clears when the story moves
on. After a restart nothing is remembered: the alarms are worked out again
as lines arrive. The alarm's shape — kind, agent, story, since, text — is
what the stories that follow build on.

**The alarm when an agent loops** (2026-12-15, S-137). A looping agent's
heartbeat is healthy, so the silence alarm cannot catch it; this one does.
It is counted from the work lines themselves, per agent, with no clock: a
stage line whose try is 3 or more — the agent's own count of its tries at
that stage — raises it, and so does the same failure text three times in a
row. Failures are compared to that agent's previous failure line: a
different failure text starts the run again, and step, command and same-
stage lines do not break it, because a retry interleaves them. The alarm
rides the silence alarm's shape — kind `loop`, since the raising line's
time, and the words "try 3 at build" or "same failure 3 times in a row" —
so the desk shows it in red, the header counts it and the company feed
carries it. One agent never has two alarms of the same kind, and may hold
one of each at once; the desk shows one per agent, and when an agent holds
both the desk shows the silence alarm. It clears when the stage changes — a new stage starts
its count again — when the story leaves in progress *and* in review (the
silence alarm still clears on leaving in progress alone: a program may
post lines on a story it sent to review), and when the agent's lines move
to another story, which starts the count afresh there. In memory only:
after a restart the loop count starts afresh from new lines.

**The alarm when a stage overruns** (2026-12-16, S-138). A stage that takes
far longer than usual is trouble even while lines flow, and the silence and
loop alarms cannot see it: its heartbeat is healthy and its tries are few.
This one compares the stage against its own history. The history is the work
summary each completed story's work gains in its log when the story
completes — the summary names every stage with its tries and its time — and
the usual length of a stage is its median over the last twenty completed
stories' summaries. Five summaries carrying at least one stage time above
zero must exist, and the stage must have a time above zero of its own, before
the alarm can raise: no history yet means no alarm; a zero time from an old
summary is no time and is left out of both the count and the median, and a
summary without stage times — a story whose work kept no stage lines — is
skipped. A stage's clock starts at the agent's first
line for that stage on the story: a retry of the same stage does not restart
it, and a line within the stage does not reset it. One timer per running
stage, armed at three times the median when the stage starts; the history is
read from the board in the stage's own goroutine, because the line's
callback must never call back into the board, and the fire checks the story
is still in progress — a story that has moved on is no longer running a
stage. The alarm rides the shape — kind `overrun`, since the stage's first
line, and the words "build running more than 3 times its usual length" — so
the desk shows it in red, the header counts it and the company feed carries
it. It clears when the stage changes, when the story leaves in progress (the
loop alarm still stands through review), and when the agent's lines move to
another story. In memory only: after a restart the stage's clock starts
afresh from its next line, and the summaries are read again from the graph,
so the history needs no remembering.

**Projects: every workspace at a glance** (2026-12-16, S-140). `/workspaces`
is the projects page, a link away in the header: a card for every workspace
the token may use, with how it stands when the page loads — the workspace by
name and a link to its board, the current phase (the first that is neither
complete nor closed) with its progress, the stories by column as one bar
(backlog, in progress, in review, merged — released work counts as merged),
what is on hold and why, and how many questions are open. A workspace with
no phase or no stories still gets a card, its phase line saying there is no
phase. A workspace the token may not use — one being joined into another, or
one already joined into one, as on the floor — is never shown, and the page
never fails because of it. The cards update live from the company feed: on a
change the page is read again — at most about once a second, a burst of
changes collapsing into one read, and at most one read in flight — and the
fresh numbers and bar segments land on the cards the page rendered. Only
the numbers and the bars are re-read: the phase line and the on-hold list
stay as they were rendered until the page is loaded again.
The cards are fixed when the page renders: an event updates the card its
workspace has and never adds one, and a workspace the fresh page no longer
has keeps the card and the numbers it has. The floor stays the home page.

**Your desk: everything waiting on the owner** (2026-12-16, S-141). `/desk`
is the owner's desk, doorway'd from the floor's waiting count: one place
listing every open question and every phase waiting for approval, oldest
first, and questions can be answered there. Every open question across the
workspaces is listed with the story it waits on, answerable with the same
buttons and free text as the story page's: the answer runs the board's
one-query answer operation through the desk's own form route
(`POST /desk/answer`), logged with its own reason wording ("Answered on the
desk") beside the API's, the story page's and Telegram's ways, and a stale or
repeated answer is refused by the board and shown on the desk, as on the
story page. Every phase holding proposed stories is listed too, with a link
to its approve page, waiting by the time its oldest proposal appeared — the
wait begins when the first proposal appears, not when the phase was created.
A proposed story in no phase is listed too, one entry per story, linking to
its board's approval section where it can be approved, waiting by the time
it was created. It is one list: questions by the time they were asked,
phases by that time, phase-less proposals by theirs,
with a deterministic tie-break (time, then workspace, then story id or phase
number) keeping the order stable across reads. The desk holds exactly the
floor's waiting count's composition, over the same readable workspaces: a
workspace being joined into another, or one already joined into one, is
never shown and never fails the page. The page is live like the others — the
company feed, a whole-page re-read and swap, held while the person types (the
page then says it changed rather than swapping under them) — with one change:
the desk is a page without a workspace, so it watches the company feed
(`/events`) itself, and only story-kind changes re-read it; a phase title or
goals edit stays as rendered until the next read. Known limit, the feed's
own: a workspace created after the page connects is carried after
reconnecting.

**The company feed: the latest notable events** (2026-12-16, S-142; moved
off the home page to `/activity`, 2026-12-21). The activity page lists the
latest notable events across the workspaces; a link in every signed-in
page's header (an icon named "Activity", beside "Projects") reaches it, and
the page grows with the list. Notable is: a story moved to review ("moved to
review"), a story merged into a branch ("merged into <branch> (<short
commit>)", the way the events read words merges), a question asked of the
owner ("asked: <question>"), a question answered ("answered: <question> →
<answer>"), and any other decision entry whose actor owns a roster — a
program ("decision: <text> — <reason>"). A person's decision is not notable,
and neither is a decision that only places a story — placement is the log's
own marker, excluded from the read. The list lives in memory, built at
startup by reading the board's latest log entries and kept current by the
same change hook that feeds the alarms: a story's status change re-reads
after the committed write, and a read that fails is logged and skipped. It
holds at most 50 events, newest first, trimming the oldest; trimmed events
are never published to connected pages. The order carries a deterministic
tie-break (time, then workspace, then the log entry's number) so the same
list comes back on every read. The same forbidden rule as everywhere else
applies: a workspace being joined into another, or already joined, is
skipped and never fails the page. The feed carries it in two messages: the
whole list on connecting (`notables`) and each new event as it happens
(`notable`); the page renders the list, updates it live, and rebuilds it
whole on reconnecting, so a drop leaves no duplicates. Known limits: the
list is memory-only until a restart — a restart refills it from the board, and a
refill publishes nothing to anyone; alarms are not in the list; an event
from a workspace the connection does not know rides with its slug until the
connection reconnects.

**Payroll: a card per source** (2026-12-16, S-144; now Services, see S-206
below). `/payroll` showed the
readings the programs report (S-143), so the owner can see them: a card per
source, grouped per program with the time the board read its readings. A
card carries the source's state and one-line reason, whether it is free or
paid, the agents that use it, and one bar per window — the share used
filled, with the stop and the pace as marks. Pace is the share of the window
already gone, worked out at render time from the window's reset time and
length, and capped to 0 to 100. A reading so old its window has already
reset shows its age ("Read 3h ago — this window has already reset") instead
of a capped pace bar that would mislead. The page reads the board's stored
readings only — no new board read, no live updates: the readings change
only when a program sends them, and a reload shows the latest. A program
that reported nothing is not shown, and when nothing has been reported the
page says so. It is linked from the floor's header and carries a way back to
the floor; one navigation on every page is S-146's.

**Models: a block per job** (2026-12-29, S-190). `/models`, linked from the
floor beside "payroll" (now "services"), shows the scorecards programs send, so the owner can
see how each model has done at each job. The jobs come in a fixed order
(write tests, check tests, build, find defects, decide, rescue, write a
question), then any other under its own name. A row carries when the model is
asked (asked first, next or last), the model's short name with its full id on
hover, the service, a bar for its recent tries, the average time and the tries
in all. Models in use come first in the order they are asked, tried ones ahead
of untried ones; the rest are folded away under "Tried before, not used now".
Builds carry no "Asked" label, because builders are chosen by a different
record, and the block says so. The page says that usable means the answer
could be read, not that it was right. It watches nothing: a reload shows the
latest list, with when it was sent.

**Models: the engine's own order, and why** (2026-12-30, S-191). The page used
to guess the order from the groups and never said why. Where a program sends
places, a job's models are shown in that order (any without a place after
them), each with its place, its reason in words and the total and three points.
The place says when it is asked, so only two tags stay beside it: "Asked last"
for a failing model and "Gets a turn" for a new one, which may sit ahead of
models with fewer points. The total is risk + time + cost, which is the order
for a small story; a hard one counts risk twice, and the page says so above.
A scorecard without places looks as it did. Builds send no points. Moving a
model by hand is another story.

**Models: the words follow the engine's order** (2026-12-31, S-242). The engine
no longer orders by points: proven models go by their time for accepted work,
weighed by what asking costs, and it sends a place and a note. The words at the
top say that, and do not mention points, which an older engine still sends and
the rows still show. "Gets a turn" is gone, superseding S-191 above: an unproven
model may get an early turn or go after the proven ones, and the page cannot
tell which, so its place and note say it. A model in use with a note but no place
says nothing of when it is asked: the note says why.

**Models: cut off, used up, closed or not used** (2026-12-30, S-194, S-205). A disconnected
model used to read only "No tries recorded", like one nobody had tried. A row
in use now takes a line from the sources the same program reports, joined by
the source's name: "Needs you" with the source's reason when it is `refused`
(S-203); otherwise "Not reachable" with the source's reason when it is
`unreachable`; otherwise "Allowance used up" when a window of it is at or past
its stop; otherwise "Closed", with the source's reason if it gave one, when it
is closed. It first read "Resting" for both, which sounded like an agent being
held up, and is the Floor's word for an idle agent; agents carry on with other
models. A window that has already reset by the time the page is drawn
counts for nothing, as on the payroll page, since that reading is old. A source
nobody reported marks nothing, and a model not used keeps only "Not used". A
marked row with no place drops "Asked first", "next" or "last", which would
contradict the mark: the program gives a model it can't reach no place. A
placed row keeps its place and tag.
The Services page (then Payroll) marks a source by the same rule (S-206).

**A service that refuses the engine** (2026-12-30, S-203). A spent allowance
fixes itself; a refusal needs a person. When a source becomes `refused`, one
Telegram message names the program and its source, says to check its sign-in,
key or usage policy, and gives the reason. The write that replaces the list
also returns the list it replaced, so the lists that follow, sent about every
minute, say nothing, after a restart too. When the source is sent as not
refused, or left out, the message is edited to show it cleared, unless Backpack
restarted since it was sent; a later refusal is a new message. It goes to Telegram and the Services and Models pages only, not to the
floor's alarm count. With Telegram off or failing, the page shows the mark and
the request succeeds. A message not yet delivered when Backpack stops is lost.

**Try again for a refused service** (2026-12-30, S-204). Only the person knows
the cause is fixed. The source's card on the Services page carries **Try
again** (it was first a "Refused services" list on the Models page; S-206 moved
it): one source usually serves models in several jobs, and a refused source
with no model in use has no row to carry a button. Like a paused program's, it
is a web action only: it takes a signed-in browser session, a bearer token is turned away, and no API route or MCP tool
does it. A second press, and a press for a source that is not
refused or not known, change nothing and say so.

The request follows a paused program's **Try again**: a state the program reads
on its job stream, never an event. One request a program and source, each with
an id, kept on the program's sources node, so it survives a restart and an
engine that connects later still gets it. The job list carries
`try_sources: [{source, id}]`, the same in every workspace's list; a program
that does not know the field ignores it.

The list of sources is resent about every minute while a source stays refused,
so a resend settles nothing. The program settles a request with its sources
list:

- the source is sent not `refused` (open, standby, closed for another cause or
  `unreachable`), or left out: settled; or
- the source is sent `refused` with `tried` set to the request's `id`: the
  program checked it after getting the request and it still refuses. Settled,
  the page shows the button again and, with Telegram set up, one new message is
  sent. The earlier message stays as it is.

The program sends `tried` only for a check it made after receiving that id, and
may keep sending it while the source stays refused: an id already settled says
nothing more, so a lost request is covered by the next minute's list. Backpack
settles and reads the replaced requests in the query that replaces the list.
Both halves of a change are needed: a Backpack without this story refuses a
list carrying `tried` as an unknown field.

**Payroll becomes Services** (2026-12-30, S-206). The person wants one place
to see whether each subscription and service is healthy. `/payroll` is now
`/services` and redirects there, and the floor's link says how many are "Needs
you" or "Not reachable", counted as the floor is loaded. The cards are one list
ordered by health (Needs you, Not reachable, Allowance used up, Closed,
Paused (S-207), Working, On standby, Not checked yet), then name, then program: grouped per
program, one program's "Needs you" could sit below another's "Working". The
first four marks, and "Paused" since S-207, come from one rule shared with the
Models page. "Working" is
only said of an open source whose program is connected now; otherwise the card
says "Last read" with the age. The engine sends `standby` both for a source it
has not read and for a paid source kept for emergencies, told apart only by
the reason text: "no reading yet" is "Not checked yet", any other is "On
standby", which is not counted. The time a card gives is the program's last
report, the only time sent; there is none per source. A service can be asked
for from the page since S-241 (below); changing or deleting one is not built.

**Pause and Start a service** (2026-12-30, S-207). A person keeps the engine
from using a service without editing a file on its machine. Each card carries
**Pause**, or **Start** once a pause was chosen. Like **Try again** it is a web
action only: a signed-in browser session, no API route or MCP tool.

The choice (paused or not, who, when) is one node in the system graph per
program and source, apart from the engine's list, so resending or shortening
the list never changes it. The press and its rule are one query: the last
choice stands, repeating it keeps the first who and when, and only a program
that has reported sources can be chosen for. The source name is not checked
against the list, which is kept as one JSON text, so a press on a page read
before a source left the list is harmless.

Every job list carries `paused_sources`, the complete list of that program's
paused source names, sorted, left out when none; a change is pushed over the
open job stream. The engine confirms with `paused: true` on a source in
`PUT /v1/programs/sources`; an engine that never sends it keeps working and the
card keeps saying asked. The mark comes only from what the engine says, so it
wins over the other marks on both pages and nothing claims "Paused" early. The
buttons and the "asked" wording come from the person's choice. A confirmed
paused source also raises no idle-capacity alarm.

By the Pause button a card warns when every other service of a job (those with
a model in use on the program's scorecard) or of an agent (those listing it)
is already chosen as paused, or there is none, naming the job or agent. Health
is left out: a refused service is not a paused one. A paused source missing
from the list has no card until it is listed again.

**Remove and Add back a service** (2026-12-30, S-232). Pause leaves a service's
card among those in use. **Remove** is the same choice with a `removed` flag on
the same node: it sets paused and removed in one query, so the engine sees only
a paused service and needs no change. The card moves to a folded **Removed**
list, whose **Add back and start** posts Start, which clears both flags; a
Pause pressed on an old page leaves it removed. The one label is used whether
or not the service was paused before it was removed, since adding it back
always starts it. A removed service is never counted as needing attention,
confirmed or not; the Models page shows it as "Paused" once the engine says so.
Limits and other records are not touched. A removed service missing from the
program's list is not shown until it is listed again.

**Limits on a service's card** (2026-12-30, S-208). A person sets how much of
each allowance a service may use without editing a file on the engine's
machine. Where the engine reports `limits` on a source, the card has a box and
**Save** for each window named, a web action only, like Pause. A window named
there but not read has a row with no bar.

A choice (whole number 1 to 100, who, when) is one node in the system graph per
program, source and window, written with its rule in one query: the last choice
stands and repeating it keeps the first who and when. It is not part of the
pause choice, so a limit alone never reads as a request to start a service.

Every job list carries `source_limits`, complete and sorted, always present:
its presence tells the engine this server takes limits. The engine answers per
window with the stop in use, and `refused_stop` with `refused_reason` where it
would not take a value. Only that answer moves the card from "asked": nothing
shows a limit as in use because a person chose it, and a refusal counts only
for the value it names. The red line and "Allowance used up" stay on the
window's own stop, so the engine sends the same value in both.

**A handle to set the limit** (2026-12-31, S-249). The stop could only be typed.
Each limit now has a handle on its bar: a native range input from 1 to 100 with
no name, laid over the bar, so only the number box is sent and **Save** is still
the one way to send it. `services.js`, loaded whenever the page has a limit or
the add form, shows it and keeps handle and box in step; without script none of
it is painted. Nothing says "saved" that is not: a value that differs from the
one rendered says "Not saved." beside the limit in use. Asked, box and handle
hold the value asked for while the red line stays at the one in use; refused,
they hold the one in use (before, the box kept the refused number). A window with
no reading, or already reset, has the handle on an empty bar. The white time line
is drawn over the handle, so the two are told apart where they meet. At rest
the handle covers the red line, so the legend's red key is the handle's: "no new
work starts past here". The line's own key is painted only where a red line has
no handle, as without script or on a window with no limit.

**Asking the engine to add a service** (2026-12-31, S-240). Adding a service
meant editing a file on the engine's machine. A person's request is now kept
and passed to one program, from the form on the Services page (S-241, below).
There is no API route or MCP tool, since only a signed-in person may ask, as
for Pause.

A request (name, address, `openai` or `anthropic`, 1 to 20 models, free or
paid, emergency only) is one node in the system graph per program and name,
written with its rules in one query. Only a program that said it can add
services is asked; a name still waiting is refused; a new request takes a
settled one's place. It never holds a key: the engine works out the key's name
and says how to save it. An address with a user name, query or fragment is
refused before it is stored, and the refusal does not repeat it.

Every job list carries `add_sources`, the waiting requests, oldest first,
always present: its presence tells the engine this server understands adds.
The engine answers in `adds` beside its sources list, `added` or `refused` with
a reason, and the field's presence, even empty, is how it says it can add. The
list and the answers are one query. A request can be cancelled while waiting or
dismissed once refused; an added one stays.

**The form for adding a service** (2026-12-31, S-241). The Services page has
an **Add a service** button at the top, above the cards (under them until
S-245), which opens the form. It is there only when a program's latest list
said it can add services, and otherwise the page says no engine here can take
one yet; one such program is named,
several are a choice with none preselected (since S-246 it adds to the runner
picked, and says when that one can't). It is paid and kept for emergencies
unless a person says otherwise, and a small script keeps the emergency box following
paid or free until it is touched. A refused form is rendered again with what
was typed, not redirected. Waiting and refused requests have a line each, with
**Cancel** or **Dismiss**, also when their program no longer says it can add;
an added one has none, as its own card carries the program's reason, such as
the command that saves its key. No key is ever typed into the page.

**One runner at a time** (2026-12-31, S-246). Backpack supports several
programs on purpose, each with its own services, switches and limits, but both
pages printed every one of them, stopped ones included, so everything seemed to
appear twice. The Services and Models pages now show one, called a **runner** on
the page, chosen by a picker of plain links at the top: `?runner=<actor>`, no
script and no cookie. It lists every program that has sent its sources,
scorecard or models, or has a choice kept for it: those connected by name, then
the rest, latest heard from first, and the first is the one shown when the
address names none or names a stranger. Each has a dot and, when away, when it
was last seen; one not picked says how many of its services need attention. A
lone runner is only named. Every form returns to the runner it posted, refused
or not, **Add a service** adds to the runner picked (the form no longer asks
which), and a link on each page leads to the other for the same runner. The
floor's count is still of all of them; its link, and an idle alarm's, open a
runner concerned. No data is deleted.

**A short list, with the chosen service beside it** (2026-12-31, S-248). One
tall card per service made eight services thousands of pixels of scrolling. The
Services page now lists every service of the runner picked, one row each: a dot
and the health in words, name, free or paid, how much of the fullest limit read
and not yet reset is used, and how many models are on. Only the chosen one's
card is drawn beside it: limits, models in two columns, **Pause** and
**Remove**. The choice is `?service=` beside `?runner=`, plain links with no
script; with none, or a name the runner does not have (a removed one included),
it is the first, which needs a person when any does. At 760 px and under, CSS
shows either the list or, when the address names a service, that service with a
link back. Every form returns to its service, a switch's also with the long list
open; a refused switch comes back to the switch too, with the message kept in
sight. The floor's link, the idle alarm and the Models page's "Needs you" lines
name the service. A choice for a service the runner does not report has a row
at the end of the list, and the **Removed** fold is under the list.

**The Models page is one grid** (2026-12-31, S-247). It listed the same models
seven times, once a job, and ran to thousands of pixels. It is now one table
for the runner picked: a row per model that is on, grouped by service (by
name; models in the service's own list order), and a column per job, the known
seven always and any other the scorecard sends under its own name. This
supersedes "a block per job" (S-190) and showing a job's models in place order
(S-191): a place is now a number beside the job, in the model's results, so
rows keep one order. A scorecard without places no longer shows the order
among models with the same tag.

A cell is on or off as the scorecard's row for that job, service and model
says, and a dash where it has none. A model with no row at all (just turned
on, say) has one cell saying there are no results yet, since seven dashes would
claim its service can do nothing. A model is on by the same rule as its switch
on the Services page (S-243), and one asked off stays until the engine agrees.
Each row's results are folded under it and hold what the old row held. A model
that is not on but has scorecard rows is listed once under "Tried before, not
used now". The "can't be asked" marks follow the S-194 and S-205 rule above,
shown by the model's name, with the source's reason in its results. A removed
service's models are in neither the grid nor that fold, as on the Services page
(this supersedes S-232's "shows it as Paused"); added back, they return. A
paused service's stay.

**A person switches a model on or off for each job** (2026-12-31, S-199). Each
cell with a scorecard row is a switch; a dash stays a dash. It says whether the
model **may** do the job, so a model starts on for every job, and a row the
engine does not use, which nobody has switched, is on and says "Not used" (this
supersedes S-247's Off for such a row). A press posts `POST /models/job`
(program, job, source, model, allowed), a web action only, and comes back to
the cell. The choice is one node in the system graph, `ModelJobOff` per
program, job, source and model, with `off`, who and when, written by one query
as the whole-model switch is: the last choice stands, repeating it keeps the
first who and when, and only a row of the program's scorecard, or one already
chosen for, is taken. Allowing the job again keeps the record, so the cell can
say who asked and that the engine has not agreed.

Every job list carries `models_off_jobs`, each a job, source and model, sorted
by source, model and job, always present. Only what is off is sent. The engine
keeps a switched-off row on its scorecard with `in_use` false: **off** is
confirmed by such a row received at or after the choice, **on** by the row in
use. Until then the cell reads "Asked off" or "Asked on".

A model with a job choice on one of its rows stays on, and so in the grid, even
when used for no job, unless the model itself is off. One gone from its list
is marked gone on its card and keeps its switches.
When every one of its rows is off by choice, a whole-model "on" is confirmed by
any scorecard received since, so its card does not say "Asked on" for ever. The
last-model warning, in a cell and on a card, leaves out a model off for that
job.

**The idle-capacity alarm** (2026-12-16, S-145). Free capacity that sits idle
raises an alarm: a source that is open, free and not paused while none of its agents holds
a story, and some workspace has a story waiting to be built — in the backlog,
not blocked — for 5 minutes; the alarm names the program and its source. One
timer per idle source, started and stopped by events only — a story change, an
agent's line, a new source list, the timer's own firing — and re-read from the
board when it fires: no polling. A workspace being joined or already joined is
never read, the same rule as the pages. It raises and clears like the other
alarms: the floor counts it in the header (it attaches to no desk), the
company feed carries it, and with Telegram set up it reaches the owner once,
its message edited to show the alarm cleared. In memory only: a restart
evaluates the condition once at startup, and a source still idle runs its
timer again. Known limits: an agent's hold on a source is judged by its
latest heartbeat, so after a restart an agent counts as not holding until its
heartbeat arrives; a source removed from its program while idle clears the
alarm.

**One navigation, one look** (2026-12-16, S-146). Every page shares the
floor's look: the shared template puts the HQ look — a near-black page, the
mock-up's fonts where installed, the 14px type scale — on every page's body,
sign-in included. The look no longer follows the system's light or dark
setting: the dark palette that tracked the system is gone, and the look's own
overrides carry the status colours — warn, bad and good in the look's amber,
red and teal, each on a darkened bed, and six repository colours distinct
from those and from each other — readable on the dark surface, with the page
saying `color-scheme: dark`. The navigation is the one the floor already had —
the brand, Projects, then a workspace's own links where the page carries a
workspace — and the current marking follows the page: the brand on the floor,
the workspace's link on its pages. Back links stay page-level wayfinding.

**The company conversation** (2026-12-16, S-115, S-156 and S-116). The HQ page can
ask Backpack: a panel on the floor sends a question to one company-wide
conversation, and every message is kept — who asked, what and when — in the
system graph, one query per message, and shown live to every page watching the
company. Chat is company-wide, not per-project: a waiting question appears in
the jobs feed of every workspace a program is connected to, and the same
conversation is the store Telegram's chat reads: a message to the bot that is
not a reply to a question becomes a message here (actor `telegram`), the bot
shows it is typing while the answer is written, and the finished answer comes
back in Telegram, split at its 4,096-character limit (S-116).

- **The store.** A message is kept under the poster's actor with the sequence
  number the board assigns; answers ride the same message as lines, each from
  an agent of a program, with the board's times. Known secret shapes are cut
  before storing, by the rules the work lines already use; a message over 4,000
  characters, empty or not plain text, is refused. Retention is settled by the
  owner (2026-12-16): the most recent 200 answered messages are kept, forever.
  Posting trims only the oldest answered messages past that cap, in the same
  query — a question still waiting for an answer, and an answer still being
  written, are never dropped.
- **The claim.** The first accepted batch of answer lines claims the message
  for the posting program, and every accepted batch refreshes the claim. A
  claim is stale after 15 minutes of silence — the same give-back window a
  held story uses — and staleness is decided when the list is read, so no
  timer runs and a dead claim is simply re-offered. A batch is all-or-nothing:
  every line is checked (its agent is on the program's staff, its text a plain
  single line at most 2,000 characters) before any is kept, and a refused
  batch stores nothing and touches no claim. Only the claiming program closes
  a message; a stranger's close is refused naming the claimant, and a claimed
  message leaves the other claimants' feeds when they next read.
- **The feeds.** The jobs feed gains a chat list — always present, an empty
  array when nothing waits — carrying the unanswered, unclaimed-or-stale
  questions oldest-first, each with the whole conversation up to and including
  it; it is empty for a program with no agent that answers chat. The jobs
  stream re-reads on any conversation event, so a new question or a claim
  lands without a poll. The company feed carries the conversation too: the
  opening carries the whole conversation including kept answer lines, then one
  event per new message or close and one per accepted batch of lines; the
  floor's panel rebuilds from the opening on reconnect and appends lines as
  they arrive. A message sent while no chat-capable program is connected waits,
  and the panel says so plainly.
- **Asked to plan.** Nothing is built for it: the answering program uses
  Backpack's ordinary board tools with its own token, as the contract says, and
  what it adds to the board lands as Proposed under the existing approval
  rules. A program that dies mid-answer leaves an honest partial history in the
  conversation, and its claim goes stale and the question is offered again.

**The floor re-reads the desks** (2026-12-17, S-161). A desk used to change
only when the feed named its agent, so most desk-changing actions — moving a
story, pausing or nudging, renaming, merging or releasing a branch, removing
an agent from a roster — updated the header counts (S-133) and left the
desks stale until reload. The page's re-read on a board change now carries
the desks' truth too: the server embeds it in the page in exactly the shape
the feed's agent updates carry, one shape for both paths, so a desk rebuilt
from a re-read matches one rebuilt from an agent event. The re-read applies
it to the desks only: a desk the block leaves unchanged is not redrawn, a
changed one is, an agent no longer on the board loses its desk, and an empty
roster shows "No agents yet." Nothing else moves — alarms, the waiting
banner, the feed, the chat panel and an open shoulder panel stay as they
are — and a malformed or missing block leaves the desks alone. This is
event-driven, not a clock: every board write that can change a desk
publishes a change event, a dropped connection ends the stream and the
reconnect rebuilds the desks whole from the opening. One residual risk is
accepted: a tab whose connection stalls without closing keeps stale desks
until it reconnects.

**Every desk opens its panel** (2026-12-21, S-166). Every desk on the floor
opens its panel, not only one holding a story. A story-less desk's panel shows
the agent — its initials, name, role, model and state — a "Not working a
story." note, and, when it has them, its most recent
work lines across the stories it still has open, in the same line markup a
story panel uses. Those recent lines are gathered by a board read
(`RecentLinesByAgent`) that walks the workspace's stories that are not complete
— merged, released or closed stories have nothing to read — keeps only the
agent's lines, and returns the newest fifty newest first, the same page size a
story panel uses; a missing or half-written file is skipped silently, and a
refused read leaves the desk showing nothing, so a desk's lines can never fail
the floor page. Because a story-less desk does not know which workspace its
agent kept lines in — the heartbeat that carries it lives in memory only, so a
restart leaves every desk story-less at once — the read covers every workspace's
open stories. The recent-lines area is a snapshot taken when the page loads,
not a live stream. The open panel follows its desk (S-175): when the agent
takes a story it grows the story link and the job and connects the live line
stream, with the taken story's control forms; when the job ends it lets go of
the story, closes the stream and keeps the lines it showed. The open handler
skips the earlier-lines paging and the live-stream connection for a resting
desk. One limit comes with it: the recent lines are a snapshot, not streamed.

**The desk panel is a side drawer** (2026-12-21, S-169). Opening a desk used
to paint its panel in the page flow at the bottom of the page — full-width and
off-screen on a laptop — and shut it only from the desk toggle. The open panel
is now a side drawer docked to the window's right edge: full height, 360px
wide at desktop, the desk grid painting to its left and the page not growing;
at phone widths it spans the window as a full-width sheet. It sits above the
chat toggle and below the chat panel, so with both open the chat paints over
it and each still shuts on its own. The drawer opens and shuts three ways:
the desk toggle, a close button in its head, and Escape — with a desk panel
open Escape shuts it first, and the chat panel only when no desk panel is
open; Escape with nothing open does nothing. The lines fill the drawer and
scroll inside it, and the drawer itself scrolls on a very short window. Two
limits come with it: the open drawer covers the Ask toggle exactly as the
open chat panel does, and it appears at once with no slide — the panel is
un-hidden by attribute, and a transform-based slide would fight that.

**Out of scope, each needing its own approval:**
- Moving any existing project onto Backpack. Each move is its own task in that
  project.
- Logins for more than one person.

## Open questions

**Settled:**
1. **Authentication** (2026-10-10). The MCP and the API use bearer tokens that
   Backpack issues itself, one actor per token, created and revoked from the
   command line. The UI uses the same tokens: a person pastes one once and the
   browser keeps it in a cookie. OAuth waits until a second person needs a
   login.
2. **Phase order and rank** (2026-10-10). A later phase's story may rank above
   an earlier phase's stories when it doesn't depend on them. Only
   dependencies constrain order, so a quick unrelated fix can jump ahead.
3. **Stories with no phase** (2026-10-10). The "same or an earlier phase" rule
   applies only when both stories have a phase. A story with no phase is
   constrained only by rank: it must still rank below what it depends on.

**Slice 2 details** (settled 2026-10-10):
- Until story logs arrive in slice 3, everything created records who created
  it and when. A move, an edit, or a removed dependency records who made it
  and when, on the story or phase it changed.
- A story's phase is set when the story is created and can be changed at any
  time (2026-11-26): `update_story` / `PATCH` take `phase` (0 removes it) and the
  story page has a phase picker. The move keeps the dependency rule in both
  directions, and is logged on the story.
- A story is placed directly before or after a named story, or at the bottom
  of the backlog when neither is given.
- Stories are numbered `S-1`, `S-2` … and goals `G-1` … within each
  workspace. A phase is referred to by its number.
- A workspace has a slug, a name and a repository. Whether it
  has a Released stage arrives with slice 3. (Replaced by branches on
  2026-10-13; see "Branches and releases".) Every workspace has at least one
  repository, which holds its branches, stories and releases: a new workspace
  is given one named after its slug (or the `repo` name given when creating)
  with the optional `repo_url`, and a workspace from before repositories was
  given one at start-up by migration 11. Ids stay workspace-wide counters,
  and a repository name follows the slug rule and is unique in its workspace.
  The workspace list shows each workspace's repositories, name and URL.

4. **How a story reaches Merged and beyond** (2026-10-10). The agent records
   it when it happens: the merge, with its commit, or the release. Doing so is
   part of every project's delivery rules. No webhook. (Written for the
   original Merged, Released and Deployed columns; the columns changed on
   2026-10-13, the rule did not.) **Reversed in part on 2026-12-12:** a
   webhook now exists, so that a merged pull request moves its stories to
   Merged by itself and failed checks show on the story, without anyone
   polling GitHub or an agent being there. `POST /v1/workspaces/{ws}/github`
   is signed (`X-Hub-Signature-256`, HMAC-SHA256 of the body under
   `BACKPACK_GITHUB_SECRET`) instead of carrying a token, and with no secret
   set it answers 404. `pull_request` closed and merged moves every story in
   review with that pull request link (a pull request can carry several) to Merged, with the merge commit and the
   base branch, by the same status rules and in one query; `workflow_run`
   completed with `failure` or `timed_out` adds one note (never two for the
   same run) to each in-review story on that branch in that repository and
   stores the same text as `checks_failed` on the story in the same query.
   The status stays in review. The log's actor is `backpack`. A delivery that can never
   succeed (unknown pull request, a story not in review, a branch the board
   does not know) is answered 2xx, changes nothing and is logged by the
   server. Recording by an agent still works and still applies where no
   webhook is set up. Nothing else is taken from GitHub: no polling, no other
   events.

**Slice 3 details** (settled 2026-10-10):
- **Status flow.** A story moves forward one column, or back one before
  Merged (In review → In progress, In progress → Backlog). Nothing moves back
  from Merged on. Merged and everything after it count as **complete**.
  (Originally Merged, Released and Deployed; see 2026-10-13.)
- **On hold.** A story in Proposed, Backlog, In progress or In review can be put on
  hold with a reason (for example, needs more info). Resuming returns it to
  the column it left. "Blocked" stays reserved for dependencies.
- **Closed.** A story no longer needed is closed with a reason. Closing is
  refused while any story depends on it; those dependencies are removed
  first, deliberately. Closed is final, and nothing can depend on a closed
  story.
- **Blocked work.** Starting a blocked story is refused unless a workaround is
  given (for example, building against mock data). The workaround is kept on
  the story and logged as a decision. A blocked story can never be Merged.
- **Release stage** (history, replaced 2026-10-13 by branches). It was set
  when a workspace was created; the default was none, and Merged then went
  straight to Deployed. The workspace's branch names were dropped until
  something read them.
- **Activity** (Planning, Building, Testing, Waiting on agents, with what it
  is waiting on) exists only while a story is in progress. It starts as
  Planning and is cleared on leaving In progress. A wait may also carry the
  time it ends (`waiting_until`, RFC 3339, kept in UTC; 2026-12-30, S-211),
  cleared wherever `waiting_on` is, and when `waiting_on` changes without a new
  time.
- **Logging.** Only status changes write log entries automatically. Moves,
  edits and dependency changes keep their who/when fields on the story.
- **Goals** can be marked met and unmarked. A phase is complete when it has a
  story and every story that isn't closed is complete. With nothing left in
  it (no stories, or all closed), it is complete once it has goals and all
  are met. A phase is flagged when it has goals, all are met, and some of its
  stories are still open.
- **Closed phases** (2026-11-26). A phase can be closed and reopened
  (`update_phase` / `PATCH` take `closed`; each change is logged on the phase).
  An empty or ongoing phase would otherwise stay the current phase for good.
  A closed phase is skipped when choosing the current phase, takes no new
  stories (adding or moving one in is refused; moving one out is allowed) and
  is not offered for them on the web. Closing never makes a phase complete:
  the completion rules above are unchanged.
- **Where are we** also lists what is on hold and why. Plain text is chosen
  with `Accept: text/plain`.

**Slice 4 details** (settled 2026-10-10):
- **Tools.** The twelve first listed, plus what agents need and that list
  left out: changing a story's fields, branch or PR link, adding a goal,
  unmarking a goal, removing a dependency and reading a log. What a story
  is doing is one of its fields, so there is no separate activity tool.
  Creating workspaces, the full board, editing a phase and listing every
  story stay HTTP-only until an agent needs them. Listing workspaces became
  a tool on 2026-10-11 (S-8): a client without the project's
  `.backpack.json`, such as chat, had no way to learn a workspace's slug.
- **Workspace.** Every tool takes the workspace's slug, so one MCP address
  serves every project.
- **Answers.** Every tool answers with one text block of compact JSON and no
  structured copy, so no content reaches the agent twice (2026-10-31, S-38).
  This reverses the slice-4 decision that every tool answers with the same
  JSON as the HTTP API: MCP answers may now differ from HTTP answers, to keep
  them short for agents. The owner approved this on 2026-10-31. The HTTP API
  and the web keep their full shapes. `where_are_we` is the first exception
  to JSON: it answers with the session hook's plain text (the same as
  `GET .../status` with `Accept: text/plain`), one text block, under 2,000
  bytes on a large board; detail comes from `get_story` (2026-10-31, S-40).
  A story read over MCP (`get_story`, `whats_next`) is lean: no who-and-when fields (they stay in the log,
  `read_log`), nothing empty, and `blocked` only when true; fields that carry
  meaning when set stay. HTTP keeps the full story record (2026-10-31, S-41).
  Changes answer briefly (2026-10-31, S-42): `add_story` and `set_status`
  answer `{id, status}` (a merge adds `into`, the branch reached);
  `update_story` answers `{id, changed}`, the names of the fields whose value
  actually changed, plus `marked` (the ids) when the change marked dependents
  as upstream changed; `move_story` answers `{id}`; `add_dependency` answers
  `{id, blocked}`; `log` answers the new entry's `{id}`; `merge_branch` answers
  `{stories}`, the ids moved. Idea changes (`add_idea`, `update_idea`,
  `move_idea`, `refine_idea`, `drop_idea`) answer `{id, state}`; `add_phase`
  answers `{number}` (as `update_phase` does); `add_goal` and `mark_goal_met`
  answer `{id, met}` (`update_goal` answers `{id}`). `get_idea` and
  `list_phases` read the rest back (`list_phases` is a summary, see below). Branch and release changes answer the same
  way (S-59): `cut_release` answers `{id, version, stories}` (the count; `get_release`
  has the ids), `add_branch` `{name, into}`, `update_branch` `{name, changed}`
  with the fields among name, alias and into whose value actually changed
  (`list_branches` has the rest). The shape is made in each tool's handler, so the
  action nested in a `batch` is the same short form. Anything fuller is a
  `get_story` away; HTTP keeps the full records.
  Lists answer summaries (2026-10-31, S-44): `list_ideas` items are
  `{id, title, state}` (`get_idea` has the context); `list_phases` items are
  `{number, title, description, complete, stories_complete, stories_total,
  goals}` with each goal `{id, text, met}`, plus `goals_met_early` only when
  true (and, since S-83 and S-86, `closed` only when true and `attachments`
  only when there are some); the description stays (omitted when empty) because there is no
  single-phase read over MCP and it carries decisions; `list_releases` items
  are `{id, version, tag, stories}` (the count; `get_release` has the commit,
  notes and stories); `list_workspaces` and `list_branches` drop who and when.
  `get_release` stays full in content but its stories are the lean story form
  and the release carries no who and when, so the changelog keeps each
  story's title, goal and plan.
  Tool descriptions are short (2026-10-31, S-45): each says what the tool does
  and what it answers with, at most 300 characters, and the full tool list
  (names, descriptions, input schemas) stays within two thirds of v0.3.1's
  21,993 bytes (since S-62 a smaller cap, see the menu entry below), guarded by a
  test. The rules the descriptions used to
  carry live in the refusals, which name the reason, and in this document: a
  story ranks below what it depends on, and a dependency points to the same or
  an earlier phase; a story's phase is fixed at creation (until S-82, when
  `update_story` began moving a story between phases); `batch` takes up to
  100 actions and only names items that already exist, not ones an earlier
  action adds; a branch name has no whitespace and at most 100 characters;
  `into` is required on `add_branch` (one release branch exists already) and
  a merge moves a story one branch on, naming `into` when several branches
  nothing merges into exist; `cut_release` refuses a version already released
  and a cut with nothing to release; `released` is reached only by
  `cut_release`; `proposed` is set only to resume a held proposal.
  A refusal comes back as a tool error
  with the board's reason, as one text block.
- **Menu and on-request actions (2026-10-31, S-62, steps 1 and 2 of "Fewer
  tools").** Agents load a small, stable menu of tools; rarer actions are
  fetched on demand, so a new feature does not grow what every session loads.
  Server 0.5.0 breaks a client that calls a removed name directly.
  *Step 1: rarer changes.* They are no longer in `ListTools` but run through
  `batch` by name, with their own schema check, answers and refusals
  unchanged: `add_branch`, `update_branch`, `remove_branch`, `merge_branch`,
  `cut_release`, `add_phase`, `update_phase`, `add_goal`, `update_goal`,
  `mark_goal_met`, `refine_idea`, `drop_idea`, `update_idea`, `move_idea`,
  `move_story`, `remove_dependency`, `mark_reviewed` and `add_bug_fix`.
  *Step 2: rarer reads.* `list_branches`, `list_releases`, `get_release`,
  `read_log`, `list_phases`, `list_ideas` and `get_idea` leave the menu too and
  run through `actions`. `batch` still refuses reads. Called directly, a moved
  tool is an unknown tool (a JSON-RPC error).
  The menu was then exactly 13 tools: `where_are_we`, `whats_next`, `get_story`,
  `search`, `add_story`, `add_dependency`, `add_idea`, `set_status`,
  `update_story`, `log`, `batch`, `list_workspaces` and `actions`.
  `get_attachment` became the 14th on 2026-11-26 (S-88, approved by the
  owner), because only a tool of its own can answer with an image.
  `actions` takes `{name, args}`. One rule: a name alone describes the action
  (its description and arguments, each with its hint); a name with `args`
  (even `{}`) runs a read, and its arguments, `workspace` included, are
  checked against the read's own schema, so a bad or missing one is refused
  with its reason and the answer is the old tool's. Naming a change with
  `args` is refused ("run it with batch"); a change is never run here, and
  `actions` stays free of side effects. With no name it answers the list: the
  reads first (run here), then the changes (run with batch), one short line
  each (capped by a test at 1,800 bytes, raised to 2,000 with the owner's
  approval in S-88 to fit the attachment actions). The descriptions, lines and
  arguments come from each action's own registered description and argument
  schema, so they cannot drift from what runs; the `actions` and `batch`
  descriptions name branches, releases, phases, goals, ideas and logs so a
  client's tool search finds them. A name that is a menu tool, or unknown, is
  refused with a reason.
  The tool list is capped by a test at 8,000 bytes, set when Fewer tools
  measured 6,595 (x 1.25 = 8,244, rounded down), down from 14,648 in 0.4.0
  and 8,314 after step 1. The rule for new features: a new action goes on
  request by default (a change through `batch`, a read through `actions`);
  adding a tool to the menu needs the owner's approval, and the exact-menu
  test is the guard. Projects that call a moved tool directly are moved over
  by [docs/UPGRADING.md](UPGRADING.md).
  *What happened lately (2026-10-31, S-53).* `list_events` (on request through
  `actions`; `GET /v1/workspaces/{ws}/events`) answers the latest 20 things
  that happened on the board, however old, oldest first, one short line each,
  so it is empty only on a board where nothing has happened. Events are a
  decision, a correction, a story moved to merged (into any branch), on hold
  or closed (the reason on the last two), a story added (and the story it was
  found in), an idea added and a release cut. Each shows once: a release's
  own `merged` to `released` entries are left out in favour of its one line
  (version, tag, story count); a proposal's placement decision is folded into
  its added line; R-0 is not an event. Entries from before releases are
  labelled as recorded before releases (an old `released` reads as reached the
  release branch, an old `deployed` as released). Decision text, reasons and
  titles are cut at 100 characters; the full text stays in the log. A line
  starts with the event's own id, its position: `L-n`, `S-n`, `I-n` or `R-n`.
  Events order by time (stored as a 20-character UTC string, to the second),
  then kind (story, idea, release, log), then number as a number, so 9 comes
  before 10. One option at a time (two are refused): `before` a position gives
  the 20 before it, with no gap or overlap; `after` a position gives every
  event from its second on except itself, repeating the rest of that second so
  none is missed; `since` an RFC 3339 time, or a bare date as midnight UTC,
  gives every event from then, inclusive. An unknown position is a 404, an
  unreadable one or date a 400. `after` and `since` are not limited, but the
  store caps a result at 10,000 rows, a known limit. It is one read-only query
  (no migration, node, edge or index; an index on a time would return nothing
  for a range on a string in FalkorDB).
  *Search near a story first (2026-10-31, S-52).* `search` takes an optional
  `story` (`GET .../search?q=&story=`). The board works out the neighbourhood
  in one graph read (`Board.Near`): the story itself, its dependencies and
  dependents, where it was found, what it found, its nearby open bugs (the
  context read's set), the idea it came from, its phase and the phase's other
  stories. The index only ranks inside it, by a Typesense `filter_by` on the
  documents' `id` (verified on Typesense 30.2; no schema change). No board
  decision reads from the index. When nothing matches inside, the whole
  workspace is searched. The answer adds `scope` (`story` or `workspace`)
  only when `story` was given; without it the answer is as before. An unknown
  story is refused (404), as it is for the context read, rather than quietly
  searching the workspace, which would hide a mistyped id.
  *A story's context in one call (2026-10-31, S-51).* `get_context` (`id`, on
  request through `actions`; `GET /v1/workspaces/{ws}/stories/{id}/context`)
  answers summaries of a story's neighbourhood in one graph read, so an agent
  starting a story needs no call for each neighbour and no search of the
  workspace: its phase with the goals and whether each is met; the idea that
  became it; what it depends on and what depends on it, each with its status
  and its last three decisions (oldest first, `corrected` when a later
  correction points at one), read from the `DEPENDS_ON` links directly so
  merged and released dependencies are included; the story it was found in and
  the stories found while building it; and the open bugs found in it or in its
  direct dependencies, at most five. Detail stays with `get_story` and
  `read_log`. Over MCP an empty section is left out. It is one read-only
  query and writes nothing.
- **No sessions.** Every call carries its token and stands alone.

5. **Where it runs** (2026-10-10). This is dev: the instance runs on
   localhost and is reached at `backpack.eldernerds.us` through the Cloudflare
   tunnel, using the development tunnel token. The stack runs on any Docker
   host; no particular host is part of the design.
   **2026-10-12:** the dev instance moved to a separate Linux Docker host on
   the LAN. The WSL 6.18 kernel is built without per-process I/O accounting,
   so `/proc/<pid>/io` is missing, and Typesense's bundled metrics library
   crashes at startup without it. The commands drive the remote host through
   a Docker context named by `BACKPACK_DOCKER_CONTEXT`; `make forward` brings
   its ports here over SSH. The whole stack moved together, so board content
   still never leaves the host it runs on.
   **2026-12-11:** the tests stopped using the stack (S-92). Their graphs had
   grown the live append-only log to about 190,600 commands, about 640 of them
   real, and an entry left behind by a deleted test graph crashed FalkorDB
   each time it replayed the log after a reboot. The tests' own Typesense runs
   on the WSL machine: kernel 6.18.58.1 has `/proc/<pid>/io` again.

**Slice 6 details, placement proposals** (settled 2026-10-11, S-2):
- **A proposal is a story** in a new status, **Proposed**, before Backlog. It
  is not a separate record, so the ordering and dependency rules apply to it
  unchanged, and what's next and the next three, which read only Backlog,
  skip it.
- **Agents propose; a person may place.** `add_story` over the MCP always
  proposes and needs the reasoning for its spot, logged as a decision in the
  same query. This is the one automatic log entry besides status changes
  (slice 3's "only status changes" rule). `POST /stories` over HTTP still places directly into Backlog.
- **Anyone approves**, over MCP or HTTP: Proposed → Backlog. Picking another
  spot is a move, then approval. Declining is Proposed → Closed, with a
  reason. A story never goes back to Proposed, except a held proposal
  resuming (2026-10-13 decision below).
- **Where are we** lists what is waiting for approval. A proposed story in a
  phase counts as open work.

**Slice 6 details, ideas** (settled 2026-10-11, S-4):
- **Their own order.** Ideas are ranked like stories, in a list of their
  own; stories and ideas never share an order, and what's next never reads
  ideas. The ranking code is shared, keyed by the node label.
- **No approval, but context.** Every idea goes in `open`, over the MCP or
  HTTP alike. Approval gates the backlog, so only stories need it; an idea
  is not work yet. Instead the idea carries **context**: anything that helps
  understand it and turn it into work (notes, links, documents,
  background). It is optional, but `add_idea` encourages it because an idea
  without context is only as good as its title, and `refine_idea` tells the
  agent to build the stories or phase from it. Where are we has no ideas
  section. (An earlier design proposed agents' ideas with a reasoning for
  their spot; migration 6 folded that reasoning and the old notes into
  context.)
- **Worked on over time.** Title and context can be edited, and the idea
  moved, until it is closed.
- **Refine links, it doesn't create.** The stories and phase are added the
  usual way; refining an open idea links it to them with `BECAME` and closes
  it, in one query, refused whole if a story is missing or closed or the
  phase is missing. Dropping closes it with a reason. Closed is final.
- **No idea log.** The context lives on the idea; nothing yet needs more.

**Slice 7 details, search** (settled 2026-10-11, S-3):
- **Hybrid, with a local model.** Keywords and meaning together. Meaning
  uses Typesense's built-in `ts/all-MiniLM-L12-v2`, which runs inside the
  stack, so tracked content never leaves the host. The model is downloaded
  once per Typesense volume.
- **What is indexed.** One entry per story, idea and phase, in one collection
  per workspace. Meaning reads the title and summary (a story's description
  and goal, an idea's context, a phase's description and goals); keywords also
  read the detail (a story's plan and log text, an idea's drop reason). Closed stories and dropped ideas stay in, with
  their state.
- **Results.** Up to ten, best first: kind, id, title and state. A match by
  meaning further than a cosine distance of 0.75 is left out, measured on
  invented fixtures; a keyword match always stays.
- **Kept current after each write.** The board reports which item a
  successful write changed, and the index reads it back and replaces its
  entry. Moves and dependencies report nothing. If Typesense can't be
  reached, the board change stands and the item waits for repair.
- **Repairs itself.** The index remembers, in memory, what failed: an item, a
  workspace whose index is missing or whose rebuild failed, or everything
  when the search model did not load. One background loop repairs it, only
  what is broken: at once after a failure, then when a save or a search shows
  Typesense answering, or after a wait that grows from 30 seconds to 10
  minutes. The wait exists only while something is broken, so nothing polls.
  Ten seconds always pass between two tries; while a whole index is still
  broken, a try that took long is followed by a longer pause, never over 10
  minutes, so a rebuild that keeps failing leaves room for other work. An item or
  workspace the board refuses (joined away, not there) is dropped. A restart
  rebuilds everything, so nothing is written down.
- **Rebuilt at every start and on demand** (`backpack reindex`). A rebuild
  drops and recreates the collection, so a change to the search schema
  applies at the next start whatever was there before: that is its
  migration. The start's rebuild runs behind the open port, one workspace at
  a time, each with its own ten-minute limit, in small imports so
  that writes to other workspaces get their turn. While a workspace is being
  rebuilt a search there is unavailable, never partial, and a change to it is
  kept and replayed at the end, so a write never waits. A rebuild that fails
  or is stopped part-way drops the half-filled collection. `backpack reindex`
  asks the running service to do the work, over a Unix socket in the files
  directory that only the service's user can open, so the two never collide;
  with no service running it does it itself.

**Drag cards between columns** (settled 2026-10-13, S-18):
- **A proposal can be put on hold.** Proposed → On hold, with a reason like
  any hold, through MCP, API and web. It resumes to Proposed and is then
  approved as usual; while held it is not listed as waiting for approval.
  Why: dragging cards on the board needs to be able to park a proposal
  without approving or declining it. This is the only way a story returns to
  Proposed.

**Branches and releases** (settled 2026-10-13, I-2; phases 2 and 3):

*What was wrong.* The board had a fixed "has a release stage" switch, set once
when a workspace was created. Its Released column only meant "merged into
`main`", which reads like a GitHub release (a tagged version) and isn't one.
Deployed was the last step, though nothing is deployed without a release. The
switch couldn't describe how a project really branches.

*Why it happened.* Statuses were a fixed list and the project's branches were
not part of the board.

*What was decided.*
- **Branches.** A workspace has branches. Each names the branch it merges
  into, and exactly one, the **release branch** (normally `main`), merges
  nowhere. The branch stories are merged into first is the **first branch**
  (normally `dev`); with one branch, it is the release branch. (Added
  2026-10-13, S-28: a workspace can have more than one **starting branch**, one
  nothing merges into, for example right after `staging` is added into `main`
  while `dev` still merges into `main`. With exactly one, it is the first
  branch and nothing changes. With several, a merge from review that names no
  branch is refused, listing the ones it can go into ("name the branch: dev or
  staging"); one naming any starting branch is accepted; and an in-review story
  is offered one merge per starting branch, so the board lets its card drop on
  any of those columns and its page offers each.) A branch can't
  merge into itself or into anything that leads back to it. Existing
  workspaces carry over: no release stage becomes one branch (`main`), a
  release stage becomes two (`dev` merging into `main`).
- **Where a merged story is.** A story that has been merged stores the name of
  the furthest branch it reached, as `into`. (`branch` already means the task
  branch the story is built on.) It is a name, not a step number, so adding a
  branch never moves a story. Each step's merge commit is logged on the story.
- **Columns.** One Merged column per branch, in merge order, named by branch:
  Merged (dev), Merged (main). No column says Released for a merge. Merged
  into any branch is **complete**.
- **Recording a merge.** The agent names the branch the story was merged into;
  with none named it means the first branch, which is what "merged" meant
  before (with several starting branches, see above, a branch must be named). A merge moves **one step at a time**: a story goes only to the branch
  its current one merges into, so a merge into `main` straight from In review
  is refused. Dragging a card between Merged columns records a merge into that
  branch.
- **Branch merged.** One action, given a branch and the merge commit, moves
  every story merged into that branch to the branch it merges into, as one
  query, with the commit logged on each. Stories still in progress or in
  review stay put. Merging the release branch is refused. Cutting a release
  candidate changes nothing on the board.
- **Changing branches later.** A branch can be renamed (every reference
  follows, stories stay in their columns, past log entries keep the old name
  because logs are never edited), given a display **alias** (only the web
  column heading changes; tools, the API, logs and refusals use the real
  name), added (nothing moves; it must merge into an existing branch, so there is
  only ever one release branch), re-pointed to merge elsewhere (nothing
  moves; refused into itself, into anything that leads back to it, for the
  release branch, or to clear it on any other), and removed only when nothing refers to it: no story merged into it
  (whatever its status) and no branch merging into it. The release branch is
  never removed, nor the first branch. (Settled 2026-10-13, S-29: "the first
  branch" means a starting branch that is the only one; with several starting
  branches an empty one can be removed.) A refusal names the stories and
  branches still on it, and past log entries keep the removed name. An
  abandoned branch's stories are put on hold or closed first.
- **Branches belong to their repository** (2026-11-01, S-67). Each repository
  has its own branch chain with its own release branch, so two repositories can
  each have a `main`, or any other branch name; a name is unique only within
  its repository. Every branch action runs inside one repository, in its single
  query: the release and starting branches, the re-point cycle walk (it cannot
  reach another repository's chain), rename (it follows only that repository's
  branches and the stories it holds), remove (the in-use checks) and
  `merge_branch` (only that repository's stories move). Each takes an optional
  `repo`: a workspace with one repository needs none and answers exactly as
  before; with several, none named is refused (400) naming the choices ("my-app
  has several repos; name the repo: api or web"), and an unknown one is 404.
  Listing branches without a repo lists every repository's, each labelled
  with it, by repository and then in merge order. Over HTTP `repo` is the
  `?repo=` query on `GET /branches`, `PATCH` and `DELETE /branches/{name}` and
  `POST /branches/{name}/merged`, and a field in the `POST /branches` body; the
  MCP tools `add_branch`, `update_branch`, `remove_branch`, `merge_branch` and
  `list_branches` take it too.
- **A story's merges follow its own repository** (2026-11-01, S-68). A status
  change reads only the branches of the repository that holds the story: the
  starting branch a merge from review defaults to, the "name the branch"
  refusal, the one-step-at-a-time rule and the `into` checks. An `into` naming
  another repository's branch is refused like any unknown one, with the
  repository named ("api has no branch \"staging\""). There is no new input:
  the story knows its repository. The merges offered on board cards and story
  pages come from the same branches. (The board's column layout still reads
  branches workspace-wide; making it per repository is later work, S-73.)
- **Releases belong to their repository** (2026-11-02, S-69). Each repository
  cuts its own releases from its own release branch, and takes only the merged
  stories it holds, so two repositories can both release v1.0.0. A version is
  unique within its repository ("api already has a release v1.0.0"); release
  ids stay one series across the workspace (R-1, R-2 …). `cut_release` takes
  an optional `repo`, resolved in the same single query as the branch actions:
  a workspace with one repository needs none; with several, none named is
  refused (400) naming the choices, and an unknown one is 404. Over HTTP it is
  a field in the `POST /releases` body, and `?repo=` narrows `GET /releases`;
  over MCP `cut_release` and `list_releases` take it. A release shows its
  repository: always over HTTP, and over MCP (`cut_release`, `list_releases`,
  `get_release`) and on the web release pages only when the workspace has
  several repositories, so one-repository answers read as before. "Where are
  we" gathers what waits for a release against each repository's own release
  branch; the stories carry their repository in the JSON, and the text is
  unchanged for one repository (its layout for several is in the where-are-we
  entry above). The release
  stage (the second Merged column) is on when any repository has a merge
  step.
- **A story is added to a repository** (2026-11-02, S-70). `add_story`,
  `add_bug_fix` (direct or through `batch`) and `POST /stories` take an
  optional `repo`, resolved in the add's single query by the same resolver as
  the branch actions, which replaces the interim "join the repository" step.
  A workspace with one repository needs none; with several, none named is
  refused (400, "demo has several repos; name the repo: api or web", before
  any other check, a straight-in bug fix included) and an unknown one is 404.
  The repository is fixed at creation (a phase is not, since S-82): no update changes it,
  and a `repo` on `PATCH` or `update_story` is refused as an unknown field.
  Dependencies cross repositories freely and the rank rule is unchanged,
  since there is one backlog. Over MCP a story read (`get_story`,
  `whats_next`, a release's stories) shows `repo` only when the workspace has
  several repositories; over HTTP it is always there. (The web new-story form
  choosing a repository is in "The web pages show the repositories", below.)
- **The web pages show the repositories** (2026-11-02, S-73). The board is one
  view of all the work. With several repositories it gains a filter
  (`/w/{ws}?repo=api`, 404 for an unknown one; the links sit beside "New
  story" and mark the chosen one) and each repository's cards get their own
  colour, by repository order (six colours that repeat, with light and dark
  values among the page's colour tokens), plus a label with the repository's
  name so colour is never the only signal. The shared columns (Proposed to In
  review, On hold, Closed) stay shared; each repository's Merged columns sit
  together, headed "api · Merged (dev)" and keyed by `data-repo` beside
  `data-into`. A card is dropped only on its own repository's columns: the
  page lights up only those, and a status change that names another
  repository (a `repo` field beside `into`) is refused with "S-1 is in api,
  not web" even when both have a branch of that name. Branch aliases are per
  repository and branch. The story page names the repository, and the
  new-story form offers a required repository choice. With one repository
  nothing changes: no filter, colours, labels or `data-repo`. The board JSON's
  Merged columns carry `repo` beside `branch` (additive; repositories in name
  order, each one's branches in merge order).
- **Adding a repository** (2026-11-02, S-74). `add_repo` (`name`, optional
  `url`; a change, so it runs inside `batch`) and `list_repos` (a read, through
  `actions`) are on-request actions, so the tool menu does not grow. Over HTTP
  they are `POST /v1/workspaces/{ws}/repos` (201) and `GET .../repos`. The name
  follows the slug rule (1-64 lowercase letters, digits and single hyphens;
  400 otherwise) and is unique in the workspace (409 when taken). A new
  repository starts with `main` alone, its release branch, linked by
  `HAS_BRANCH`, in one query; it is shaped afterwards with `add_branch` and
  its `repo`. Adding one sends the same change notice as a branch change, so
  open pages redraw. From then on a workspace has several repositories: a
  story or branch action that names none is refused with the choice. Renaming
  or removing a repository is later work.
- **Setup.** When an agent first connects a repository it works out the
  branching (default, integration and protected branches, how pull requests
  flow), proposes it in conversation, and a person approves or adjusts it.
  Then the agent applies it with Backpack's tools. Nothing pending is stored
  in Backpack. Later changes an agent suggests work the same way.
- **Releases (R-n).** Cutting a release is its own action, because merging
  into the release branch doesn't make one. It records a version, git tag,
  commit, date and notes, and in one query takes every story merged into the
  release branch that isn't in a release yet, marks it **Released**, links it
  to the release and logs it. **Released replaces Deployed** as the final
  step: there is no deployment without a release. Existing deployed stories
  read as released. Every Released story belongs to a release (2026-10-13,
  S-36): at start-up, a workspace with released stories that belong to none
  gets **R-0, "Before releases"**, with no tag, linked to them and logged on
  each. It happens once; a workspace with none gets no R-0. R-0 lists after
  every real release, and cutting still starts at R-1 (`next_release` is left
  alone). The agent records the release tag and commit in Backpack.
- **Old statuses.** Setting `released` (the old "merged into main") or
  `deployed` is refused, with a message naming the new form: record a merge
  into the release branch, or cut a release.
- **Later idea: sub-boards.** A long-lived branch for a revision (V2) could be
  a sub-board of the same workspace, with its own ranked backlog and
  `whats_next` per board, and closing it would move its stories to the parent
  branch's column at the merge commit. Not designed or scheduled; for now one
  workspace has one backlog.
- **Order of delivery.** Phase 2 (Branches) brought branches, `into` and the
  branch tools; phase 3 (Releases) added `cut_release` (2026-10-13, S-31),
  which removed Deployed, and `list_releases`, `get_release`, the release pages and
  `unreleased` in "where are we" (2026-10-13, S-32) read them. A story showing
  its release comes after.

Questions about remaining work are logged on their stories in Backpack.

---

## Technical appendix

### Stack (versions checked 2026-10-10)

- Go 1.26 (installed locally: `go1.26.0`). HTTP via standard library
  `net/http` routing; no framework.
- FalkorDB server `falkordb/falkordb-server:v4.20.7` (2026-09-24), the latest
  4.x release more than two weeks old. The `-server` image is the same
  database without the bundled web browser UI, which a public service doesn't
  need. 6.0 shipped
  2026-09-29 and is held back until it has settled; revisit once slice 2 is
  done. Go client: `github.com/FalkorDB/falkordb-go/v2` v2.1.0.
- Typesense server `typesense/typesense:30.2` (31.0 is still in release
  candidates). No Go client: the index needs five REST calls, made with
  `net/http` (decided 2026-10-11, in place of `typesense-go`).
  Auto-embedding with the built-in `ts/all-MiniLM-L12-v2` model, on CPU.
- MCP: `github.com/modelcontextprotocol/go-sdk` v1.8.0, streamable HTTP at
  `/mcp` on the same server.

### FalkorDB persistence

`appendonly yes`, `appendfsync always` (the default `everysec` can lose up to
one second of writes; this is the only copy of the board), plus RDB snapshots on
the data volume. Backup copies the RDB file off the host, together with the
`backpack-files` volume (attachments, since S-86): the graph names each file
and only that volume holds its bytes.

### Graph model (one graph per workspace, `ws:<slug>`)

| Node | Key properties |
|---|---|
| `Workspace` | `slug`, `next_story`, `next_goal`, `next_log`, `next_idea` (counters for `S-n`, `G-n`, `L-n` and `I-n` IDs), `next_release` (the `R-n` counter) once releases exist, and `next_attachment` (the `A-n` counter) once a file is attached. `has_release_stage` is history: replaced by `Branch` nodes |
| `Repo` | `name` (the slug rule; unique in the workspace), `url` (optional), `created_by`, `created_at`. Owns the branches, stories and releases of one git repository |
| `Branch` | `name`, `into` (the name of the branch it merges into, a property rather than an edge; none for the release branch), `alias` (display only), `created_by`, `created_at` |
| `Phase` | `number`, `title`, `description`, `created_by`, `created_at`, `updated_by`, `updated_at`, `closed_by`, `closed_at` (both absent while open), `approved_by`, `approved_at`, `follow_up_limit`, `follow_ups` (absent until a person approves the phase, and again once it is withdrawn; no index or constraint) |
| `Goal` | `id` (`G-n`), `text`, `created_by`, `created_at`, `met_at`, `met_by` |
| `Story` | `id` (`S-n`), `title`, `description`, `goal`, `plan`, `kind` (`bug`, absent for any other story), `effort` (1, 2, 3, 5, 8 or 13, absent when none), `straight_in` (`true` on a bug that skipped approval, absent otherwise), `rank`, `status`, `created_by`, `created_at`, `moved_by`, `moved_at` (in review, the move into review), `updated_by`, `updated_at` (an edit, or a dependency removed), `held_from`, `hold_reason`, `activity`, `waiting_on`, `waiting_until`, `branch`, `pr_url`, `checks_failed` (the latest failed-run note during this review, absent when none), `workaround`, `into` (the furthest branch a merged story reached, a `Branch.name`) `upstream_id`, `upstream_at` (the upstream-changed mark, absent when none) |
| `Release` | `id` (`R-n`), `version`, `tag`, `commit`, `notes`, `created_by`, `created_at` |
| `Idea` | `id` (`I-n`), `title`, `context`, `rank`, `state` (`open`/`closed`), `drop_reason`, `created_by`, `created_at`, `moved_by`, `moved_at`, `updated_by`, `updated_at`, `closed_by`, `closed_at` |
| `Attachment` | `id` (`A-n`, from `Workspace.next_attachment`), `key` (the file's random 128-bit hex name in the files volume; never sent to a caller), `name`, `type` (`image/png`, `image/jpeg`, `image/gif`, `image/webp` or `text/markdown; charset=utf-8`), `size`, `at`, `actor` |
| `LogEntry` | `id` (`L-n`), `at`, `actor`, `kind`, `text`, `reason`, `commit`, `pr_url`, `branch`, `into` (the branch a merge entry reached), `field` (an edit entry: the field changed), `from`, `to` (a status entry's statuses, or an edit entry's old and new value) |

| Edge | Meaning |
|---|---|
| `(Phase)-[:HAS_GOAL]->(Goal)` | |
| `(Phase)-[:CONTAINS]->(Story)` | optional; a story without one sits directly in the backlog |
| `(Story)-[:DEPENDS_ON {created_by, created_at}]->(Story)` | read in reverse as "blocks" |
| `(Story)-[:FOUND_IN]->(Story)` | the story this one was found while building; read in reverse as what was found while building it |
| `(Story\|Phase\|Goal)-[:LOGGED]->(LogEntry)` | phases and goals log edits only (see "Editing phases and goals"), plus a phase's close and reopen, a goal's met and unmet, and files attached to or removed from a phase |
| `(LogEntry)-[:CORRECTS]->(LogEntry)` | |
| `(Story\|Idea\|Phase)-[:HAS_ATTACHMENT]->(Attachment)` | adding one is a single query (node, edge and, on a story or phase, a log line); so is removing one. The bytes are saved before the query and deleted after it, so a failure leaves at worst a file nothing names |
| `(Idea)-[:BECAME]->(Story\|Phase)` | |
| `(Story)-[:IN_RELEASE]->(Release)` | |
| `(Repo)-[:HAS_BRANCH]->(Branch)` | every branch has exactly one repository; the branch's `repo` field is that repository's name |
| `(Repo)-[:HOLDS]->(Story)` | every story has exactly one repository (`repo` on a story read) |
| `(Repo)-[:HAS_RELEASE]->(Release)` | every release has exactly one repository, R-0 included (`repo` on a release read) |

Migration 11 gives each existing workspace graph one `Repo` named after the
workspace slug, with the registry's `repo_url`, and links every branch, story
and release to it; a repeat links nothing. The URL lives in the system graph,
so `falkor.Migrate` takes parameters that `board.New` fills from each
registry entry. While a workspace has one repository, new stories, branches
and releases join it and nothing else about the board changes. Later work adds
an optional `repo` input: a repository that identifies something goes in the
HTTP query, and one that is a field of something new goes in the body.

The upstream-changed mark is two properties on `Story`, not a node or an edge,
and nothing looks stories up by it, so it needs no index or migration.

A separate `backpack` graph holds actors with hashed tokens and the workspace
registry: `WorkspaceEntry {slug, name, repo_url, has_release_stage,
created_by, created_at}`. `repo_url` is the URL the workspace was created
with: it seeds the workspace's first `Repo` (migration 11 and creation read
it) and is not read afterwards; the repositories are the truth. Until 2026-10-13 `has_release_stage` was also kept
on the workspace graph's `Workspace` node, so the status query could read it.
Branches replace it: the status query reads `Branch` nodes, and a new
workspace's branches are seeded from the creation setting (one branch, or
`dev` into `main`).

A registry entry can also carry the marks of a join (Phase 6). `joined_into`
(the target workspace's slug), `joined_repos` (the repositories the work went
to), `joined_at` and `joined_by` say the workspace was joined into another;
`joining` (the target's slug) says a join is under way, on a source and also
on the entry that reserves the slug of a target still being built. The
join (S-78) sets them; tests set them directly. The one
workspace lookup every request goes through (HTTP, MCP, web and search) reads
them: a joined workspace is 404 with `<ws> was joined into <t>; use workspace
<t> with repo <r>` (several repositories read `r1 or r2`), and one being joined
is 409 with `<ws> is being joined into <t>; try again shortly`. A joined
workspace is left out of the registry listing, so it drops out of
`list_workspaces` and the web list, and start-up neither migrates it nor
rebuilds its search index; its graph is kept (the join drops its collection). A workspace being joined stays
listed and migrated. Creating a workspace checks the registry directly, so a
slug that is registered (joined or not) or that a join is building is a 409
before any graph is touched. Workspaces that are not joined answer exactly as
before.

**Previewing a join (Phase 6, S-77).** `backpack join --into <slug> --name
<name> --actor <who> <ws> <ws>...` (`make join-preview INTO= NAME= ACTOR=
FROM="a b"`) reports what joining workspaces into one new workspace would do,
and writes nothing: sources are read with read-only queries, the target's graph
and registry entry are not touched, and a test compares every graph and the
registry before and after. A usage mistake (a missing flag, fewer than two
workspaces) exits 2; a refusal exits 1 with its reason. The plan the preview
builds (`board.JoinPlan`) is what the join applies, so it holds exact data
and not only text. Each source is read generically (`MATCH (n) RETURN n` and
every edge with its end points' internal ids), so a join cannot drop what it
does not know: a label or edge type outside the known set (labels `Workspace`,
`SchemaVersion`, `Repo`, `Branch`, `Phase`, `Goal`, `Story`, `Release`, `Idea`,
`LogEntry`; edges `HAS_GOAL`, `CONTAINS`, `DEPENDS_ON`, `FOUND_IN`, `LOGGED`,
`CORRECTS`, `BECAME`, `IN_RELEASE`, `HAS_BRANCH`, `HOLDS`, `HAS_RELEASE`) is
refused by name. Source k's offsets are the sum, over the sources before it, of
each counter less one (`next_story`, `next_log`, `next_idea`, `next_goal`,
`next_release`) and of the highest phase number; the first source keeps its ids.
The target's counters carry on after every source, and its `next_log` also
reserves one id per story for the join notes. `Remap` is the rule for a node:
`Story.id`, `Story.upstream_id`, `Idea.id`, `Goal.id`, `LogEntry.id` and
`Release.id` (not `R-0`) move up by the offset and `Phase.number` by the phase
offset; `Story` and `Idea` ranks get the next unused digit of the rank alphabet
as a prefix (`1` for the first source, so at most 61 sources, each source's
order kept and no rank ending in `0`); `Story`, `Idea`, `Goal`, `Release` and
`Phase` gain `old_id` and `old_workspace`; every other property, text
included, is copied as it is. The report gives, per source, its repositories,
branches, counts and old range to new range for each kind of id, then the
target's counters (`next_attachment` included, since attachments' `A-n` ids
are renumbered too), the join notes' block, the story that would top the merged
backlog, and warnings: stories in progress or in review that get new ids, and
how many text fields (a story's description, goal and plan, an idea's context,
a phase's description, a goal's text, a release's notes) name an id such as
`S-3`, which keep naming the old one. The preview refuses: fewer than two or
duplicate sources, or more than 61; a target slug that is not a valid slug, a
name that is empty or not plain text, no actor; a target that is registered
(joined or not), or whose graph exists, unless every source is already marked
`joining` this target (an interrupted join being resumed); a source that does
not exist, was joined, is being joined into another target, has no graph or is
not on the current schema; another workspace being joined into the same target;
two sources with a repository of one name; more than one `R-0`; an unknown
label or edge.

**Applying a join (Phase 6, S-78).** `backpack join ... --apply` (`make join
INTO= NAME= ACTOR= FROM="a b"`) does what the preview reports; `backpack join
--abort --into <slug>` (`make join-abort INTO=`) undoes an interrupted one.
Copying between graphs cannot be one query, so the new workspace's graph is
built where nobody can reach it (it has no registry entry, and a request for it
is a 404) and made visible by one registry query. Every change anyone can see
is one query that checks its own rules:

1. **Freeze.** One system query sets `joining = <target>` on every source, if
   all of them exist, none was joined or is being joined into another target,
   the target has no entry and no other workspace is being joined into it. A
   frozen source refuses requests (409 `being joined`, try again). Freezing again
   to the same target is the resume path.
2. **Snapshot** each source, as the preview does (it is run again once frozen).
3. **Prepare.** An unregistered graph left by an interrupted run of this join is
   deleted (only when every source was already frozen to this target before the
   run, so a graph a person made is never touched); then `Migrate` runs on the
   empty graph, so the schema version is recorded and start-up adds nothing.
4. **Build in memory** (`buildJoin`): each node through `Remap`; the source
   `Workspace` nodes collapse into one (slug is the target, counters from the
   plan), `SchemaVersion` nodes are left to `Migrate`; edges follow their end
   points; one join note per story (`Joined into <t> from <src>, where this was
   S-n. Ids in earlier entries are <src>'s.`, kind `note`, by the join's actor)
   takes its id from the block the plan reserved, in the order of the new story
   ids, with a `LOGGED` edge.
5. **Write** in chunks of 500 rows: nodes per label set with `UNWIND $rows AS r
   CREATE (n:L) SET n += r.p RETURN r.k, id(n)` (each row carries its own key,
   so new internal ids map back by key and not by row order), then edges per
   type matched by `id()`. The FalkorDB client sends a list of maps as a
   parameter: a test round-trips strings with quotes, newlines and non-ASCII
   text, integers, floats, booleans and lists through exactly this shape.
6. **Verify** by reading the new graph back generically: every node's labels
   and properties and every edge (type, end points, properties) must equal what
   was meant to be written, with nothing extra and one `SchemaVersion` at the
   current version; then one read query for the rules (no dependency ranked
   above its dependent; each story held by one repository, each branch in one,
   each release in one) and a check that each counter is above the highest id
   of its kind; then each source is read again and must equal its snapshot. Any
   failure deletes the new graph and clears the freeze in one query, and the
   join reports the failure. The sources were never written.
7. **Switch.** One system query, if the target has no entry and every source is
   frozen to it, creates the target's entry (`has_release_stage` from the new
   graph), sets `joined_into`, `joined_repos` (the repositories that went to the
   target), `joined_at` and `joined_by` on each source and clears `joining`. If
   a rule does not hold it writes nothing and the join fails like a verify
   failure. The sources' graphs are kept; tokens are not touched.

`--abort` refuses a target that has an entry, and one that no join froze sources
for (so it never deletes a graph it cannot show to be a join's); otherwise it
deletes the half-built graph and then clears the freeze (in that order, so
nobody can take the name in between). A killed run leaves the sources frozen
and the target unregistered: running the join again resumes it, `--abort` undoes
it. Tests use a hook (`JoinHooks.After`) to fail or interrupt a run after a
stage.

**Search after a join (Phase 6, S-79).** Once the switch has happened, the
command asks the running service to rebuild the new workspace's search index
over the reindex socket, so that the rebuild never collides with searches or
repairs in the service, and rebuilds it itself (`Index.Rebuild`) only when no
service runs; any other failure of the request is a failed rebuild, with no
second rebuild in the join's process. Only after the rebuild succeeds does the
join drop each source's collection (`Index.Drop`, which takes a workspace slug
and nothing else, so it can only reach `prefix + slug`; a collection that is not
there counts as dropped). The new workspace is searchable at once, including
the join notes. The board change has stood by then, so a search failure never
fails the join: it prints `search: run make reindex` and exits 0. When the
rebuild fails nothing is dropped — including when the service stops part-way
through it, which gives the same hint — and a source whose collection cannot be
dropped is reported on stderr and its stale index is harmless (a joined
workspace is left out of every rebuild, so only `make reindex` of nothing would
recreate it). On success the report ends `search: rebuilt <new>, dropped <sources>`.

- **Rank** is a fractional string key over `0-9A-Za-z` (ASCII order, so Go
  and FalkorDB compare keys alike). Between two neighbours there is always a
  key, so a move rewrites only the moved story. `Story.rank` is deliberately
  not indexed: FalkorDB 4.20 answers a range comparison on an indexed string
  property with no rows.
- **Each action is one query.** Its rule checks compute a `violation`, and the
  write runs inside `FOREACH (… CASE WHEN violation IS NULL …)`, so a refused
  change writes nothing. The query returns the violation so that the API can
  say why. Path checks count matches with a pattern comprehension, because
  FalkorDB's `exists(pattern)` is true even when nothing matches.
- **Placement:** a read-only query finds the neighbours' ranks, and Go computes
  the key. The write rechecks that the gap is still empty and the anchor still
  in place. If another write took the gap, it retries (up to 3 times).
- **Ordering checks.** For a move: no `DEPENDS_ON` target may rank below the
  new position, and no dependent may rank above it. For a new dependency: the
  target ranks above the dependent and adds no cycle. When both stories have a
  phase, the target is in the same or an earlier phase.
- **Text** containing characters Go would escape when quoting (control and
  invisible formatting characters, apart from newline, carriage return and
  tab) is refused. The FalkorDB client inlines values as Go-quoted literals,
  and FalkorDB doesn't read those escapes, so such text would otherwise be
  stored changed, without an error.
- **Creating a workspace** is the one action that spans two graphs. The
  workspace graph is prepared first, and the registry entry, written last, is
  what makes the workspace exist. An interrupted create can be repeated. Start-up
  migrates every registered workspace graph.
- **Status changes follow the column order.** Each change writes a `status`
  log entry in the same query, plus a `decision` entry when a blocked story is
  started with a workaround.
- **Statuses:** `proposed`, `backlog`, `in_progress`, `in_review`, `merged`,
  `released`, `on_hold`, `closed`. A merged story's `into` says which branch
  column it is in. Complete is `merged` or `released`; `blocked`, `blocked_by`
  and `blocks` are computed on read (S-63). `released` means an official release (R-n). The old meaning of
  `released` (merged into `main`) and the old `deployed` status are refused
  with a message naming the new form. Migrations turn old released stories
  into merged into the release branch, and old deployed stories into released.
  Two migrations did it: old released stories became merged into the release
  branch, and old deployed stories got `into` the release branch (migration 8),
  then became released (migration 9, which makes no release record). Released
  is reached only by `cut_release` (2026-10-13, S-31): `set_status` to
  `released` or `deployed` is refused naming it, and a released story keeps its
  `into`. A merge to the next branch is a `merged` to
  `merged` change that names it (`into`) and carries its own commit.
- **Empty lists:** `all(…)` over an empty list is true, so phase completion
  and the goals flag guard against no stories and no goals.

### HTTP API sketch (contract in `api/openapi.yaml`)

```
GET  /healthz                                        (unauthenticated)
GET  /v1/workspaces                                  POST
GET  /v1/workspaces/{ws}/next                        what's next
GET  /v1/workspaces/{ws}/status                      where are we (JSON, or text/plain for the hook); ?repo= narrows Next
GET  /v1/workspaces/{ws}/board                       stories by column, ranked
GET  /v1/workspaces/{ws}/events                      the latest events; ?before= ?after= ?since=
GET  /v1/workspaces/{ws}/releases                    POST (cut); GET /releases/{id}
GET  /v1/workspaces/{ws}/phases                      POST, PATCH /phases/{n} (title, description, closed)
GET  /v1/workspaces/{ws}/phases/{n}                  one phase
POST /v1/workspaces/{ws}/stories/{id}/reviewed          clear the upstream-changed mark ({reason}; 409 when not marked)
GET  /v1/workspaces/{ws}/phases/{n}/log              a phase's log
POST /v1/workspaces/{ws}/phases/{n}/goals            PATCH /goals/{id} (met, or text)
GET  /v1/workspaces/{ws}/goals/{id}/log              a goal's log
GET  /v1/workspaces/{ws}/stories                     POST (with position)
PATCH /v1/workspaces/{ws}/stories/{id}               fields, kind, activity, branch, pr_url, phase (0 removes it)
POST /v1/workspaces/{ws}/stories/{id}/move           new position
POST /v1/workspaces/{ws}/stories/{id}/status         to (+ branch / pr_url / commit / reason / workaround)
POST /v1/workspaces/{ws}/stories/{id}/dependencies   DELETE /dependencies/{dep}
GET  /v1/workspaces/{ws}/stories/{id}/log            POST
GET  /v1/workspaces/{ws}/stories/{id}/stream         a story's work lines back, newest first; ?offset= ?limit=
POST /v1/workspaces/{ws}/stories/{id}/stream         a program posts work lines for a story it holds or sent to review; 204
GET  /v1/workspaces/{ws}/ideas                       POST
GET  /v1/workspaces/{ws}/ideas/{id}                  PATCH; POST /move, /refine, /drop
POST /v1/workspaces/{ws}/{stories|ideas|phases}/{id}/attachments   multipart, part `file`; 413 over 10 MiB, 415 for a type not accepted
GET  /v1/workspaces/{ws}/attachments/{aid}           the bytes, locked down (see Attachments); DELETE removes it
GET  /v1/workspaces/{ws}/search?q=[&story=]          stories, ideas and phases by keyword and meaning; story looks near it first
POST /v1/workspaces/{ws}/batch                       1–100 POST/PATCH/DELETE requests, each sent to its own route
GET  /v1/programs/staff                              every program's staff roster; PUT replaces the caller's own
PUT  /v1/programs/sources                            replaces the calling program's source readings; 204
PUT  /v1/programs/scorecard                          replaces the calling program's scorecard of models by job; 204
PUT  /v1/programs/models                             replaces the calling program's list of the models each service offers, and answers refresh requests; 204
PUT  /v1/programs/pause                              says what stops the calling program, or that nothing does; 204
```

Auth: `Authorization: Bearer <token>`. Tokens (`bp_` + 32 random bytes) are
created with `backpack token create --actor <name>`, stored as SHA-256 hashes
in the `backpack` system graph, and shown once. `backpack token revoke --actor
<name>` disables every live token that actor holds. `GET /v1/whoami` returns
the token's actor: it is how a client checks its configuration.

### MCP tools (slice 4)

Served at `/mcp` (streamable HTTP, stateless) behind the same bearer check
as `/v1/`; the actor reaches each tool through the request context. Since
0.5.0 only the menu is listed (see "Menu and on-request actions"); the
tools named below that are not on the menu are on request: the changes run
through `batch`, the reads through `actions`, which describes them all.
`whats_next`, `where_are_we`, `get_story`, `add_story`, `update_story`,
`move_story`, `set_status`, `add_dependency`, `remove_dependency`, `log`,
`read_log`, `list_phases`, `add_phase`, `add_goal`, `mark_goal_met` (`met`
true or false). Every tool takes `workspace`. Since slice 6, `add_story`
proposes: the story goes in as `proposed`, with a required `reasoning`.
Ideas add `add_idea` (open at once, with optional `context`),
`list_ideas`, `get_idea`, `update_idea`, `move_idea`,
`refine_idea` and `drop_idea`. Search adds `search`. Attachments (S-88) add
`get_attachment` (on the menu), `attach_markdown` and `remove_attachment`
(see "Attachments"). `cut_release` (2026-10-13, S-31) takes a `version` and a `tag` (both required, plain text) and an optional `commit` and `notes`, answers with the release (`id`, `version`, `tag`, `commit`, `notes`, `created_by`, `created_at` and `stories`, the ids it released in delivery order), and is the same action as `POST /v1/workspaces/{ws}/releases` (201); a version already released or nothing to release is a 409, a missing version or tag or odd text a 400, and it runs inside `batch`. It is one query: it makes the Release (R-n, from the workspace's `next_release` counter), marks each story merged into the release branch Released, links it with `IN_RELEASE`, and logs a status entry (merged to released, naming the release, with the commit when given) from one block of log ids. `list_releases` and `get_release` (2026-10-13, S-32) read releases: `GET /v1/workspaces/{ws}/releases` answers `{releases}` newest first (by number, so R-10 before R-9), each as `cut_release` answers, with the ids of its stories; `GET /v1/workspaces/{ws}/releases/{id}` (tool `get_release`, with `id`) answers the release with `stories` as full stories in delivery order, and an unknown id is a 404. "Where are we" (`where_are_we`, `GET .../status`, and its text) gains `unreleased`: the stories merged into the release branch that are not in a release yet, in delivery order (an empty list when none). The web has `/w/{ws}/releases` (the list, in the navigation, newest first) and `/w/{ws}/releases/{id}` (version, tag, commit, date, notes and its stories as links), and the board's where-are-we area counts the stories waiting for a release. A story read (`get_story`, `GET .../stories/{id}`, the lists and the board, all from the one story read) carries `release` (`id` and `version`) when the story shipped in a release, and omits it otherwise, including for stories released before releases were recorded; the web story page links it to the release page (2026-10-13, S-33). `list_branches` (2026-10-13) answers with a workspace's branches in merge order, the same JSON as `GET /v1/workspaces/{ws}/branches`. `merge_branch` (2026-10-13, S-25) takes a branch and its merge commit and answers
`{"stories": [...]}`, the ids of the stories it moved (over HTTP, the stories); it is the same action as `POST /v1/workspaces/{ws}/branches/{name}/merged` and runs inside `batch`. `add_branch` (2026-10-13, S-28) takes a `name`, the branch it merges `into` (required) and an optional `alias`, answers with the branch, and is the same action as `POST /v1/workspaces/{ws}/branches` (201); an unknown `into` is a 404, a taken name a 409, a missing `into` or a bad name a 400, and it runs inside `batch`. `update_branch` (2026-10-13, S-26, S-27, S-28) takes a branch and an optional new `name`, `alias` and `into`, answers with the branch, and is the same action as `PATCH /v1/workspaces/{ws}/branches/{name}`; `into` re-points where the branch merges (nothing moves; one query, with the cycle check a bounded walk of the branches' `into` names, since `into` is a property and not an edge), and is refused for the branch itself or one leading back to it, an unknown branch, the release branch, or empty on any other branch (409, or 404 for an unknown one); fields not given are left alone, a name already in use or with whitespace or over 100 characters is refused, and renaming to the branch's own name changes nothing. An `alias` (plain text, at most 100 characters; empty clears it) replaces only the branch name inside its web column heading, "Merged (Production)"; the story page, API, tools and logs keep the name. `remove_branch` (2026-10-13, S-29) takes a branch, answers `{"removed": true}`, and is the same action as `DELETE /v1/workspaces/{ws}/branches/{name}` (204, as removing a dependency); it is one query and runs inside `batch`. It is refused with 409 for the release branch, the only starting branch, and a branch that still has stories merged into it or branches merging into it (the reason names them), and with 404 for an unknown branch. `list_workspaces` is the
one tool that takes no `workspace`: it answers with every workspace, the same
JSON as `GET /v1/workspaces`.

Editing phases and goals (2026-10-31, S-55): `update_phase` (`number`, and
`title` and `description`, each optional; `closed` since S-83, see "Closed
phases") and `update_goal` (`id`, `text`)
answer with only the phase's number or the goal's id; over HTTP they are
`PATCH /phases/{n}` and `PATCH /goals/{id}` (with `text`; one request gives
`met` or `text`, not both), which answer with the full phase or goal. Fields
not given are left as they are; an empty title or goal text, or an unknown
phase or goal, is refused (400, 404). Each runs as one query that also writes
the log, and both run inside `batch`. Every field that really changes writes
one `LogEntry` of kind `edit`, linked from the phase or goal with `LOGGED`:
`field` (`title`, `description` or `text`), `from` (the old value), `to` (the
new one), with `id` (from the workspace's `next_log` counter, shared with
stories), `at` and `actor` as a story's entries have. A phase edited in two
fields writes two entries, from one block of ids; setting a field to the value
it has writes none. Entries are never edited. They are read with `read_log`
(`phase` for a phase, `id` of a goal such as `G-3` for a goal; stories as
before) and `GET /phases/{n}/log`, `GET /goals/{id}/log`. Adding a phase or
goal is not logged. Marking a goal met or not met is logged on the goal
(`field` `met`, `from`/`to` `met` or `not met`; setting what it already is
writes none) and reports the phase as changed (2026-11-26, S-84). The web
phase page makes these edits too (see "The phase page"). No migration: the `LogEntry` id index already covers the
entries.

`batch` makes many board changes in one call: a list of `{tool, args}`,
1 to 100, each naming a tool that changes the board (on the menu or on
request, see "Menu and on-request actions"), with that tool's
arguments minus `workspace`, which the batch gives once. Each action runs
through its tool's own handler, so it is answered exactly as if called alone,
and runs as its own query. A failed action is answered with its reason and
doesn't stop the rest; nothing is undone. An action can name only items that
already exist, not one an earlier action in the batch adds. Reads can't be
batched. `POST /v1/workspaces/{ws}/batch` does the same over HTTP with
requests (`method`, a `path` relative to the workspace, `body`), answering
each with its route's own status and body.

### Per-project config and hook (slice 5)

The committed file `.backpack.json` holds `{ "workspace": "my-app", "url":
"https://backpack.<domain>" }`, and optionally `"repo": "api"`, which the hook
sends as `?repo=` so a session in one repository sees that repository's next
stories (S-72). The token comes from `BACKPACK_TOKEN` in the
environment. The hook, `deploy/hook.sh`, is `curl -fsS --max-time 3` against
`/status` as plain text. Without `.backpack.json` it prints nothing; on any
other failure it prints "Backpack unreachable — orientation skipped". It always
exits 0. It reads the config with `sed`, so it needs no `jq`.
`docs/ADOPTING.md` covers connecting a project: creating its workspace, the
MCP server (per person, or per team with `.mcp.json`, from an environment
variable or a secrets manager), the hook, and the section to paste into a
project's CLAUDE.md.

### Deployment

`docker-compose.yml` runs four services:
- `backpack`;
- `falkordb`, with its data volume;
- `typesense`, with its data volume and the API key from the environment;
- `backpack` also has a files volume, `backpack-files`, at `/data/files`
  (`BACKPACK_FILES_DIR`). The image is distroless and runs as uid 65532, and a
  new named volume is seeded from the image, owner included; the Dockerfile
  therefore creates `/data/files` owned by 65532. Backups cover this volume as
  well as FalkorDB's;
- `cloudflared` (`cloudflare/cloudflared:2026.9.3`), under the `tunnel`
  profile: `make tunnel` starts it with `CLOUDFLARE_TOKEN`. `make down` stops
  the containers rather than removing them, so a stopped tunnel keeps its
  token, and `make up` starts a stopped (exited) tunnel again through
  `deploy/tunnel-resume.sh`, after the same guard as `make tunnel` (S-89);
  with no tunnel container it leaves the tunnel off. The tunnel is token-managed; its public hostname routes
  to `http://backpack:8780` in the Cloudflare dashboard. `make tunnel` first
  runs `deploy/tunnel-guard.sh`, which refuses when the public address already
  answers and the tunnel isn't running on this Docker host: two copies on one
  tunnel would split requests between two boards.

The commands drive whichever Docker host `BACKPACK_DOCKER_CONTEXT` names (the
local one when unset; `local.mk`, gitignored, remembers it per checkout, and an
environment variable overrides it). Commands that exec into the container,
and `make logs`, run `deploy/running.sh` first, which names the Docker it checked when Backpack
isn't running there. For a remote host reached over SSH, `make forward`
(`deploy/forward.sh`) forwards its ports to this machine's `127.0.0.1`.

Only the tunnel reaches `backpack` from outside. FalkorDB and Typesense are on the internal
network only.

### Gates and CI (slice 1)

`gofmt -l .`, `go vet ./...`, `go test -race ./...` and `go build ./...` in
GitHub Actions, with FalkorDB and Typesense as service containers so storage
tests run against the real thing.

On a developer's machine `make test` and `make gates` do the same through
`deploy/with-test-dbs.sh` (S-92): it starts an empty FalkorDB and Typesense on
the local Docker, whatever `BACKPACK_DOCKER_CONTEXT` says, on ports Docker
picks, using the image versions in `deploy/docker-compose.yml`. It removes them
when the run passes, fails or is stopped. Only the downloaded search
model is kept, in the volume `backpack-test-models`. As a second line of
defence, the test helpers list the database first and fail, before writing,
when it holds a graph or collection whose name doesn't start with `test_`, or
can't be listed.

### Layout

```
cmd/backpack/        main: serve, token create|revoke, reindex, join
internal/falkor/     connection and numbered migrations, applied at start-up
internal/auth/       tokens, the actor store, the bearer middleware
internal/health/     dependency checks
internal/board/      the operations and their rules (Cypher)
internal/search/     Typesense indexing and queries
internal/files/      attachment bytes on disk (BACKPACK_FILES_DIR)
internal/transfer/   reading an upload and serving a file, shared by the API and the pages
internal/httpapi/    handlers
internal/mcpserver/  tool definitions
internal/web/        the web pages, their templates and static files
internal/live/       live updates to open pages
api/openapi.yaml
deploy/              Dockerfile, docker-compose.yml, hook, tunnel guard and resume, running check, forward and test database scripts
```
