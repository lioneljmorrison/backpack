# Lifecycle: how work moves through Backpack

**Status:** Living document — describes the delivery workflow as it is today,
and the shape it is building toward.
**Read beside:** [PLAN.md](PLAN.md) (the design record) and
[ENGINEERING-STANDARD.md](ENGINEERING-STANDARD.md) (the rules every change follows).

This is the map of one piece of work's journey: from the moment an idea
appears, through planning, building, review and release, to the points where a
person decides and the checks every step must pass.

---

## 1. The whole journey at a glance

```
idea ──refined into──> story ──grouped into──> phase
                                            │
                              person approves (story or phase)
                                            │
                                            v
   Proposed ──> Backlog ──> In progress ──> In review ──> Merged (dev)
                                                              │
                                              dev ──merged──> main
                                                              │
                                                        cut_release
                                                              v
                                                          Released
```

A story can also go **On hold** or **Closed** (both with a reason), and every
move is written to its append-only log. Nothing on the board changes without a
record of who moved it and why.

---

## 2. Planning

Work starts as **ideas** — rough notes anyone can add. An idea is refined into
**stories**: one story is one reviewable slice of a feature, sized so it fits
one branch, one review and one pull request. Stories group into **phases**
(epics) that carry a description, goals and their stories.

Before any code is written, a plan exists for the work:

- **Plans are written for people.** For each item: *what's wrong → why it
  happens → how we'll fix it*, in plain language. Files, commands and tests go
  in a technical appendix at the end.
- **Every plan ends with "What could go wrong"**: only the risks this work
  actually has — a failed write, two refusals that both apply, malformed input,
  a crash part-way — each with the behaviour wanted. The tests are written from
  that list.
- **Planning is a distinct role.** In this repository the split is a
  `planner` agent (a stronger model, high effort, cannot edit) for
  architecture and plans, an `executor` agent (a cheaper model, medium effort)
  for building one already-scoped step, and a `researcher` for read-only
  lookups. Cheap questions never go to an expensive model.
- **Dependencies are explicit and read both ways** (blocks / blocked by). A
  story always ranks below what it depends on, so "what's next" always has a
  correct answer.

## 3. Where the person decides (human-in-the-loop)

Approval is the hinge of the whole system. Three rules govern it:

1. **A person approves work — once per story or once per phase.** A story an
   agent adds is *Proposed* until a person approves it. Instead of approving
   story by story, a person can approve a whole phase at once: its stories move
   to the Backlog marked to build, and **follow-up stories a program finds while
   building go ahead inside that phase automatically, up to a limit the person
   set**. The approval can be withdrawn at any time. The only other way past
   approval is a bug with a clear fix, which goes in on its own fast path.
2. **Questions interrupt only when they must.** If a build hits a decision that
   isn't settled by the plan, the standard, or the API contract, work stops and
   the question is asked — logged on the story, then answered on the story page
   or, for remote interruptions, in **Telegram** (a button or a reply closes the
   question and returns the story to the Backlog). Milestone updates go the same
   way: short, pushed, not polled.
3. **Merging is tiered.** Merging a finished story's branch into `dev` is
   authorised once its checks pass. Merging `dev` into `main`, and deploying,
   are never automatic — a person does them.

The direction of travel is **approving outcomes, not stories**: one approval
per phase, then the loop runs and the person is interrupted only for decisions
genuinely handed back. The board exists so that any agent — or any future
automated runner — can ask "what's next" and "where are we" and get a short,
trustworthy answer without reading a growing status document.

## 4. Building a story

One story at a time, in this order:

1. **Pick it.** The next ready story comes from the ranked backlog
   (`whats_next`). Rank is order, not urgency; dependencies decide readiness.
2. **Branch.** `bug/` or `feature/` + date + short name
   (`feature/20261216-one-navigation`), cut from an up-to-date `dev`. `dev` is
   the integration branch; `main` holds released work. Neither is ever
   committed to directly — everything lands through a pull request.
