# Operations Guide

Common admin tasks. For service-by-service recovery see [runbook.md](runbook.md).

## Start / stop / status

These run on the server, in its scheff-of-staff folder. On any other
machine they stop with a message instead of starting a stack there.

```bash
make up           # docker compose up -d
make down         # docker compose down
make ps           # service status
make logs         # follow all logs
```

Optional services run under compose profiles and start separately:

```bash
make research-up   # forager + scheff-runner
make writer-up     # scheff-writer on :8445
make writer-logs
```

Per-service logs:

```bash
docker compose -f compose/docker-compose.yml logs -f open-webui
```

## Run the demo

`make demo` runs a separate, throwaway stack (compose project
`scheff-demo`, `demo/compose.yml`) with fictional data and a stub model.
It shares nothing with the real stack except ports 5678 and 8444–8446
on `127.0.0.1`, so don't run both on one machine. `make demo-check`
smoke-tests it, `make demo-down` stops it, and `make demo-reset`
deletes its data. See [demo/README.md](../demo/README.md).

When a workflow, the SPA or a package image changes, run
`make demo-reset`, `make demo` and `make demo-check`. That starts the
demo fresh and shows whether the change still works there. The demo's
package tags must match production's defaults; a config test enforces
this.

## Update a service image

1. Find the new image digest in the registry.
2. Update the pinned digest in `compose/docker-compose.yml`.
3. `docker compose pull <service> && docker compose up -d <service>`.
4. Verify with `make ps` and `make logs`.
5. On regression, revert the digest and `up -d` again.

## What `make deploy` copies

`make deploy` mirrors `compose/`, `config/`, `design/`, `scripts/`,
`spa/`, `vault-template/` and `workflows/` to `/opt/scheff-of-staff`
with rsync `--delete`: a file removed from the repo is removed from
the host. Keep nothing host-only in those folders; secrets belong in
`.env` (rendered from the vault) and data in `data/` and `vault/`,
which are not synced. It does not restart containers: follow with
`make build-spa`, `make up` or the relevant `-up` target.

## Update a sibling-repo image (forager, scheff-runner, scheff-writer, scheff-reader, scheff-intake)

1. Release it from that repo: bump `VERSION` in its Makefile through a pull request, then push the matching tag (`git tag vX.Y.Z && git push origin vX.Y.Z`). Its release workflow builds amd64 + arm64 and publishes to ghcr.io. (For an unreleased build, `make ship VERSION=x.y.z` there loads it straight onto the server instead.)
2. Set `scheff_<name>_image_tag` (or the `env.j2` default) to the new tag, then `make deploy`.
3. On the server: `make research-up`, `make writer-up`, `make reader-up` or `make intake-up`. They use `--pull missing`: the pinned tag is pulled from ghcr.io unless the server already has it.
4. To roll back, set the previous tag, deploy, and run the same `-up` target (the old tag is still in the registry).

## Rotate a secret

1. Update the value in `.env` on the host (and your password manager).
2. `docker compose -f compose/docker-compose.yml --env-file .env up -d --force-recreate <affected-service>` (a plain `restart` keeps the old environment).
3. If it is an LLM provider key, also confirm LiteLLM picked it up on restart.

For values managed by Ansible (everything in `vault.yml`, such as
`vault_writer_token`): change it with `make vault-edit` (or delete the
line and let `make vault-fill` generate a new one), `make deploy`
from the controller, then recreate the service so it re-reads `.env`
(`make writer-up` or `make research-up`; a plain `restart` keeps the
old value). Changing the writer token signs out every browser.
Changing or clearing `vault_writer_api_token` cuts off API callers
only; browsers stay signed in.

Forager tokens are per caller. To rotate one, change its vault key,
`make deploy`, then recreate forager **and** that caller:

| Key | Caller | Recreate |
|---|---|---|
| `vault_forager_runner_token` | research runner | `make research-up` |
| `vault_forager_writer_token` | writer | `make research-up` and `make writer-up` |
| `vault_forager_reading_token` | reading list (scheff-reader) | `make research-up` and `make reader-up` |

