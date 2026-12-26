# Research agent network — design

Status: **R0 + G0 + R1 + R2 + R3 + R4 + H0 shipped** (shaped and approved 2026-11-15). Repos: `scheff-forager` 0.5.2, `scheff-runner` 0.5.2 (with the H0 housekeeper; 0.5.1 logs a paused run as `paused`; 0.5.2 logs its real version at startup). Validation is optional: runner-wide `RUNNER_VALIDATION=off` or per project `validate: false`. So are questions (R4): `RUNNER_QUESTIONS=off` or per project `questions: no`.
Owner: the operator. This doc is the §9.1 plan-of-record for the research
capability and the first two repo extractions. Mark it up before R0
starts; it becomes stale the moment code contradicts it, so each
phase updates this file in the same change.

---

## 1. What this is

A new event class: email to `yourname+research@…` spawns an
autonomous research pipeline that gathers sources, drafts findings,
validates and classifies them, and produces a report — tracked as a
first-class project in the existing Projects infrastructure, with
all human interaction happening inside the tailnet.

Decisions locked 2026-11-15:

| Decision | Choice |
|---|---|
| Orchestration runtime | Hand-rolled **Go runner** (no agent framework), LiteLLM for all inference |
| Agent → the operator channel | SPA questions inbox + **fixed-recipient** notify ping; agent never composes email |
| Source gathering | **Standalone pluggable gatherer service** (own repo, shareable); external search API is just one plugin, not the architecture |
| Repo strategy | Extract runner + gatherer as image-shipped repos; everything else stays monorepo |

## 2. Shape: three roles, one runner, one gatherer

The "research agent / validator agent / reports agent" are **three
roles, not three services**: distinct system prompts, tool
allowlists, and budgets executed by one Go runner over shared state.
The pipeline is the evaluator–optimizer pattern plus a reporting
stage. Pipelines with explicit state beat free-running swarms for
reliability, debuggability, and cost control.

The **gatherer** is deliberately separate from the runner:

- Gatherer = mechanical recall. Discover → fetch → extract → score
  candidate documents. Cheap models only. No vault access.
- Runner = expensive judgment. Decide what becomes a finding, what
  needs validation, what the report says. Vault access scoped to the
  project subtree.

This split is also the reuse story: the reading-list web-search
phase (July backlog) is literally the gatherer with interests as the
directive, and the article source-ingest fetch stack (browser UA +
Wayback fallback) eventually migrates INTO the gatherer so there is
one hardened fetch path instead of three.

```
Gmail (yourname+research)                        the operator
      │                                         ▲
      ▼                                         │ questions inbox,
intake→research_create ─POST /jobs─┐            │ status, report
  (parse level, create project,    │      ┌─────┴─────┐
   mint LiteLLM virtual key)       │      │ Scheff SPA │
                                   │      └─────┬─────┘
n8n notify_operator ◀──ping────┐   │            │ POST /answer
  (recipient + template        │   ▼            ▼
   HARDCODED server-side)      │  ┌──────────────────┐
                               └──│  scheff-runner    │◀──LiteLLM
                                  │  researcher →     │   (virtual key
                                  │  validator →      │    per project,
                                  │  reporter         │    budget caps)
                                  └───┬──────────┬────┘
                        scoped writes │          │ POST /gather
                                      ▼          ▼
                     04_Projects/<slug>/   ┌──────────┐
                                           │ gatherer │◀──LiteLLM
                                           │ (plugins)│   (research-utility
                                           └──────────┘    alias)
```

n8n remains transport only: intake polling and the notify ping.
Long-running, resumable loops do not fit vm2 Code nodes.

## 3. The gatherer (standalone, pluggable, shareable)

Purpose: given a research directive, produce normalized **evidence
documents**. Other people should be able to run it with their own
source mix — the contract is the product.

### 3.1 Contract

`POST /gather` →

```json
{
  "id": "job uuid",
  "directive": "what we are researching, 1-3 sentences",
  "queries": ["generated search queries"],
  "seeds": ["https://explicit-urls-from-the-request"],
  "scope": { "max_docs": 40, "time_window_days": 0, "max_fetch_bytes": 2000000 },
  "providers": ["tavily", "rss", "seeds"],
  "callback": "http://runner:8080/gather-results"
}
```

