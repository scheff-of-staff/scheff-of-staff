# Contracts

Version **0.16** (2026-12-29). The interfaces between Scheff of Staff
packages. Each package may change its internals freely; changes here
need a version bump and a note in the changelog at the bottom.

Packages: orchestrator,
forager, research agent (scheff-runner), writer, reader, intake.

## 1. The vault is the integration bus

A vault is a folder of Markdown files with YAML front matter (Obsidian
compatible). Packages integrate by reading and writing files in agreed
places, and use HTTP only to nudge or request work. A package must
work against any vault root (`*_VAULT_PATH`), never a hard-coded path.

| Folder | Owner (writes) | Readers | Contents |
|---|---|---|---|
| `00_Inbox/` | orchestrator, intake | orchestrator | captures (one file each) |
| `01_Daily/` | operator | — | daily notes |
| `04_Projects/<slug>.md` | orchestrator (front matter, e.g. status; Log); research agent for `kind: research`; writer for the body above `## Log` only | all | project master file |
| `04_Projects/<slug>/revisions/` | writer | writer | body snapshots, `YYYY-MM-DD-HHMMSS.md` |
| `04_Projects/<slug>/attachments/` | writer | writer | pasted images (checked by content) |
| `04_Projects/<slug>/chat.md` | writer | writer | writing-assistant thread |
| `04_Projects/<slug>/research/` | research agent | orchestrator, writer | findings, report |
| `04_Projects/<slug>/sources/` | writer (URL via forager, pasted text, PDF upload) | writer, research agent | source extracts |
| `05_Briefs/` | orchestrator | orchestrator | briefs, focus payloads |
| `.writer/voice/` | writer | writer | voice builder staging: pieces of the operator's own writing, keep decisions (`<id>.kept.json`) and the latest draft (`draft.json`); never read by Transform or chat |
| `06_Reference/` | operator: by hand, via chat, or by an explicit operator action in a package UI (e.g. adding a topic in the reader). Never a package's own judgment. | all | `interests.md`, `profile.md`, `contacts.md`, `newsletter_senders.md`, `tone/` |
| `07_Reading/{queue,saved,archive}/` | reader (scheff-reader) only, including newsletter stories (from scheff-intake, P4d) and links the orchestrator saves through `POST /api/v1/saved` (captured links, brief links; P5a). | orchestrator | reading items; the folder is the state |
| `99_Archive/` | orchestrator | — | archived captures |

**Write-scope rule.** A package writes only where this table says it
owns. The research agent and the writer enforce their scope in code
(slug regex plus a post-clean path prefix check); other packages must
do the same. The writer preserves front matter and everything from the
first `## Log` line onward when it saves a body.

## 2. Identifiers

- **Slug:** `^[a-z0-9][a-z0-9-]{0,39}$`. It names a project file and
  its folder, and is unique within `04_Projects/`.
- **Item files:** `YYYY-MM-DD-<slugified-title>[-N].md`.
- **URL identity:** reading and evidence dedupe on the URL string; the
  reader strips fragments (`#…`) before comparing.
- **Timestamps:** RFC 3339 UTC (`2026-11-15T06:30:00Z`).

## 3. Front-matter schemas

Unknown keys must be preserved by any package that rewrites a file.
Quoted strings use YAML double quotes with `\"` and `\\` escapes.

### Project (`04_Projects/<slug>.md`)

| Key | Type | Notes |
|---|---|---|
| `type` | `project` | |
| `status` | `active\|paused\|done\|archived` | the coarse state every consumer reads |
| `kind` | `research` \| `coding` \| absent | absent = ordinary project |
| `created`, `started` | timestamp, date | |

Body: free Markdown above a literal `## Log` heading. Packages only
**append** bullets under `## Log`, never edit above it.

### Research project (adds to Project, `kind: research`)

