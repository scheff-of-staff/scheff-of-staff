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

It also installs the pinned `scheff-secrets` release to
`/usr/local/bin` (only if its SHA-256 matches the one in
`ansible/roles/scheff_layout/defaults/main.yml`) and, once the store
exists, copies the encrypted store and the recovery key's public half
to `secrets-backup/` in your checkout (gitignored, mode 0600).

## Is everything running what's pinned?

A deploy updates `.env` and the synced files but restarts nothing, so a
new pin only takes effect when its service restarts. On the server:

```bash
cd /opt/scheff-of-staff && make drift
```

It lists each service whose container runs a different image than is
pinned, was built before its image was rebuilt, or isn't running, with
the make target that fixes it. Optional services you never started show
as not running; that's fine.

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

### Secrets that need more than a recreate

Generate a new value by emptying the key with `make vault-edit` and
running `make vault-fill`, then `make deploy` (it writes `.env` and
restarts nothing). Then, per secret:

| Key | Also do | Then recreate |
|---|---|---|
| `vault_postgres_*_password` | On the server, `make pg-passwords` right after the deploy: the roles keep the passwords they were created with until told otherwise. Open connections survive. | `make up` |
| `vault_litellm_master_key` | First, on the server, `make pg-passwords ARGS=--check-litellm`. If it says *Stop*, LiteLLM keeps values encrypted with the master key; set `LITELLM_SALT_KEY` to the current key before changing it. Afterwards, Open WebUI may still hold the old key in its saved settings (Admin → Settings → Connections); update it there if chat fails with an authentication error. | `make up`, `make research-up`, `make writer-up`, `make reader-up` |
| `vault_openwebui_secret_key` | Signs everyone out of Open WebUI. | `make up` |
| `vault_openwebui_litellm_key` | Nothing: the deploy registers the new key with LiteLLM and removes the old one. | `make up` |
| `vault_n8n_*_webhook_token` | Nothing; n8n and its callers read it from `.env`. | `make up`, plus `make intake-up` for the capture and research-create tokens |
| `vault_n8n_encryption_key` | **Never rotate.** n8n encrypts its stored credentials with it; a new key orphans every one. | — |

Do the server steps straight after the deploy: until then, a service
that restarts (a reboot, a crash) would come up with a new password the
database doesn't know yet. `make drift` doesn't catch this; check
`make ps` and each service's logs.

## Fill in vault keys

After an upgrade that adds a token, or to switch on an optional API:

```
make vault-fill
make vault-fill KEYS=vault_writer_api_token
```

It asks for the vault password once, then generates every key that is
missing or still a placeholder, including keys a new release added to
the secrets catalog ([`config/secrets.toml`](../config/secrets.toml)). It asks only for
setup values that are still placeholders. It never changes a value that
is set, never prints one, and replaces the vault file only after the
new copy decrypts correctly. Then `make deploy`.

## Check the secrets

Every secret is in the secrets catalog,
[`config/secrets.toml`](../config/secrets.toml): its name in `.env`,
its vault key, what it's for, which services use it, how it's made and
whether the stack needs it. These checks compare a vault or a `.env`
with the catalog by name and length. They never print a value.

On the controller, against the vault:

```
make vault-check
```

On the server, against the rendered `.env` (in the scheff-of-staff
folder):

```
python3 scripts/check_secrets.py --env .env
```

Each key gets a line:

- `✓` set, with its length.
- `✗` a problem. The deploy stops on these too:
  - a required key that's missing, empty or still a placeholder;
  - a generated token shorter than 16 characters;
  - a vault key the catalog doesn't know. Usually it's a misspelled
    name, and the right name shows as missing. Rename or delete it with
    `make vault-edit`;
  - two secrets with the same value.
- `!` worth a look:
  - a key a profile needs (writer, reader, intake) that isn't set.
    Fine if you don't run that profile; `make vault-fill` generates
    the generated ones;
  - a retired key still in the vault. Safe to delete with
    `make vault-edit`.
- `·` information: an optional key that's off.

The deploy runs the same check against the vault before it changes
anything on the server ("Check the vault against the secrets catalog").
It stops on `✗` lines and lists `!` lines under "Secrets to look at".
Run `make vault-check` after editing the vault and before `make deploy`.

**Adding or retiring a secret** (a code change). A new secret goes in
the catalog, in `vault.yml.example`, and wherever it's used: for most,
`env.j2` and the compose services that get it.
`tests/config/test_secrets_wiring.py` fails until they agree, including
the catalog's `used_by` list against compose. To retire one, remove it
from those files and add its vault key to `retired` in the catalog, so
a vault that still has it gets "safe to delete" instead of a stopped
deploy.

## The secrets store

