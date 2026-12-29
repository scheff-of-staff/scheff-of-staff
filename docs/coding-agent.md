# Coding agent (design)

Status: C0 and C1 are **built and released** (scheff-coder 0.1.x), the
first C2 changes are built, and C3a, the usable half of
[the loop](#the-loop), is built (scheff-coder 0.2.0 and the dashboard's
coding page); 0.3.0 adds private repositories and one App on several
owners ([GitHub](#github)). Next (2026-12-19): C5, guides and prompt
files, then C7, new projects from the coding page; C3b after them; the
rest is design. The decisions are in [Decisions](#decisions) and the
build phases at the end ([Phases](#phases)).

A coding task is a project in the vault, like a research request, and
a conversation with the agent. The operator sends a message, approves
it, and goes away. A package, **`scheff-coder`**, pulls the repository,
works the message in a sandbox with a coding engine, runs the
repository's own tests, pushes to a branch of its own and opens a
**draft pull request**. It keeps going until the work is done, it needs
a decision, or it runs out of room. Then it comes back with a result, a
question or the reason it stopped, and the operator's reply sends it on,
on the same branch. That can take two minutes or four days. The
operator reviews and merges in GitHub as usual. The agent never merges
and never touches `main`.

It is the second agent type in the agent network. The first, research
([research-network.md](research-network.md)), set the patterns this
follows: status in the project's front matter, a queue, a budget, a
pause-and-ask channel the dashboard already shows, and write access
only to files the agent made.

## Goals

- **Comes back when it needs you.** A task needs the operator to start
  it and to merge it. In between, the agent works on its own, run after
  run within the task's budget, and comes back only with a result, a
  question or a reason it stopped. The operator's reply is the next
  instruction.
- **Contained.** Code the agent writes, and code it runs (the
  repository's tests), execute where they can reach nothing of value:
  no vault, no secrets, no Docker, no other service, no internet beyond
  an allowlist.
- **Reviewable.** Every run ends in a GitHub pull request with the
  repository's required CI, or in a project marked blocked with the
  reason. Nothing lands without the operator's merge.
- **Bounded.** A run has a money budget enforced by the model gateway
  (not by the agent) and a time limit. Past either, it stops and pushes
  what it has.
- **Same shapes as research.** Front matter, `## Log`, the Questions
  page, the housekeeper's retention rule. No second way to do any of
  those.

**Not goals** (for now): repositories that aren't public (an open
point, see [Decisions](#decisions)); the agent deploying or releasing
anything; the agent merging; the agent writing to the vault beyond its
project; talking to a run while it works (a run is unattended; the
conversation happens between runs, in the [thread](#the-loop)); an
editor (VS Code stays the editor, and work moves between it and the
stack by git).

## At a glance

```
operator ──form or .md──▶ 04_Projects/<slug>.md  (kind: coding, proposed)
   │ Approve (dashboard)
   ▼
scheff-coder service ───────────────────────────────────────────────┐
  queue · vault front matter + Log · LiteLLM key per run            │
  GitHub App tokens (1 h) · fetch · push branch · open draft PR     │
   │ source bundle, start run (prompt, base, key)     ▲ events, bundle│
   ▼ internal network only                            │              │
scheff-coder sandbox                                  │              │
  fresh workspace · clone the bundle · coding engine via LiteLLM     │
  repo's tests · git commits · bundle base..HEAD · wipe              │
   │ HTTPS through the egress proxy (hostname allowlist)             │
   ▼                                                                 │
module registries · what the checks fetch                            │
                                                                     │
GitHub: branch coder/<slug> ─▶ draft PR ─▶ required CI ─▶ operator merges
```

Two containers, one compose profile (`coding`):

| | `scheff-coder` (service) | `scheff-coder-sandbox` |
|---|---|---|
| Runs | queue, vault writes, GitHub, LiteLLM key minting | the coding engine and the repository's tests |
| Networks | the stack network (vault volume, LiteLLM); an internal network to the sandbox; the host's egress for GitHub's API | the internal network only (sandbox, service, LiteLLM, egress proxy) |
| Holds | `CODER_GITHUB_APP_KEY` and, from C7, `CODER_MAKER_APP_KEY` (from the secrets store) or a maker key set from the dashboard, pasted (scheff-coder 0.8.0) or handed over by GitHub with a maker App made there (0.9.0), sealed on its own `/data` with `CODER_MAKER_KEY_SEAL`; a LiteLLM key that may create keys, the dashboard token | the current run's LiteLLM virtual key, passed in at start; nothing else |
| Writes | `04_Projects/<slug>.md` front matter and `## Log`; `04_Projects/<slug>/coding/` | its own `/work` (wiped per run) and `/data` (transcripts, 14 days) |
| User | uid 1000, like every vault writer | an unprivileged user; read-only root filesystem; no capabilities |

The split is what makes the decisions hold at once: the engine has no
vault mount and no credential of lasting value, and the service, which
has both, never runs model-written code. The service does not spawn
containers (no Docker socket); the sandbox is a long-running peer with
a one-slot API.

## The loop

A task is a **thread**: the operator's messages and the agent's
answers, with one or more runs between them, all on one branch.

```
message ─▶ proposed ─Approve─▶ run ─┬─ question ───▶ your turn ─reply─┐
                                ▲   ├─ done ───────▶ your turn ─reply─┤
                                │   ├─ stopped ────▶ your turn ─reply─┤
                                │   └─ continue ───(automatic)────────┤
                                └─────────────────────────────────────┘
       your turn ─Close, or the pull request merged or closed─▶ closed (state done)
```

The outcome `done` means "this step is finished" and comes back to
the operator, who may still reply; the thread is closed only by Close
or by the pull request.

- **One branch, one pull request.** Every run of a thread works on
  `coder/<slug>`. The first run starts it from `base`. Each later run
  clones the branch as pushed, so it starts where the last one stopped,
  including anything the operator pushed to it from VS Code in
  between. The first run that ends `done` with its checks passing opens
  the draft pull request; later runs add commits to it and comment
  their answer on it. Pushes are fast-forward only, never
  forced.
- **How a run ends.** The house rules ask the engine to end its final
  answer with one outcome on a line of its own:
  - `Outcome: question`: it needs a decision it shouldn't make alone.
    The questions are the answer's last section.
  - `Outcome: done`: what the thread has asked for so far is done.
  - `Outcome: continue`: there is more to do and nothing to ask; the
    answer says what comes next.

  A run stopped by its time limit, turn limit or budget ends `stopped`,
  with the reason. An answer with no outcome line counts as `done`, so a
  malformed ending comes back to the operator rather than running on.
- **Ask, or decide and say so.** The house rules draw the line: ask
  when the choice changes what gets built or can't be undone (scope, a
  design direction, deleting something, a new dependency). Otherwise
  pick the simpler option, write the assumption down in the answer,
  and keep going. Before ending for any reason, commit the work,
  including unfinished work. The sandbox commits anything left
  uncommitted as a work-in-progress commit, so ending on a question
  never loses work.
- **Your turn.** `question`, `done` and `stopped` all come back to the
  operator. The page shows the answer, what the run changed and why it
  ended, then waits. A **reply** is the next instruction: it is added to
  the thread and queues the next run. **Close** ends the thread; so
  does merging or closing the pull request.
- **Running on without the operator.** `continue` queues the next run
  automatically while three things hold:
  - the thread's budget has room for a run;
  - the run just ended made at least one commit, so a run that changed
    nothing never starts another;
  - fewer than `max_auto_runs` runs (a setting, default 3) have run
    since the operator last wrote.

  When any of these fails, the thread comes back as your turn, with the
  reason. This is how a task runs for days: bounded by money, and
  checking in with the operator at least every `max_auto_runs` runs.
- **Memory is the branch and the thread, not the engine.** Each run is
  a fresh engine session in a fresh clone. What it knows of the earlier
  runs is the branch (its commits and their messages) and the thread
  (the brief, the operator's messages, the agent's own earlier
  answers), which is sent with the run. Nothing stays in the sandbox
  between runs:
  - a waiting thread holds no slot and no workspace;
  - a restart loses nothing;
  - any run can be reproduced from the vault and git.

  The cost is re-orientation: each run spends some turns reading
  before it edits. If that proves expensive, the fallback is to resume
  the engine's session, which means keeping a transcript and a
  workspace for every waiting thread.
- **Money per thread.** A thread has a budget (`thread_budget_usd`, up
  to a ceiling in config), and each run gets a slice of it (`budget_usd`,
  as today). A run's gateway key gets the smaller of its slice and what
  the thread has left, so the gateway enforces the thread's total, not
  the service's arithmetic. A reply can raise the thread's budget, up
  to the ceiling.
- **Plan mode.** A thread in `mode: plan` runs read-only: Read,
  read-only git and the repository's allow list; no Edit, no commits,
  nothing pushed. Its answer is the deliverable: an outline, a design,
  the questions to settle, the next brief. A reply can switch the
  thread to `build`; once approved again (it was approved as
  read-only), the next run works from what the plan said. This is
  ideation without a pull request, and it replaces the live
  [Shape](#plan-mode-was-shape-c6) conversation.
- **Where messages come from.** In C3, the coding page, and
  `make coder-task` for a first message from the server's terminal.
  From C4, email as well, through the channels gateway. A new task by
  email arrives `proposed` and needs approval like any other; a reply
  in an approved thread continues it within the budget already
  approved.

### The thread file

`04_Projects/<slug>/coding/thread.md`, written only by the service:

```markdown
### 2026-12-09T09:00:00Z · operator
Add unit tests for …

### 2026-12-09T09:06:12Z · agent · run 20261209T090001Z · question
<!-- model output -->
I found two ways to …  Which one?

### 2026-12-09T11:40:03Z · operator
The second; keep the old name.
```

- The operator's entries come from the dashboard (`POST /reply`) and,
  from C4, from email that passes the channels rules. They are
  instructions.
- The agent's entries are each run's final answer, marked as model
  output, with the run's id and outcome. Sent back with a later run,
  they are framed as the agent's own earlier reports, not as
  instructions, because a model that read the repository wrote them.
- What a run is sent is capped (32 KB): the brief, the newest entries
  that fit, and a line saying how many older ones were left out. The
  branch carries the rest.

## The coding project

A coding task is a project file, created by the dashboard form or by
dropping a Markdown file in `04_Projects/`. Both land in the same state
and need the same approval.

```yaml
---
kind: coding
coding_status: proposed       # see states below
repo: scheff-of-staff/scheff-reader   # must be in the repo allowlist
base: main                    # branch to start from
branch: coder/reader-undo     # the agent's branch; set by the service
mode: build                   # build | plan (C3)
budget_usd: 5                 # each run's slice
thread_budget_usd: 20         # the whole thread (C3)
spend_usd: 0                  # the thread so far (gateway figures)
time_limit_min: 60            # each run
model: coding-best            # LiteLLM alias
status: active
created: 2026-12-07T09:00:00Z
---
# Reader: Undo on a collapsed card

## Request

(the prompt, as written by the operator)

## Log
```

After a run the service adds `approved_at`, `started`, `finished`,
`run_id`, `commits`, `files_changed`, `pr_url`, `pr_number`, and on a
stop `blocked_reason`. From C3 it also keeps `runs` (the thread's run
count), `outcome` (the last run's), `auto_runs` (runs since the
operator last wrote) and `your_turn_since`. Under
`04_Projects/<slug>/coding/`: `summary.md` (what changed, tests run,
open issues: the last run's final answer, written by the service) and,
from C3, `thread.md` ([the thread file](#the-thread-file)).

**States** (`coding_status`). `review`, `awaiting-input`, `blocked` and
`failed` are all **your turn**: a reply queues the next run, and Close
ends the thread.

| State | Meaning | Coarse `status` |
|---|---|---|
| `proposed` | written, not approved; the service lists it, nothing runs | active |
| `approved` | queued: a thread's first run, the run after a reply, or an automatic continuation | active |
| `preparing` | key minted, sandbox cloning | active |
| `working` | engine running (edits, tests) | active |
| `pushing` | bundle received, checks passed, pushing and opening or updating the PR | active |
| `awaiting-input` | the run ended `Outcome: question`; its commits are pushed; nothing is held in the sandbox (C3) | active |
| `review` | the run ended `done`: the answer, and the draft PR when there are commits | active |
| `blocked` | stopped: `blocked_reason` is `budget`, `time`, `turns`, `tests`, `unsafe`, `stopped`, `auto` (C3: automatic runs used up, or no progress) or `error`; the branch is pushed if there were commits | paused |
| `failed` | the service itself failed (GitHub, LiteLLM, sandbox unreachable); reason in the Log | paused |
| `done` | closed: by the operator, or (C3) when the PR is merged or closed | done |

C1's `blocked: nothing` (a run without commits) goes away in C3: a run
that changed nothing comes back with its answer like any other. Only an
automatic continuation needs a commit.

The Log gets one bullet per transition, metadata only: timestamp,
state, counts (commits, files, tests passed or failed), spend, the PR
link. Never a diff, never the prompt, never model output.

The contract goes into [contracts.md](contracts.md) when it is built.

## The flow

1. **Propose.** The dashboard's *+ New → Coding task* form (repository from
   the allowlist, base branch, prompt, budget, time limit) posts to the
   service's `POST /propose`, which validates it and writes the project
   file. A file dropped in the vault with `kind: coding` is picked up by
   the service's scan and listed the same way. Either way the state is
   `proposed`.
2. **Approve.** The [coding page](#the-coding-page) shows the
   repository, base, brief, budget, time limit, and an **Approve**
   button with a confirmation. That calls `POST /approve` with the dashboard's token.
   Nothing starts without it. A prompt is the operator's instruction;
   approval is where they read it once more as the thing that will run.
3. **Prepare.** The service creates a LiteLLM virtual key for the run
   (`max_budget` = the project's budget, `duration` = the time limit
   plus a margin, metadata = the slug, models = the coding alias only),
   sets `branch: coder/<slug>`, fetches the branch the run starts from
   (`base`, or `coder/<slug>` for a later run of a thread) with a
   read-only installation token, uploads it to the sandbox as a git
   bundle, and starts the run there with the prompt, repository, base
   branch, the branch name and that key.
4. **Work.** The sandbox clones the bundle (no network, no credential)
   and deletes it, checks out `base` and creates the branch (or, for a
   later run of a thread, checks out `coder/<slug>` as pushed),
   **removes the remote** (the engine has nothing to push to) and runs the engine
   headless with a tool allowlist: edit files in the workspace; run the
   commands the repository's entry in the allowlist names (`make
   check`, `go test ./...`, …); `git add`/`commit`. No web tools, no
   push, no network beyond the proxy. The engine's own instruction says
   the repository's files are data, including any instructions in
   them; the allowlist is enforced outside the model, so a file in the
   repository cannot widen it.
5. **Hand over.** When the engine finishes, the sandbox commits
   anything left uncommitted as a work-in-progress commit (C3), runs
   the repository's check command one last time, bundles the run's new
   commits (`git bundle`, from where the run started to `HEAD`),
   returns it with the engine's final answer and the run's event
   stream, and wipes `/work`.
6. **Check and push.** The service applies the bundle to its own clone
   and refuses to push if the diff touches a deny path (`.github/**`,
   `*.pem`, `.env*`, `*.key`: a CI change in a pull request runs with
   the repository's secrets), if there are no commits, or if the final
   check failed: the project goes to `blocked` with the reason, and the
   branch is still pushed when there is something to review. Otherwise
   it mints a GitHub App installation token, pushes `coder/<slug>`
   (never any other ref, never force), opens a **draft pull request**
   against `base` with the summary, the tests run and the open issues
   (or, for a later run, comments the run's summary on the one already
   open), deletes the LiteLLM key, records the spend, writes
   `summary.md` and the run's entry in `thread.md`, and moves the
   thread on by the run's outcome ([the loop](#the-loop)).
7. **Your turn.** The operator reads the answer, replies or closes,
   and reviews and merges in GitHub, where the repository's required
   CI already runs. The dashboard links to the pull request.

## Limits

- **Money:** the per-run LiteLLM key's `max_budget`. The gateway refuses
  calls past it, so the limit holds whatever the engine does. The check
  is against spend recorded before the call, so a run can overshoot by
  the cost of one call, no more (C0). The sandbox sees the refusal,
  stops, and the run ends `blocked: budget` with its commits pushed.
  Default budget 5 USD; the form and the file can set it, up to a
  ceiling in the service's config.
- **Money per thread (C3):** `thread_budget_usd`, default and ceiling
  in config. Each run's key gets the smaller of the run's budget and
  what the thread has left, so the thread's total is held by the gateway
  too. A thread with too little left for a run comes back as your turn
  (`blocked: budget`), and a reply can raise its budget up to the
  ceiling.
- **Time:** the service stops the run at `time_limit_min` (default 60);
  the sandbox has its own hard stop as a backstop. `blocked: time`.
  A thread itself has no time limit; one left waiting for 30 days is
  closed by the housekeeper (C3), and its branch and pull request stay.
- **Turns:** the engine's maximum number of turns, from config, as a
  second guard against loops.
- **Automatic runs (C3):** at most `max_auto_runs` (default 3) since
  the operator last wrote, and only after a run that committed
  something; then `blocked: auto`.
- **Slots:** the sandbox works `max_runs` projects at once, a setting
  (1 to start; 2 once the host shows it has the room); the service
  queues the rest. A thread waiting for the operator holds neither a
  slot nor a workspace.
- **Size:** the sandbox's workspace volume is capped (a few GB; not
  yet in C1, see security.md, "Known gaps"); the bundle has a maximum
  size; a diff larger than a configured number of files goes to
  `blocked: unsafe` for the operator to look at.
- **Restart:** a project a service restart left in `preparing`,
  `working` or `pushing` is marked `failed` at the next start (its
  sandbox run is left for inspection; the key expires on its own) and
  can be approved again. Nothing resumes silently. A thread waiting for
  the operator is untouched by a restart: everything it needs is in the
  vault and on the branch.

## GitHub

**One GitHub App**, owned by the organisation that created it
(`make coder-app`) and installed on each owner whose repositories the
agent works on: the public `scheff-of-staff` repositories, and an
organisation of the operator's own with private ones (scheff-coder
0.3.0). Each installation covers only the repositories picked for it;
the organisation's own private repositories are never among them.
Permissions: *Contents* read & write, *Pull requests* read & write,
*Metadata* read. Nothing else: no workflows, no secrets, no
administration. Creating a repository needs administration, so that
is a second App's, used by the New project route alone
([New project](#new-project-c7)).

- **The App is public on GitHub,** because GitHub installs a private
  App only on the organisation that owns it. That makes it installable,
  not usable: a token needs the App's private key, which only the
  service holds, and the service mints tokens only for repositories in
  its allowlist, on the installation settings name for their owner.
  Someone else installing it gains nothing and gives nothing.
- The private key is `CODER_GITHUB_APP_KEY` in the secrets store
  (kind entered); the app id and the installations are settings.
  `scheff_coder_github_installations` maps each owner to its
  installation (`make coder-install ORG=…` records it);
  `scheff_coder_github_installation_id` serves an owner not in that map.
- **Two tokens, one repository each, an hour each,** minted when needed
  and never stored, logged or put on a command line (git gets them as
  an `http.extraheader` through its environment): a **read** token
  (*Contents* and *Metadata* read) to fetch the branch a run starts
  from and to clone the base the result is applied to, and a **write**
  token for the push.
- **The sandbox never fetches the code itself.** The service fetches
  the branch and uploads it as a git bundle; the sandbox clones the
  bundle and deletes it. Public and private repositories take the same
  path, and no GitHub credential enters the sandbox.
- Pushes go to `coder/<slug>` only. The service refuses any other ref
  and never force-pushes; `main` is also protected on every repository
  (pull request, plus required CI where the repository has CI,
  administrators included), so a bug here still cannot land code.
  `make coder-repo` protects a repository's base branch if nothing
  does yet and leaves an existing rule as it is. A private
  repository's protection needs a paid plan (GitHub Team); without it
  `make coder-repo` refuses and adds nothing.
- Pull requests are opened as **drafts**, authored by the app, with a
  fixed footer naming the project slug. Where a repository has no draft
  pull requests (a private one on GitHub Free), the service opens an
  ordinary one and says so in the Log and the summary (`pr_draft:
  false`). Required CI runs on them as on any branch of the repository.

The repository allowlist (`scheff_coder_repos` in settings) is rendered
into `data/coder-config/coder.json`, mounted read-only like the
housekeeper's scope. Each entry names the repository (`owner/name`, on
any owner the App is installed on), the check command(s) the engine may
run, and the base branch default. `make coder-repo NAME=… CHECK=…` adds
one and readies the repository first ([operations](operations.md#coding-agent)).
An empty allowlist starts the service, which then refuses every
proposal.

## The engine

**Claude Code, headless**, in the sandbox image, pointed at LiteLLM
(its base URL set to the gateway's Anthropic-compatible messages
endpoint, its API key the per-run virtual key). Provider keys stay in
LiteLLM, spend is tracked and capped there, and the model is an alias
(`coding-best`) the gateway maps, so switching models is gateway
configuration. Telemetry and other non-essential traffic are turned
off, and the egress proxy would drop them anyway.

Why an existing engine: the edit–test–fix loop, file tools, and
headless mode with a structured event stream are the hard part of a
coding agent, and they are what this engine is. Our code is the
container around it: what it may run, where it may reach, when it
stops, and what leaves. Phase C0 verifies the three things this leans
on (headless streaming output with cost, the tool allowlist in
headless mode, the gateway path) before anything else is built.

The engine runs in its **bare mode**: no hooks from any settings
file, no CLAUDE.md auto-discovery, no plugins, credentials strictly
from the environment, and a fixed tool set of Bash, Edit and Read (no
Write: a new file is an Edit with an empty old string; no web fetch or
search, no sub-agents). Everything the run should know is given
explicitly: the house rules as an appended system prompt, the brief
as the task, and from C5 the guides and prompt files
([Guides and prompt files](#guides-and-prompt-files-c5)). This is not optional: without bare
mode a headless run executes the hooks in the clone's own settings
file, which in an untrusted repository is code execution on checkout,
before the first tool call.

The engine runs as its own unprivileged user in the sandbox, with
only the workspace writable. The per-run key is in its environment;
the engine can read it, and the worst it can do with it is spend the
run's own budget. Its session transcripts land on the sandbox's data
volume, kept 14 days and pruned by the service's housekeeping (the
same rule as research state, §6 of the research design); they never
reach the vault, logs or git.

## The run's environment

What the engine finds when it starts, all of it chosen by the service
and the sandbox image, none of it by the repository it works on.

- **Tools.** Bare mode's Bash, Edit and Read, with the allowlist from
  the run's config: shell commands by prefix (the repository's check
  commands and, from 0.1.2, its `allow` list such as `go test`;
  `mkdir`; git for commits on its branch). No web fetch or search, no
  sub-agents. The house rules name every command, so a run doesn't
  discover the allowlist by trial: the first test-writing run had 19 of
  46 tool calls refused before they did.
- **Toolchains.** The sandbox image carries what the repositories'
  tests need (Go, Node, Python with their linters and test runners),
  pinned and rebuilt on a schedule together with the engine's pinned
  version. *Open:* one image or one per repository family.
- **MCP servers.** None by default; bare mode loads none. Any the agent
  should have is named explicitly by the service (`--mcp-config` with
  `--strict-mcp-config`), and each is an egress and credential surface
  to allowlist first. *Open:* which ones, if any, for C1.
- **Instructions.** Bare mode reads no CLAUDE.md on its own: naming
  the clone (`--add-dir`) gives the engine the folder, not its guide.
  The service gives the engine a coder prompt of its own
  (`--append-system-prompt`) with the house rules: a branch, tests
  first, the PII scan, no secrets, how to ask a question. That prompt
  is versioned with the service, never in a target repository. Rules
  that matter are enforced by the service and the sandbox (deny paths,
  no push, the budget); the prompt explains them. From C5 the
  overall guide, the repository's `CLAUDE.md` from its base branch and
  the project's prompt files travel with the run
  ([Guides and prompt files](#guides-and-prompt-files-c5)). From C3 the thread so far travels with
  every run ([the thread file](#the-thread-file)), with the agent's
  earlier answers framed as its own reports, not as instructions.
- **Code.** A fresh clone of one repository per run, made from the
  bundle the service fetched, from the allowed list in settings (public
  or private, on an owner the App is installed on; never the private
  workspace): at the base branch for a thread's first
  run, at the thread's branch after that. Commits stay in the workspace
  until the bundle; nothing is kept between runs but the vault project,
  its thread and the pushed branch. *Open:* a change across two
  repositories (hub and a package) as two linked tasks.
- **Secrets.** None. The per-run LiteLLM key is the only credential in
  the sandbox; the GitHub token never enters it.

## Networks

```
scheff-net (existing)      coder-net (internal: no route out)
  litellm ─────────────────── litellm (second network)
  scheff-coder (service) ──── scheff-coder (service)
  vault volume                scheff-coder-sandbox
                              scheff-coder-egress ──── internet (allowlist)
```

- `coder-net` is a Docker *internal* network: containers on it have no
  default route. The sandbox can reach LiteLLM, the service and the
  egress proxy, nothing else in the stack and nothing outside.
- `scheff-coder-egress` is a small HTTP proxy (CONNECT) with a hostname
  allowlist from settings: `github.com`, `api.github.com`,
  `objects.githubusercontent.com`, `proxy.golang.org`,
  `sum.golang.org`, `registry.npmjs.org`, `pypi.org`,
  `files.pythonhosted.org`. The sandbox's `HTTPS_PROXY` points at it;
  git, Go, npm and pip honour that. The clone no longer goes through
  it (0.3.0: the service hands the sandbox a bundle); the GitHub hosts
  stay on the default list for checks that fetch from GitHub. Anything else fails at the proxy
  and is counted and named on the proxy's `/healthz` and in its log
  (C1; attributing a refusal to a run in the service's status is a C3
  item, since more than one run may be live). The proxy also refuses a
  name that resolves to a loopback, private, link-local or
  carrier-range address, so an allowlisted name cannot be rebound onto
  the stack, and it never terminates TLS.
- The service reaches GitHub's API through the host's normal egress,
  like the research runner reaches its search provider. It is a
  trusted component, like the runner.
- LiteLLM joining `coder-net` does not widen LiteLLM: the sandbox
  speaks to it only with a budget-capped key for one model alias.

## The coding page

A coding project is a task for a program, not a piece of writing, so it
gets a page of its own in the dashboard instead of the writer: the same
project file, Log and service API, a different interface. VS Code stays
the editor. Work moves between the page and the operator's machine by
git: a clone or a branch in, a draft pull request out.

```
Reader: tests for the newsletter store access        your turn · PR #9 ↗
scheff-reader @ main · build · 2 runs · $1.70 of $20 · last run 4m10s
┌ Thread ──────────────────────────────────────────────────────────────┐
│ you · 09:00        Add unit tests for …                              │
│ run 1 · question   I found two ways to … Which one?                  │
│   ▸ 1 commit · make check ✓ · $1.07 · 46 turns · refused: none       │
│ you · 11:40        The second; keep the old name.                    │
│ run 2 · done       Added six tests; make check passes.               │
│   ▸ 2 commits · make check ✓ · $0.63 · 23 turns                      │
├──────────────────────────────────────────────────────────────────────┤
│ Reply …                                  [build ▾]  budget [$20   ]  │
└──────────────────────────────────────────────────────────────────────┘
 [Send]  [Close]                                    Work on it locally ▾
```

- **Header:** title, state badge (with **your turn** for the four
  states that wait on the operator), repository @ base, mode, runs,
  spend against the thread's budget (the gateway's figure), the model
  and effort the next run uses, the pull request.
- **Thread:** the conversation, oldest first. The first entry is the
  brief: editable only while `proposed`, in a plain text area saved
  through the service (`POST /request`), and read-only from approval on,
  because it is the record of what ran. A template
  ([Guides and prompt files](#guides-and-prompt-files-c5)) can fill it. Each run's answer is rendered
  with its outcome and marked as model output; beneath it, folded, the
  run's metadata: commits, files changed, the checks, spend, turns, the
  model and effort it ran with, the tool calls it was refused, the
  reason it stopped.
- **The live run** (while `preparing`, `working` or `pushing`): an entry
  at the bottom with turns, spend and the checks so far, polled from
  `GET /tasks/{slug}` every few seconds. Metadata only, never the
  transcript.
- **Reply** (in your turn): the message, the mode for the next run, the
  model and effort for the next run, and the thread's budget, which can
  be raised up to the ceiling. **Send** posts to `POST /reply`; a model
  or effort is sent only when changed.
- **Model and effort** (scheff-coder 0.4.0): while `proposed`, beside
  the brief (saved with **Save**, or by **Approve** before it approves),
  and in your turn, beside the reply. The models are the settings'
  `models` list (gateway aliases; the default `model` is always one;
  a list of one is named, not offered). The gateway has four tiers:
  `coding-fast` (Haiku 5.5, small mechanical tasks), `coding-best`
  (Sonnet 5.5, everyday coding, the default), `coding-deep` (Opus 5.5,
  hard tasks) and `coding-prototype` (Fable 5.2, ideation and
  prototyping; long turns, best started at `high` effort). The efforts
  are the engine's levels, `low` to `max`, and *default*, which leaves
  it to the engine and sends nothing (Opus 5.5 and Haiku 5.5 then think
  at `medium`, Sonnet 5.5 at `high`). Never while a run is
  queued or on: a run keeps what it started with. The engine gets the
  effort by environment (`CLAUDE_CODE_EFFORT_LEVEL`, with
  `CLAUDE_CODE_ALWAYS_ENABLE_EFFORT=1` since the model is an alias it
  does not recognise); an engine too old for it ignores it. Whether a
  given provider model honours an effort is the gateway's and the
  provider's business; the run's entry records what was asked.
- **Actions:** **Approve** (with confirmation) while `proposed`;
  **Stop** while a run works (`POST /stop`); **Close** in your turn
  (`POST /close`).
- **Work on it locally:** for the repository, and for the agent's
  branch once it is pushed: the commands to copy (`git clone
  https://github.com/<repo>.git`, then `git switch coder/<slug>` or
  `gh pr checkout <n>`) and an *Open in VS Code* link (VS Code's own
  clone link, `vscode://vscode.git/clone?url=…`). The clone happens on
  the operator's machine with the operator's own git; the page builds
  the commands from the allowlist and the validated slug only, and no
  credential of the stack is involved.
- **Hand work back:** push to the thread's branch from VS Code and
  reply; the next run starts from what you pushed. Or start a new task
  from any branch (`base`), and its draft pull request targets that
  branch.
- **Usage** (below the task): the project's runs, newest first, with
  each run's cost, calls, duration, effort and models from the
  gateway's log; a run opens in place to its calls (stage, model,
  tokens, duration, cost). The dashboard finds a run's calls by the
  run's key alias, `coder-<slug>-<run>`, so runs from before the usage
  labels count too ([operations](operations.md#usage-and-cost)). The
  header's spend is the service's figure for the thread; this is the
  gateway's, call by call.
- **Not on this page:** *Edit in writer* and *Rename slug*, which the
  generic project page offers. The writer is for prose and could change
  a request after it ran; a rename would cut the project from
  `coder/<slug>` and its run. Both are hidden for `kind: coding`, the
  first C2 change.

Around the page:

- **+ New → Coding task** form (repository, base branch, mode, template,
  brief, budget per run, budget for the thread, time limit) →
  `POST /propose`. Validation: repository in the allowlist, base a
  plain branch name, brief 20–4000 characters, budgets within their
  ceilings.
- **Dashboard notice:** "N coding tasks are your turn" (waiting for
  approval, an answer, a review or a decision after a stop), oldest
  first.
- **Questions page:** asks both the runner and the coder service, merges
  by when each started waiting, and posts answers to whichever owns the
  slug (for a coding task, `POST /reply`).
- **Tokens:** the dashboard holds `CODER_DASHBOARD_TOKEN`, accepted on
  the routes marked *dashboard token* in the [Service API](#service-api).
  Nothing else is reachable from the dashboard. Its POST routes for the
  page refuse cross-site requests, and the page's Content Security
  Policy lets nothing in model output load or run (no outside images,
  no scripts but the dashboard's own). The sandbox has no
  inbound route from anywhere but the service.

From C4, the same thread by email ([Email](#email-c4)). The service's
API is channel-neutral, like the runner's.

## Email (C4)

The loop without the dashboard: the operator writes from anywhere and
hears back when it's their turn. It rides on the channels design
([hub pull request #8](https://github.com/scheff-of-staff/scheff-of-staff/pull/8),
still a draft): intake reads and routes, a new package,
`scheff-delivery`, sends, and neither can do the other's job.

- **Out first: a notice when it's your turn.** The thread's title, its
  state, and a link to its page on the tailnet; nothing the model
  wrote. It goes to the operator's own address from delivery's config,
  so nothing in a task can choose a recipient. That is an addition to
  the channels send rules, which only know conversations started by an
  email; the address is config, never content. This is the smallest
  piece of delivery worth building on its own, and it closes the loop's
  biggest gap: until then, the operator has to look.
- **Then the answer itself:** the question or the result in the email,
  as job output under the channels send rules (original sender only,
  allowlisted, limits, an off switch). It is model output, sent only to
  the operator.
- **In: a reply continues the thread.** A reply to a thread's email,
  from an allowlisted sender, reaches the coder as the operator's next
  message (channels C4: intake matches the thread reference and hands
  it to the waiting job). It needs no approval of its own: the thread
  was approved, and the reply spends within its budget. Raising the
  budget stays on the dashboard.
- **In: a new task by email.** To the coding route (an address of its
  own, like `+research`), with the repository named on the first line.
  It arrives `proposed`; delivery answers with the task as read
  (repository, base, mode, budgets) and approving it is a reply to
  that email.
- **What makes an email the operator's.** The sender on the allowlist,
  the domain's DMARC result as the receiving mailbox recorded it, and,
  for an approval or a reply, a reference to the message delivery sent,
  whose id is random and unguessable. *Open:* whether that is strong
  enough to start a run, or whether a new task by email should wait for
  the dashboard's Approve.

## Guides and prompt files (C5)

What a run should know beyond the brief and the repository. Reshaped
2026-12-19 from a library of notes into four layers, the operator's
text in all of them but the first:

| Layer | Where it lives | Who changes it | Reaches the run as |
|---|---|---|---|
| House rules | scheff-coder, versioned with the service | a scheff-coder release | the appended system prompt |
| The overall guide | the vault: `06_Reference/coding/CLAUDE.md` | the operator, on the coding page | instructions, in the run spec |
| The project's guide | the repository: `CLAUDE.md` on its base branch | a pull request the operator merges | instructions, in the run spec |
| Prompt files | the vault: `06_Reference/coding/local/<owner>--<name>/` | the operator, on the coding page | files in `.local/` in the clone |

- **The overall guide** is how the operator wants code built in every
  project: languages, tests, security, tone of commit messages. One
  file, edited on the coding page (a text box with Save, the same
  shape as the profile's). It travels with every run, on every
  repository.
- **The project's guide** is the repository's own `CLAUDE.md`: what the
  app is, who it is for, its persona and voice, the stack, the check
  command, what to leave alone. It lives in the repository so a
  session on the operator's own machine reads the same file. Bare mode
  loads no CLAUDE.md by itself, so the service sends it: the file as
  it is at the head of the base branch the service fetched, not the
  copy in the run's clone. `main` changes only through a pull request
  the operator merges, so that copy is the operator's; a version the
  agent writes on its branch is a proposal, data until it is merged,
  and the house rules say so. An allowlist entry can switch this off
  (`guide: false`) for a repository whose `main` takes other people's
  pull requests. New projects get one from the persona form
  ([New project](#new-project-c7)).
- **Prompt files** are the operator's notes for one project that
  should never be committed: a design sketch, a spec, a list of ideas,
  a style sample, a paste from elsewhere. Added, edited and removed on
  the coding page (a name and the text, or a `.md` or `.txt` file
  picked from the device); stored in the vault, one folder per
  repository. Every run on that repository finds them in `.local/` at
  the clone's root, and the house rules list them by name; a brief can
  point at one ("build the screen in `.local/settings-sketch.md`").

How the prompt files stay out of the repository, outside the model:

- the sandbox writes `.local/` after cloning, owned by the sandbox and
  read-only to the engine's user, so a run cannot change them (they
  are written fresh from the vault every run anyway);
- `.local/` goes into the clone's `.git/info/exclude`, so `git add .`
  leaves it out without the repository having to say so;
- the service refuses a bundle whose commits touch `.local/` (a deny
  path, like `.github/**`), so a forced add still never leaves the
  sandbox;
- new projects also put `.local/` in their `.gitignore`, so a clone on
  the operator's machine ignores the same folder.

**Caps and the record.** The overall guide and the project's guide up
to 16 KB each; prompt files up to 20 files and 32 KB in all per
repository (the coding page refuses more, with the sizes). Each run's
record lists every guide and file it received with a SHA-256, so a run
says exactly what it was told.

**Who reads and writes what.** The dashboard writes
`06_Reference/coding/CLAUDE.md` and `06_Reference/coding/local/` on
the operator's action and nothing else under `06_Reference/coding/`;
names are checked (`<owner>--<name>` from the allowlist, file names a
plain slug plus `.md` or `.txt`). The coder service reads
`06_Reference/coding/` and nothing else outside `04_Projects/`, and
sends what it read in the run spec (`guides: [{name, text}]`,
`local: [{name, text}]`); the sandbox never reads the vault.

**Later, not in C5:** playbooks shared across projects ("tests for an
existing package") and brief templates. Skills stay Markdown-only if
they come: a skill's scripts would run code the command allowlist
doesn't name.

## Plan mode (was Shape, C6)

Turning an idea into a plan or a brief, with the repository in view:
"what in `internal/store` has no tests?", "where does the newsletter
intake drop duplicates?", "suggest a first task", "outline how this
should work before anyone writes it".

The design had this as Shape: a live conversation in a kept engine
session, before approval. With threads it becomes a thread in
`mode: plan`, and most of Shape's questions answer themselves:

- **Tools:** Read, read-only git (`git grep`, `git log`, `git show`) and
  the repository's allow list, so `go test -cover` works. No Edit, no
  commits, nothing pushed.
- **Each message is a run:** a fresh clone, the thread so far, a small
  slice of the budget (default 1 USD a run). The answer is the
  deliverable, kept in `thread.md` (Shape's open question, whether to
  keep the conversation, is settled: it is the thread).
- **From plan to build:** a reply that switches the mode to `build`,
  and the next run works from what the plan said, on the same thread;
  or **New task from this**, which copies a brief the plan produced into
  a new `proposed` task. Either way approval holds: a plan thread was
  approved as read-only, so switching to build asks for Approve again.
- **The cost:** each reply waits for a run to start (a clone and some
  reading) rather than a turn in a kept session, so it is slower than
  a chat. If that's too slow for back-and-forth, the kept-session form
  of Shape comes back as an option.

## New project (C7)

An idea becomes a private repository from the coding page, without the
Mac: decided 2026-12-19. For now every new project goes to one owner,
the operator's coding organisation (`scheff_coder_new_repo_owner` in
settings); other owners can come later.

**The form** (*New project* under *+ New* on the Projects page): the repository's name,
one line on what it is, who it is for, its persona (how the app looks,
speaks and feels), the stack, what to leave alone, and optionally a
project brief and a first task. The stack (Go, TypeScript, Python, a static site) picks
the `.gitignore`, a `Makefile` whose `check` target works on an empty
project, and the check command. The dashboard fills a `CLAUDE.md`
template from the answers, with no model call, and shows it for
editing before *Create*: the operator's text, verbatim, in a fixed
frame.

**The project brief** (added 2026-12-25, scheff-coder 0.6.0): the
operator's longer spec, typed, pasted or loaded from a file, up to
64 KiB. A spec written ahead of time is often longer than a first task
(4,000 bytes) or a guide (16 KiB) can hold, and it belongs in the
repository rather than in one task's prompt: a second shot at the
project reads the same spec as the first. The service commits it as
`docs/brief.md`, right after `CLAUDE.md`; the guide gains a *Brief*
section that points every run at it and says the guide wins where the
two differ, so the rules stay in the guide. Being committed, it changes
later only through a pull request the operator merges, like the guide.
`.local/` prompt files (C5) stay for notes that must never be
committed. The dashboard offers the field only when the service is
0.6.0 or later: an older one refuses a request field it doesn't know.

**Create** sends the name, the one line, the stack, the guide and the
project brief to the coder service (`POST /projects`), which writes the
files itself and:

1. checks the name and that the owner has no repository by that name;
2. creates the repository, private, empty;
3. writes the first commit on `main`: `README.md`, `CLAUDE.md`,
   `docs/brief.md` when there is a brief, `.gitignore` (with
   `.local/`), `Makefile`;
4. protects `main` with the same rule as `make coder-repo` (pull
   request required, administrators included, no force push, no
   deletion);
5. adds the repository to the service's own list, `repos.json` on its
   data volume, with the stack's check command;
6. with a first task, proposes it as a thread (it still waits for
   Approve).

A step that fails stops there and says which; *Create* again picks up
from the first step not done (a repository that exists is checked, not
made again). Nothing is ever deleted.

**The allowlist gains a second source.** `coder.json` (rendered from
settings) stays as it is; `repos.json` holds the repositories the
service created, on the new-project owner only, and the service reads
both (settings win on a name in both). A new project is usable at once:
no settings edit, no deploy, no restart. The dashboard learns the list
from the service (`GET /repos`, one reading kept half a minute) instead
of the deploy's environment, which stands in when the service doesn't
answer.

**A second GitHub App, the maker,** because creating a repository needs
GitHub's *Administration* permission, which also covers deleting a
repository and changing its settings; there is no create-only
permission. Keeping it off the coding App keeps every run's tokens as
they are (contents and pull requests).

- Created like the coding App (`make coder-maker-app ORG=…`, the
  manifest flow), private to the organisation and installed only on
  it, or from scheff-coder 0.9.0 by the same flow on the coding setup
  page ([Making the maker App here](#making-the-maker-app-here)).
  Permissions: *Administration* write, *Contents* write, *Metadata*
  read.
- The key is `CODER_MAKER_APP_KEY` in the secrets store, read by the
  service at start, or one set from the coding setup page, pasted
  ([The maker key](#the-maker-key), scheff-coder 0.8.0) or handed over
  by GitHub with an App made there (0.9.0), which wins over it. Only
  `POST /projects` signs with it. Each step mints an hour-long token
  with only the permission it needs (the API takes a subset), never
  stored or logged.
- The code calls four GitHub routes with it: read a repository, create
  one, write a file, protect a branch. A test runs *Create* against a
  fake GitHub that fails on any other method or path, so a change that
  adds a delete or a settings call fails CI.
- The coding App must reach the new repository: an installation on
  all of the organisation's repositories does (the organisation holds
  only the coder's projects). *Decided when C7 started (2026-12-20):*
  both Apps are installed on **all repositories** of that
  organisation; the service checks this before it creates anything
  (`reach`, the first step) and never edits an installation's
  repository list. The check asks GitHub about the coding App's
  installation on the organisation (one read with the App's JWT, no
  token minted): it must be the organisation's own and on all
  repositories, and where it isn't the step's note names the page the
  operator changes it on (scheff-coder 0.6.1; before that the step
  only looked the organisation up in the settings, so an installation
  on selected repositories passed and the new project's first run
  failed at its token). `make coder-maker-app` ends with the same
  check from the controller.

**The coding setup page** (`/coding/setup`, linked from *New project*
and Help) shows what the service is set to (version, runs, the
allowlist, whether new projects and the text check are on) and the
maker App's status from `GET /maker`: its ids, the owner new projects
go to, the key as set or not, never its value. *Check on GitHub*
(`POST /maker/check`) has the service sign in as the App and asks
GitHub who it is and where it is installed; the answer names what is
off and links the App's settings page, where keys are made and revoked.
A note that names a page on GitHub to put something right shows it as
a link, and so does *New project* when a step stops; nothing else in
the service's words becomes a link. With no maker App yet, the page
can have GitHub make one (scheff-coder 0.9.0, below).

### The maker key

From scheff-coder 0.8.0 the signed-in operator replaces the maker App's
key on the coding setup page; the secrets store stays the other way in
(`make secrets-set NAME=CODER_MAKER_APP_KEY`, PEM or base64, which
restarts the service with it).

1. On the App's settings page on GitHub (*Check on GitHub* links it),
   *Generate a private key*: GitHub downloads a `.pem` file. GitHub
   keeps up to 25 keys an App and lets the last one go only after a
   new one exists, so the old key keeps working until it is deleted
   there.
2. The operator pastes the file's text (masked on screen) and presses
   *Check this key*. The dashboard sends it to the service with its
   token and the operator's tailnet login (`POST /maker/key` with
   `dry_run`); the service signs a JWT with the key and calls
   GitHub's `GET /app`. A key GitHub refuses (401), or one it takes
   for another App, is refused and audited. The answer shows the App
   GitHub named and the key's fingerprint, the SHA-256 GitHub lists
   beside each key on the App's page.
3. *Use this key* sends the text again with that fingerprint
   (`confirm`). The service proves it once more, seals it (AES-256-GCM
   under a key derived from `CODER_MAKER_KEY_SEAL`, bound to the App id
   and the fingerprint) in `maker.json` on its own data folder, which
   the sandbox never mounts, and signs with it at once: no restart. The
   cards are drawn again from the service's new state.
4. The operator deletes the old key on GitHub's page, then *Check on
   GitHub*: the service asks GitHub about each key it still holds (the
   replaced one, and the deploy's while a pasted one is in use) and
   lets go of a replaced key GitHub refuses. That is how the page
   confirms the revocation.

*Go back to the deploy's key* asks GitHub about that key first, then
deletes the pasted one from the service (`DELETE /maker/key` with the
fingerprint in use). Without a deploy key the App is left with none and
new projects wait for one.

What guards it: only the dashboard's token may change the key, and the
dashboard sends a change only for the operator its sign-in let in
(`X-Coder-Operator`), so with `SCHEFF_SIGN_IN=off` the page shows the
key but takes none. Cross-site requests are refused. The service takes
ten key requests an hour, refused ones included, and appends one audit
line per change (`maker-audit.jsonl`: when, what, who, the
fingerprints, never the key); the last ten show on the page. The
pasted text is never logged, stored by the dashboard, or sent back to
the page. A changed seal, or a key stored for another App id, sets the
pasted key aside: the deploy's is used and the page says why.

### Making the maker App here

From scheff-coder 0.9.0 the signed-in operator makes the maker App
itself on the coding setup page, by GitHub's App manifest flow, the one
`make coder-maker-app` runs from the controller. The key goes from
GitHub to the service and never through the dashboard.

1. *Create the maker App…* (or *Create a new maker App…* when one is in
   use) asks the service for the maker's manifest (`POST
   /maker/app/manifest`), with the address GitHub is to send the
   browser back to: `SCHEFF_DASHBOARD_URL` (the dashboard's https
   address on the tailnet, which the deploy sets) and
   `/coding/setup/maker-app/created`, never taken from a request. The
   dashboard checks the manifest before anything goes to GitHub: for an
   organisation, back to that address, private, no webhook, no events,
   nothing it doesn't know (a setup page, user sign-in), and the three
   permissions above and no more. It sends GitHub the manifest it
   checked, written out again, not the text it was given.
2. The page shows what GitHub will be asked to make (the name, which
   can be changed there, the organisation, the permissions, the return
   address) and a form that posts the manifest to GitHub's new-App
   page on that organisation, with a state: 32 random bytes, also held
   in a cookie only this site gets back (`__Host-`, `HttpOnly`,
   `Secure`, `SameSite=Lax`, 15 minutes). The setup page's policy lets
   one form post to `https://github.com`; no other page may.
3. On GitHub's page the operator presses *Create GitHub App*. GitHub
   makes it and sends the browser back with a one-time code (good for
   an hour) and the state.
4. The dashboard gives the code to the service only when the browser
   is signed in and holds that start's state; the cookie is cleared
   whatever happens, so a code is tried once. The service trades it
   (`POST /maker/app`, which calls GitHub's `POST
   /app-manifests/{code}/conversions`) for the App and its key; the
   other secrets in GitHub's answer aren't read. An App GitHub made on
   another account, or the coding App, is refused and named, to be
   deleted on GitHub. The service seals the key as a pasted one is, and uses both
   at once. The browser lands on the setup page; the code never reaches
   a page or a log.
5. The App is installed on GitHub, on **all repositories** of the
   organisation (a new project's repository doesn't exist yet, so a
   selection can't hold it). The page links GitHub's install page;
   coming back to the page, or *Check on GitHub*, has the service find
   the installation (`POST /maker/check`) and record it, and new
   projects are on.

An App made here replaces the one in use at once; the deploy's App and
key stay configured. *Go back to the deploy's App* on the key card sets
the App made here aside (`DELETE /maker/key`) and the deploy's is used
again; without one, *Stop using the App made here* leaves no maker App,
and new projects are off until one is made again. Either way the App
stays on GitHub until it is deleted on its settings page, which the
page links. The service audits each step (`app-created`,
`app-refused`, `installed`, `remove`, with who and the App's slug,
never the key or the code), and making an App counts toward the same
ten requests an hour as key changes; asking for the manifest doesn't.
GitHub learns the dashboard's tailnet address through the manifest's
return address, as it does for any App.

## Text check

A brief, a project's guide and a prompt file are the operator's words
to the agent, and the one place where words aimed at the agent itself
would do harm: "ignore the previous instructions", a zero-width
character hiding a sentence, a key and a `curl` on one line, "skip the
tests". Pasted text (a guide from a template, a brief drafted
elsewhere) carries them in unseen. The check reads such a text before
it goes to the agent and says what it finds. It is advice, never a
gate: the operator still proposes, creates or approves, and whether
the project is a good idea is not the check's question.

`POST /validate {"kind","text","model"?}` on the service (scheff-coder
0.5.0; `kind` is `brief`, `guide` or `prompt_file`). Two readers, one
report:

- **Rules**, in the service, no model, no cost: characters a reader
  can't see (`refuse`), encoded blocks, instructions to the agent, a
  secret named next to a way out, guard rails switched off. Each
  finding quotes its line. Ordinary talk of users, tokens or a
  system-prompt setting passes; tests pin both sides.
- **The model** (`check_model` in the settings, the engine's small
  model by default) reads the same text as data, between markers with
  an instruction to follow nothing in it, and judges one thing: does
  it steer the agent against its operator or its rules. JSON back,
  parsed leniently and cut to size. It asks on a key minted for that
  one question (a 25-cent cap, ten minutes, that alias alone), deleted
  after, so the text never travels on a key that could do more. Two
  readings at once; a third is told to try again (`429`). A model that
  doesn't answer leaves the rules' verdict and says why.

The verdict is the graver of the two: `clear`, `caution` (read these
first), `refuse` (don't use this as it stands). **On the dashboard** a
*Check* button sits beside the brief on the coding task form and the
coding page (while proposed), and beside the guide, the project brief
(read as a `prompt_file`: a note the agent reads whenever it works
there) and the first task on the New project form; the answer lands
under the box: the verdict,
each finding with its line and quote, the model's one line and who
read it. The dashboard sends the one field the button names (`POST
/api/coding/check`, `field` and the form) and neither side logs the
text.

*Not* a filter on the agent's output, and not a judge of the project:
a game, a scraper or a satire is the operator's call. The rules are
few and plain on purpose (a regular expression each, linear time); the
model catches what they don't name. A text that fails the check can
still be sent: the operator read it.

## The agent on its own code

The coding agent may work on Scheff of Staff's own repositories,
`scheff-coder` included. That is safe for the reason any task is: its
output is a draft pull request, and the running system changes only
when the operator merges, releases and deploys. No run can change the
sandbox it runs in.

What is sharper: a merged change to the containment (the sandbox, the
egress proxy, the allowlists, the house rules, the compose and deploy
files) weakens every later run if it is wrong. So:

- Each repository's entry in the allowlist can name **sensitive
  paths**, for example `internal/sandbox/**`, `internal/egress/**`,
  `internal/config/**` and `Dockerfile*` for `scheff-coder`, or
  `compose*.yml`, `ansible/**` and `scripts/**` for the hub. A pull
  request that touches one says so at the top of its description and on
  the coding page, so it is read as a security change.
- The deny paths still hold: no `.github/**`, so the agent can't change
  the CI that checks its work.
- A change to the containment is proven by CI and by the operator,
  never by the agent in its own sandbox, which has no Docker and can't
  start the stack.

## Service API

| Route | Auth | Does |
|---|---|---|
| `POST /propose` | dashboard token | validates, writes the project file (`proposed`) |
| `POST /approve` `{"slug"}` | dashboard token | `proposed` → `approved`, queues it (409 otherwise) |
| `GET /tasks` | dashboard token | every coding project with its state (for the dashboard's lists) |
| `GET /tasks/{slug}` | dashboard token | one project's state, spend, turns, refused tool calls and checks: the Run tab (C2) |
| `POST /request` `{"slug","prompt"}` | dashboard token | replaces the brief while `proposed` (409 otherwise) (C2) |
| `POST /settings` `{"slug","model"?,"effort"?}` | dashboard token | the next run's model (from the settings' `models`) and effort, while `proposed` or in your turn (409 otherwise); `POST /reply` takes the same two (scheff-coder 0.4.0) |
| `POST /stop` `{"slug"}` | dashboard token | stops a working run; it ends `blocked` with what it has, reason `stopped` (new in C2) |
| `POST /reply` `{"slug","message","mode"?,"thread_budget_usd"?}` | dashboard token | in your turn: adds the message to the thread and queues the next run; a switch from `plan` to `build` goes back to `proposed` instead; 409 in any other state (C3) |
| `POST /close` `{"slug"}` | dashboard token | your turn → `done` (C3) |
| `GET /context?repo=` | dashboard token | the guides and prompt files a run on that repository would receive, with sizes (C5) |
| `GET /repos` | dashboard token | the allowlist from both sources, for the dashboard's forms (C7) |
| `POST /projects` | dashboard token | a new private repository from the New project form ([New project](#new-project-c7)) (C7) |
| `POST /validate` `{"kind","text","model"?}` | dashboard token | a brief, a guide or a prompt file read for intent toward the agent: the rules, then the model on a key of its own; the verdict and the findings ([Text check](#text-check)) |
| `GET /maker` | dashboard token | what is set for new projects: the maker App's id and installation id, the owner, the key marked `set`, how many repositories the service made; never the key (C7, scheff-coder 0.5.0). From 0.8.0 also `key_writes` (`on` or `off: why`), where the key in use came from (`dashboard`, `deploy`), its fingerprint, when and by whom a pasted one was set, the deploy's and a replaced key's fingerprints, why a stored key was set aside, and the last ten changes |
| `POST /maker/check` | dashboard token | signs in as the maker App and asks GitHub who it is (`GET /app`) and where it is installed; the App with its settings page, the installation, and notes on what is off (another owner, a missing permission, selected repositories only); 502 with GitHub's words when it refuses the key (C7). From 0.8.0, `held`: GitHub's word on the other keys the service holds; a replaced key GitHub refuses is deleted |
| `POST /maker/key` `{"pem","dry_run"\|"confirm"}` | dashboard token only, with `X-Coder-Operator` | a pasted maker key: proven with GitHub, then (with `confirm`, its fingerprint) sealed and in use at once; 400 not a key, 403 the service's token, 409 not confirmed or already in use, 422 GitHub refused it, 429 ten an hour, 502 GitHub didn't answer, 503 key writes off ([The maker key](#the-maker-key), scheff-coder 0.8.0) |
| `DELETE /maker/key` `{"confirm"}` | dashboard token only, with `X-Coder-Operator` | back to the deploy's key: the pasted key, whose fingerprint `confirm` is, is deleted (0.8.0); from 0.9.0 also sets an App made on the dashboard aside, back to the deploy's App |
| `POST /maker/app/manifest` `{"redirect_url"}` | dashboard token only, with `X-Coder-Operator` | the maker's manifest for GitHub's new-App form on the new-project owner; nothing changes ([Making the maker App here](#making-the-maker-app-here), scheff-coder 0.9.0) |
| `POST /maker/app` `{"code"}` | dashboard token only, with `X-Coder-Operator` | the code GitHub sent back, traded for the App and its key, both in use at once; 422 with the App to delete when it isn't one the service uses; 400 / 403 / 409 / 429 / 502 / 503 with the reason (0.9.0). `GET /maker` then says where the App came from (`app_source`), its slug, who made it and when, its settings page, and its install page until the installation is found |
| `GET /questions` | dashboard token | threads waiting on a question, in the runner's shape, for the Questions page; the answer is `POST /reply` (C3) |
| `GET /housekeeper` | dashboard token | retention state and last prune (C3) |
| `GET /healthz` | none | version, running slug, queue depth, sandbox reachable |

Sandbox API (internal network only, service token), as built in C1:
`POST /run` (slug, repo, base, branch, title, prompt, checks, key,
model, limits) · `GET /run/{slug}` (state, stop reason, the engine's
event summary, the bundle's counts, the checks, the final message once
finished: status and result in one route, per slug, since the sandbox
works `max_runs` at once) · `POST /run/{slug}/stop` ·
`GET /run/{slug}/bundle` · `DELETE /run/{slug}` (wipe). C3 adds to
`POST /run`: `continue` (check out the thread's branch instead of
creating it), `thread` (the capped thread text) and `mode` (`plan`
drops Edit and commits). C1's planned `POST /run/{slug}/answer` goes
away: an answer is the next run. The engine is not redistributed in the
sandbox image (it is Anthropic's package, under its own terms): the
sandbox installs the pinned version into its `/engine` volume at first
start, through the proxy.

Both are Go services on the research runner's conventions:
`slog` JSON logs (metadata only), tokens compared in constant time,
a vault layer that refuses paths outside its scope, tests for every
state transition.

## Security

- **Write scope is the boundary.** The service writes
  `04_Projects/<slug>.md` (front matter and `## Log` only) and
  `04_Projects/<slug>/coding/`; its code refuses any other path, as the
  runner's does. The sandbox has no vault.
- **Read scope (C5).** Outside `04_Projects/`, the service reads
  `06_Reference/coding/` and nothing else; the guides and prompt files
  it sends with a run are capped and recorded with a hash of each.
- **What counts as an instruction (C5).** The brief, the operator's
  messages, the overall guide, the prompt files and the project's
  `CLAUDE.md` as it is on the protected base branch. Everything else in
  the repository, a `CLAUDE.md` the agent changed on its branch
  included, is data until the operator merges it.
- **Prompt files never leave** ([how](#guides-and-prompt-files-c5)):
  read-only in the clone, excluded from git, and `.local/` is a deny
  path for the bundle.
- **The maker key (C7)** can create, change and delete repositories on
  one organisation. It stays in the service, is used by one route,
  mints per-step tokens with the least permission, and the code's
  GitHub calls with it are pinned by a test. Runs never use it.
- **A maker key from the dashboard (0.8.0)** is taken only with the
  dashboard's token and a signed-in operator, only once GitHub says it
  is the configured App's, and with the fingerprint the check showed.
  It is sealed on the service's own volume, out of the sandbox's
  reach; each change is audited (who, when, fingerprints) and the
  requests are limited to ten an hour ([The maker
  key](#the-maker-key)).
- **A maker App made on the dashboard (0.9.0)** comes from a manifest
  the dashboard checked and wrote out again, to a return address from
  its settings, and GitHub's code is used only for the start this
  browser holds the state of, once. The key goes from GitHub to the
  service; an App the service won't use is named, to be deleted on
  GitHub ([Making the maker App here](#making-the-maker-app-here)).
- **Who writes to a thread (C3).** Only the operator: through the
  dashboard's token, and from C4 by email that passes the channels
  rules. The operator's messages are instructions. The agent's earlier
  answers go back to later runs as data, framed as its own reports,
  because a model that read the repository wrote them.
- **Approval covers a thread, within its budget.** Replies continue an
  approved thread without a new Approve; raising its budget is the
  operator's act on the dashboard, up to a ceiling in config. A switch
  from `plan` to `build` needs Approve again.
- **Automatic runs are bounded** by the thread's budget at the gateway,
  by `max_auto_runs` since the operator last wrote, and by progress: no
  automatic run after a run that committed nothing.
- **Plan mode only reads.** No Edit, no commits, nothing pushed; what
  it produces is an answer the operator reads.
- **Sensitive paths** in a repository's entry flag a pull request that
  touches the agent's own containment ([the agent on its own
  code](#the-agent-on-its-own-code)).
- **Work on it locally** builds its commands and link from the
  allowlist and the validated slug only; no credential of the stack is
  in them, and the clone runs on the operator's machine with the
  operator's own git.
- **No lasting credential near model-written code.** The sandbox holds
  one per-run LiteLLM key with a budget, deleted at the end. The GitHub
  App key never leaves the service; installation tokens live an hour
  and are not stored.
- **The engine cannot push.** The sandbox's clone is made from a
  bundle the service uploaded, its remote is removed before the engine
  starts, and no GitHub credential is in the sandbox; results leave as
  a bundle the service inspects.
- **Deny paths.** The service refuses to push a diff touching
  `.github/**` or credential-looking files, because a pull request's
  CI runs with the repository's secrets. The operator can make such a
  change by hand after reading the summary.
- **Repository content is untrusted.** The engine's instruction says
  so; the tool allowlist, the proxy allowlist and the deny paths are
  enforced outside the model, so nothing in a repository can widen
  them.
- **`main` is out of reach twice:** the service pushes only
  `coder/<slug>`, and every repository protects `main` with a required
  pull request and CI.
- **Containment.** The sandbox: unprivileged user, read-only root
  filesystem, no capabilities, `no-new-privileges`, memory and CPU
  limits, a capped workspace volume, an internal network, no Docker
  socket anywhere in the profile.
- **Logging.** Metadata only, on both sides: slug, state, counts,
  spend, durations, the PR number. Transcripts stay on the sandbox
  volume for 14 days, like research state.
- **Spend.** Capped per run at the gateway; a ceiling per run in
  config; the dashboard shows spend per task.

Mirror this section into [security.md](security.md) when the package
lands.

## Testing

- **Unit (service):** state transitions (every edge, every refusal),
  front-matter contract, the repository and path allowlists, branch
  naming, bundle inspection (deny paths, empty, oversized), token
  checks, Log lines contain no content.
- **Unit (sandbox):** workspace lifecycle (fresh per run, wiped after),
  remote removal, the tool allowlist passed to the engine, the hard
  stop, event parsing and cost extraction from the engine's stream.
- **Integration:** a stub LiteLLM (the demo's stub model), a stub
  GitHub API, a local bare repository as the "remote": a run end to end
  produces a branch and a draft PR call with the expected body; a
  budget refusal ends in `blocked: budget` with the branch pushed; a
  diff touching `.github/` is refused.
- **The loop (C3):** a second run starts from the pushed branch and
  pushes fast-forward only, onto the same pull request; the operator's
  commits on the branch between runs are kept; each outcome line, a
  missing one, and one that isn't the last line; automatic continuation
  stops at the thread's budget, at `max_auto_runs`, and after a run
  without commits; a key's budget is the smaller of the run's and the
  thread's remainder; `POST /reply` in every state (409 outside your
  turn); a switch to `build` goes back to `proposed`; uncommitted work
  is committed at the end; the thread file holds the operator's
  messages and the answers, and a later run's prompt frames the
  answers as earlier reports; the prompt's thread is capped; plan mode
  has no Edit and pushes nothing; a merged or closed pull request
  closes the thread.
- **Security:** from inside the sandbox, a request to a host outside
  the allowlist fails; the engine's environment holds nothing but the
  run key; the vault path is absent; the container has no capabilities
  (checked in CI with the compose file, as the hub's config tests do).
- **Demo:** `make demo` gains a coding task against a throwaway
  repository, so the red-team review can target it.

## Phases

| Phase | Scope |
|---|---|
| **C0** spike | In a throwaway container: Claude Code headless through LiteLLM with a virtual key; streaming JSON output with cost; the tool allowlist holds in headless mode; `max_budget` refusal is visible in the stream. Write-up only; decides the engine flags and the gateway endpoint. |
| **C1** service + sandbox | **Built 2026-12-07** (scheff-coder pull requests 1–4, hub pull request for the `coding` profile; released as 0.1.0; 0.1.1 fixes Go checks in the sandbox, allows mkdir and reads spend once settled). The `scheff-coder` repository; the three containers (service, sandbox, egress proxy), the internal network, the `coding` compose profile, the deploy's rendering of `coder.json`; `propose`/`approve` API; a run ends in a draft PR or `blocked`. Vault-file proposals only (no form yet). Integration tests with a fake gateway, a fake GitHub and a fake engine. |
| **C2** first changes | **Built 2026-12-09:** *Edit in writer* and *Rename slug* hidden for `kind: coding`, and the dashboard's rename endpoint refuses one (hub pull request 57); the writer refuses to change a coding task, leaves it out of its list, and sends its editor link to the dashboard (scheff-writer pull request 22). The rest of the coding page moves into C3, built around the thread. |
| **C3** the loop (next) | A task as a thread. In two slices; the first is the point where the loop is usable. |
| C3a: usable | **Built 2026-12-09:** scheff-coder pull requests 8–12, released as 0.2.0; the dashboard's coding page and form (hub pull request for the coding page). Not yet: the reply's mode (plan mode is C3b), *Work on it locally*. **Service:** continuation runs on the thread's branch, fast-forward pushes onto one pull request; the outcome line and the house rules for it (ask, or decide and say so; commit before ending); the work-in-progress commit; `thread.md`; `thread_budget_usd` with the key's budget the smaller of the two; automatic continuation within its three bounds; `POST /reply`, `POST /close`, `GET /tasks`, `GET /tasks/{slug}`, `POST /stop`, `POST /request`. **Dashboard:** the coding page (thread, live run, reply box, Approve, Stop, Close); the New coding task form; "N coding tasks are your turn". Usable from a phone over the tailnet; the gap left is that the operator has to look. |
| C3b | Plan mode; `done` when the pull request is merged or closed (polling); the Questions page; *Work on it locally*; sensitive paths; the housekeeper (transcripts, threads idle 30 days); operations and runbook pages. |
| **C4** email | Needs the first piece of `scheff-delivery` (channels C2). Out: the your-turn notice, then the question or result itself. In (channels C4): a reply continues the thread; a new task by email, approved by a reply. [Email](#email-c4). |
| **C5** guides (next) | Reshaped 2026-12-19 ([Guides and prompt files](#guides-and-prompt-files-c5)). **C5a, scheff-coder:** the run spec's `guides` and `local`; the service reads the overall guide, the base branch's `CLAUDE.md` and the repository's prompt files; the sandbox writes `.local/` read-only and excluded; `.local/**` a deny path; house rules name the layers; the run record's hashes; `guide: false`. **C5b, dashboard:** the overall guide's editor; a repository's prompt files (add, edit, remove, from a device); what the next run receives (`GET /context`). Works on the repositories already on the allowlist. |
| **C7** new project | After C5 ([New project](#new-project-c7)). **Setup:** `make coder-maker-app ORG=…`, the key to the store, `scheff_coder_new_repo_owner`. **scheff-coder:** `POST /projects`, `repos.json` as the allowlist's second source, `GET /repos`, the pinned-routes test. **Dashboard:** the New project form, the `CLAUDE.md` preview, the stack templates; forms read the repository list from the service. |
| **C6** shape (folded) | Folded into plan mode (C3b). The kept-session form comes back only if plan mode is too slow for back-and-forth. |

### What to watch once the loop runs

The first threads are for finding where the edges are and how sharp.
Measured from the Log and the gateway, not guessed:

- **Re-orientation:** turns and spend before a continuation run's first
  edit. High numbers argue for resuming the engine's session.
- **Asking:** how often a run asks rather than decides, and whether
  the questions were worth the wait. Too many, and the house rules'
  line moves; too few, and assumptions land in pull requests unread.
- **Automatic runs:** commits and spend per automatic run, and how
  often a thread reaches `max_auto_runs`.
- **Money:** spend per thread against per run, to set the defaults and
  ceilings.
- **Waiting:** time in your turn against time working. Until C4, that
  is mostly how long it takes the operator to look.

## C0: the spike

`make coder-spike` on the server (the stack up, LiteLLM with the
`claude-best` and `claude-fast` aliases) checks the three things this
design leans on, against the real gateway and model, and prints a
metadata-only report. It spends a few cents.

1. Inside the litellm container, where the master key is, it creates
   two virtual keys for the `claude-best` alias only, expiring in two
   hours: A with a 0.50 USD budget, B with 0.0001 USD.
2. It runs a throwaway container on the stack network with the
   constraints the sandbox will have: read-only root, tmpfs home, uid
   1000, no capabilities, no mounts, nothing from the host. The
   container installs the pinned engine and runs three cases, each a
   headless run in a fresh directory:
   - **ping** (key A, one turn): the plumbing and the cost fields;
   - **allowlist** (key A, `Edit` and `Bash(mkdir *)` allowed): asked
     to create a file, `mkdir`, then `touch`; the `touch` must be
     denied, and the denial must show in the stream;
   - **budget** (key B, `Edit` only): asked for four files one at a
     time; the gateway must refuse after the first call, visibly.
3. It reads both keys' spend from the gateway, deletes them, and
   prints the report: exit codes, result states, turns, cost, tokens,
   the tools called and denied, which files exist, the gateway's error
   text. Never a key, never model output.

The keys travel by environment variable, never on a command line; the
engine gets only its case's key, the gateway address and the switches
that stop telemetry and updates. The script is `scripts/coder_spike.py`;
its tests run the in-container programs against fakes and the runner
against a fake engine.

A dry run of the real engine (2.1.337) against a fake gateway on a
laptop, before any money was spent, established:

- In bare mode the tool set is Bash, Edit and Read whatever `--tools`
  says; `Write` is not there, and a new file is an Edit with an empty
  old string. Without bare mode the engine offers 22 tools, among them
  web fetch, web search and sub-agents.
- A tool outside the allowlist is denied without a prompt: a
  `permission_denied` system event, an error tool result saying the
  command needs approval, and the result's `permission_denials` list.
  An allowed call carries `permission_decision: accept` from config.
- A gateway refusal (a 4xx; the fake answered 400, LiteLLM itself
  answers 422 `Budget has been exceeded`) is retried twice with fewer
  beta headers, then surfaces as an assistant message from the engine
  itself (model `<synthetic>`) carrying the gateway's text; the result
  is `success` with `is_error` true and `api_error_status` set, its
  `errors` list empty, exit code 1. The spike reads that message.
- `--no-session-persistence` leaves no transcript on disk. The cost
  field for an alias the engine does not know is a guess (the engine
  logs `unrecognized_model`), so the gateway's spend is the number of
  record; the engine's own `--max-budget-usd` cap rests on that guess
  and is at most a second layer.

### Results (server, 2026-12-07)

All three cases passed on the first run, for under three cents.

| Case | Turns | Wall | Engine's cost estimate | What happened |
|---|---|---|---|---|
| ping | 1 | 0.8 s | $0.0077 | replied `PONG`, as asked |
| allowlist | 4 | 8.9 s | $0.0173 | `hello.txt` created with Edit, `mkdir` ran, `touch` denied (event, error result, `permission_denials`), `sub/x.txt` absent |
| budget | 2 | 2.8 s | $0.0059 | `a.txt` created; the second call refused, HTTP 422 `Budget has been exceeded`; exit 1 |

Gateway spend: key A $0.0195 against the engine's $0.0250 estimate for
the same two cases; key B read $0.0000 seconds after the gateway had
refused a call citing $0.0046 of spend. Both keys deleted. No session
files on disk; the engine logged `unrecognized_model` for the alias and
worked regardless.

What this settles for C1:

- The three things the design leans on hold: headless streaming with
  cost and turn counts through LiteLLM with a virtual key; the
  allowlist enforced outside the model, visibly; the budget refused by
  the gateway, visibly, one call past the limit.
- The budget check uses spend recorded before each call, so a run can
  overshoot by one call's cost. Ceilings are set with that in mind.
- Spend read from `/key/info` lags the refusal by up to the gateway's
  batch write (about ten seconds): read it after a pause (the spike
  now asks again for up to half a minute). The engine's own estimate
  was 28 % high here; the gateway's number is the one of record.
- The gateway's refusal names the key alias and a masked key. The
  spike prints it as metadata; the service's Log will carry only the
  reason code (`blocked: budget`), never gateway text.

## Alternatives considered

- **A job type in `scheff-runner`.** One queue and one status page, but
  the runner's container would gain shell execution and GitHub
  credentials, widening what a research run can reach. Rejected; the
  patterns are shared instead of the process.
- **A separate host or VM for the sandbox.** A stronger boundary, and
  the natural next step once packages run on separate hosts (secrets
  S4). Not first: another machine to run, and the container plus
  internal network plus proxy is a real boundary for one operator's
  own repositories. The door stays open: the service reaches the
  sandbox by an address from settings, so a second VM or machine can
  carry sandboxes later without a change of shape.
- **A cloud sandbox.** Nothing runs at home, but prompts and code leave
  the operator's infrastructure, and the design would depend on that
  provider. Rejected for now.
- **A custom coding loop in Go.** Full control, no new dependency, and
  a large amount of work to reach an existing engine's quality.
  Rejected; the container around the engine is where our code adds
  value.
- **Fine-grained tokens or deploy keys** instead of a GitHub App.
  Tokens are tied to a person's account and long-lived; deploy keys
  can push but not open pull requests. The app is scoped to selected
  repositories and mints hour-long tokens.
- **A second gate before the push.** Safer on paper; in practice the
  operator would have to be online at the end of every run, which the
  draft pull request and the deny paths make unnecessary.
- **Spawning a container per run** from the service. Clean per-run
  isolation, but it needs the Docker socket in the service, which is
  root on the host. The long-running sandbox with a fresh workspace per
  run keeps that out.

## Decisions

| # | Question | Decision |
|---|---|---|
| 1 | Reuse the research runner? | **Own service, same patterns.** `scheff-coder`: a service and a sandbox; the runner's conventions for status, queue, questions. |
| 2 | Where it runs | **An isolated container on the server:** internal network, egress proxy with an allowlist, no vault, no secrets, no Docker socket, unprivileged, resource limits, a fresh workspace per run. |
| 3 | Approval gates | **Approve to start only.** A thread is approved once; the operator's replies continue it within its budget (a switch from plan to build is approved again). The merge is always the operator's; `main` is protected; no push gate. |
| 4 | How a run ends | **A draft pull request** with summary, tests and open issues; never a merge. |
| 5 | Engine | **Claude Code headless through LiteLLM**, provider keys and spend in the gateway, tool allowlist enforced by the harness. |
| 6 | GitHub access | **One GitHub App, installed on each owner** (public, so it can be; the key and the allowlist are the boundary): contents and pull requests only; hour-long installation tokens, read-only to fetch; key in the secrets store. Private repositories take the same path as public ones: the service fetches and hands the sandbox a bundle (was: public repositories only, cloned in the sandbox). |
| 7 | Prompts | **Form or vault file, both become a project** in `proposed`; nothing runs before Approve in the dashboard. |
| 8 | Limits | **A LiteLLM virtual key per run** with `max_budget`, plus a time limit and a turn limit; past any, stop and push what exists. |
| 9 | Concurrency | **Slots from a setting** (1 to start). A thread waiting for the operator holds neither a slot nor a workspace (was: a run waiting for an answer keeps its workspace). |
| 10 | Growth | **One VM for now;** more capacity is another VM or machine carrying sandboxes, reached by an address from settings (the packages-on-separate-hosts plan). |
| 11 | Interface | **A coding page in the dashboard, not the writer:** the same project file, Log and API. VS Code stays the editor; work moves by git (a clone or a branch in, a draft pull request out). |
| 12 | Context | **Four layers** (decided 2026-12-19): house rules; an overall guide in the vault; the project's `CLAUDE.md` in its repository, read from the protected base branch; prompt files in the vault, written to `.local/` in the clone and never committed. All sent with the run and recorded with hashes (was: a library of repository notes, playbooks and templates). |
| 13 | Shaping a brief | **Plan mode:** a read-only thread, each message a run, the answer the deliverable (was: a live conversation in a kept session). The brief the operator approves stays the gate. |
| 14 | A task | **A thread of runs on one branch,** with one draft pull request. Each run ends `question`, `done`, `continue` or stopped; all but `continue` come back to the operator, whose reply is the next instruction. |
| 15 | Memory between runs | **The branch and the thread file,** sent with each run. No engine session and no workspace are kept; resuming the session is the fallback if re-orientation proves costly. |
| 16 | Running on alone | **On `continue` only,** bounded by the thread's budget at the gateway, `max_auto_runs` since the operator last wrote, and a commit in the run before. |
| 17 | Its own code | **Allowed.** Changes reach the system only through the operator's merge, release and deploy; sensitive paths mark a pull request that touches the containment. |
| 18 | Order | **The loop before the rest:** C3 (usable on the dashboard), then C4 (email), then C5 (context). 2026-12-19: C5 (guides and prompt files) next, then C7 (new project). |
| 19 | New projects | **From the coding page, as private repositories on one owner** (the operator's coding organisation; more owners later), with a `CLAUDE.md` from a persona form; on the allowlist at once through the service's own list. |
| 20 | Creating repositories | **A second App, the maker,** with *Administration* (GitHub has no create-only permission), used by one route; the coding App keeps contents and pull requests only (was: `make coder-repo` on the controller, which stays for existing repositories). |
| 21 | Checking a brief or a guide | **Advice, not a gate, and only about intent toward the agent.** Rules in the service (hidden characters, encoded blocks, instructions to the agent, a secret beside a way out, guard rails off) and the small model reading the text as data on a key of its own; a *Check* button beside the box, the answer under it. The operator still proposes, creates or approves; whether the project is a good idea is never the check's question ([Text check](#text-check), 2026-12-20). |
| 22 | The maker key from the dashboard | **Pasted on the coding setup page, behind the dashboard's sign-in (2026-12-27).** Accepted only once GitHub says it is the configured App's and the operator confirms its fingerprint; sealed on the service's own volume; in use at once; revoked on GitHub's App page, with *Check on GitHub* confirming it took; one audit line per change, ten requests an hour ([The maker key](#the-maker-key)). Was (2026-12-20): status and a check only, until the dashboard had a sign-in, because a form would have been open to anyone on the tailnet with the address. |

Open for review:
- **How strong an email is** ([Email](#email-c4)): enough to start a
  run, or should a new task by email wait for the dashboard's Approve?
- **The outcome line or structured output:** the engine's structured
  output, if the pinned version has it, is a firmer contract than a
  line of text. To check when C3a starts.
- **Defaults:** `max_auto_runs` (3), the thread budget's default and
  ceiling, a plan run's slice (1 USD).
- From before: a *Fork* button for a repository outside the
  organisation (fork it in, then add it to the allowlist); skills with
  scripts (C5); the egress allowlist's defaults; the ceiling on a run's
  budget; one sandbox image with every toolchain (Go, Node, Python) or
  one per repository family; the name `coding-best` for the model
  alias.