Each result is an **EvidenceDoc**:

```json
{
  "id": "sha256 of canonical url",
  "source": { "provider": "web", "url": "...", "fetched_at": "RFC3339" },
  "title": "...",
  "mime": "text/html | application/pdf | text/markdown",
  "text": "extracted text, capped",
  "summary": "cheap-model abstract, 3-5 sentences",
  "people": ["named authors/subjects found in the doc"],
  "published_at": "best-effort",
  "weight": 0.73,
  "validity": 0.8
}
```

`weight` = relevance to the directive (cheap-model judgment).
`validity` = source-credibility heuristic (domain class, author
presence, publication date, cross-reference count) blended with a
cheap-model score. Both are advisory inputs to the researcher, not
verdicts.

### 3.2 Plugin architecture

Three plugin kinds behind Go interfaces, **compiled-in registry**
(Go's runtime plugin system is a trap; config enables/disables):

- **Discovery** — produces candidate URLs/documents from queries:
  `tavily` (or brave/exa), `rss`, `sitemap`, `seeds`, `vault`
  (search our own Qdrant), later `sharepoint`.
- **Fetcher** — retrieves bytes: `http` (port the browser-UA +
  Wayback fallback from source_ingest), `pdf`, `file`.
- **Processor** — extract / summarize / score via the
  `research-utility` LiteLLM alias.

### 3.3 Model reality check (the "Gemma thing")

Two corrections to fold in:

1. **A model is not an index.** Discovery on the open web requires a
   search index (Tavily/Brave/Exa), a crawl frontier, or feeds. A
   small model generates queries, filters relevance, extracts, and
   scores — it cannot *find* URLs. So: search APIs are demoted to
   plugins (your instinct), but at least one discovery plugin beyond
   `seeds` is needed before side quests mean anything. Tavily free
   tier is the pragmatic default while the plugin set grows.
2. **Gemma-class locally is a later swap, not a blocker.** All
   gatherer inference goes through one LiteLLM alias
   (`research-utility`). Point it at `openai-fast` today
   (fractions of a cent per doc); re-point it at Ollama/Gemma when
   local inference lands (on the roadmap) with
   zero code change. On a CPU-only host, Gemma 3
   4B-class at Q4 runs ~5–15 tok/s, fine for background batch
   extraction, not for anything latency-sensitive.

### 3.4 SharePoint / corporate sources

Design the Discovery interface now; **defer the connector**. Corporate
content entering the personal vault crosses the same boundary as the
corporate-assistant bridge concept and needs the same sanitization thinking
before any build. Not an MVP concern.

## 4. The runner

Go service. Owns:

- **Job queue** (SQLite): research projects, status transitions,
  concurrency cap (start at 1, max 2).
- **Role execution**: researcher / validator / reporter prompts with
  per-role tool allowlists; tool-use loop against LiteLLM.
- **Budget enforcement**: one LiteLLM virtual key per project,
  budget set at intake; runner also tracks per-stage spend and
  writes it to the project Log (SPA shows "researching · $1.80 of
  $5.00").
- **Vault writes** confined to `04_Projects/<slug>.md` +
  `04_Projects/<slug>/research/**`. This file-scope restriction is
  the prompt-injection boundary; the validator is quality control,
  never the security boundary.
- **HTTP API** (token-authed, compose network only):
  `POST /jobs` (intake), `POST /answer` (SPA), `POST /gather-results`
  (gatherer callback), `GET /status/<slug>` (SPA cards).

### 4.1 Status machine

**In-line revision (R0):** research projects carry *two* status
fields, not one. `status` stays the existing coarse enum
(`active|paused|done|archived`) so the Projects index, the capture
picker, and the update-project workflow keep working untouched;
`research_status` carries the fine-grained machine below. The runner
owns `research_status` and mirrors it into `status` (anything
in-flight → `active`, `parked-budget` → `paused`, `done` → `done`).

Front matter: `kind: research`, `level`, `budget_usd`, `spend_usd`,
`seeds`, `source_email_id`, plus

```
requested → researching → validating → revising → reporting → done
                 │              │
                 └── awaiting-input ──┘        parked-budget (from any)
```

`revising → validating` loops are capped at **2 rounds**; leftover
disagreements become operator questions instead of token burn.

**R4 (built):** the runner pauses at two points, at most twice per
project: after planning, when the request is too ambiguous to research
(up to 3 clarifying questions, before any sources are gathered), and
after the revision rounds, when the validator still disputes findings.
Pausing sets `research_status: awaiting-input` (mirrored to `status:
active`), `questions_open: N` and `awaiting_since`. Answering sets it
back to `requested`; the runner resumes from its saved state (§6) with
the answers appended to the request as data, so a resume doesn't pay
for planning or gathering twice. `questions: no` on a project, or
`RUNNER_QUESTIONS=off`, turns the pauses off.

**R1 addition:** `failed` (mirrored to `status: paused`) for runs that
error out; the stage and reason go in the project Log. To run it
again, fix the cause and press **Run again** on the project's page
(§5), or set `research_status: requested` by hand. **R1 design note:** the
vault *is* the queue — the runner scans for `requested` projects every
2 minutes and the intake's `POST /jobs` is only a nudge, so the SQLite
queue in §4 was not needed.

### 4.2 Vault layout per project

```
04_Projects/<slug>.md              # master: level, status, budget, spend, ## Log
04_Projects/<slug>/research/
  findings/<date>-<slug>.md        # one file per finding
  questions.md                     # agent questions + the operator's answers
  report.md                        # reporter output
```

Finding front matter (the inter-role contract):

```yaml
kind: research-finding
classification: relevant   # relevant | complementary | spurious-noted | irrelevant
confidence: high
source_url: "https://..."
source_people: ["Jane Doe (author)"]
side_quest: false          # or parent finding filename
validator_notes: ""
status: draft              # draft | validated | needs-revision
```

`source_people` feeds the report's References section (links **and**
people) — which also closes the July backlog item about citing
sources at the end of articles/research.

### 4.3 Side quests

Allowed, bounded: max 3 per project, each names its parent finding
and a one-line justification; validator classifies their output with
the same taxonomy ('complementary' / 'spurious-noted' exist exactly
for this). Side-quest budget ≤ ~25% of project budget.

### 4.4 Levels

Subject tag `[brief] | [standard] | [deep]`, default standard.
Level biases report template, side-quest allowance, and model mix
(brief = fast models, validator skipped; deep = claude-best
validation + counter-arguments + open-questions sections).

### 4.5 Housekeeper (fourth role, scheduled)

The operator's addition 2026-11-15: a scheduled role whose **scope is a
config file, not code**, so what gets cleaned is easy to review and
extend without a deploy. Initial scope:

- prune runner transcripts / resume-state older than 14 days (§6)
- reduce completed captures older than N days to a one-line synopsis
  in the owning project's Log, move the file to `99_Archive`
- after a research report is done: delete findings classified
  `irrelevant`, compact `spurious-noted` into a report appendix
- clean stale digests / "chuff" under rules added to the scope file

Runs inside the same runner (same budget + audit machinery) on a
schedule, with a **dry-run mode** that reports what it *would* do.
Destructive actions are gated by an explicit allowlist of directories
it may touch. It is never silent: every run appends a Log entry and
the dashboard shows "housekeeper: N pruned / M archived".

**As built (H0, runner 0.5.0):** scoped to files the runner made
(operator decision 2026-12-06); the captures and digests jobs above
stay ideas. Two jobs, each on only if its directory is in the scope's
`allow`:

- `state`: remove paused-run state older than 14 days (§6). A project
  still waiting for answers is set to `failed`, with a Log line on how
  to start over.
- `04_Projects/*/research`: once a `done` report is 3 days old, delete
  `irrelevant` findings and fold `spurious-noted` ones into an
  "Appendix: also noted" at the end of the report.

The scope is JSON, rendered by the deploy from settings
(`housekeeper.json.j2`) into `data/runner-config/` and mounted
read-only; the runner rejects unknown keys and any other `allow`
value. Dry run until `scheff_runner_housekeeper_dry_run: false`. Each
run's report is in the runner's log and at `GET /housekeeper`; the
dashboard shows the last run in one line under its footer, and every
project it changes gets a Log line.

### 4.5b Notifications (R3, revised)

The planned fixed-recipient *email* ping was dropped: CONTRIBUTING.md
forbids email send, and the Gmail credential is read-only. Instead
`research_publish.json` writes one **Inbox capture** per outcome
(done / failed / parked-budget), linked to the project via
`project_resolved` and deduped by `notified_status` on the project.
Because of that, a project that is run again and stops the same way
gets no second capture: its page and its Log show it.
A push channel (for example ntfy over the tailnet) would need
explicit approval.

### 4.6 Consuming reports (added 2026-11-15)

- **SPA:** `/report?slug=<slug>` renders the report as a full reading
  page with **Copy as Markdown** and **Open in Chat ↗**; the project's
  research panel links to it.
- **OpenWebUI:** `workflows/research_publish.json` (n8n, every 10 min)
  uploads each `done` report into the **Scheff Research** knowledge
  collection, replacing the old copy when a report is regenerated, and
  records `openwebui_file_id` / `openwebui_published_at` on the project.
  In a chat, `#` → *Scheff Research* attaches all reports, or pick one
  by name. n8n holds the OpenWebUI key, not the runner, so the research
  agent never gains write access to the chat surface.

## 5. Communication channel

**As built (R4):** when the runner needs the operator it writes the
questions to `questions.md`, flips the project to `awaiting-input` and
stops. It has a raise-hand capability, never a send capability.

- **Dashboard.** `/questions` lists every project waiting, with one
  answer box per question; the dashboard shows "N research projects
  waiting for your answers" and the project page links to its
  questions. Answers go to the runner's `POST /answer` (each up to
  1000 characters; a blank one lets the researcher decide) and the
  project resumes within a couple of minutes.