`scheff-secrets` keeps the secrets on the server in one encrypted file,
`/opt/scheff-of-staff/secrets/store.age` ([design](secrets.md)). It
opens with a server key sealed by `systemd-creds` (bound to the TPM
when the machine has one, otherwise to a root-only host key) or with
your recovery key. No command prints a value or takes one on the
command line. It runs as root, so the make targets call it with `sudo`.

**Phase S2b:** the store is filled and backed up, but the stack still
reads `.env`, rendered from the vault. Until the switch-over (S2c) the
vault stays the source: change a secret there (`make vault-edit`,
`make deploy`), then copy it across with `make secrets-import REPLACE=1`.

**First setup.** On the server, in `/opt/scheff-of-staff`:

```
make secrets-init
```

It shows the recovery key once, and only in a terminal. Save it in your
password manager now, then clear the screen (`clear`); nothing can show
it again. Then, on the controller, in your scheff-of-staff checkout:

```
make secrets-import
```

It asks for the vault password, checks the vault against the catalog
like the deploy does, and passes the values to `scheff-secrets import`
on its stdin over SSH. Values already in the store are kept unless you
add `REPLACE=1`. Settings (user, host name, timezone, tailnet) stay in
the vault.

**Check it.** On the server:

```
make secrets
```

One line per catalog entry: `✓` set (length, when, and whether it was
imported, generated or entered), `✗` a required one that's missing, `!`
one a profile needs, `·` an optional one that's off. Never a value.
`make secrets-render` writes `secrets.env` (mode 0600) from the store
and reports anything the stack needs that's missing; nothing reads that
file until S2c.

**Set or generate one** (S2c makes these the normal way to change a
secret):

```
make secrets-set NAME=OPENAI_API_KEY
```

```
make secrets-generate NAME=WRITER_API_TOKEN
```

`secrets-set` asks with a hidden prompt, or reads a pipe. A value with
whitespace, quotes, `$` or a backslash is refused, since an env file
can't hold it safely. `secrets-generate` makes a random token; it
replaces a set one only with `REPLACE=1`, and never one marked
`rotate = "never"` in the catalog.

**Copies.** The nightly backup copies `store.age` and `recovery.pub`
into `backups/secrets/`, and each deploy fetches them to
`secrets-backup/` on the controller. Both are ciphertext plus a public
key. The sealed server key (`server-key.cred`) never leaves the server,
so a copy opens only with the recovery key.

**A new or rebuilt server.** Put a copy of `store.age` and
`recovery.pub` in `/opt/scheff-of-staff/secrets/` (root-owned, mode
0700), then:

```
make secrets-recover
```

It asks for the recovery key (hidden), seals a new server key for this
machine and re-encrypts the store to it. See the runbook, "Disaster
recovery".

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
- **Does a route find it at all?** `make intake-check` on the server
  runs every route's search once, without fetching or delivering
  anything, and prints per mailbox and route how many messages match
  and how many of those intake hasn't handled yet (counts only, never
  addresses or content). `0 matching`: the search finds nothing (wrong
  address, label or filter, or older than the window). `matching` but
  `0 not yet handled`: it was already delivered, adopted or rejected;
  `make intake-status` says which. Not handled yet: the next poll
  takes it (`make intake-poll` to do it now).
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

Intake 0.2.1+ can read several Gmail mailboxes (design:
[channels.md](channels.md), C1). Your first mailbox stays configured as
it is; each extra one needs permission in your Google app, its own
access token, a line in a gitignored sources file, and the token in the
vault. About 20 minutes. The steps below were tested end to end; do
them in order, in **one** terminal window on the controller (steps 2–4
share shell variables).

**1. Let the mailbox use intake's Google app** (browser). In Google
Cloud Console, open the project that holds intake's OAuth client
(`vault_intake_gmail_client_id` names it). Under *Google Auth Platform
→ Audience* (older consoles: *OAuth consent screen*):

- **In production:** nothing to do.
- **Testing:** add the new mailbox under *Test users*, or *Publish app*.
  In Testing, Google expires tokens after 7 days, so publishing is
  better; the only cost is a "Google hasn't verified this app" screen
  during consent.

