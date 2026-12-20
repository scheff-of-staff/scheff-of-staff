# Runbook

Per-service recovery, backup, and restore procedures.

## Service documentation template

Every new service must document the following ([CONTRIBUTING.md](../CONTRIBUTING.md)):

```text
Purpose:
Ports:
Volumes:
Environment variables:
Secrets required:
How to start/stop:
How to back up:
How to restore:
Security considerations:
```

## Postgres

- **Purpose:** Authoritative store for Open WebUI, LiteLLM, and n8n. One container, three application databases (`openwebui`, `litellm`, `n8n`) each owned by a per-service user — services cannot read each other's tables.
- **Ports:** `5432/tcp` inside `scheff-net` only. Not published to the host.
- **Volumes:**
  - `../data/postgres` → `/var/lib/postgresql/data` (state — the database files).
  - `../config/postgres/init` → `/docker-entrypoint-initdb.d` (read-only init scripts that create the per-service users/dbs on first start).
- **Environment variables:** `POSTGRES_SUPERUSER`, `POSTGRES_SUPERUSER_PASSWORD`, plus three triplets `POSTGRES_{OPENWEBUI,LITELLM,N8N}_{USER,PASSWORD,DB}`. Full list in `.env.example`.
- **Secrets required:** every `*_PASSWORD` variable above. Vault-encrypted under Ansible.
- **How to start/stop:** `make up` for the whole stack, or `docker compose -f compose/docker-compose.yml --env-file .env --env-file secrets.env up -d postgres` / `stop postgres` to act on this service alone.
- **How to back up:** `make backup` (or `scripts/backup.sh`) runs `pg_dump --no-owner --no-acl` against each application database, gzips to `backups/postgres/<db>-YYYY-MM-DD.sql.gz`. The superuser db is intentionally not dumped. Retention 14 days.
- **How to restore:** `make restore-check` validates dumps restore cleanly into a throwaway container; for a real restore against the live stack, `docker compose exec postgres psql -U "$POSTGRES_SUPERUSER" -c 'CREATE DATABASE "<db>";'` then `gunzip -c backups/postgres/<db>-<date>.sql.gz | docker compose exec -T postgres psql -U "$POSTGRES_SUPERUSER" -d <db>`.
- **Security considerations:** container-internal network only — no host port to scan. Per-service users prevent lateral reads. `init/` scripts run once on first start; rotating any password later requires `ALTER ROLE` against the live db and a recreate of the consuming service; `make secrets-generate NAME=POSTGRES_…_PASSWORD REPLACE=1` offers both (`make pg-passwords`, then the recreate).

## LiteLLM

- **Purpose:** Model gateway (`ghcr.io/berriai/litellm-database`, the 1.108 long-term-support line). Every chat call from Open WebUI and every workflow LLM call from n8n goes through `http://litellm:4000/v1/chat/completions`. Today configured with OpenAI and Anthropic; adding a provider is a `config/litellm/config.yaml` edit, not a code change.
- **Ports:** `4000/tcp` inside `scheff-net` for the services; published on the host as `127.0.0.1:8448` only, which Tailscale Serve puts on the tailnet at `:8448` for the admin UI (`/ui`).
- **Volumes:** `../config/litellm/config.yaml` → `/app/config.yaml` (read-only).
- **Environment variables:** `LITELLM_MASTER_KEY` (the key n8n and the packages use; Open WebUI has its own, `OPENWEBUI_LITELLM_KEY`), `LITELLM_SALT_KEY` (encrypts what LiteLLM stores; never rotated), `LITELLM_UI_PASSWORD` (the shared admin UI sign-in's password; the user name is `LITELLM_UI_USERNAME` in `.env`, default `admin`; turned off with `make litellm-env-login ARGS=off` once you have your own admin account, back on with `ARGS=on` if you're locked out), `STORE_MODEL_IN_DB` (on: credentials kept in its database), `PROXY_BASE_URL` (the tailnet URL its login redirects to), `DATABASE_URL` (built from `POSTGRES_LITELLM_*`).
- **Secrets required:** all of the above except `DATABASE_URL`, from `secrets.env`. The deploy generates `LITELLM_SALT_KEY` if the store lacks it.
- **How to start/stop:** `make up` (or compose `up -d litellm`). The healthcheck calls `/health/liveliness` with the image's own Python (it has no curl or wget). Memory limit 1.5 GiB; it settles around 800 MiB. Reload after a config edit: `make restart-litellm`.
- **Upgrading from 1.59 (once):** 1.108 can't migrate a database 1.59 created. After the `make deploy` that pins 1.108, run `make litellm-upgrade` on the server straight away (don't `make up` first; a 1.108 container on the old database stops at its migration). It dumps the old database to `backups/litellm-1.59-final.dump`, stops LiteLLM, renames the old database to `litellm_v1_59` (kept), creates an empty `litellm`, starts LiteLLM on it (about a minute of downtime) and registers the services' own keys again. Spend history before the upgrade stays in `litellm_v1_59`. **Rollback:** revert the pin and `make deploy`, then `make litellm-upgrade ARGS=--rollback` (the 1.59 database back under its name, the new one kept renamed) and `make up`.
- **How to back up:** durable state lives in the `litellm` Postgres database (captured by `scripts/backup.sh`). `config.yaml` is in this repo and gets re-deployed by Ansible — nothing extra to capture.
- **How to restore:** restore the `litellm` Postgres dump (see Postgres above), then `make up`. `config.yaml` comes from the repo via Ansible's `scheff_layout` role on the next play.
- **Security considerations:** `LITELLM_MASTER_KEY` is the single secret guarding all model calls — leaking it spends money on the operator's behalf. Rotate with `make secrets-generate NAME=LITELLM_MASTER_KEY REPLACE=1` on the server, after `make pg-passwords ARGS=--check-litellm`; it offers to recreate every client that uses it (operations, "Secrets that need more than a recreate"). Provider API keys never leave the container. Open WebUI no longer holds the master key: it has its own ordinary LiteLLM key (`OPENWEBUI_LITELLM_KEY`, alias `scheff-open-webui`), which can't manage keys or users.