- **Reminder.** `research_publish.json` (n8n, every 10 minutes) drops
  an Inbox capture when a project pauses, then one a day while it
  waits (`awaiting_reminded_at` on the project). A project waits until
  answered; nothing times out.
- **Run again.** A project that stopped (`failed`, or
  `parked-budget`) goes back in the queue from its own page: the
  research panel shows the budget and a **Run again** button, and the
  dashboard calls the runner's `POST /retry` (scheff-runner 0.5.5)
  with the slug and the budget in the box (none when it is empty). The
  runner owns the change: it sets `research_status: requested`, the
  new `budget_usd` and a Log line, and queues the project. It refuses
  anything but a stopped project, a budget that isn't above what was
  spent, and a budget over 100; the refusal is shown at the form, and
  the panel is swapped in place either way.
- **Tokens.** The SPA holds `RUNNER_ANSWER_TOKEN`, which the runner
  accepts only on the dashboard's routes: `GET /questions`,
  `GET /questions/{slug}`, `POST /answer`, `GET /housekeeper` and
  `POST /retry`. Creating a project is n8n's (the research-create
  webhook), and `POST /jobs` and `GET /status` need `RUNNER_TOKEN`,
  which only n8n holds. The runner ignores an answer token equal to
  the job token.
- **Answers are data.** They're appended to the request under a
  heading that says so, never as instructions to the model, and kept
  in `questions.md` next to the questions.