**2. Get the mailbox's access token.** This reads intake's client ID and
secret from the vault into variables (no file download: Google may not
let you download an existing client's secret again), runs the consent
from the published image, and keeps the token in a variable, never on
screen. It asks for your vault password; when the browser opens, sign
in as **the new mailbox**, and if Google warns the app isn't verified,
choose *Advanced → Go to … (unsafe)*, then *Allow*.

```bash
cd /path/to/scheff-of-staff && \
VAULT=$(ansible-vault view ansible/group_vars/control_plane/vault.yml) && \
export INTAKE_GMAIL_CLIENT_ID=$(printf '%s\n' "$VAULT" | sed -n 's/^vault_intake_gmail_client_id: *"*\([^"]*\)"*$/\1/p') && \
export INTAKE_GMAIL_CLIENT_SECRET=$(printf '%s\n' "$VAULT" | sed -n 's/^vault_intake_gmail_client_secret: *"*\([^"]*\)"*$/\1/p') && \
unset VAULT && \
TOKEN=$(docker run --rm -p 127.0.0.1:8765:8765 -e INTAKE_GMAIL_CLIENT_ID -e INTAKE_GMAIL_CLIENT_SECRET ghcr.io/scheff-of-staff/scheff-intake:0.2.3 auth -listen 0.0.0.0:8765) && \
echo "token: ${#TOKEN} characters"
```

Expect "Consent OK (gmail.readonly; a test read worked)" and a token
length above 0. "Access blocked" means step 1 isn't done;
`redirect_uri_mismatch` means the client isn't a Desktop client.

**3. Describe the mailboxes** in `.intake-sources.json` at the root of
this repo (gitignored: addresses are personal data). Keep your existing
mailbox as `default`, pointing at `INTAKE_GMAIL_REFRESH_TOKEN` with its
usual routes, so its record carries over and nothing is delivered twice.
Give the new one a short name, its address, a token variable named
`INTAKE_<NAME>_REFRESH_TOKEN` (the deploy refuses other names), and
routes. Routes by address need no Gmail labels or
filters, and match mail sent to, copied to, forwarded to, or sent by the
mailbox to itself.

```json
{"sources": [
  {"name": "default", "transport": "gmail", "refresh_token_env": "INTAKE_GMAIL_REFRESH_TOKEN",
   "routes": [{"label": "Scheff/Capture", "handler": "capture", "window": "7d"},
              {"label": "Scheff/Research", "handler": "research", "window": "14d"},
              {"label": "Scheff/Reading", "handler": "newsletter", "window": "14d"}]},
  {"name": "assistant", "transport": "gmail", "address": "assistant@example.org",
   "refresh_token_env": "INTAKE_ASSISTANT_GMAIL_REFRESH_TOKEN",
   "routes": [{"to": "+capture", "handler": "capture", "window": "7d"},
              {"to": "+research", "handler": "research", "window": "14d"},
              {"to": "+reading", "handler": "newsletter", "window": "14d"}]}
]}
```

Check it: `python3 -m json.tool .intake-sources.json > /dev/null && echo valid`.

**4. Put the token in the vault.** In the same window, this puts the
whole vault entry, token filled in, on the clipboard (macOS `pbcopy`)
and opens the vault in an editor. Move to the bottom of the file and
paste. If `vault_intake_source_tokens:` is already there (another extra
mailbox), paste only the second line under it. Use the variable name
from step 3.

```bash
cd /path/to/scheff-of-staff && \
printf 'vault_intake_source_tokens:\n  - "INTAKE_ASSISTANT_GMAIL_REFRESH_TOKEN=%s"\n' "$TOKEN" | pbcopy && \
EDITOR=nano make vault-edit
```

In nano: paste with Cmd-V, save with Ctrl-O then Enter, exit with
Ctrl-X. Then clear the clipboard and the variables, and check the vault
(names only, never values). `vault_intake_source_tokens` should show
`✓` with one more entry than before:

```bash
cd /path/to/scheff-of-staff && \
pbcopy < /dev/null && \
unset TOKEN INTAKE_GMAIL_CLIENT_ID INTAKE_GMAIL_CLIENT_SECRET && \
make vault-check
```

**5. Deploy** (controller): `make deploy`. Look for "Copy intake's
sources file to the host" and "Render intake's per-mailbox tokens"
(`changed`), "Check the vault against the secrets catalog" and "Check
intake's per-mailbox tokens" (`ok`), and `failed=0`. The deploy checks each token entry's shape without printing
it; only the next step proves the token works.

**6. Restart intake and poll** (server, in its scheff-of-staff folder):

```bash
cd /opt/scheff-of-staff && make intake-up && make intake-poll
```

Each mailbox's routes appear by name (`assistant/capture → capture`).
A new mailbox starts from now: on its first poll, whatever is already
there is recorded without being delivered. An error on its routes
(`assistant/capture: list: … invalid_grant`) means the token isn't
right: repeat steps 2 and 4.

**7. Test it.** Send a mail to `assistant+capture@…` (from any account,
including the mailbox itself), wait a minute, and run
`make intake-poll` again: `delivered 1`, and the capture is in the
dashboard's Inbox. From then on the 5-minute schedule handles it.
Still `delivered 0`? `make intake-check` on the server shows whether
the route finds the mail at all (see [Mail intake](#mail-intake)).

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

The backup includes the encrypted secrets store (`backups/secrets/`;
see "The secrets store"). It copies it with the deploy user's
passwordless sudo, and exits non-zero if it couldn't.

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