The other callers keep working throughout.

## Fill in vault keys

After an upgrade that adds a token, or to switch on an optional API:

```
make vault-fill
make vault-fill KEYS=vault_writer_api_token
```

It asks for the vault password once, then generates every key that is
missing or still a placeholder, including keys a new release added to
`vault.yml.example` and keys the Ansible templates use. It asks only for
setup values that are still placeholders. It never changes a value that
is set, never prints one, and replaces the vault file only after the
new copy decrypts correctly. Then `make deploy`.

## Check the secrets

`scripts/check_secrets.py` reports on secrets by name, never printing a
value.

Run on the controller, against the vault:

```
ansible-vault view ansible/group_vars/control_plane/vault.yml | python3 scripts/check_secrets.py --vault
```

Run on the server, against the rendered `.env`:

```
python3 scripts/check_secrets.py --env .env
```

It checks the intake keys (set, empty, still `change-me`, too short),
names keys that look like a typo of one, and checks tokens that must
differ. With `--vault` it also compares the vault with `ansible/`:

- **unused vault keys:** nothing in the templates or tasks uses them
  any more (a retired workflow's token, say). Safe to delete with
  `make vault-edit`.
- **used by ansible/ but not in the vault:** `env.j2` renders these
  empty (most use `default('')`), so the feature fails later instead of
  the deploy. Usually a misspelled key name in the vault.

Run it after adding or retiring a secret, and before `make deploy`.

## Ship a change to an existing n8n workflow

Edit the JSON in `workflows/`, `make deploy`, then on the server:

```
bash workflows/_loader/update.sh --check workflows/capture.json
bash workflows/_loader/update.sh workflows/capture.json
```

Read the `--check` output before applying: it lists, per node, the
lines that differ (`-` live, `+` file). Lines only on the live side may
be edits someone made in the n8n UI, which applying would replace; copy
them into the JSON first if they should stay. (The first P5a update
also shipped P1's never-imported depersonalisation of the brief prompt,
which `--check` couldn't show then.)

`update.sh` finds the live workflow by its webhook path (by name for a
schedule), refuses if there are two copies or the node structure
changed (then re-import with `import.sh` and retire the old copy), and
otherwise replaces each node's parameters in place, keeping its id and
credentials, re-activating it if it was active. `import.sh` is only for
new workflows: it would create a second copy of an existing one.

## Mail intake

- **Is it working?** `make intake-status` on the server: the last
  poll's counts per label (listed, new, delivered, failed, rejected),
  the totals, and one line per failed message (route, message key, HTTP
  status). `listed 0` on a label means nothing carries it in the
  window. The raw JSON: `bash scripts/intake.sh json`. Failed messages are
  retried every poll; rejected ones (a 4xx from the destination) are
  not.
- **Mail you sent isn't picked up** (its label shows `new 0` after a
  poll): the email doesn't carry the label. Open it in Gmail and check
  its labels; if there are none, the filter for that address is wrong.
  The usual mistakes: matching on From instead of To, or a label name
  that differs from the route (`Scheff/read` vs `Scheff/Reading`).
  Fix the filter (see README); labelling one email by hand is a fine
  test, and intake delivers it on the next poll.
- **Right now:** `make intake-poll` polls and waits for the result.
- **`invalid_grant`** in the errors: Google revoked or expired intake's
  token. On the controller, in the scheff-intake repo: `make auth CLIENT=…`;
  put the new token in `vault_intake_gmail_refresh_token`, `make
  deploy`, then `make intake-up` on the server.
- **Rotate `vault_intake_api_token`**: `make deploy`, then recreate n8n
  (`make up`) and intake (`make intake-up`). For
  `vault_reader_intake_token`: `make deploy`, `make reader-up`, `make
  intake-up`.

## Add a mailbox to intake

Intake 0.2.0+ can read several Gmail mailboxes (design:
[channels.md](channels.md), C1). The first mailbox stays configured as
above; each extra one needs its own consent, a line in a gitignored
sources file, and its token in the vault.

1. **Allow the mailbox in your OAuth client.** Google Cloud Console →
   the project that holds intake's OAuth client → OAuth consent screen:
   if the app is in "Testing", add the new mailbox under Test users (or
   publish the app). The same client serves every mailbox.
2. **Get the mailbox's refresh token.** On the controller, with the
   client JSON you downloaded when you first set up intake (or a new
   one from the same client), sign in as **the new mailbox** when the
   browser asks:

   ```bash
   docker run --rm -it -p 127.0.0.1:8765:8765 -v ~/Downloads/client_secret.json:/client.json:ro ghcr.io/scheff-of-staff/scheff-intake:0.2.1 auth -client /client.json -listen 0.0.0.0:8765
   ```

   The token is the only thing printed on stdout.
3. **Describe the mailboxes** in `.intake-sources.json` at the root of
   this repo (gitignored; addresses are personal data). Keep your
   existing mailbox as `default`, pointing at `INTAKE_GMAIL_REFRESH_TOKEN`
   and its usual routes, so its record carries over and nothing is
   delivered twice. Give the new one a name, its address, a token
   variable starting with `INTAKE_`, and routes. Routing by address needs
   no Gmail labels or filters:

   ```json
   {"sources": [
     {"name": "default", "transport": "gmail", "refresh_token_env": "INTAKE_GMAIL_REFRESH_TOKEN",
      "routes": [{"label": "Scheff/Capture", "handler": "capture", "window": "7d"},
                 {"label": "Scheff/Research", "handler": "research", "window": "14d"},
                 {"label": "Scheff/Reading", "handler": "newsletter", "window": "14d"}]},
     {"name": "assistant", "transport": "gmail", "address": "assistant@example.org",
      "refresh_token_env": "INTAKE_ASSISTANT_GMAIL_REFRESH_TOKEN",
      "routes": [{"to": "+capture", "handler": "capture", "window": "7d"},
                 {"to": "+research", "handler": "research", "window": "14d"}]}
   ]}
   ```

4. **Put the token in the vault** (`make vault-edit`), one entry per
   extra mailbox, named as in the file:

   ```yaml
   vault_intake_source_tokens:
     - "INTAKE_ASSISTANT_GMAIL_REFRESH_TOKEN=1//…"
   ```

5. **Deploy, then restart intake:** `make deploy` on the controller,
   then `make intake-up` on the server. The deploy copies the sources
   file to `data/intake/sources.json` and the tokens to
   `intake-sources.env`, which only intake reads.
6. **Check it:** `make intake-poll`. A new mailbox starts from now: its
   first poll records what's already there without delivering it, so
   send a test to `assistant+capture@…` after that and poll again.

Each mailbox's errors are named by source (`assistant/capture: list:
…`); an `invalid_grant` for one means repeating step 2 for that mailbox.

## Build your voice in the writer

The writer's **Your voice** page (`https://<host>.<tailnet>.ts.net:8445/voice`,
writer 0.4.0+) drafts the two Voice sections of `profile.md` and picks
samples for `tone/` from your own writing; you review before anything is
saved. Steps and limits: the
[writer README, "Your voice"](https://github.com/scheff-of-staff/scheff-writer#your-voice).

- **Model.** Set `scheff_writer_voice_model` in group vars (e.g. your
  strongest alias) to use a different model from Transform; empty uses
  `SCHEFF_TRANSFORM_MODEL`. Deploy, then `make writer-up`.
- **Privacy patterns (optional).** Put names, employer and project code
  names in `.voice-patterns` at the repo root on the controller (one
  case-insensitive regex per line, `#` comments; same format as
  `.pii-patterns`, and gitignored). `make deploy` copies it to
  `data/writer/voice-patterns` (0400) and points the writer at it;
  `make writer-up` to apply. A bad pattern stops the writer at start-up
  (`make writer-logs` names the line, never the pattern). Without the
  file, only the built-in checks run (emails, phones, internal links).

## Call the writer's JSON API

Set `vault_writer_api_token` (and, to let callers pick a model,
`scheff_writer_api_models`, e.g. `openai-fast,claude-best`), deploy, and
`make writer-up`. Then, from any tailnet machine:

```bash
curl -sS https://<host>.<tailnet>.ts.net:8445/api/v1/projects/<slug>/chat \
  -H "Authorization: Bearer $WRITER_API_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"message":"Hello there","persist":false,"history":false}'
```

The reply is JSON (`reply`, `model`, `usage`, `elapsed_ms`,
`persisted`). For automated runs against real projects, keep
`persist` and `history` false so the run neither reads nor writes the
project's `chat.md`. Field and error reference: the
[writer README](https://github.com/scheff-of-staff/scheff-writer#json-api).

## Check LiteLLM spend

```bash
docker compose exec postgres \
  psql -U "$POSTGRES_LITELLM_USER" -d "$POSTGRES_LITELLM_DB" \
  -c "SELECT model, sum(spend) FROM \"LiteLLM_SpendLogs\" \
      WHERE \"startTime\" > now() - interval '7 days' \
      GROUP BY model ORDER BY 2 DESC;"
```

Exact table name verified against schema during Sub-project B.

## Backup / restore

```bash
make backup           # writes to /opt/scheff-of-staff/backups/
make restore-check    # spins up a throwaway Postgres, restores latest dump
```

Real restores follow the runbook — they are rare and destructive.

## Brand Open WebUI (Scheff of Staff + Tracked Therapy palette)

Branding is **baked into the image**, not configured through the admin UI. The custom Dockerfile at `compose/open-webui/Dockerfile` extends the upstream `ghcr.io/open-webui/open-webui` and overlays three files:

| Source (repo) | Destination (image) | What it controls |
|---|---|---|
| `design/logo.png` | `/app/backend/open_webui/static/logo.png` | Logo shown in chat header, sidebar, login screen |
| `design/favicon.png` | `/app/backend/open_webui/static/favicon.png` | Browser tab favicon |
| `config/open-webui/brand.css` | `/app/backend/open_webui/static/custom.css` | Full theme override — Open WebUI's `app.html` always loads this file via `<link rel="stylesheet" href="/static/custom.css">` |

The displayed app name comes from the `WEBUI_NAME` env var (currently `Scheff of Staff`), threaded through `.env` → `compose/docker-compose.yml`.

**To apply the branding:** any `docker compose build open-webui` + `up -d open-webui` cycle rebuilds the image from the Dockerfile, so the latest committed branding files land in the running container. Nothing to do in the admin UI. A full `data/postgres` wipe is no longer a branding regression — the image carries the brand regardless.

**To change the branding:** edit the file in the repo (logo, favicon, or `brand.css`), commit, deploy. The image rebuilds from current source.

```bash
docker compose -f compose/docker-compose.yml --env-file .env build open-webui
docker compose -f compose/docker-compose.yml --env-file .env up -d open-webui
```

**To iterate on CSS quickly without rebuilding the whole image:** bind-mount `config/open-webui/brand.css` into the container at `/app/backend/open_webui/static/custom.css`. Add this volume line to the open-webui service for development only, remove before committing:

```yaml
volumes:
  - ../config/open-webui/brand.css:/app/backend/open_webui/static/custom.css:ro
```

The bind-mounted file is live-edited; a browser refresh picks up CSS changes immediately. The committed-image path stays the source of truth for production.

**To bump the upstream Open WebUI version:** edit the `OPEN_WEBUI_VERSION` arg in `compose/open-webui/Dockerfile`, then rebuild. Major-version bumps run database schema migrations on first start — always `make backup` first.

## Common issues

| Symptom | First check |
|---|---|
| Open WebUI returns 502 from Caddy | `docker compose logs caddy` and `... logs open-webui` — healthy? |
| LiteLLM returns 401 | Provider key valid? Env loaded? (verify presence, do not echo) |
| n8n workflow cannot write vault | Volume mount + ownership: `ls -ld /opt/scheff-of-staff/vault/ScheffVault` |
| Postgres will not start | Disk space; stale `data/postgres/postmaster.pid` from a hard crash |