3. **Mark it in progress** on the board, with the branch named.
4. **Build test-first.** Write the smallest failing test, watch it fail for the
   right reason, write the smallest implementation that passes it, refactor
   with the tests green. YAGNI throughout: build only what the task needs now.
   Storage is tested against real FalkorDB and Typesense in throwaway
   databases — never a mock of the store, never a running stack's data.
5. **Pass the gates** (§6) and keep the story's activity current on the board.
6. **Review the diff** against the story's goal, and check the docs match: if
   the change alters how Backpack is built, run, configured or used, the
   README, CLAUDE.md or docs are updated in the same branch.
7. **Open a pull request into `dev`** with test evidence and known limits; the
   board moves to *In review*. Merge once checks and review pass, recording the
   merge commit. Log decisions and deviations as they happen — entries are
   never edited; a mistake is fixed with a correction entry.

### Releasing

When `dev` is ready to release, a person opens a pull request from `dev` into
`main`. After it merges, `cut_release` records the official release (the git
tag is created by hand) and the release's stories move to **Released**.

## 5. The eventual shape

Today a person's session coordinates the loop and sub-agents do each build. The
destination is a **runner** that owns the loop itself: it asks the board what's
next, routes each story to the model tier that fits it, watches checks, merges
what passes, and pushes updates to the person. The board is the only
coordination point — no tracking document, no chat transcript required to
continue. What stays fixed either way is §3: people approve outcomes, questions
arrive only when a decision truly isn't theirs to assume, and `main` and
deployment stay in human hands.

## 6. Gates and checks

Every change must pass the same gate set before handoff — locally
(`make gates`) and again in CI on the pull request.

| Check | Tool | What it enforces |
|---|---|---|
| Formatting | `gofmt -l .` | prints nothing |
| Static analysis | `go vet ./...` | pass |
| Ignored errors | `errcheck` (pinned version; `make lint-errors`) | no ignored error in production code; deliberate discards are `_ = f() // reason`; exclusions live in `errcheck-excludes.txt`, each with its reason |
| Tests | `go test -race ./...` | pass, against real FalkorDB and Typesense in empty per-run databases |
| Coverage | `make coverage` | total coverage at or above the minimum (70%) |
| Build | `go build ./...` | pass |
| API spec | `npx @redocly/cli lint api/openapi.yaml` (`make lint-api`) | 0 errors, 0 warnings |

**CI** (GitHub Actions) runs the same gates on every pull request and on pushes
to `dev` and `main`, with FalkorDB and Typesense as service containers. On top
of that:

- **CodeQL** (`Analyze`) — GitHub's code-security scanner over the Go source,
  on every pull request, on pushes to `dev` and `main`, and on a weekly
  schedule.
- **GitHub's webhook** feeds the board itself: a merged pull request or a
  failed run is recorded on the stories it belongs to (the route is off until a
  signing secret is configured).

**Browser checks** are deliberately manual: Playwright scripts under `deploy/`
drive the web pages at desktop and phone widths against a throwaway local
stack. They are run by a person or an agent on demand — never by `make test`
and never in CI. What CI does check: a pull request touching `internal/web/`
(Go tests aside) must carry a `## Walkthrough` section with screenshots attached to its
description (`.github/workflows/walkthrough.yml`); see
`docs/ENGINEERING-STANDARD.md` §8.

## 7. Security posture

- **Every request is authenticated.** The service is reachable from the
  internet through a tunnel; the only unauthenticated routes are health,
  GitHub's webhook (authenticated by its signature, off when unset) and
  Telegram's (authenticated by a secret header derived from the bot token, off
  unless configured, and accepting only the one configured user).
- **Secrets come from the environment** — never in code, tests, fixtures or
  any tracked file. The Telegram bot token is cut out of URLs before requests
  so it can never reach a log or an error message, and a test proves it.
- **This repository is public.** No other project's tracked content, no
  confidential material, ever lands here — not in code, docs, fixtures or pull
  requests.
- **The board is atomic.** Every board action is one FalkorDB query, so a rule
  (ordering, dependencies, status flow) can never be half-applied. FalkorDB is
  the source of truth; the search index is rebuilt from it and never decides
  anything.