# Backpack

[![GitHub release](https://img.shields.io/github/v/release/lioneljmorrison/backpack?style=flat-square)](https://github.com/lioneljmorrison/backpack/releases/latest)
[![Tests](https://img.shields.io/github/actions/workflow/status/lioneljmorrison/backpack/ci.yml?branch=main&style=flat-square&label=tests)](https://github.com/lioneljmorrison/backpack/actions/workflows/ci.yml)
[![CodeQL](https://img.shields.io/github/actions/workflow/status/lioneljmorrison/backpack/codeql.yml?branch=main&style=flat-square&label=CodeQL)](https://github.com/lioneljmorrison/backpack/security/code-scanning)
[![Coverage threshold](https://img.shields.io/badge/coverage-%E2%89%A570%25-brightgreen?style=flat-square)](https://github.com/lioneljmorrison/backpack/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/lioneljmorrison/backpack?style=flat-square)](LICENSE)
[![Go](https://img.shields.io/github/go-mod/go-version/lioneljmorrison/backpack?style=flat-square&logo=go&logoColor=white)](https://go.dev/)

A Kanban board for agentic projects, built as a Go service.

Agent-driven projects often track progress in a document committed beside the
code. Every status change becomes a commit, and the document grows until the
current state is hard to find. Backpack replaces that document: agents ask it
"what's next" or "where are we" and get a short answer.

- Each project has its own **workspace**, with one backlog ranked in delivery
  order. A workspace can hold several repositories, each with its own branches
  and releases, and every story belongs to one.
- Stories move (Proposed →) Backlog → In progress → In review → Merged →
  Released, where Merged is one column per branch (such as Merged (dev) and
  Merged (main)), Released means the story is in an official release (cut with
  `cut_release`, which records a version and its git tag), and each keeps an
  append-only log. The web board ends at the last Merged column, then Closed;
  released stories are read on the Releases pages, one release at a time (the
  API and MCP board listings still carry them). A story an agent
  adds is Proposed until a person approves it, one story or a whole phase at
  a time.
- Dependencies are explicit, and a story always ranks below what it depends on.
- Stories can be grouped into **phases** (epics with a description and goals).
  "What's next" is the top ready story in the current phase (the first that is
  neither complete nor closed), or the top ready story in the backlog when
  that phase has none.
- A story, idea or phase can carry **attachments**: images and markdown files.
- Agents can **search** stories, ideas and phases by keyword or by meaning,
  to check whether something is already covered before adding it.
- Agents use it through an **MCP server**, people through **web pages** at
  `/`, and scripts through the **HTTP API** (`api/openapi.yaml`). Every
  request needs a token; in a browser you paste it once to sign in. Each phase
  has its own page there, to see what is left and to manage it.

The full design is in [docs/PLAN.md](docs/PLAN.md).

## Running it

You need Docker. Running `make gates` also needs Go, Node (for `npx`) and
Docker on this machine, even when the stack runs on another. The stack is
Backpack, FalkorDB (the store) and Typesense (the search index).

```bash
make up                  # build and start the stack (and a stopped tunnel)
make tunnel              # the same, plus the Cloudflare tunnel (needs CLOUDFLARE_TOKEN)
make down                # stop (data volumes are kept)
make logs                # follow Backpack's log
make forward             # bring a remote stack's ports here over SSH, for a local browser
make token ACTOR=<name>  # issue a token for a person or agent (shown once)
make reindex             # rebuild the search index from the board
make join-preview INTO=<slug> NAME=<name> ACTOR=<who> FROM="a b"  # what joining workspaces would do; writes nothing
make join INTO=<slug> NAME=<name> ACTOR=<who> FROM="a b"          # join workspaces into a new one, search included (preview first)
make join-abort INTO=<slug>                                         # undo an interrupted join
make gates               # gofmt, vet, error check, tests, build, API spec lint
make test                # the tests alone, with databases of their own (never the stack's)
make coverage            # fail when coverage.out is under the minimum (run by make gates)
make lint-errors         # fail on an ignored error in production code (errcheck; run by make gates)
make lint-api            # lint api/openapi.yaml with Redocly (run by make gates; needs Node and npx)
```

For `make up` and `make tunnel`, the optional GitHub and Telegram settings can
also live in a gitignored `.env.deploy` at the repository root instead of being
exported in the caller's shell. From the repository root, provision it with
`(umask 077 && touch .env.deploy && chmod 600 .env.deploy)` — the `umask 077`
keeps the file private from the moment it is created — then add one
`NAME=value` per line, using `BACKPACK_GITHUB_SECRET`, `TELEGRAM_BOT_TOKEN`,
`TELEGRAM_USER_ID` and `BACKPACK_PUBLIC_URL`. It must be a readable regular
file (not a symlink) you own, with no group or other permission bits. Values are read
literally, so no quotes or expansion are needed. Every line but a blank one or
a comment must be exactly `NAME=value` for one of the four names: any other
line — a spaced assignment, an `export` line, an unknown name, or a carriage
return (DOS line endings) — stops `make up` and `make tunnel`, naming the file
and the line number and never printing the line. A variable already set in the
environment takes precedence over the file, even when it is explicitly empty;
an input absent from both is passed to Compose as empty. Before rebuilding,
both check any existing Backpack container and refuse if a setting would go from
nonempty to empty, naming each missing input and where to supply it, without
changing the stack or starting a stopped tunnel. Keep real values in the
environment or `.env.deploy`, never in a tracked file.

The search index is rebuilt from the board at every start, in the background:
the board answers at once, and search comes back one workspace at a time. A
search in the workspace being rebuilt says so; the others answer from the
index they had. The log says `search: index rebuilt` when all are done. The
first start on a new Typesense volume also downloads the small embedding model
search uses for matching by meaning. It runs inside the stack, so nothing
tracked is sent anywhere. If Typesense is down when the board changes, the
change still saves, and Backpack repairs search by itself once Typesense
answers again: a missed item is updated on its own, and a workspace is rebuilt
only when its index is missing or its rebuild failed. `make reindex` is there
for doubt; it is safe at any time, as the running service does the work. A
join asks the running service to rebuild the new workspace's index, and does
it itself only when none runs, before dropping the old ones.

Backpack keeps attachments (images and markdown files on a story, idea or
phase) in its own Docker volume, `backpack-files`, mounted at `/data/files`
(`BACKPACK_FILES_DIR`). The image creates that directory owned by the
service's user, so a fresh volume is writable. Back the volume up together
with FalkorDB's: the board names each file, and the volume holds its bytes.
On the pages, each story, idea and phase has an Attachments section to attach,
view and remove them. Agents attach markdown with `attach_markdown` and read
any attachment with `get_attachment`; an image is uploaded over the HTTP API.

Locally, Backpack answers on `http://127.0.0.1:8780`.

The stack can also run on another machine. Make it a Docker context, for
example `docker context create box --docker "host=ssh://box"`, and set
`BACKPACK_DOCKER_CONTEXT ?= box` in `local.mk` (gitignored, kept for this
checkout; an environment variable of the same name overrides it): every
`make` command then builds and runs the stack there. Its ports stay bound to that machine's
`127.0.0.1`; `make forward` brings them to this machine over SSH, which a
local browser needs.

The tests never use the stack, so they can't write to a live board.
`make test` and `make gates` start an empty FalkorDB and Typesense on this
machine's Docker and remove them afterwards, even when a test fails or you
stop the run. Only the search model is kept between runs, in the Docker volume
`backpack-test-models`. If the tests are pointed at a database that holds
anything but test data, they fail before writing to it.

To reach Backpack from other machines, `make tunnel` starts `cloudflared` with a token-managed Cloudflare
tunnel. It deploys the stack as `make up` does (the same settings and the same
refusal), with the tunnel profile, after checking the public address. In the
Cloudflare dashboard, route the tunnel's public hostname to the
service **HTTP**, URL **`backpack:8780`**. That URL is the Backpack container's
name inside Docker. `localhost` won't work there, because inside the tunnel's
container it means the tunnel itself. Before starting, `make tunnel` checks
the public address in `.backpack.json`: if Backpack already answers there and
the tunnel isn't running on the Docker host being started, it refuses, since
two copies on one tunnel would split requests between two boards.
`make down` stops the tunnel with the rest of the stack, and `make up` starts a
stopped tunnel again after the same check. If the check fails, the stack is up
and only the tunnel stays stopped.

### GitHub webhook (optional)

With `BACKPACK_GITHUB_SECRET` set, GitHub can tell Backpack when a pull
request merges or its checks fail. Stories move to Merged automatically and
failed runs appear in their logs. The jobs stream also reports review changes
to the program that sent the story to review. Unset (the default), the
route is off and answers 404. The secret is a long random string you make up;
set it in the environment where you run `make up` or `make tunnel`, or in
`.env.deploy` for either (mode `0600`), and never commit it. To add the
webhook, in each GitHub repository:

1. Settings, Webhooks, Add webhook.
2. Payload URL: `https://<your Backpack>/v1/workspaces/<workspace slug>/github`.
3. Content type: `application/json`. Secret: the same string.
4. Choose individual events: **Pull requests** and **Workflow runs**, nothing
   else. Save; GitHub's first delivery is a ping that Backpack accepts.

A merged pull request moves every story that is in review with that pull request
link; a failed or timed-out run adds one note to each story in review on that
branch (a story of a repository whose URL is set must match it, or have its
pull request there). Deliveries that match nothing change nothing, and the
server log says why. See `api/openapi.yaml`.

### Questions in Telegram (optional)

A story that needs a person's decision can ask a question (see
`api/openapi.yaml`, `ask_question`), and goes on hold until it is answered.
Without anything below, the person answers on the story's page, or on their
desk (`/desk`), which gathers every open question oldest first. With
Telegram set up, the question also arrives in their Telegram, with a button
for each option; a press, or a reply to the message in their own words,
answers it and the story carries on. The message holds only the story's title,
the question and the choices. Once the question is answered anywhere, the
message is edited to show the answer and loses its buttons. Telegram needs
to reach Backpack, so this works where Backpack has a public https address
(the tunnel above).

1. In Telegram, talk to **@BotFather**, send `/newbot` and follow its two
   questions. It answers with the bot's **token**; treat it like a password.
2. Open a chat with your new bot and send it any message (a bot cannot write
   to someone who has not written first).
3. Find your **numeric user id**: send a message to **@userinfobot**, which
   replies with it. It is a number such as `123456789`, not your username.
4. Set three values in the environment where you run `make up` or `make
   tunnel`, or in `.env.deploy` for either (mode `0600`, one `NAME=value`
   per line), and never commit them: `TELEGRAM_BOT_TOKEN` (step 1),
   `TELEGRAM_USER_ID` (step 3) and `BACKPACK_PUBLIC_URL`, the address Telegram
   reaches Backpack at, such as `https://backpack.example.com` (https only,
   no path).
5. Start Backpack. At start it tells Telegram where to send updates (the
   webhook, with a secret it derives from the token, so there is nothing
   more to set); the log says `telegram: webhook registered`. If Telegram is
   unreachable then, it keeps trying with a growing wait and Backpack serves
   meanwhile.

It is off unless the token and the user id are both set. Once they are, a
missing or malformed `BACKPACK_PUBLIC_URL` stops Backpack at start with a
message naming it. Only you can answer: updates from anyone else, or from a
group the bot was added to, change nothing. A question that could not be sent
(Telegram down) is kept and sent when it is back, or after a restart; it can
always be answered on the story's page. Alarms ride the same setup: with
Telegram set up, each alarm raised on the floor also arrives here once, and
its message is edited to show the alarm cleared. A program that says it
cannot work is one message too, with what is wrong, how to fix each problem and
a **Try again** button; the message is edited as things change and says when
the program is working again. So does chat: a message to
the bot that is not a reply becomes a message in the company conversation,
the bot shows it is typing while the answer is written, and the finished
answer arrives here. Note that conversation content passes through
Telegram's servers.

## Using the pages

Open Backpack's address in a browser (`http://127.0.0.1:8780` locally) and
paste a token from `make token ACTOR=<your name>`. The browser keeps it until
you sign out or the token is revoked. The home page is the floor. At the top,
each story being worked has one panel: what the run is doing now and for how
long, whether it needs you, one progress bar and every attempt below it,
newest first, with its model and why it failed or was refused. A question is answered from
the panel. A run that waits says what for and, when known, until when or when
it tries again, and is not called quiet. The same panel is on the story's
page, and both update as the run goes. A sentence over them says how many runs
are going and what needs you. A story a person paused says so on its panel
and by whom, with **Resume** there, on the floor and on the story's page, and
the sentence counts it ("1 paused by you"). Under the runs, **Queued** lists the stories set to build
automatically that no program has taken, five at most and then how many more:
each says it is next in line in its project, which story it comes after, or
what blocks it, and that no engine is connected when none is. Below are the agents, a desk for each. A desk
shows a story only while the agent is working on it: the job in plain words,
the time on it and its latest line. When the job ends (its last line is a
result or a failure) the agent is free, keeping one line about what it did
last, so with nothing running the whole floor is quiet.
Every page shares one look — the HQ look: a near-black page, desk cards
and one blue accent — whatever the system's light or dark setting is. The
fonts are Inter, Space Grotesk and JetBrains Mono where installed, with a
system stack behind them, so a page renders the same on a machine that
never reaches the internet. The desks update live from the company feed: a line
lands on its desk without a reload, a change on the board re-reads the floor
and refreshes the desks along with the header counts, and the dot turns amber
two minutes into a running job's silence. An alarm shows when an agent goes
silent part-way through a job on a story in progress: it names the agent and
the job, its desk carries it in red, the header counts it, and it clears
itself when a line arrives or the story moves on. Another shows when an
agent loops — a third try at one stage, or the same failure three times in
a row — and clears when the stage changes or the story moves on. A third shows when a stage
overruns — running past three times its usual length, the median over the last twenty
completed stories' summaries — and clears when the stage changes or the story moves on.
A fourth shows when free capacity sits idle: a source that is open and free while none
of its agents holds a story, with a story waiting to be built somewhere, for 5 minutes;
it clears when an agent takes a story or the source stops being free.
A taken story's desk also carries the story's instructions — a nudge, a pause,
a resume or a reassign — what is sent, and the program's answer, done or
refused with its reason, updating live; the program holding the story hears
each one on its jobs stream.
The desk shows Pause while the story runs and Resume once a pause was asked,
taken or not; an asked pause or resume not yet answered says asked, and a
refusal puts the button back. Between steps no desk holds the story, so its
run panel is where it is resumed. Resume pressed on a story that is not paused,
or no longer in progress, changes nothing and says why.
The floor also carries the company conversation: ask Backpack from its side
panel and every question is kept — who asked, what and when — and shown
there live to every page watching the company. The **Ask** button in the floor's
header row opens the panel over the desks; its badge counts the messages that arrived
while it was shut, the conversation is read again on opening so the panel is
never stale, Escape or the close button shuts it again, and whether it was
open is remembered across reloads. On a narrow screen it is a full-width
sheet. A program whose staff includes an agent that answers chat sees the
waiting questions on its jobs feed, and its answer lines are kept in the
conversation and shown live as they are posted. When no program that
answers the chat is connected, the panel says plainly that the message
waits.
With Telegram set up, each raised alarm also reaches you in your Telegram chat once —
the story's title, the agent and what is wrong, the idle alarm naming the program and
its source in place of a title — and its message is edited to show the
alarm cleared.
Above the desks, the header
shows the company pulse — the lines per minute over the last minute — and the
counts: agents at work, stories in flight, things waiting for the owner and
alarms, which update live too. Pressing the alarm count lists the alarms
standing now — who, what and where, each with a link to its story, the
services page or the paused program's banner, or without one when its story
is gone. The waiting count links to the desk
(`/desk`): every open question across the workspaces — answerable there with
the same buttons and free text as a story's page — every phase holding
proposed stories, and every proposed story in no phase, oldest first,
updating live from the company feed.
A services link in the header leads to `/services` (`/payroll`, its old
address, goes there), and says how many services need attention when any do:
those marked "Needs you" or "Not reachable", as counted when the page was
loaded.

The Services and Models pages show one **runner** at a time, a runner being a
program with its own services, switches and limits. A picker at the top names
each one, with a filled dot when it is connected and when it was last seen when
not, and says on a runner you have not picked how many of its services need
attention. The pick is in the address (`?runner=`), so a reload, a press and
the link between the two pages keep it. With no pick, or a name nobody has,
it is the connected runner first by name, or, with none connected, the one that
reported last, and the page says it is not connected. A lone runner is only
named. The floor's link opens a runner with a service that needs attention,
when there is one.

The Services page is a short list of the sources the runner picked reports, with
one of them beside it, the one you choose. A row has a dot and the health in
words, the name, free or paid, how much of the fullest limit is used (no bar
when no limit has been read, or every one has reset) and how many models are on.
Health is one of "Needs you", "Not reachable", "Allowance used up", "Closed",
"Paused", "Working", "On standby" or "Not checked yet" (no reading yet). Those
that need you come first, then by name. The choice is in the address
(`?service=`), so a reload and a press keep it; with none, or a name the runner
does not have, the first is shown. On a screen 760 px wide or less the list
comes first, and tapping a row shows that service alone, with **All services**
to go back. The floor's link, an alarm and the Models page open the service
they are about.

"Working" means the source is reported open and its program is connected now; if
the program is not connected an open source says "Last read" with the age
instead, and every card says how old its reading is. The card of the service
shown also has the source's reason, when the program last reported (one time for
all its sources), free or paid, the agents that use it, and under **Limits** a
bar per window with the share used, the stop, the pace (the share of the window
already gone) and when it resets. A window that has already reset shows the
reading's age instead of a bar that could mislead. The page reloads for the
latest readings; they change only when a program sends them.

A source marked "Needs you" is one the program reports the service turned away
(`refused` in `PUT /v1/programs/sources`: signed out, key rejected, use not
allowed). With Telegram set up, one message then names the program's source and
the reason; it is not repeated while the source stays refused, and the
key-shaped text in the reason is cut before it is kept. Once the cause is
fixed, press **Try again** on its card (one button a service, however many jobs
its models do). The card says the engine was asked until the engine reports
back: the service is either no longer refused, or "Needs you" again with the
button and one new message. The request is kept until then, so an engine that
is not running gets it when it connects. It needs an engine that answers it
(see `try_sources` in `api/openapi.yaml`).

Every service has a **Pause** button, to keep the engine from giving that service
new work until you press **Start**; work already running on it finishes. Only a
signed-in browser can press either. The card says the engine was asked, by whom
and when, until the engine confirms; only then is it marked "Paused" (also on
the Models page), which wins over the other marks, keeps the engine's reason,
and is not counted as needing attention. An engine that is not running is told
when it connects, and one that does not know pausing leaves the card saying
"asked". Before you pause the last unpaused service of a job or an agent, the
card says which. A service the engine stops listing has no card, so it cannot
be started until it is listed again; it stays paused meanwhile. It needs an
engine that answers it (see `paused_sources` in `api/openapi.yaml`).

A card also has a **Remove** button, for a service you don't want. It pauses
the service the same way and moves it to a folded **Removed** list under the
list of services, where it is not counted as needing attention and offers no
limit boxes. **Add back and start** there returns the card and lets the service take
work again, even if it was paused before you removed it. Its limits and other
records are kept. A removed service the engine stops listing is not shown, and
cannot be added back until it is listed again.

Where the engine says which stop it uses for an allowance, its card has a box
for that limit (a whole number from 1 to 100) and a **Save** button, for a
signed-in browser only, and a red handle on the bar with the percentage over it.
Drag the handle, or move it with the arrow keys, and the box follows; type a
number and the handle follows. Nothing is sent until **Save**, and the row says
"Not saved." until then. Without JavaScript there is no handle: the box and
**Save** work the same, and the limit in use stays a red line. With no reading,
or a window already reset, the handle stands on an empty bar. The card shows the
limit in use; after a save it says the engine was asked, until the engine
confirms (the handle stays at what you asked for, the bar's red line moves only
then) or says why it would not (box and handle go back to the limit in use). An
engine that is not running is told when it connects. An engine that sends no
limits leaves the bars with no boxes or handles. A limit once saved can be
changed but not cleared. A legend over the limits names the bars' marks: the
white line is how much of the time has passed, and no new work starts past the
red mark, which is the handle where there is one (the thin red line shows once
the handle is moved away from the limit in use). It needs an engine that answers it
(see `source_limits` in `api/openapi.yaml`).

Each card ends with its service's models, in two columns where there is room:
how many are on, when the program
last asked the service for them, and an **On/Off** switch for each. The models
that are on come first, then those you turned off, then the rest. A card shows
12 and folds the others under **Show all**; a model that is on, or that you
switched, is never folded. A model not yet in use, first listed in the last 7
days before the service was checked, is marked **New**. A service that couldn't
be asked says why and keeps its last list, one with no list to give says its
models are typed in by hand, and a card for a service the program sent no list
for says so, with switches for any models on the scorecard. A removed service's
models are not shown. A program sends the lists with `PUT /v1/programs/models`.

A list can be a week old. **Refresh models**, beside when it was checked, asks
the engine to ask that service now. The card says it is asking until the answer
to that request arrives (reload to see it), and an engine that is not running
gets the request when it connects. A service that couldn't be asked says why. A
card with no list to give has no button. It needs an engine that answers it
(see `refresh_models` in `api/openapi.yaml`): one that sends lists but predates
this leaves the card asking.

A card's switch says whether the engine may use the model at all, for any job
(one job at a time is switched on the Models page, below). It is
for a signed-in browser only; there is no API route or agent tool. A model
nobody has switched is on if the engine uses it and off if it is only listed.
After a press, refused or not, you come back to the switch on its service, with
the whole list open, and it reads "Asked off" or "Asked on", with who and when, until the engine's own
report agrees; an engine that is not connected is sent the choice when it
connects, and one that does not know the switch leaves it saying asked. Work
already running finishes. Before you turn off the last model in use for a job,
the row says which job. A model sold by two services has a switch at each, and
the row says where else it is on. A switched model that leaves its service's
list is marked gone and can still be changed. A choice for a service the
program no longer reports has a row at the end of the list. The switches need an engine
that answers them (see `models_off` and `models_on` in `api/openapi.yaml`);
turning on a model the engine does not already use also waits for the engine to
learn to do so.

At the top of the page, **Add a service** asks the runner picked to add an AI service
that speaks the OpenAI or Anthropic style of API, for a signed-in browser only.
It takes a name, the address (with its version part, such as `/v1`), the type,
the model names one a line, free or paid, and **Only in an emergency** (ticked
for a paid one until you set it). The button is there only when the runner
picked says it can add services, and otherwise the page says it can't yet, even
when another runner could. No key is typed into the page: once added, the service's card
says how to save it on the engine's machine. A line says the engine was asked,
and whether it is still to connect, until the engine answers. An added service
shows as a card; a refused one gives the engine's reason. **Cancel** withdraws
a waiting request and **Dismiss** clears a refused one. A service can't be
edited on the page. It needs an engine that answers it (see `add_sources` in
`api/openapi.yaml`).

A models link beside it leads to `/models`: one grid for the runner picked,
a row for each model that is on, grouped by service, and a column for each job.
Each cell is a switch that says whether the model may do that job, or a dash
where the service can't do it. A model starts on for every job; one the engine
may use but doesn't at that job says **Not used**. A press is for a signed-in
browser only and comes back to the cell, which reads "Asked off" or "Asked on",
with who and when, until the engine's own report agrees; an engine that does
not know these switches leaves it saying asked. The cell of the last model in
use for a job says so before you press. A model off for every job stays in the
grid with its switches, and turning a model off altogether and on again keeps
them. The switches need an engine that answers them (see `models_off_jobs` in
`api/openapi.yaml`). A model just turned on or off altogether says it is
waiting for the engine, and leaves the grid once the engine agrees it is off.
**Results** under each model are folded: at each job, when it is asked (first,
next or last) or its place in the engine's order with the reason, a bar for its
last 10 tries, the average time and the tries in all. Models not used at any
job are folded under **Tried before**. A removed service's models are in
neither, until it is added back; a paused one's stay. A model that can't be asked says so by
its name: "Paused"; "Needs you" when the service turned the engine away, which
leads to the service; "Not reachable" when the program reports it can't get to
the service (`unreachable` in `PUT /v1/programs/sources`); "Allowance used up"
when a window of it is at its stop; or "Closed" for another cause. The
service's own reason is in the model's results, and a job with no place then
says nothing of when it is asked. "Usable" means the answer could be read, not
that it was right; how the order is made is folded under **How is the order
decided?**. With no model on, the page says so and links to Services. A program
sends the scorecard with `PUT /v1/programs/scorecard`, and the page reloads for
the latest.
A link in the header (an icon named "Activity", beside "Projects") leads
to `/activity`: the latest notable events across the workspaces — stories
moving to review or merged, questions asked and answered, program
decisions — newest first, updated live, and the page grows with the list.
When a program reports that it cannot work, a red banner above the desks names
it, says what is wrong and how to fix each problem, and offers **Try again**,
which asks the program to check now. It goes when the program is working again.

Between the header and the desks, a waiting banner appears while any story
you can read holds an open question. It counts them and shows up to three,
the one with the most unfinished stories waiting behind it first ("4 stories
wait behind it"), then the oldest. Each has its title, the agent that asked,
the question in one readable line with the full text one click away, its
options and an "Answer it" link to the question on the desk. Any more are
counted and are on the desk. A story goes from the banner when its question is
answered. The same re-reads that update the counts keep the
banner current without a reload.

Above the desks each running story has a panel. A program that says so on its
work lines gets more in it: a build made of several tasks fills piece by
piece ("Building task 2 of 3", then "Checking everything together"), and hearts
show the tries the current step has left. A program that reports its checks
gets a "Checks" list: what passed, what is failing and why, and what it keeps
failing, first and marked as struggling. Passes read "Not checked yet" once a
new build starts.

Clicking a desk opens its panel — a side drawer docked to the window's right
edge, full height and overlaying the desks (a full-width sheet on phones),
showing the agent's work on its story line by line, newest at the bottom,
earlier lines loading as the panel scrolls up, new lines arriving live as the
agent works — the view stays at the bottom unless you have scrolled up — and
a dropped connection reconnects and fills the gap from the board. It shuts by
the desk toggle, its close button, or Escape: Escape shuts the desk panel when
one is open, and the chat panel only when no desk panel is open. Take back is offered for a story the agent
has taken. Every desk opens, not just one holding a story: a story-less desk
shows the agent — its name, role, model and state — a "Not working a story."
note, and, when it has them, its most recent lines across the stories it still
has open. Those recent lines are a snapshot taken when the page loads, not a
live stream, and a panel upgraded in the browser when the agent takes a story
gains the story link and stage but not its control forms until a full reload,
since the forms are server-rendered only. The projects page is a link away ("Projects" in the header): a
card per workspace the token may use — its current phase and progress, its
stories by column as one bar, what is on hold and why, how many questions
are open — updating live from the company feed. Each workspace has
its board, with where it stands above, and pages for each story, its phases (an
index and a page for each phase), its releases, its ideas and search.
From the pages you can approve or decline proposed stories, re-rank the
backlog (drag a card, or use its arrows), move a story across the board, say
what it is doing, mark it a bug, give it an effort number (1, 2, 3, 5, 8, 13 or
none; the cards, approval lists and story pages show it, and mark an 8 or 13
"should be split"), move it into, between or out of phases, add
to its log, add stories and ideas, and refine or drop ideas. On the phases
pages you create a phase, and on a phase's own page see what is left (with
what blocks each story) and what is done, edit its title, description and
goals, mark goals met, close or reopen it, approve the whole phase once (the
stories shown move to the backlog and are marked to build, and follow-up
stories a program finds while building go ahead inside it, up to a limit; you
can withdraw it), and add stories to it from a
checklist. A closed phase takes no new stories and is skipped when Backpack
picks the current phase. Each story, idea and phase also has an Attachments
section to attach PNG, JPEG, GIF or WebP images and `.md` files (up to 10 MiB),
view them and remove them. Every change is recorded under the token's actor,
and the board's rules apply exactly as they do for agents.

On the board with a mouse, a card can be dragged to the columns it may go to,
which light up while you drag: drop a proposed story in the backlog where it
should rank to approve it, send an in-progress story back to the backlog,
resume a held story, step a story in review back to in progress, or move a
merged story on to the next branch's Merged column (releasing is a separate action, `cut_release`, not a drag). A move that needs details asks for
them in a small prompt before it goes through: a reason to hold or close
(including declining a proposal), a branch to start (and a workaround when the
story is blocked), a pull request link for review, a merge commit for a merge.
Only the reason and the workaround are required. Cancel, Escape or a click
outside leaves the card where it was. Your own moves on the board, by drag,
prompt or arrows, are sent in the background and the board redraws in place
without reloading the page. Dragging does not work on touch
screens; the forms and arrows do.

## Connecting a project

[docs/ADOPTING.md](docs/ADOPTING.md) is written for an AI agent in the
project. The agent creates the workspace, connects the MCP server, adds
`.backpack.json` and the session hook, and tells the project's agents how to
track. It asks the person only for the address, a few choices and a token,
and tells them how to get one. A project that spans several repositories gets
one workspace with each repository's `.backpack.json` naming its repository;
the guide has a section for it. (Workspaces that already exist
separately are joined into one by the person running the board: `make join`.) To set up a new project, point its agent at:

```
https://github.com/lioneljmorrison/backpack/blob/main/docs/ADOPTING.md
```

A project that already uses Backpack is brought up to date by
[docs/UPGRADING.md](docs/UPGRADING.md), organised by version.