## Open WebUI

- **Purpose:** The chat UI the operator uses to talk to Scheff. Routes every chat call through LiteLLM; never holds a provider key directly.
- **Ports:** `8080/tcp` inside `scheff-net`. Exposed to the host via Caddy as `https://${CADDY_CHAT_HOST}/`.
- **Volumes:** `../data/open-webui` → `/app/backend/data` (user preferences, locally-stored chat history, uploaded files).
- **Environment variables:** `WEBUI_SECRET_KEY` (signs sessions), `WEBUI_AUTH`, `ENABLE_SIGNUP`, `OPENAI_API_BASE_URL` (points at litellm), `OPENAI_API_KEY` (its own LiteLLM key, `sk-${OPENWEBUI_LITELLM_KEY}`, registered by the deploy; chat only), `DATABASE_URL` (Postgres). `ENABLE_OLLAMA_API`, `ENABLE_RAG_WEB_SEARCH`, `ENABLE_IMAGE_GENERATION`, `ENABLE_COMMUNITY_SHARING` are all forced to `false` (CONTRIBUTING.md ("Security")).
- **Secrets required:** `WEBUI_SECRET_KEY`, `OPENWEBUI_LITELLM_KEY` (consumed as `OPENAI_API_KEY`), `POSTGRES_OPENWEBUI_PASSWORD` (inside `DATABASE_URL`).
- **How to start/stop:** `docker compose ... up -d open-webui`. Healthcheck hits `/health`. After `WEBUI_SECRET_KEY` rotation, all existing sessions are invalidated.
- **How to back up:** state spans two locations — the `openwebui` Postgres database (captured by `backup.sh`) and `data/open-webui` (also captured into `backups/data/open-webui-YYYY-MM-DD.tar.gz`). Both must be restored together to get a consistent picture.
- **How to restore:** restore the `openwebui` Postgres dump, then `tar -xzf backups/data/open-webui-<date>.tar.gz -C data/` to put `data/open-webui/` back, then `make up`.
- **Security considerations:** `ENABLE_SIGNUP=false` is the only thing keeping random Tailscale users off the chat. UFW restricts 80/443 to `tailscale0` inbound, so the surface is "anyone on the operator's tailnet" — keep the tailnet small. Sessions are HMAC'd with `WEBUI_SECRET_KEY`; rotating it logs everyone out.

## n8n

- **Purpose:** Workflow runtime. Hosts the three Sub-project D webhooks (`/webhook/capture`, `/webhook/gmail-summary`, `/webhook/morning-brief`) and any future automation. Reads from and writes to the vault.
- **Ports:** `5678/tcp` inside `scheff-net`. Exposed to the host via Caddy as `https://${CADDY_FLOW_HOST}/`.
- **Volumes:**
  - `../data/n8n` → `/home/node/.n8n` (workflow definitions, encrypted credential store, internal sqlite).
  - `../vault/ScheffVault` → `/vault/ScheffVault` (read/write — captures and briefs land here).
- **Environment variables:** `DB_TYPE`, `DB_POSTGRESDB_{HOST,PORT,DATABASE,USER,PASSWORD}`, `N8N_ENCRYPTION_KEY`, `N8N_HOST`, `N8N_PROTOCOL`, `N8N_PORT`, `WEBHOOK_URL`, `N8N_PROXY_HOPS`, `GENERIC_TIMEZONE`, `TZ`, the four telemetry-off flags, and the workflow secrets `LITELLM_MASTER_KEY`, `N8N_CAPTURE_WEBHOOK_TOKEN`, `N8N_GMAIL_WEBHOOK_TOKEN`, `N8N_MORNING_BRIEF_WEBHOOK_TOKEN`.
- **Secrets required:** `DB_POSTGRESDB_PASSWORD`, `N8N_ENCRYPTION_KEY` (encrypts the credential store at rest — **do not lose this**), `LITELLM_MASTER_KEY`, and the three webhook tokens (one per workflow per CONTRIBUTING.md ("Least privilege")).
- **How to start/stop:** `docker compose ... up -d n8n`. After a fresh restore, re-import `workflows/*.json` from the n8n UI (it upserts by node id, so re-importing is idempotent).
- **How to back up:** state lives in three places — the `n8n` Postgres db (captured by `backup.sh`), `data/n8n` (also captured), and any credentials stored only inside n8n (e.g., the Gmail OAuth credential) which sit inside `data/n8n` encrypted with `N8N_ENCRYPTION_KEY`. The workflow JSON files are in this repo.
- **How to restore:** restore the `n8n` Postgres dump and `tar -xzf backups/data/n8n-<date>.tar.gz -C data/`. **The `N8N_ENCRYPTION_KEY` in the secrets store must match the key that was active when `data/n8n` was tarred** (the store refuses to replace it, so restoring the store restores the key) — otherwise OAuth credentials are unreadable and have to be recreated in the n8n UI. After restore, re-import the workflow JSON if any was edited in the UI since the last commit.
- **Security considerations:** the Gmail OAuth credential must scope to `gmail.readonly` only (CONTRIBUTING.md, "Untrusted content") — never `gmail.send`/`modify`/`labels`. Workflow webhooks are token-gated with three distinct shared secrets per CONTRIBUTING.md ("Least privilege") so a leaked token compromises exactly one workflow. n8n's per-execution logs are disabled on all three D-workflows so capture text and email snippets never sit in the n8n state (CONTRIBUTING.md ("Logging")). If you re-enable error capture in the n8n UI for live debugging, revert before saving the workflow back to disk.

