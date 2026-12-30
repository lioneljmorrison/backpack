# CLAUDE.md — backpack

@AGENTS.md

## What Backpack is

A Kanban board for agentic projects, built as a Go service. Agent-driven
projects commonly track progress in a document committed beside the code, so
every status change becomes a commit and the document grows until the current
state is hard to find. Backpack replaces that document: agents ask it "what's
next" or "where are we" and get a short answer, so tracking is no longer a
dependency of the code.

- Each project has its own **workspace**, which can hold several repositories
  (Backpack's own holds one).
- Work starts as **ideas**, which are refined into **stories**, and into
  **phases** (epics with a description, goals and stories).
- Each workspace has **one backlog ranked in delivery order**. Rank is order,
  not urgency.
- **Dependencies** are explicit and read both ways (blocks / blocked by). A
  story always ranks below what it depends on.
- Stories move: (Proposed →) Backlog → In progress → In review → Merged
  (complete, one column per branch: Merged (dev), Merged (main)) → Released
  (in an official release, cut with `cut_release`). A story an agent adds is
  Proposed until a person approves it (or approves its whole phase; follow-ups
  found by a program inside an approved phase go ahead up to a limit).
- Every story keeps an **append-only log**.

Three ways in: an **MCP server** for AI agents, an **HTTP API**, and **web
pages** for people (sign in once with a pasted token).
**FalkorDB** is the store, with one graph per workspace. **Typesense** is a
search index rebuilt from it. It runs in Docker on any host. The dev instance
runs on a separate Docker host on the LAN, driven from here through a Docker
context, and is reached at `backpack.eldernerds.us` through a Cloudflare
tunnel. Every request is authenticated. `docs/PLAN.md` has the full
design.

## Read this first, every session

1. The session starts with "where are we" from Backpack (see "How this project
   tracks"). `docs/PLAN.md` is the design record: how the board works and why.
2. Read `docs/ENGINEERING-STANDARD.md` — TDD, YAGNI, branch and delivery
   hygiene. It governs all work here.
3. Check `git log --oneline -15` and `git status`.

## Default to plan mode

Enter plan mode for any request that writes or changes code. Questions (explain,
what/why/how, status) are answered directly.

Any change touching more than one file, or any new endpoint, MCP tool, graph
node or edge, index or migration, is planned and explicitly approved before code is written.
Working through the backlog (below) is the one exception: there, an approved
story's plan is the approved plan.

## Plans are written for people

For each item: **what's wrong → why it happens → how we'll fix it**, in plain
language with no file paths or internals in the main body. Files, commands and
tests go in a "Technical appendix" at the end.

## Stories are reviewable slices

A story is one reviewable slice of a feature: one branch, one review, one pull
request. A whole feature is several stories joined by dependencies. The
runner's planning model breaks each story into tasks before any build.

Every new story gets an effort number (Planning Poker: 1, 2, 3, 5, 8, 13),
set as `effort` when it is proposed:

- 1 to 3 is the target.
- 5 is allowed when the plan says why it can't be smaller.
- 8 or 13 is split before it is proposed. Each slice must work and be testable
  alone.

Every story's plan ends with **What could go wrong**: only the risks this work
actually has, such as a failed or half-finished write, two refusals that both
apply, malformed or repeated input, or a crash part-way, each with the
behaviour wanted. There is no standard list. The tests are written from it.

## UI changes need painted evidence

A UI change is not verified until a real browser has painted it. Assert
computed styles, bounding boxes and screenshots — never attributes or text —
read every screenshot before reporting, and attach the walkthrough (a
`## Walkthrough` section with screenshots) to the pull request: CI fails a PR
touching `internal/web/` (Go tests aside) without one. The rule in full:
`docs/ENGINEERING-STANDARD.md` §8.

## Never guess

If requirements, scope or intent are not settled by the plan, the engineering
standard or the API contract, stop and ask.

## Commands

```bash
make up                  # build and start backpack, FalkorDB and Typesense (and a stopped tunnel)
make tunnel              # the same, plus the Cloudflare tunnel (needs CLOUDFLARE_TOKEN)
make down                # stop (data volumes are kept)
make logs                # follow Backpack's log
make forward             # bring a remote stack's ports here over SSH, for a local browser
make gates               # gofmt, vet, error check, tests, build, API spec lint
make test                # the tests alone, with databases of their own (never the stack's)
make coverage            # fail when coverage.out is under the minimum (run by make gates)
make lint-errors         # fail on an ignored error in production code (errcheck; run by make gates)
make lint-api            # lint api/openapi.yaml with Redocly (run by make gates; needs Node and npx)
make token ACTOR=<name>  # issue a bearer token (shown once)
make reindex             # rebuild the search index from the board
make join-preview INTO=<slug> NAME=<name> ACTOR=<who> FROM="a b"  # what joining workspaces would do; writes nothing
make join INTO=<slug> NAME=<name> ACTOR=<who> FROM="a b"          # join workspaces into a new one (preview first)
make join-abort INTO=<slug>                                         # undo an interrupted join
```

`make up` and `make tunnel` load the four optional deployment inputs —
`BACKPACK_GITHUB_SECRET`, `TELEGRAM_BOT_TOKEN`, `TELEGRAM_USER_ID` and
`BACKPACK_PUBLIC_URL` — from a gitignored `.env.deploy` at the repository root.
From the repository root,
provision it with `(umask 077 && touch .env.deploy && chmod 600 .env.deploy)`,
then add one `NAME=value` per line; the `umask 077` keeps the file private from
the moment it is created. It must be a readable regular file (not a symlink)
you own with no group or other permission bits, or the deploy stops naming
`.env.deploy`. Every line but a blank one or a comment must be exactly
`NAME=value` for one of the four names: any other line — a spaced assignment,
an `export` line, an unknown name, or a carriage return (DOS line endings) —
stops the deploy, naming the file and the line number and never printing the
line. A variable already set in the caller's environment wins over the
file, even when explicitly empty; inputs absent from both are passed to Compose
as empty.
Before rebuilding, both compare the proposed values with any existing
Backpack container and refuse if any setting would go from nonempty to empty, naming
each input and where to supply it, without changing the stack or starting a
stopped tunnel. Real values belong only in the environment or `.env.deploy`,
never in a tracked file.

Ports, all bound to the stack host's 127.0.0.1: backpack 8780, FalkorDB 16379,
Typesense 18108. The commands drive the local Docker unless
`BACKPACK_DOCKER_CONTEXT` names another Docker host (a `docker context`; set
`BACKPACK_DOCKER_CONTEXT ?= <context>` in the gitignored `local.mk`, never in
a tracked file; an environment variable overrides it). Commands that run
inside the container, and `make logs`, first check Backpack is running on that
Docker and say how to fix it if not. The tests never use the stack:
`make test` and `make gates` start an empty FalkorDB and Typesense on this
machine's Docker and remove them afterwards (`deploy/with-test-dbs.sh`), and
the test helpers refuse a database that holds anything but test data. A bare
`go test` skips every storage test. `make tunnel` refuses to start when the
public address is already served from another host. `make down` stops the
containers, tunnel included, and `make up` starts a stopped tunnel again after
the same check; when the check fails, the stack is up and only the tunnel is
left stopped. The stack's Typesense key is `TYPESENSE_API_KEY` (the Makefile
defaults it to `local-dev-only`; set a real one where the stack is reachable). Configuration is environment variables: `BACKPACK_ADDR`,
`BACKPACK_FALKORDB_URL`, `BACKPACK_TYPESENSE_URL`,
`BACKPACK_TYPESENSE_API_KEY`, `BACKPACK_SYSTEM_GRAPH`, `BACKPACK_FILES_DIR`
(where attachments are kept, default `/data/files`; the stack gives it its own
volume), `BACKPACK_GITHUB_SECRET` (optional: signs GitHub's webhook at
`POST /v1/workspaces/{ws}/github`; unset, that route answers 404; never print
or log it) and, for questions in Telegram (optional, off unless the first two
are set), `BACKPACK_TELEGRAM_BOT_TOKEN` (a secret: never print, log or put in
a URL on a command line), `BACKPACK_TELEGRAM_USER_ID` (the one person's
numeric id) and `BACKPACK_PUBLIC_URL` (the https address Telegram calls,
required once the other two are set). The stack passes them from
`TELEGRAM_BOT_TOKEN`, `TELEGRAM_USER_ID` and `BACKPACK_PUBLIC_URL`.
`make up` and `make tunnel` also read the four optional values above from the
gitignored `.env.deploy` at the repository root (mode `0600`); the caller's
environment wins, including an explicitly empty value, and a running setting
that would be emptied stops the rebuild. `ENVs.txt` (gitignored, never read
into context unless needed) holds deploy secrets.

## Off-limits

- Secrets — the API token and the Cloudflare tunnel credentials come from the
  environment. Never commit them, never echo them, never put them in a file the
  repository tracks.
- Tracked content belongs to other projects and may be confidential. Never
  paste it into this repository, an artifact, a published page, a test fixture
  or any external service. This repository is public.

## Memory and continuity

- **Backpack's own status** lives in Backpack itself, workspace `backpack`.
- **Git history carries the "why."** Consequential decisions go in commit
  messages and pull request descriptions.
- **Auto-memory carries preferences** and context not derivable from the repo.

## How this project tracks

Delivery is in Backpack, workspace `backpack` (see `.backpack.json`),
through the `backpack` MCP tools (set up: `docs/ADOPTING.md`). There is no
tracking document, and tracking is never committed. `actions` lists rarer
actions; run rarer changes through `batch`.

- **Orientation.** The session hook shows "where are we"; trust it.
  Call `where_are_we` only if the hook didn't. `whats_next` gives the next
  story, `get_story` its detail. Pass `.backpack.json`'s `repo`, if any,
  to `whats_next`, `add_story` and `add_bug_fix`.
- **Record each move as it happens** with `set_status`: `in_progress` with the
  task branch, `in_review` with the PR link, `merged` with the merge
  commit. `merge_branch` moves `dev`'s stories to `main`; `cut_release` records a
  release (you create the git tag).
- **While in progress,** keep `update_story` activity current.
- **Log as you go** with `log`: decisions with their reason. Entries are never
  edited; fix one with a `correction`. Stuck or unneeded: `on_hold` or
  `closed`, with a reason.
- **Upstream changed.** Check each marked story against the plan; update its
  plan, or `mark_reviewed` with a reason.
- **Search first,** before `add_story` or `add_idea`. New work goes in with
  `add_story` and its `reasoning`, waits as proposed for a person (a bug with a
  clear fix: `add_bug_fix`), then `add_dependency`. Break an `add_idea`
  into proposed stories and any phase, then `refine_idea` it.
- **Many changes** go in one `batch`; read each answer.

## Working through the backlog

"Work the backlog", "complete the backlog" or "build backlog" means: deliver
every ready story, one at a time, with a sub-agent doing each build. This
instruction is the standing request to use sub-agents for it. A story in the
backlog was approved by a person, so its plan is the approved plan. Merging
into `dev` is authorised; merging `dev` into `main` and deploying are not.

The main session coordinates and keeps Backpack current; it does not write
the code. For each story:

1. `whats_next`. If no story is ready, stop and report.
2. If the story's plan is thin or leaves a question open, hand it to the
   `planner` and bring its plan to the person for approval; work on nothing
   else until they answer.
3. Cut the task branch from an up-to-date `origin/dev`; `set_status`
   `in_progress` with the branch.
4. Hand the story to the `executor`, one at a time, never in parallel. Give
   it the story's id, goal and plan, the branch, and these rules: follow the
   plan and `docs/ENGINEERING-STANDARD.md`; tests first; `make gates` must
   pass; if the change alters how Backpack is built, run, configured or used,
   or adds a known limitation, update README.md, CLAUDE.md or `docs/` to match
   and list the doc changes in the report; commit on the branch (don't push); log
   decisions and add found work on the board; hand back as soon as the work is
   committed and the gates pass, without running or watching anything longer;
   report what changed, any deviation from the plan and why, any gap, the ids it
   added, and the command for each longer test run still to do. Keep the
   story's activity current with `update_story` as it moves.
5. On hand-back, start those longer runs in the background and, while they run,
   review the diff against the goal (`git diff origin/dev...`) and check the
   docs match. Send it back to the same sub-agent (`SendMessage`) for fixes.
6. Push, open the pull request into `dev` (`in_review`) without waiting for the
   longer runs; merge it once they and the gates pass (`merged`, with the merge
   commit). Log decisions and deviations.
7. New work the sub-agent found: check what it added and its found-in link,
   rather than adding it again. Don't wait for approval; continue with the
   next ready story.
8. If the build fails twice or the plan doesn't hold, `on_hold` with the
   reason and move on.

Never sit idle: before waiting on anything, do every step that doesn't depend
on it. When only waiting is left, tell the person what it is, where it runs and
about how long it will take.

When a story needs a decision from the person, ask them then, log the question
on the story, and only then set it waiting.

Internal refactors and bug fixes that don't change behaviour need no doc
change. Finish with a summary: stories merged, stories on hold and why,
proposed stories awaiting approval.

## Branching

`<type>/<YYYYMMDD>-<short-name>` — type is `bug` or `feature`, kebab-case name.
**`dev` is the integration branch.** Every task branch starts from `dev` and
merges back into `dev` through a pull request — never a direct push. `main`
holds released work: `dev` is merged into `main` by a pull request when it is
ready to release. Neither `dev` nor `main` is committed to directly.
