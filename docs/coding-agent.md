# Coding agent (design)

Status: **draft** for review. The eight design questions are decided
(see [Decisions](#decisions)); nothing is built. Build phases are at
the end ([Phases](#phases)).

A coding task is a project in the vault, like a research request. The
operator writes a prompt, approves it in the dashboard, and goes away.
A new package, **`scheff-coder`**, pulls the repository, works the
prompt in a sandbox with a coding engine, runs the repository's own
tests, pushes to a branch of its own and opens a **draft pull request**.
The operator reviews and merges in GitHub as usual, or answers a
question the agent asked, or reads why it stopped. The agent never
merges and never touches `main`.

It is the second agent type in the agent network. The first, research
([research-network.md](research-network.md)), set the patterns this
follows: status in the project's front matter, a queue, a budget, a
pause-and-ask channel the dashboard already shows, and write access
only to files the agent made.

## Goals

- **Unattended.** A run needs the operator twice: to approve it and to
  review the pull request. Anything in between is a question the agent
  asks and waits for, with the reminder research already has.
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

**Not goals** (for now): private repositories; the agent deploying
anything; the agent merging; the agent writing to the vault beyond its
project; a chat interface.

## At a glance

```
operator ──form or .md──▶ 04_Projects/<slug>.md  (kind: coding, proposed)
   │ Approve (dashboard)
   ▼
scheff-coder service ───────────────────────────────────────────────┐
  queue · vault front matter + Log · LiteLLM key per run            │
  GitHub App token (1 h) · push branch · open draft PR              │
   │ start run (prompt, repo, base, LiteLLM key)      ▲ events, bundle│
   ▼ internal network only                            │              │
scheff-coder sandbox                                  │              │
  fresh workspace · git clone (public) · coding engine via LiteLLM   │
  repo's tests · git commits · bundle base..HEAD · wipe              │
   │ HTTPS through the egress proxy (hostname allowlist)             │
   ▼                                                                 │
github.com (clone) · module registries                               │
                                                                     │
GitHub: branch coder/<slug> ─▶ draft PR ─▶ required CI ─▶ operator merges
```

Two containers, one compose profile (`coding`):

| | `scheff-coder` (service) | `scheff-coder-sandbox` |
|---|---|---|
| Runs | queue, vault writes, GitHub, LiteLLM key minting | the coding engine and the repository's tests |
| Networks | the stack network (vault volume, LiteLLM); an internal network to the sandbox; the host's egress for GitHub's API | the internal network only (sandbox, service, LiteLLM, egress proxy) |
| Holds | `CODER_GITHUB_APP_KEY` (from the secrets store), a LiteLLM key that may create keys, the dashboard token | the current run's LiteLLM virtual key, passed in at start; nothing else |
| Writes | `04_Projects/<slug>.md` front matter and `## Log`; `04_Projects/<slug>/coding/` | its own `/work` (wiped per run) and `/data` (transcripts, 14 days) |
| User | uid 1000, like every vault writer | an unprivileged user; read-only root filesystem; no capabilities |

The split is what makes the decisions hold at once: the engine has no
vault mount and no credential of lasting value, and the service, which
has both, never runs model-written code. The service does not spawn
containers (no Docker socket); the sandbox is a long-running peer with
a one-slot API.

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
budget_usd: 5
spend_usd: 0
time_limit_min: 60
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
stop `blocked_reason`. Under `04_Projects/<slug>/coding/`: `summary.md`
(what changed, tests run, open issues: the engine's final answer,
written by the service) and, from phase C3, `questions.md`.

**States** (`coding_status`):

| State | Meaning | Coarse `status` |
|---|---|---|
| `proposed` | written, not approved; the service lists it, nothing runs | active |
| `approved` | queued | active |
| `preparing` | key minted, sandbox cloning | active |
| `working` | engine running (edits, tests) | active |
| `awaiting-input` | the engine asked; workspace kept, slot released; `questions_open`, `awaiting_since` (C3) | active |
| `pushing` | bundle received, checks passed, pushing and opening the PR | active |
| `review` | draft PR open; the operator's turn | active |
| `blocked` | stopped: `blocked_reason` is `budget`, `time`, `tests`, `unsafe`, `nothing` or `error`; the branch is pushed if there were commits | paused |
| `failed` | the service itself failed (GitHub, LiteLLM, sandbox unreachable); reason in the Log | paused |
| `done` | the operator closed it (C3: set when the PR is merged or closed) | done |

The Log gets one bullet per transition, metadata only: timestamp,
state, counts (commits, files, tests passed or failed), spend, the PR
link. Never a diff, never the prompt, never model output.

The contract goes into [contracts.md](contracts.md) when it is built.

## The flow

1. **Propose.** The dashboard's *New coding task* form (repository from
   the allowlist, base branch, prompt, budget, time limit) posts to the
   service's `POST /propose`, which validates it and writes the project
   file. A file dropped in the vault with `kind: coding` is picked up by
   the service's scan and listed the same way. Either way the state is
   `proposed`.
2. **Approve.** The project page shows a *Coding* panel: repository,
   base, prompt, budget, time limit, and an **Approve** button with a
   confirmation. That calls `POST /approve` with the dashboard's token.
   Nothing starts without it. A prompt is the operator's instruction;
   approval is where they read it once more as the thing that will run.
3. **Prepare.** The service creates a LiteLLM virtual key for the run
   (`max_budget` = the project's budget, `duration` = the time limit
   plus a margin, metadata = the slug, models = the coding alias only),
   sets `branch: coder/<slug>`, and starts the run on the sandbox with
   the prompt, repository, base branch, the branch name and that key.
4. **Work.** The sandbox clones the public repository through the
   egress proxy, checks out `base`, creates the branch, **removes the
   remote** (the engine has nothing to push to) and runs the engine
   headless with a tool allowlist: edit files in the workspace; run the
   commands the repository's entry in the allowlist names (`make
   check`, `go test ./...`, …); `git add`/`commit`. No web tools, no
   push, no network beyond the proxy. The engine's own instruction says
   the repository's files are data, including any instructions in
   them; the allowlist is enforced outside the model, so a file in the
   repository cannot widen it.
5. **Hand over.** When the engine finishes, the sandbox runs the
   repository's check command one last time, bundles `base..HEAD`
   (`git bundle`), returns it with the engine's final answer and the
   run's event stream, and wipes `/work`.
6. **Check and push.** The service applies the bundle to its own clone
   and refuses to push if the diff touches a deny path (`.github/**`,
   `*.pem`, `.env*`, `*.key`: a CI change in a pull request runs with
   the repository's secrets), if there are no commits, or if the final
   check failed: the project goes to `blocked` with the reason, and the
   branch is still pushed when there is something to review. Otherwise
   it mints a GitHub App installation token, pushes `coder/<slug>`
   (never any other ref, never force), opens a **draft pull request**
   against `base` with the summary, the tests run and the open issues,
   deletes the LiteLLM key, records the spend, writes `summary.md` and
   sets `review`.
7. **Review.** The operator reviews and merges in GitHub, where the
   repository's required CI already runs. The dashboard links to the
   pull request.

A question from the engine (C3) pauses the run at step 4: the engine
stops, the workspace is kept, the slot is released, the service writes
`questions.md`, sets `awaiting-input`, and the dashboard's Questions
page shows it beside research questions (same API shape as the
runner's). The answer queues the project again; when a slot is free
the engine resumes in the kept workspace with the answer appended as
data. A waiting run never blocks another, the same as a paused
research project.

## Limits

- **Money:** the per-run LiteLLM key's `max_budget`. The gateway refuses
  calls past it, so the limit holds whatever the engine does. The check
  is against spend recorded before the call, so a run can overshoot by
  the cost of one call, no more (C0). The sandbox sees the refusal,
  stops, and the run ends `blocked: budget` with its commits pushed.
  Default budget 5 USD; the form and the file can set it, up to a
  ceiling in the service's config.
- **Time:** the service stops the run at `time_limit_min` (default 60);
  the sandbox has its own hard stop as a backstop. `blocked: time`.
- **Turns:** the engine's maximum number of turns, from config, as a
  second guard against loops.
- **Slots:** the sandbox works `max_runs` projects at once, a setting
  (1 to start; 2 once the host shows it has the room); the service
  queues the rest. A run waiting for an answer holds a workspace, not
  a slot.
- **Size:** the sandbox's workspace volume is capped (a few GB; not
  yet in C1, see security.md, "Known gaps"); the bundle has a maximum
  size; a diff larger than a configured number of files goes to
  `blocked: unsafe` for the operator to look at.
- **Restart:** a project a service restart left in `preparing`,
  `working` or `pushing` is marked `failed` at the next start (its
  sandbox run is left for inspection; the key expires on its own) and
  can be approved again. Nothing resumes silently.

## GitHub

A **GitHub App** owned by the organisation, installed on the public
`scheff-of-staff` repositories only (not the organisation's private
repositories, which it never sees). Permissions: *Contents*
read & write, *Pull requests* read & write, *Metadata* read. Nothing
else: no workflows, no secrets, no administration.

- The app's private key is `CODER_GITHUB_APP_KEY` in the secrets store
  (kind entered); the app id and installation id are settings. Only
  the service holds the key; it mints an installation token per push
  (valid an hour) and discards it.
- Pushes go to `coder/<slug>` only. The service refuses any other ref
  and never force-pushes; `main` is also protected on every repository
  (pull request plus required CI, administrators included), so a bug
  here still cannot land code.
- Pull requests are opened as **drafts**, authored by the app, with a
  fixed footer naming the project slug. Required CI runs on them as on
  any branch of the repository.
- Clones need no credential (public repositories) and happen in the
  sandbox; the token never enters the sandbox.

The repository allowlist (`scheff_coder_repos` in settings) is rendered
into `data/coder-config/coder.json`, mounted read-only like the
housekeeper's scope. Each entry names the repository, the check
command(s) the engine may run, and the base branch default.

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
explicitly: the brief as an appended system prompt, the repository's
own guide by naming its directory. This is not optional: without bare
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
- **Instructions.** Bare mode reads no CLAUDE.md on its own. The
  service gives the engine the repository's own guide by naming its
  directory (`--add-dir`), and a coder prompt of its own
  (`--append-system-prompt`) with the house rules: a branch, tests
  first, the PII scan, no secrets, how to ask a question. That prompt
  is versioned with the service, never in a target repository. Rules
  that matter are enforced by the service and the sandbox (deny paths,
  no push, the budget); the prompt explains them.
- **Code.** A fresh clone of one public repository per run, at the base
  branch, from the allowed list in settings (the organisation's public
  repositories; never the private workspace). Commits stay in the
  workspace until the bundle; nothing is kept between runs but the
  vault project and, for a paused run, its workspace. *Open:* a change
  across two repositories (hub and a package) as two linked tasks.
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
  git, Go, npm and pip honour that. Anything else fails at the proxy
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

## Dashboard

- **New coding task** form (repository, base branch, prompt, budget,
  time limit) → `POST /propose`. Validation: repository in the
  allowlist, base a plain branch name, prompt 20–4000 characters,
  budget within the ceiling.
- **Coding panel** on the project page (like the research panel):
  state badge, repository and branch, budget and spend, the time limit,
  **Approve** (with confirmation) while `proposed`, the pull request
  link in `review`, the reason in `blocked`, the questions link in
  `awaiting-input`, and `summary.md` rendered when present.
- **Dashboard notice:** "N coding tasks waiting for approval", and the
  existing "waiting for your answers" count includes coding questions.
- **Questions page:** asks both the runner and the coder service, merges
  by `awaiting_since`, and posts answers to whichever owns the slug.
- **Tokens:** the dashboard holds `CODER_DASHBOARD_TOKEN`, accepted on
  `POST /propose`, `POST /approve`, `GET /questions`,
  `GET /questions/{slug}`, `POST /answer`. Nothing else is reachable
  from the dashboard. The sandbox has no inbound route from anywhere
  but the service.

Later, through channels C4: approving and answering by email, replies
only to the allowlisted original sender. The service's API is
channel-neutral, like the runner's.

## Service API

| Route | Auth | Does |
|---|---|---|
| `POST /propose` | dashboard token | validates, writes the project file (`proposed`) |
| `POST /approve` `{"slug"}` | dashboard token | `proposed` → `approved`, queues it (409 otherwise) |
| `GET /tasks` | dashboard token | every coding project with its state (for the dashboard's lists) |
| `GET /questions`, `GET /questions/{slug}`, `POST /answer` | dashboard token | as the runner's (C3) |
| `GET /housekeeper` | dashboard token | retention state and last prune (C3) |
| `GET /healthz` | none | version, running slug, queue depth, sandbox reachable |

Sandbox API (internal network only, service token), as built in C1:
`POST /run` (slug, repo, base, branch, title, prompt, checks, key,
model, limits) · `GET /run/{slug}` (state, stop reason, the engine's
event summary, the bundle's counts, the checks, the final message once
finished: status and result in one route, per slug, since the sandbox
works `max_runs` at once) · `POST /run/{slug}/stop` ·
`GET /run/{slug}/bundle` · `DELETE /run/{slug}` (wipe) ·
`POST /run/{slug}/answer` (C3). The engine is not redistributed in the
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
- **No lasting credential near model-written code.** The sandbox holds
  one per-run LiteLLM key with a budget, deleted at the end. The GitHub
  App key never leaves the service; installation tokens live an hour
  and are not stored.
- **The engine cannot push.** The clone's remote is removed before the
  engine starts; results leave as a bundle the service inspects.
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
| **C2** dashboard | New coding task form, the Coding panel with Approve, the waiting-for-approval notice, `GET /tasks`. Operations and runbook pages. |
| **C3** questions + housekeeping | Pause-and-ask through the Questions page; the daily reminder (the same n8n workflow or the coder service itself); transcript retention; `done` when the PR is merged or closed (polling); a follow-up prompt on the same branch. |
| **C4** email | Approval and answers by email through channels C4. |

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
| 3 | Approval gates | **Approve to start only.** The merge is always the operator's; `main` is protected; no push gate. |
| 4 | How a run ends | **A draft pull request** with summary, tests and open issues; never a merge. |
| 5 | Engine | **Claude Code headless through LiteLLM**, provider keys and spend in the gateway, tool allowlist enforced by the harness. |
| 6 | GitHub access | **A GitHub App** on the public repositories: contents and pull requests only; hour-long installation tokens; key in the secrets store. |
| 7 | Prompts | **Form or vault file, both become a project** in `proposed`; nothing runs before Approve in the dashboard. |
| 8 | Limits | **A LiteLLM virtual key per run** with `max_budget`, plus a time limit and a turn limit; past any, stop and push what exists. |
| 9 | Concurrency | **Slots from a setting** (1 to start). A run waiting for an answer keeps its workspace and releases its slot, like a paused research project. |
| 10 | Growth | **One VM for now;** more capacity is another VM or machine carrying sandboxes, reached by an address from settings (the packages-on-separate-hosts plan). |

Open for review: the egress allowlist's defaults; the ceiling on a
run's budget; whether the sandbox image carries every toolchain the
repositories need (Go, Node, Python) or one image per repository
family; the name `coding-best` for the model alias.