## Scheff SPA

- **Purpose:** Read-only Go-rendered web UI for the vault. Surfaces today's morning brief, recent captures, and recent Gmail summaries in one place so the operator can consume Scheff's output from any tailnet device (Mac, iPad, iPhone) without setting up vault sync.
- **Ports:** `8444/tcp` inside `scheff-net`, published to `127.0.0.1:8444` on the host. Tailscale Serve fronts it at `https://<host>.<tailnet>.ts.net:8444/`.
- **Volumes:** `../vault/ScheffVault` → `/vault/ScheffVault` **read-only**. No write path from the SPA today.
- **Environment variables:** `SCHEFF_LISTEN_ADDR` (default `:8444`), `SCHEFF_VAULT_PATH` (default `/vault/ScheffVault`), `TZ` (the same setting n8n gets: it decides today's date on the masthead, "due today" and the times shown; the binary carries the zone data, since the image has none), `SCHEFF_WRITER_URL` (scheff-writer base URL: project pages link there and old `/article` URLs redirect there; empty hides the links), `SCHEFF_READER_URL` (scheff-reader base URL: `/reading` and `/reading/saved` redirect there, and the reading strip's links are built on it), `SCHEFF_READER_API_URL` (`http://scheff-reader:8446`, set in compose) and `READER_PICKS_TOKEN` for the reading strip's picks (empty, or the reader down: the strip shows saved items), plus the n8n webhook tokens and `SCHEFF_OPENWEBUI_URL` set in compose. The coding page: `SCHEFF_CODER_URL` (`http://scheff-coder:8080`, set in compose), `CODER_DASHBOARD_TOKEN` (empty: coding projects show the vault copy and the new-task form is hidden) and `SCHEFF_CODER_REPOS` (from `CODER_REPOS`, which the deploy renders from `scheff_coder_repos`: the form's repository list).
- **Secrets required:** the n8n webhook tokens, `RUNNER_ANSWER_TOKEN`, `LITELLM_MASTER_KEY`, for the coding page `CODER_DASHBOARD_TOKEN`, and for the reading strip `READER_PICKS_TOKEN` (read-only: the queue's picks), all from `secrets.env`. Auth is provided by Tailscale (only tailnet members reach the URL).
- **How to start/stop:** `docker compose ... up -d spa`. Built locally from `spa/Dockerfile` — no registry push. `make deploy` rebuilds it and recreates the container when its source or settings changed (`make build-spa` on the server does the same by hand).
- **How to back up:** nothing to back up. The Go binary is built from source on every deploy; static assets (logo, CSS) live in `spa/static/` in the repo. The vault it reads is backed up by `scripts/backup.sh`.
- **How to restore:** re-deploy via Ansible; the SPA image rebuilds itself.
- **Security considerations:** read-only mount means a compromise can't write to the vault. The container runs as uid 1000 (`scheff` user inside the image). No outbound network calls from the SPA — purely serves embedded assets and reads the vault filesystem. Future write actions (quick capture from the SPA, mark-as-read, etc.) will need their own threat model when they land; today there is no attack surface beyond "render Markdown."

## scheff-writer

- **Purpose:** Standalone writing surface (sibling repo `scheff-writer`): Markdown editor with live preview, autosave and revision history, Transform, writing-assistant chat, image paste, sources (add by URL through forager, pasted text, or PDF upload), and the voice builder (`/voice`, 0.4.0+) that drafts the author's voice from their own writing. The only writing surface since P2d: the dashboard links each project to it (`SCHEFF_WRITER_URL`) and redirects old `/article` URLs.
- **Ports:** `8445/tcp` inside `scheff-net`, published to `127.0.0.1:8445`. Tailscale Serve fronts it at `https://<host>.<tailnet>.ts.net:8445/`. Networks: `scheff-writer-front` (its own /29, default `172.30.245.0/29`, highest `gw_priority`, so the published port lands there; the tailnet sign-in trusts only that path) and `scheff-net` (the stack). If `docker compose` reports the subnet overlaps, set `WRITER_FRONT_SUBNET`/`WRITER_FRONT_GATEWAY` in `.env`.
- **Volumes:** `../vault/ScheffVault` → `/vault/ScheffVault` **read-write**. Writes are limited by its store to a project's `04_Projects/<slug>.md` body (front matter and `## Log` preserved) and `04_Projects/<slug>/{revisions,sources,attachments}/` plus `chat.md`; the voice builder stages pieces and its draft in `.writer/voice/`. Reads `06_Reference/profile.md` and `tone/`, and writes them only when the operator saves a reviewed voice (the two Voice sections of `profile.md`; replaced samples move to `tone/archive/<stamp>/`). Optional read-only mount: the voice privacy patterns at `/run/writer/voice-patterns` (from `data/writer/voice-patterns`).
- **Environment variables:** `WRITER_TOKEN`, `WRITER_IMAGE_TAG` (default `0.7.0`), `WRITER_HOME_URL`, `WRITER_PROJECT_URL`, `OPERATOR_TAILNET_LOGIN` (from `scheff_operator_tailnet_login`; passed as `WRITER_TAILNET_LOGIN`, with `WRITER_TAILNET_PROXY`/`_NETWORK` from the front network; empty leaves the tailnet sign-in off); model settings come from `LITELLM_MASTER_KEY` and `SCHEFF_TRANSFORM_MODEL`. Optional JSON API: `WRITER_API_TOKEN` (off when empty), `WRITER_API_MODELS` (allowed model aliases), `WRITER_API_MAX_CONCURRENT` (default 4). URL sources: `WRITER_FORAGER_URL` (set in compose to `http://forager:8090`) and `WRITER_FORAGER_TOKEN` (= `FORAGER_WRITER_TOKEN`, limited to the `seeds` provider); they need forager 0.5.0+ running (`make research-up`). Voice builder: `WRITER_VOICE_MODEL` (empty uses `SCHEFF_TRANSFORM_MODEL`; from `scheff_writer_voice_model`) and `WRITER_VOICE_PATTERNS_FILE` (set by the deploy when the controller has `.voice-patterns`). Memory limit 384m (30 MB PDFs).
- **Secrets required:** `WRITER_TOKEN` in the secrets store (generated by `make secrets-init` / `make secrets-fill`). The writer refuses to start without it. Optional `WRITER_API_TOKEN` (`make secrets-generate NAME=WRITER_API_TOKEN`) turns on the JSON API; it must differ from the sign-in token, or the writer refuses to start.
- **How to start/stop:** image released from the scheff-writer repo to ghcr.io (tag push; `make ship` there for an unreleased build). `make writer-up` pulls the pinned tag if needed / `make writer-logs` on the host; stop with `docker compose ... --profile writer stop scheff-writer`. Upgrade: release the new tag, bump `scheff_writer_image_tag`, deploy, `make writer-up`.
- **How to back up:** nothing beyond the vault, which `scripts/backup.sh` covers.
- **How to restore:** restore the vault, re-ship the image, `make writer-up`.
- **Security considerations:** token sign-in (HttpOnly, SameSite=Strict, Secure cookie holding an HMAC of the token), or the operator's tailnet login on Serve's path only (security.md, *Tailnet sign-in*), Go `CrossOriginProtection` on every write, non-root distroless image as uid 1000. The JSON API has its own bearer token that works only on `/api/v1/`. URL sources are fetched only through forager (non-public addresses refused); PDF uploads are signature-checked, capped at 30 MB and never stored. Drafts and sources are untrusted input to the model; Transform output is never saved without an explicit Accept. The voice builder sends only pieces the operator has cleared of flagged private details, and writes `06_Reference/` only on an explicit Save that is refused if `profile.md` changed meanwhile. The patterns file is personal data: gitignored on the controller, mode 0400 on the host, never logged.

## scheff-reader

- **Purpose:** The reading list (sibling repo `scheff-reader`): the queue (New today, Your queue; Save, Done, Discard), the saved library (Unsave) and the interests manager. It runs the gather on request ("Gather now", or `POST /api/v1/gather` with `READER_API_TOKEN`); n8n's *Reading Schedule* calls that at 06:30. Since P4d it also turns newsletters from scheff-intake into queue items (allowlist, story extraction, `07_Reading/newsletter_seen.json`); since 0.4.1 a model outage answers 503 and is retried by intake's next poll, while a bad model answer is recorded as `error: …`). Since P5a it is the only writer of `07_Reading/`: capture's link branch and the morning brief save links through its API. The dashboard's `/reading` redirects here (P3d).
- **Ports:** `8446/tcp` inside `scheff-net`, published to `127.0.0.1:8446`. Tailscale Serve fronts it at `https://<host>.<tailnet>.ts.net:8446/`. Networks: `scheff-reader-front` (its own /29, default `172.30.246.0/29`, highest `gw_priority`, so the published port lands there; the tailnet sign-in trusts only that path) and `scheff-net` (the stack). If `docker compose` reports the subnet overlaps, set `READER_FRONT_SUBNET`/`READER_FRONT_GATEWAY` in `.env`.
- **Volumes:** `../vault/ScheffVault` → `/vault/ScheffVault` **read-write**. Writes are limited by its store to `07_Reading/` (queue, saved, archive, `discarded_urls.txt`, `gather_state.json`) and, on an explicit operator action only, `06_Reference/interests.md`.
- **Environment variables:** `READER_TOKEN`, `READER_IMAGE_TAG` (default `0.8.0`), `READER_HOME_URL`, `OPERATOR_TAILNET_LOGIN` (from `scheff_operator_tailnet_login`; passed as `READER_TAILNET_LOGIN`, with `READER_TAILNET_PROXY`/`_NETWORK` from the front network; empty leaves the tailnet sign-in off), `READER_API_TOKEN` (the orchestrator's API token: n8n starts the gather and, since P5a, saves captured links and brief links with `POST /api/v1/saved`), `READER_INTAKE_TOKEN` (newsletters from scheff-intake at `POST /api/v1/newsletter`), `READER_PICKS_TOKEN` (the dashboard's reading strip reads the queue's picks at `GET /api/v1/picks`; it opens nothing else). Set in compose: `READER_FORAGER_URL`/`_TOKEN` (forager, `reading` caller; needs `make research-up`), `READER_LLM_URL`/`_KEY`/`_MODEL` (LiteLLM, `research-utility`).
- **Secrets required:** `READER_TOKEN` in the secrets store (generated by `make secrets-init` / `make secrets-fill`). The reader refuses to start without it. Optional `READER_API_TOKEN` turns on the gather API (must differ from the sign-in token). `READER_PICKS_TOKEN` is generated by the deploy, like the others; the four must differ. Rotating `READER_TOKEN` also ends every tracked link made under it (the pages carry new ones as soon as they load).
- **How to start/stop:** image released from the scheff-reader repo to ghcr.io (tag push; `make ship` there for an unreleased build). `make reader-up` pulls the pinned tag if needed / `make reader-logs` on the host; stop with `docker compose ... --profile reader stop scheff-reader`. Upgrade: ship the new tag, bump `scheff_reader_image_tag`, deploy, `make reader-up`.
- **How to back up:** nothing beyond the vault, which `scripts/backup.sh` covers.
- **How to restore:** restore the vault, re-ship the image, `make reader-up`.
- **Security considerations:** token sign-in (HttpOnly, SameSite=Strict, Secure cookie holding an HMAC of the token), or the operator's tailnet login on Serve's path only (security.md, *Tailnet sign-in*), Go `CrossOriginProtection` on every write, non-root distroless image as uid 1000, 128m memory. Item text (from the web and newsletters) is escaped on every page. Feed fetches refuse non-public addresses on every connection; web pages are fetched by forager. The gather API token works only on `/api/v1/` (but not the newsletter endpoint); the intake token works only on `/api/v1/newsletter`. Logs carry the action and file name, or a run's counts, only.

## scheff-intake

- **Purpose:** Mail intake (sibling repo `scheff-intake`, P4d). Reads Gmail with its own OAuth client (`gmail.readonly` only) and routes each labelled message: `Scheff/Capture` (7 days) → the capture webhook, `Scheff/Research` (14 days) → the research-create webhook, `Scheff/Reading` (14 days) → scheff-reader's newsletter endpoint. n8n's *Intake Schedule* calls `POST /api/v1/poll` every 5 minutes; intake never schedules itself. It replaced the n8n workflows Scheff Capture Email, Scheff Research Intake and Reading Email.
- **Gmail filters (prerequisite):** intake only reads labels; Gmail filters apply them. One filter per address, matching on **To**: `+capture` → `Scheff/Capture`, `+research` → `Scheff/Research`, `+reading` → `Scheff/Reading` (newsletters arriving at the main address can use `from:<sender>` instead). The label name must match the route; Gmail ignores case. A filter that matches From instead of To never fires. See [README](../README.md) for the table.
- **Ports:** `8447/tcp` inside `scheff-net` only. No host port, no Tailscale Serve: only n8n calls it. `make intake-status` / `make intake-poll` reach it from inside the n8n container. `make intake-check` runs `scheff-intake check` inside the intake container (read-only).
- **Volumes:** `../data/intake` → `/data` (uid 1000, created by the playbook): `state.json`, the processed-message record (mode 0600), and `sources.json` when there are extra mailboxes (mode 0400, copied from the controller's gitignored `.intake-sources.json`). No vault mount. Extra mailboxes' refresh tokens come from `intake-sources.env` beside `.env` (mode 0600, rendered from the secrets store's `INTAKE_<NAME>_REFRESH_TOKEN` values), passed to this container only as an optional `env_file`.
- **Environment variables:** `INTAKE_IMAGE_TAG` (default `0.2.4`), `INTAKE_SOURCES_FILE` (set by the deploy to `/data/sources.json` when the controller has `.intake-sources.json`; extra mailboxes), `INTAKE_API_TOKEN`, `INTAKE_GMAIL_CLIENT_ID`, `INTAKE_GMAIL_CLIENT_SECRET`, `INTAKE_GMAIL_REFRESH_TOKEN`. Set in compose: `INTAKE_ROUTES`, `INTAKE_STATE`, and each handler's URL and token (`N8N_CAPTURE_WEBHOOK_TOKEN`, `N8N_RESEARCH_CREATE_WEBHOOK_TOKEN`, `READER_INTAKE_TOKEN`).
- **Secrets required** (in the secrets store): `INTAKE_API_TOKEN`, `INTAKE_GMAIL_CLIENT_ID`, `INTAKE_GMAIL_CLIENT_SECRET`, `INTAKE_GMAIL_REFRESH_TOKEN` (from `make auth` in the scheff-intake repo, run on the controller, then `make secrets-set` on the server); optional `INTAKE_<NAME>_REFRESH_TOKEN`, one per extra mailbox (see operations, "Add a mailbox to intake"); and `READER_INTAKE_TOKEN` for the reader. Intake refuses to start without them.
- **How to start/stop:** image released from the scheff-intake repo to ghcr.io (tag push; `make ship` there for an unreleased build); the `-up` targets pull the pinned tag if needed. First time: `make intake-switch` (retires the old n8n mail workflows, starts intake, adopts the capture and research mail they already handled, activates the Intake Schedule). After that `make intake-up` / `make intake-logs`; stop with `docker compose ... --profile intake stop scheff-intake` (and deactivate the Intake Schedule, or its runs fail).
- **How to back up:** `data/intake/state.json` is covered by the `data/` backup. Losing it means the next poll re-delivers up to 7 days of captures and 14 of research requests (newsletters are deduped by the reader): restore it, or, on a deliberate reset, stop the schedule, empty it, `bash scripts/intake.sh adopt capture,research`, restart the schedule.
- **How to restore:** restore `data/intake/`, re-ship the image, `make intake-up`.
- **Security considerations:** Gmail is read-only by construction (only list/get calls) and by scope: a token granted anything beyond `gmail.readonly` is refused at consent and at every refresh. The credential is intake's alone; n8n's Gmail credential (for `gmail_summary`) is separate. Message content is untrusted and never logged; logs and `make intake-status` carry counts, message keys and HTTP statuses. Capture gets sender, subject and Gmail's snippet only, never the body. Handlers post to internal URLs only and refuse redirects; a 4xx is recorded as rejected and not retried. Non-root distroless image, 64m. If Google answers `invalid_grant` (revoked or expired), polls fail saying so: run `make auth` again (scheff-intake repo, on the controller), then `make secrets-set NAME=INTAKE_GMAIL_REFRESH_TOKEN` on the server, which offers to recreate intake.

## scheff-runner

- **Purpose:** The research runner (sibling repo `scheff-runner`): picks up research projects (`research_status: requested`; the vault is the queue, scanned every 2 minutes, nudged by n8n's `POST /jobs`), plans, gathers through forager, writes findings, validates and revises, and writes the report. Since R4 (0.4.0) it can pause to ask the operator (`awaiting-input`) and resumes when answered on the dashboard's Questions page. See [research.md](research.md).
- **Ports:** `8080/tcp` inside `scheff-net` only. No host port, no Tailscale Serve: n8n starts jobs and the dashboard reads questions and sends answers, both over the docker network.
- **Volumes:** `../vault/ScheffVault` → `/vault/ScheffVault` **read-write**, writes limited to `04_Projects/<slug>.md` and `04_Projects/<slug>/research/**`. `../data/runner` → `/data` (uid 1000, created by the playbook): `state/<slug>.json`, a paused project's saved work (mode 0600), deleted when the project finishes; the housekeeper (H0) prunes any older than 14 days. `../data/runner-config/housekeeper.json` → `/config/housekeeper.json` **read-only**: the housekeeper's scope, rendered by the deploy from `scheff_runner_housekeeper_*` settings (dry run unless `scheff_runner_housekeeper_dry_run: false`).
- **Environment variables:** `RUNNER_IMAGE_TAG` (default `0.5.3`), `RUNNER_RESEARCH_MODEL`, `RUNNER_VALIDATE_MODEL`, `RUNNER_VALIDATION`, `RUNNER_REPORTER`, `RUNNER_REPORT_MODEL`, `RUNNER_QUESTIONS` (`on`/`off`, from `scheff_runner_questions`). Set in compose: `RUNNER_STATE_DIR=/data/state`, the LiteLLM and forager URLs.
- **Secrets required** (in the secrets store): `RUNNER_TOKEN` (n8n starts jobs), `RUNNER_ANSWER_TOKEN` (the dashboard: questions and answers only; must differ from `RUNNER_TOKEN`), `FORAGER_RUNNER_TOKEN`, and `LITELLM_MASTER_KEY`. The deploy generates the tokens.
- **How to start/stop:** `make research-up` (forager + runner, pulls the pinned tag if needed) / `make research-logs` on the host; stop with `docker compose ... --profile research stop scheff-runner`. Upgrade: release the new tag in the scheff-runner repo, bump `scheff_runner_image_tag`, deploy, `make research-up`.
- **How to back up:** the vault holds everything that matters (`scripts/backup.sh`). `data/runner` isn't backed up: it's short-lived, and losing it costs a re-run, not data.
- **How to restore:** restore the vault, `make research-up`. If the dashboard counts a project as waiting but the Questions page doesn't list it, its saved state is gone (a lost or emptied `data/runner`): set the project's `research_status: requested` to run it again from the start.
- **Security considerations:** non-root image as uid 1000, 256m. Requests, fetched pages and the operator's answers are untrusted data in every prompt; model output is schema-checked before any write. The answer token works only on the questions routes, never `/jobs`. The housekeeper deletes only runner-made files, only in the directories its read-only scope allows, and only once the dry run is off; `GET /housekeeper` and the dashboard show its last run. Logs carry stages, counts and costs, never content. See [security.md](security.md#research-network).

## scheff-coder

- **Purpose:** The coding agent (sibling repo `scheff-coder`; design [coding-agent.md](coding-agent.md)): three containers under the `coding` profile. `scheff-coder`, the service, reads approved coding projects from the vault (the vault is the queue), mints a budget-capped LiteLLM key per run, drives the sandbox, checks the result and pushes `coder/<slug>` with a draft pull request. `scheff-coder-sandbox` is the only place model-written code runs: it clones the repository through the proxy, runs the coding engine headless with a tool allowlist and the repository's own checks, and hands back a git bundle. `scheff-coder-egress` is the sandbox's only way out: `CONNECT` to an allowlist of hosts on port 443.
- **Ports:** none on the host, no Tailscale Serve. The service listens on `8080` on `scheff-net` and `coder-net`; the sandbox on `8081` and the proxy on `3128`, both on the internal `coder-net` only (the proxy also on its own bridge, `coder-out`, for the internet).
- **Volumes:** service: `../vault/ScheffVault` → `/vault/ScheffVault` **read-write**, writes limited to `04_Projects/<slug>.md` (front matter, `## Log`) and `04_Projects/<slug>/coding/`; `../data/coder-config/coder.json` → `/config/coder.json` **read-only** (the repository allowlist and limits, rendered by the deploy from `scheff_coder_*` settings); `/work` and `/tmp` tmpfs. Sandbox: named volumes `coder-work` (one folder per run, wiped after) and `coder-engine` (the engine, installed at first start); `../data/coder` → `/data` (uid 1000, created by the playbook): `transcripts/`, the runs' event streams, not backed up. Proxy: none.
- **Environment variables:** `CODER_IMAGE_TAG` (default `0.4.1`, all three images; the dashboard's coding page needs 0.2.0's thread API, private repositories and several owners 0.3.0, a task's model and effort 0.4.0; from 0.4.1 a run's key also allows the engine's small model), `CODER_ENGINE_VERSION` (the engine the sandbox installs, `2.1.337`), `CODER_MAX_RUNS` (1 to 4), `CODER_EGRESS_ALLOW` (exact hostnames, from `scheff_coder_egress_allow`), `CODER_GITHUB_APP_ID`, `CODER_GITHUB_INSTALLATION_ID` (from `scheff_coder_github_app_id` / `_installation_id`), `CODER_GITHUB_INSTALLATIONS` (`owner=id,…`, from `scheff_coder_github_installations`, which `make coder-install` writes; an owner not in it uses the installation id). Set in compose: the LiteLLM, sandbox and proxy URLs, the coding aliases, `SANDBOX_NO_PROXY`, the volume paths.
- **Secrets required:** in the secrets store, `CODER_TOKEN` (the service's own API), `CODER_DASHBOARD_TOKEN` (the dashboard's coding page and `make coder-task`; must differ; the SPA has it too), `CODER_SANDBOX_TOKEN` (service ↔ sandbox), all generated; `CODER_GITHUB_APP_KEY` (the GitHub App's private key, stored by `make coder-app` on the controller); and `LITELLM_MASTER_KEY` (the service mints per-run keys with it). Without the App's id, installation id and key the service runs but takes proposals and approvals only, and says so on `/healthz` and in its log.
- **How to start/stop:** run `make coder-app` (and `make coder-install ORG=…` for another owner) and set `scheff_coder_repos` (`make coder-repo`) first ([operations](operations.md#coding-agent)), `make deploy`, then on the server `make coding-up` (pulls the pinned tag if needed; the first start installs the engine, a few minutes, visible in `make coding-logs`; it returns once all three containers pass their healthchecks, or fails after 15 minutes naming the one that didn't); `make coding-status` for health and the proxy's counts; `make coder-task` gives it a task. Stop with `make coding-down`: it names the three containers, because a profile's `stop` without service names stops the whole stack. They stay stopped across reboots until `make coding-up`. Upgrade: release the new tag in the scheff-coder repo, bump `scheff_coder_image_tag`, deploy, `make coding-up`. A change to the engine pin is `scheff_coder_engine_version`, deploy, `make coding-up`: the sandbox installs the new version into its volume at the next start.
- **How to back up:** the vault holds everything that matters (`scripts/backup.sh`): the project file and `coding/summary.md`. The branch and the pull request are on GitHub. `data/coder` (transcripts) and the two named volumes aren't backed up: losing them costs nothing but inspection material and one engine reinstall.
- **How to restore:** restore the vault, `make coding-up`. A project the restore finds in `preparing`, `working` or `pushing` is marked `failed` at the service's start (its Log says why); approve it again to rerun. A pushed branch survives on GitHub either way.
- **Security considerations:** see [security.md, "Coding agent"](security.md#coding-agent-scheff-coder). In short: the sandbox has no vault, no lasting credential and no route out but the proxy; the service pushes only `coder/<slug>` and never to `main`; deny paths, the tool allowlist and the proxy allowlist are enforced outside the model; all three containers are read-only, without capabilities, uid 1000, with memory limits; logs carry metadata only. Known gaps are listed under "Known gaps".

## scheff-secrets (secrets store)

- **Purpose:** keeps the stack's secrets encrypted on the server ([secrets.md](secrets.md)). A host command from its own repo (`scheff-secrets`), not a container. The store is the source: each deploy renders `secrets.env` and `intake-sources.env` from it, and the stack reads `secrets.env` next to `.env`.
- **Ports:** none. No network API; it's run by the make targets, as root through `sudo`.
- **Volumes:** `/opt/scheff-of-staff/secrets/` (root, 0700, outside every synced folder): `store.age` (the values, age-encrypted), `server-key.cred` (the server key, sealed with `systemd-creds`), `recovery.pub` (the recovery key's public half), `activity.log` (name, action, time, result; no values), `.lock`. The command itself is `/usr/local/bin/scheff-secrets`.
- **Environment variables:** it writes the stack's: `secrets.env` (every secret the stack reads, `NAME=` when unset) and `intake-sources.env` (extra mailboxes' tokens), both 0600 and owned by the operator. `SCHEFF_SECRETS_DIR` overrides the store folder; the make targets pass `-dir` instead. The deploy pins `scheff_secrets_version` and its SHA-256 per platform in `ansible/roles/scheff_layout/defaults/main.yml`.
- **Secrets required:** the recovery key, kept by the operator in a password manager; it's shown once by `make secrets-init`. Nothing else: the server key is made and sealed on the machine.
- **How to start/stop:** nothing runs. `make deploy` installs the pinned release (refused if the checksum differs) and renders the files. `make secrets-init` once per server, `make secrets` for status, `make secrets-set` / `secrets-generate` to change a value. An install from the Ansible vault days runs `make secrets-switch` once. See operations, "The secrets store".
- **How to back up:** `scripts/backup.sh` copies `store.age` and `recovery.pub` into `backups/secrets/` (date-stamped, 14 days); each deploy fetches the same two files to `secrets-backup/` on the controller. The sealed server key is never copied.
- **How to restore:** `make secrets-restore` on the controller copies `secrets-backup/` back to a server without a store (it never replaces one; from a backup instead, put `backups/secrets/store-<date>.age` and `recovery-<date>.pub` in `secrets-backup/` as `store.age` and `recovery.pub` first). Then `make secrets-recover` on the server and enter the recovery key: it seals a new server key for this machine and re-encrypts the store. Then `make deploy`.
- **Security considerations:** values never appear on a command line, in output, in logs or in the activity log; they come from a hidden prompt or stdin. `make secrets-switch` sent the vault's over SSH on stdin from a `no_log` task. A copy of the store (backup or controller) is ciphertext and opens only with the recovery key. With a TPM2 chip the server key is bound to it; without one it falls back to a root-only host key, so root on the server can open the store either way. Agents may run `make secrets` (status only); everything else here is a restricted action ([secrets.md](secrets.md)).

## Tailscale Serve

- **Purpose:** TLS-terminating ingress for Open WebUI and n8n. Runs on the host (not in the docker stack) and proxies HTTPS traffic from the tailnet to the apps' loopback ports. Replaces Caddy — Tailscale Serve gives us valid certs that every tailnet device already trusts, with zero DNS configuration.
- **Ports:** Tailscale binds `tailscale0:443` (Open WebUI), `tailscale0:8443` (n8n), `tailscale0:8444` (Scheff SPA), `tailscale0:8445` (scheff-writer), `tailscale0:8446` (scheff-reader) and `tailscale0:8448` (LiteLLM's admin UI). Cockpit is independently bound to `tailscale0:9090` by its own systemd socket — not part of Serve.
- **Volumes:** none. Serve config lives in `/var/lib/tailscale/tailscaled.state` (managed by tailscaled, not us).
- **Environment variables:** none. The mapping is set once via the CLI and persists in tailscaled state.
- **Secrets required:** none. Tailscale issues and renews the certs itself.
- **How to start/stop:** `sudo bash scripts/tailscale-serve-setup.sh` runs the configuration once. Idempotent — re-run safely. To unconfigure: `sudo tailscale serve reset`.
- **How to back up:** nothing to back up. State is per-host and trivially recreated by re-running the setup script. The script itself lives in this repo.
- **How to restore:** on a fresh host after Ansible provisioning, run the setup script again. Tailscale issues new certs automatically.
- **Security considerations:** **the only ingress path** from the tailnet to the docker stack. Apps bind only to `127.0.0.1:<port>`, so even if UFW is misconfigured the apps stay unreachable from the LAN — Tailscale Serve is the only way in. Certs are issued by Tailscale's CA, which every tailnet device trusts automatically (no `tls internal` warnings, no `-k` flag in curl). If you ever want to expose a service to the public internet, that's a separate decision — Tailscale Funnel, a public reverse proxy, or a real domain + ACME — not a tweak to this setup.

## Backup pipeline

- **Trigger:** `scheff-backup.service` / `scheff-backup.timer` (Sub-project A7) — runs `scripts/backup.sh` daily.
- **What gets captured:**
  - `backups/postgres/<db>-YYYY-MM-DD.sql.gz` — three gzipped pg_dumps (openwebui, litellm, n8n).
  - `backups/data/<svc>-YYYY-MM-DD.tar.gz` — `data/open-webui` and `data/n8n` directories.
  - `backups/vault/ScheffVault-YYYY-MM-DD.tar.gz` — the full vault.
  - `backups/secrets/store-YYYY-MM-DD.age` and `recovery-YYYY-MM-DD.pub` — the encrypted secrets store and the recovery key's public half, copied with the deploy user's passwordless sudo. The run exits non-zero if they couldn't be copied. The sealed server key is left out on purpose.
- **Retention:** files older than 14 days are pruned at the end of each run. Adjust `RETENTION_DAYS` in `scripts/backup.sh`.
- **Log:** systemd appends stdout/stderr to `logs/backup.log` (no prompt or response content per CONTRIBUTING.md ("Logging")).
- **Manual run:** `make backup` from the project root, or `bash scripts/backup.sh` directly.
- **What is NOT captured:** the superuser Postgres database (intentional — it holds no application data), Caddy's issued certs (re-issued cheaply), the LiteLLM `config.yaml` (in the repo), and the n8n workflow JSON (also in the repo).

## Restore drill

- **Tool:** `scripts/restore-check.sh` (or `make restore-check`).
- **What it does:** spins up a throwaway `postgres:16-alpine` container, restores the latest dump of each application database into it, counts the tables in `public` schema, and exits 0 only if every dump restores. The throwaway container is destroyed on exit; no live stack is touched.
- **Run cadence:** at least monthly, and after any change to `scripts/backup.sh`. CONTRIBUTING.md, "Tests": a backup you can't restore is not a backup.
- **For a real disaster recovery,** see the Disaster recovery section below — `restore-check.sh` only validates dump integrity, it does not rebuild the host.

## Disaster recovery (full host rebuild)

Two scenarios — pick the one that matches the situation.

### A. Burn-down drill (host healthy, prove the IaC)

Use this when you want to verify the repo is the single source of truth. Run periodically (monthly?) so drift can't accumulate.

**First, while the server still works:** run `make deploy` (it refreshes `secrets-backup/` with the store as it is now, including any `make secrets-set` since the last deploy) and make sure you have the recovery key. Teardown deletes the live store and `backups/secrets/` with it; without that copy and the key, every secret is gone.

```bash
# on the box
sudo bash /opt/scheff-of-staff/scripts/teardown.sh

# from your controller
make deploy
```

Teardown keeps the sudo user, SSH config, Tailscale join, and Docker engine; nukes everything else under `/opt/scheff-of-staff/` (the secrets store included) plus `/usr/local/bin/scheff-secrets`, containers, volumes, images, and `tailscale serve` rules. The deploy stops once the repo is synced and `scheff-secrets` installed, because there's no store: run `make secrets-restore` on the controller, `make secrets-recover` on the server (recovery key), and `make deploy` again, and Ansible rebuilds the rest end-to-end. You still need to redo the browser steps (admin signup, OAuth credential creation, workflow imports) — those are interactive by nature.

### B. Full host rebuild (hardware dead, restoring from backup)

1. Reinstall Ubuntu Server 24.04+ on replacement hardware. Create your sudo user with your laptop's SSH pubkey during OOBE.
2. Bootstrap: SSH in, drop `/etc/sudoers.d/00-bootstrap`, install Tailscale, `tailscale up`. See [README.md](../README.md#1-host-bootstrap-manual-one-time-per-host) for the exact commands.
3. From the controller: `make deploy` (your `settings.yml` is still on the controller). It provisions the host, syncs the repo, installs `scheff-secrets`, and stops: no secrets store yet.
4. Secrets store: `make secrets-restore` on the controller (it copies `secrets-backup/`; for an older copy, see the scheff-secrets section above), then on the server `make secrets-recover` with the recovery key.
5. From the controller: `make deploy` again. It renders `secrets.env` and starts the stack.
6. Copy latest backup files into `/opt/scheff-of-staff/backups/{postgres,data,vault}/` via `scp` from a known-good store.
7. Restore Postgres dumps and the vault tarball — see the Restore drill section above for the per-database steps.
8. `make ps` on the server should show all services healthy. If not, `make up` to nudge.
9. Redo browser steps (admin signup, OAuth credential, workflow imports).
10. Verify with `make ps` and a round-trip chat through Open WebUI.