- **Later (C4).** Asking and answering by email goes through the
  channels gateway (replies only to the allowlisted original sender).
  The runner's API is channel-neutral, so that needs no runner change.

## 6. Transcript retention (documented exception)

CONTRIBUTING.md (Logging) forbids logging prompt/response content. A resumable agent
must persist conversation state, which *is* content. Policy:

- Structured findings/questions/report → vault (operator-facing).
- Resume state + transcripts → runner data volume only, retained
  **14 days**, then pruned. Never in git, never in the vault, never
  in service logs.

**As built (R4):** the runner keeps no transcripts. A paused project's
saved state (queries, gathered sources, draft findings, validation)
is one JSON file per project in `data/runner/state/` (mode 0600, the
runner's uid only), deleted when the project finishes. A project
abandoned while waiting leaves its file behind; H0 prunes those after
14 days.

**Signed off by the operator 2026-11-15.** The prune is a housekeeper job
(§4.5, Phase H) rather than an ad-hoc cron, so its scope lives in
the same reviewable config as every other cleanup rule. Mirror this
section into `docs/security.md` when the runner lands.

## 7. Repo map

| Repo | Contents | Ships as |
|---|---|---|
| `scheffofstaff` (existing) | SPA, n8n workflows, ansible, compose, vault-template, docs | ansible source sync (unchanged) |
| `scheff-runner` (new) | Go runner: roles, queue, budgets, vault writes, API | GHCR image; compose pulls a tag |
| gatherer (new, name TBD — candidates: `forager`, `gleaner`) | Go gatherer + plugin SPI; generic contract, shareable | GHCR image; compose pulls a tag |

Image-shipped repos mean: no source sync to the host, no
`make build-spa` equivalent — version bump in compose, `pull && up -d`.
This is the extraction template for anything else that splits later.

Monorepo additions: `docs/contracts.md` documenting the seams
(webhook payloads + tokens, EvidenceDoc, finding front matter,
runner API) so future extractions cut along documented lines.

Explicitly NOT splitting now: SPA/GUI, gmail input, writing surface.
OpenWebUI is upstream software — the real question there is the
everyday-inference front door (own shape session; the Qdrant RAG
half already exists as quiet infra).

## 8. Build phases

| Phase | Scope |
|---|---|
| **R0** | Intake plumbing: `Scheff/Research` label → n8n → research project in vault, `kind: research` badge in SPA. No agent. |
| **G0** | Gatherer skeleton in its own repo: contract above, `seeds` discovery + `http` fetcher (ported from source_ingest) + extract/score processors via `research-utility` alias. One search plugin (Tavily) behind config. |
| **R1** | Runner skeleton in its own repo: single-shot researcher consuming gatherer output, writes findings + naive report, budget enforced. Already useful. |
| **R2** | Validator pass + classification + capped revision loop. |
| **R3** | Reporter with levels, References (links + people), notify-on-done ping. |
| **R4** | Interactive questions: `awaiting-input`, SPA questions inbox, answer → resume. Hardest state work; deliberately after the linear path is trusted. |
| **R5** | Queue hardening, spend dashboard, side-quest tuning, golden-topic evals, more gatherer plugins (`rss`, `pdf`, `vault`). |
| **H0** | Housekeeper role (§4.5): scheduled run, config-file scope, dry-run mode, directory allowlist. First job is the §6 transcript prune. Needs the runner, so lands after R1; can precede R2 if transcript volume demands it. |

Each phase ships alone. R0+G0 can proceed in parallel.

## 9. Tuning doctrine

- Structured handoffs everywhere; every stage testable from fixtures.
- Golden topics: 2–3 reference requests; rerun + diff reports on any
  prompt change.
- Model mix: cheap for gather/extract, best for validator and final
  report. Validator on claude-best is cheap insurance (one call per
  finding).
- Closed classification enum. First candidate addition if ever:
  `contradicts` — contradiction is what reporters bury.
- Per-stage spend telemetry into the project Log.
- UNTRUSTED framing on all fetched content end-to-end; findings are
  schema-validated before any vault write.

## 10. Prior art (steal, don't adopt)

- Anthropic "Building effective agents" — orchestrator-workers +
  evaluator-optimizer; this design is those two patterns.
- gpt-researcher — plan → parallel search → curate → write with
  citations; closest OSS analog to R1–R3; read its report templates.
- STORM (Stanford) — perspective-driven question asking before
  writing; stealable for the researcher's planning step.
- Deep Research products (OpenAI/Gemini/Claude) — the report-quality
  bar: outline-first, inline citations, explicit "couldn't verify".
- LangGraph / CrewAI / AG2 — considered, not adopted; the Go runner
  + explicit status machine covers the need without the framework.