| Key | Type | Written by |
|---|---|---|
| `research_status` | `requested\|researching\|reporting\|validating\|revising\|awaiting-input\|parked-budget\|failed\|done` | intake / orchestrator (`requested`), research agent (rest; and `requested` again when the operator answers its questions or runs a stopped project again, 0.10) |
| `level` | `brief\|standard\|deep` | creator |
| `budget_usd`, `spend_usd` | number | creator / research agent (`budget_usd` too, with the operator's new budget, when a stopped project is run again: 0.10) |
| `directive` | string ≤300 | creator (full text under `## Request`) |
| `seeds` | `["url", …]` | creator |
| `source` | `research-spa\|research-openwebui\|research-api\|research-intake` | creator (`research-intake`: a request by email, through scheff-intake) |
| `source_email_id`, `source_email_from` | string (quoted) | creator, for `research-intake` only |
| `validate` | bool, default true | creator |
| `report`, `findings_count`, `sources_count` | path, int, int | research agent |
| `validated`, `validation_score`, `findings_validated`, `findings_disputed`, `findings_rejected`, `revisions` | | research agent |
| `notified_status`, `openwebui_file_id`, `openwebui_published_at` | | orchestrator |

Mirror rule: `status` = `done` when `research_status` is `done`;
`paused` for `parked-budget` / `failed`; otherwise `active`.

### Coding project (adds to Project, `kind: coding`; contract 0.7, the thread 0.8)

| Key | Type | Written by |
|---|---|---|
| `coding_status` | `proposed\|approved\|preparing\|working\|awaiting-input\|pushing\|review\|blocked\|failed\|done` | creator (`proposed`), the operator's approval (`approved`), the coding agent (rest) |
| `repo`, `base` | `owner/name` (in the agent's allowlist), branch name | creator |
| `branch` | `coder/<slug>` | coding agent |
| `model` | alias (`coding-best`), one of the agent's `models` | creator; the operator, before approval or in their turn (scheff-coder 0.4.0) |
| `effort` | `low\|medium\|high\|xhigh\|max`, or absent or `""` for the engine's default; optional | creator (the agent's `effort` setting); the operator, before approval or in their turn (scheff-coder 0.4.0) |
| `budget_usd`, `time_limit_min` | number, within the agent's ceilings | creator |
| `spend_usd`, `commits`, `files_changed`, `run_id`, `started`, `finished` | | coding agent |
| `pr_url`, `pr_number` | quoted string, int | coding agent, once a draft pull request is open |
| `blocked_reason` | `budget\|time\|turns\|tests\|unsafe\|stopped\|auto\|error` (`nothing` in 0.7 records) | coding agent, with `blocked` |
| `thread_budget_usd` | number, within the thread ceiling; optional | creator, the operator's reply |
| `runs`, `auto_runs`, `outcome`, `head`, `your_turn_since`, `replied_at`, `closed_at` | int, int, `question\|continue\|done`, commit, timestamps | coding agent |
| `source` | `form\|file` | creator |
| `approved_at` | timestamp | the approval |

The prompt is the body under `## Request`, up to `## Log`. Mirror
rule: `status` = `done` when `coding_status` is `done`; `paused` for
`blocked` / `failed`; otherwise `active`. Each run writes
`04_Projects/<slug>/coding/summary.md` (`type: coding-summary`:
outcome, pull request, commits and files, checks with the output of
failed ones, the engine's closing message marked as model output), and
the thread keeps `04_Projects/<slug>/coding/thread.md` (the brief, then
each run's answer and each reply, in order). The agent writes nothing
else in the vault. Schema and states:
[scheff-coder README](https://github.com/scheff-of-staff/scheff-coder#the-project-file).

### Finding (`04_Projects/<slug>/research/findings/*.md`)

`kind: research-finding`, `project`, `classification`
(`relevant|complementary|spurious-noted|irrelevant`), `confidence`
(`high|medium|low`), `source_url`, `source_urls`, `source_people`,
`side_quest`, `validator_verdict` (`supported|partial|unsupported|none`),
`validator_notes`, `status` (`draft|validated|disputed|rejected`),
`created`.

### Report (`04_Projects/<slug>/research/report.md`)

`kind: research-report`, `project`, `level`, `generated`, `model`,
`sources_gathered`, `sources_used`, `findings`, `spend_usd`,
`validated`, `validation_score`, `validator_model`, `revisions`,
`written_by` (`reporter|researcher`), `report_model` / `report_note`.
Body ends with `## Validation` and `## References` sections.

### User profile (`06_Reference/profile.md`)

The operator's own description of themselves, hand-edited (never
written by a package). The body is free text (the writer grounds its
Transform pass in it). Optional front matter that packages may use to
address the user:

| Key | Type | Rule |
|---|---|---|
| `name` | string | how to refer to the user. Plain name characters (letters, spaces, `.`, `'`, `-`), at most 40 characters and five words; anything else is ignored |
| `pronouns` | `he/him\|she/her\|they/them\|…` | the first word picks the possessive (`his`, `her`, `their`). Never inferred from the name |

Absent or unusable, packages use neutral wording ("the operator",
"their"). With a name but unknown pronouns, they repeat the name
("Robin's") rather than guess. A future multi-user deployment keeps one
profile per user's vault; a user without a vault has none.

### Reading item (`07_Reading/{queue,saved,archive}/*.md`)

`kind` (`reading-item` in queue/archive, `reading-saved` in saved),
`url`, `title`, `source` (`web|rss|newsletter|capture|brief|research`),
`interest`, `score` (0–10), `validity` (0–1), `added_at`,
`published_at`, `people`, `via` (`direct|wayback`); saved adds
`saved_at`; archive adds `archived_at`, `archive_reason`
(`done|discarded|expired`); newsletters add `newsletter`,
`newsletter_subject`, `source_email_id`. Body: `## Title`, summary,
optional bullets, `[Read the source ↗](url)`.

Since 0.9 the reader records opens: `opened_at` (the first),
`last_opened_at` (the latest) and `opens` (a count), written when the
item's tracked link is followed and kept through save, done, discard
and expiry. All three are absent until the first open, so a reader of
these files must treat them as optional.

### Capture (`00_Inbox/*.md`)

`created`, `title`, `category`, `source`, `source_email_id`,
`project_suggestion_type` (`existing|new|none`),
`project_suggestion_slug`, `project_suggestion_description`,
`project_resolved` (slug or null), `status`
(`open|done|deferred|future|tbd`), `done_at`, `due`, `priority`
(`high|med|low|null`).

## 4. HTTP interfaces

All are internal (a private Docker network). Every request carries a
shared-secret header, compared in constant time. Each token is distinct.

| Service | Endpoint | Header | Contract |
|---|---|---|---|
| forager | `POST /gather` (contract 0.4: `raw_mime` returns PDF bytes; 0.6: `tags` and `session`, usage labels forwarded on the model calls made for the request), `GET /healthz`. Callers: research agent, writer, reader | `X-Forager-Token`, one per caller; each caller limited to its providers (contract 0.5) | [forager docs/contract.md](https://github.com/scheff-of-staff/scheff-forager/blob/main/docs/contract.md) |
| research agent | `POST /jobs {"slug"}` → 202; `GET /status/{slug}`; `GET /healthz` | `X-Runner-Token` | [scheff-runner README](https://github.com/scheff-of-staff/scheff-runner) |
| research agent, for the dashboard | `GET /questions`, `GET /questions/{slug}`, `POST /answer {"slug", "answers"}`, `GET /housekeeper`; `POST /retry {"slug", "budget_usd"?}` (0.10; a `failed` or `parked-budget` project goes back to `requested`: 200, or 409 with the reason; `budget_usd` more than what was spent and at most 100) | `X-Runner-Token` with the dashboard's own token (`RUNNER_ANSWER_TOKEN`), which opens these and nothing else | [scheff-runner README](https://github.com/scheff-of-staff/scheff-runner) |
| writer | `POST /api/v1/projects/{slug}/chat`; `GET /healthz` | `Authorization: Bearer` (`WRITER_API_TOKEN`; the API is off without it) | [scheff-writer README, "JSON API"](https://github.com/scheff-of-staff/scheff-writer#json-api) |
| reader | `POST /api/v1/gather` (202 / 409), `GET /api/v1/gather/status`, `POST /api/v1/saved` (save a link to the library: 201 saved / 200 already saved), `GET /healthz` | `Authorization: Bearer` (`READER_API_TOKEN`; off without it) | [scheff-reader README](https://github.com/scheff-of-staff/scheff-reader#saving-links-for-an-orchestrator) |
| reader | `POST /api/v1/newsletter` (one newsletter email; 200 with the result, or `already seen`; 503 when the model is down, nothing recorded, so intake retries: 0.4.1) | `Authorization: Bearer` (`READER_INTAKE_TOKEN`, which opens only this) | [scheff-reader README, "Newsletters"](https://github.com/scheff-of-staff/scheff-reader#newsletters) |
| reader | `GET /api/v1/picks?n=` (0.9; what to read next from the queue: never-opened items, today's first, best score, spread across interests; `n` 1–20, default 3; each pick has `title`, `path`, `url`, `source`, `interest`, `score`, `summary`, `added_at`, `new`, and the answer has `queue` and `unopened` counts). Link to the reader's address plus `path`, never to `url`. | `Authorization: Bearer` (`READER_PICKS_TOKEN`, which reads this one list and opens nothing else; off without it) | [scheff-reader README, "Picks"](https://github.com/scheff-of-staff/scheff-reader#picks-for-a-dashboard) |
| reader | `GET /go/{id}?t={signature}` (0.9; a tracked link, followed by a browser: records the open in the item's file, then 302 to the item's stored web address; 404 for anything else) | the link's own signature (keyed from the reader's sign-in token); no session | [scheff-reader README, "Tracked links"](https://github.com/scheff-of-staff/scheff-reader#tracked-links) |
| intake | `POST /api/v1/poll` (202 / 409; `?adopt=1` or `?adopt=<handlers>`), `GET /api/v1/status` (counts per route), `GET /healthz` | `Authorization: Bearer` (`INTAKE_API_TOKEN`) | [scheff-intake README](https://github.com/scheff-of-staff/scheff-intake#api) |
| coding agent (scheff-coder) | `POST /propose` (201 with the slug / 400 / 409), `POST /approve {"slug"}` (`proposed` → `approved`), `POST /request`, `POST /reply`, `POST /close`, `POST /stop` (0.8), `GET /tasks`, `GET /tasks/{slug}` (0.8: the brief, the thread and the live run), `POST /projects` (scheff-coder 0.5.0: a new repository on the allowlist, 201 with the steps / 400 / 409 / 502 / 503; 0.6.0 takes an optional `project_brief`, committed as `docs/brief.md`), `GET /repos` (the allowlist, both sources), `GET /stacks`, `POST /validate {"kind","text","model"?}` (scheff-coder 0.5.0: a brief, a guide or a prompt file read for intent toward the agent; 200 with the verdict and the findings / 400 / 429 while two model readings are on), `GET /maker` (scheff-coder 0.5.0: what is set for new projects, the key marked set, never its value), `POST /maker/check` (asks GitHub about the maker App and its installation; 200 with the App, the installation and notes / 502 with GitHub's words / 503 while new projects are off; 0.15: `held`, GitHub's word on the other keys the service holds), `POST /maker/key {"pem","dry_run"\|"confirm"}` and `DELETE /maker/key {"confirm"}` (0.15, scheff-coder 0.8.0: a maker key pasted on the coding setup page, proven with GitHub, used with the fingerprint the check showed; going back to the deploy's key; 400 / 403 / 409 / 422 / 429 / 502 / 503 with the reason), `POST /maker/app/manifest {"redirect_url"}` and `POST /maker/app {"code"}` (0.16, scheff-coder 0.9.0: the maker App made on the coding setup page by GitHub's manifest flow; the manifest for GitHub's new-App form, then the code GitHub sent back, traded for the App and its key; 422 with the App to delete when the service won't use it), `GET /healthz` | `X-Coder-Token`: the service's token, or the dashboard's (`CODER_DASHBOARD_TOKEN`), which opens the same routes; the dashboard's coding page is its caller. The key and App routes take the dashboard's token only, with `X-Coder-Operator`: the login the dashboard's sign-in let in (printable ASCII), which the service audits | [scheff-coder README, "API"](https://github.com/scheff-of-staff/scheff-coder#api) |
| coding sandbox | `POST /run`, `GET /run/{slug}`, `POST /run/{slug}/stop`, `GET /run/{slug}/bundle`, `DELETE /run/{slug}`, `GET /healthz`. On the internal `coder-net` only; the coding agent is its only caller | `X-Sandbox-Token` | [scheff-coder README, "The sandbox"](https://github.com/scheff-of-staff/scheff-coder#the-sandbox) |
| egress proxy | `CONNECT host:443` for the allowlisted hosts, `GET /healthz` (counts). On `coder-net` only; the sandbox is its only caller | none: the allowlist and the network are the control | [scheff-coder README, "The egress proxy"](https://github.com/scheff-of-staff/scheff-coder#the-egress-proxy) |
| model gateway (LiteLLM), for the dashboard | `GET /spend/logs/v2` and `GET /spend/tags` (0.12; the usage pages, read only: §5, "Reading them back") | `Authorization: Bearer` with the dashboard's usage key, `SPA_USAGE_KEY` (0.14; it was `LITELLM_MASTER_KEY`): it may call these two routes only, and its owner is a view-only user, so it reads every call's spend and can't call a model or change anything | [docs/operations.md, "Usage and cost"](operations.md#usage-and-cost) |
| orchestrator (n8n today) | `POST /webhook/<name>`; `research-create` takes `source: email` with `source_email_id` and `source_email_from` (from intake); from intake 0.2.0, `capture` and `research-create` may also carry `source_mailbox` (the name of the mailbox it came from, set only for mailboxes other than `default`, whose `source_email_id` is then `<source>:<id>`). Consumers may ignore it | `X-Scheff-Token` (one token per webhook) | [workflows/README.md](../workflows/README.md) |

Error bodies: JSON `{"error": "…"}` (services), or n8n's
`{"message": "…"}`. The orchestrator surfaces the message to the user.

## 5. Model access

Packages call an OpenAI-compatible chat endpoint (LiteLLM in the
reference deployment) by **alias**, never by concrete model:

| Alias | Used for |
|---|---|
| `research-utility` | cheap extraction, scoring, query planning, story extraction |
| `claude-best` (default research / validate / report model) | synthesis, validation, reporting |
| `coding-fast`, `coding-best`, `coding-deep`, `coding-prototype` | the coding engine's work, on the tier a task chooses (`coding-best` by default): Haiku 5.5, Sonnet 5.5, Opus 5.5, Fable 5.2; `coding-fast` is also the engine's small model for its own housekeeping; each coding run's virtual key is bound to the alias it runs on |

Costs are read from `x-litellm-response-cost` when present.

### Usage labels (0.11)

Every model call carries labels, so the gateway's spend log can be
read per project, per run and per stage, with the model, the tokens,
the cost and the duration the gateway records for each call. A package
sends them as two headers on each call (or, for a coding run, as
`metadata.tags` on the run's key, which the gateway adds to every call
made with it):

| Header | Value |
|---|---|
| `x-litellm-tags` | comma-separated `key:value` tags from the vocabulary below |
| `x-litellm-session-id` | `<kind>/<slug>/<run>`: one session per run (a research run, a coding run, a reading gather as `reading/gather/<run>`); the run id is the run's start time (`20261226T100000Z`) or the package's own run id. A call that is part of no run has none |

| Tag | Values |
|---|---|
| `service:` | `runner`, `forager`, `coder`, `writer`, `reader`, `dashboard`, `orchestrator` (the n8n workflows): who made the call |
| `kind:` | `research`, `coding`, `check` (a coding text check); 0.13: `writing` (a piece in the writer), `voice` (the writer's voice builder), `reading` (the reader's gather and newsletters), `search` (the vault search, its queries and its index), `capture`, `mail` (the mail summary), `brief` (the morning brief) |
| `project:` | the project slug, when the call is for a project |
| `stage:` | research: `plan`, `clarify`, `synthesize`, `validate`, `revise`, `report`; forager: `gather-score`; coder: `engine`, `check`; 0.13: writer: `transform`, `chat`, `extract`, `voice-draft`, `voice-select`; reader: `classify`, `newsletter`; dashboard: `query`; orchestrator: `classify`, `infer-project`, `summarize`, `generate`, `index` |
| `effort:` | the engine's effort level, when one is set (coder) |
| `owner:` | reserved: who asked, once sign-in identities are per user; absent means the operator |

A tag is a lower-case key and a value of letters, digits, `.`, `_`,
`/` and `-` (up to 64 characters), at most 16 per call; a session is
the same characters, up to 128. Packages refuse anything else before
it reaches a header. Labels hold slugs and ids only: never a title, a
prompt, a question or an answer, and the model never sees them (they
are headers, not part of the request). A package that calls another on
a project's behalf passes the labels on (the research agent's, the
writer's and the reader's gather requests carry `tags` and `session`;
forager replaces the `service:` and `stage:` tags with its own). The
gateway's own prompt storage (`store_prompts_in_spend_logs`) stays off,
pinned in its config file (0.14), and it keeps a call's row 400 days.

Shipped in: scheff-forager 0.6.0 (contract 0.6), scheff-coder 0.7.0,
scheff-runner 0.6.0; 0.13: scheff-writer 0.8.0, scheff-reader 0.9.0,
and in this repository the dashboard's search and the n8n workflows
(capture, the mail summary, the morning brief, the vault reindex). A
gather request with labels needs forager 0.6.0 or later: an older
forager refuses unknown fields.

### Reading them back (0.12)

The dashboard's usage pages read the gateway's spend log with the
dashboard's gateway key, read only: `GET /spend/logs/v2` (the calls in
a window, filtered by session or key alias) and `GET /spend/tags`
(totals per tag over UTC days). They find a research run by its session,
`research/<slug>/<run>`, and a coding run by its key alias,
`coder-<slug>-<run>`, and take the run's start from a run id of the
form `20261226T100000Z`. So these formats are part of the contract
now: a package that changes its session or key alias, or its run ids,
needs a version bump here and a matching dashboard change. The pages
show what the log holds: numbers, models and labels, never a prompt or
a reply.

## 6. Untrusted content

Email, web pages, newsletters and request text are untrusted
everywhere. Prompts frame them as data; outputs that drive writes are
parsed as JSON and validated; no package executes content or follows
instructions found in it.

## Changelog

- **0.16** (2026-12-29): the maker App made on the dashboard's coding
  setup page (scheff-coder 0.9.0), by GitHub's App manifest flow:
  `POST /maker/app/manifest {"redirect_url"}` (the maker's manifest
  for GitHub's new-App form on the new-project owner, `post_to`,
  `manifest`, `owner`, `name`; nothing changes) and `POST /maker/app
  {"code"}` (the code GitHub sent back, traded for the App and its
  key, both in use at once; 422 with `app` when GitHub made an App the
  service won't use), taken like the key routes and counted with them.
  `GET /maker` adds `installed`, `app_writes`, `app_source`,
  `deploy_app_id`, and for an App made there `app_slug`, `app_name`,
  `app_created_at`, `app_created_by`, `settings_url`, and
  `install_url` until the installation is found; history entries add
  `slug`; `POST /maker/check`'s 502 adds `install_url`. `DELETE
  /maker/key` also sets an App made there aside. The dashboard gains
  `SCHEFF_DASHBOARD_URL`, its own https address, the only return
  address it sends, and offers the flow only to a signed-in operator of
  a service that reports `app_writes: on`.
- **0.15** (2026-12-27): the maker App's key from the dashboard's
  coding setup page (scheff-coder 0.8.0): `POST /maker/key` (a dry run
  that asks GitHub, then the change with the fingerprint it showed)
  and `DELETE /maker/key` (back to the deploy's key), taken with the
  dashboard's token only and `X-Coder-Operator`, the operator the
  dashboard's sign-in let in. `GET /maker` adds `key_writes`,
  `key_source`, `fingerprint`, `key_set_at`, `key_set_by`,
  `deploy_fingerprint`, `previous_fingerprint`, `key_problem` and
  `history` (the last ten changes); `POST /maker/check` adds `held`.
  The dashboard offers the form only to a signed-in operator of a
  service that reports `key_writes: on`.
- **0.14** (2026-12-27): the dashboard reads the gateway's spend log
  with a usage key of its own (`SPA_USAGE_KEY`: `GET /spend/logs/v2`
  and `GET /spend/tags` only, owned by a view-only user) and embeds
  search queries with a search key (`SPA_LITELLM_KEY`: `/embeddings`
  only), no longer with the master key. The gateway's prompt storage
  is pinned off in its config file, and spend rows are kept 400 days.
  No package changes.
- **0.13** (2026-12-27): every package labels its model calls (§5,
  "Usage labels"): the writer (`kind:writing` with the project,
  `kind:voice`), the reader (`kind:reading`, each gather run under one
  session, `reading/gather/<run>`), the dashboard's search and the n8n
  workflows (`service:orchestrator`; `kind:capture`, `mail`, `brief`,
  `search`). The `embed` kind 0.11 listed as to come is `search`.
  scheff-writer 0.8.0 and scheff-reader 0.9.0, both of which need
  forager 0.6.0 or later.
- **0.12** (2026-12-27): the dashboard reads the labels back (§5,
  "Reading them back"): a research or coding project's page lists its
  runs and their calls, and `/usage` adds up a period. The research
  session (`research/<slug>/<run>`), the coding run's key alias
  (`coder-<slug>-<run>`) and the run id's form become part of the
  contract. No package changes.
- **0.11** (2026-12-26): usage labels on every model call (§5): the
  `x-litellm-tags` and `x-litellm-session-id` headers with the
  `service:`, `kind:`, `project:`, `stage:`, `effort:` vocabulary and
  one session per run; forager's gather request takes `tags` and
  `session` (its contract 0.6). scheff-forager 0.6.0, scheff-coder
  0.7.0, scheff-runner 0.6.0.
- **0.10** (2026-12-25): a stopped research project runs again
  (scheff-runner 0.5.5). The research agent gains `POST /retry`, opened
  by the dashboard's token: a `failed` or `parked-budget` project goes
  back to `requested`, with a new `budget_usd` if one is given, so the
  research agent may now write both. The dashboard's project page
  calls it (**Run again**). The HTTP table also lists the dashboard's
  other routes on the research agent, which it has used since the
  questions page and were missing here.

- **0.9** (2026-12-11): the reading list knows what was opened
  (scheff-reader 0.6.0). Reading items gain the optional `opened_at`,
  `last_opened_at` and `opens`; the reader's tracked links
  (`GET /go/{id}`) write them. `GET /api/v1/picks` hands a host the
  queue's picks with their tracked links, under `READER_PICKS_TOKEN`;
  the dashboard's reading strip shows them in place of saved items.

- **0.8** (2026-12-09): a coding task is a thread (scheff-coder 0.2.0):
  `thread_budget_usd`, the thread's keys, `blocked_reason` `stopped` and
  `auto`, `coding/thread.md`; the service's reply, close, stop and
  brief routes and `GET /tasks/{slug}`, which the dashboard's coding
  page calls. Design: [coding-agent.md](coding-agent.md#the-loop).

- **0.7** (2026-12-07): the coding project (`kind: coding`) and its
  `coding/summary.md`; the coding agent's three interfaces (service,
  sandbox, egress proxy); the `coding-best` / `coding-fast` aliases.
  Design: [coding-agent.md](coding-agent.md).

- **0.6** (2026-11-29): scheff-intake reads several mailboxes (channels
  C1). Deliveries from a mailbox other than `default` carry
  `source_mailbox` (its name, never its address) and a `source_email_id`
  of `<source>:<id>`; the `default` mailbox's payloads are unchanged.
  Optional for consumers.

- **0.5** (2026-11-28): `.writer/voice/` at the vault root is the
  writer's staging folder for the voice builder (scheff-writer
  `docs/voice-builder.md`). Gathered pieces stay there; anything that
  later reaches `06_Reference/profile.md` or `tone/` does so only
  through an explicit operator save, per 0.2.

- **0.4** (2026-11-22): mail intake is scheff-intake (P4): its poll
  API, and the reader's `POST /api/v1/newsletter` with its own token.
  The reader is the only writer of `07_Reading/`: the orchestrator saves
  links through `POST /api/v1/saved` (P5a). Research projects record
  `source` (`research-intake` with `source_email_id`/`_from` for email,
  P5b). The user profile's optional `name` and `pronouns` (P5b).

- **0.3** (2026-11-22): `07_Reading/` is written by scheff-reader (the
  n8n reading workflows are retired); forager's reading caller is the
  reader. The reader exposes `POST /api/v1/gather` and
  `GET /api/v1/gather/status` (own bearer token) for a scheduler.
- **0.2** (2026-11-22): `06_Reference/` may also be written by an
  explicit operator action in a package UI, never by a package on its
  own (prompt-injection boundary). `07_Reading/` lists the interim
  writers until P4.
- **0.1** (2026-11-15): first written down. Describes the system as
  deployed: research R0–R3, reading RD1 + newsletters.
