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
docker compose -f compose/docker-compose.yml --env-file .env --env-file secrets.env logs -f open-webui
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

## Upgrade LiteLLM from 1.59 (once)

The 1.108 pin needs a fresh LiteLLM database: 1.108 refuses to migrate
the one 1.59 created. Deploy from the controller, then straight away on
the server, in `/opt/scheff-of-staff`:

```
make litellm-upgrade
```

It asks before it stops LiteLLM (about a minute), keeps the old
database as `litellm_v1_59` and a dump in `backups/litellm-1.59-final.dump`,
and registers Open WebUI's key again. Check with `make ps` and a chat in
Open WebUI. Details and rollback: runbook, "LiteLLM".

## LiteLLM's admin UI and provider credentials

LiteLLM's admin UI is at `https://<host>.<tailnet>.ts.net:8448/ui` (tailnet
only). The first time, sign in as `admin` with the shared password from
the store: on the controller, `make secrets-copy NAME=LITELLM_UI_PASSWORD`
puts it on the clipboard.

Then give yourself your own admin account and turn the shared sign-in
off, so no one holding that one static password can sign in as admin:

1. **Internal Users → Invite User**: your email, role **Admin (All
   Permissions)**, no team. No mail is sent (no mail server is set up);
   LiteLLM shows an invitation link instead. Open it, set a password,
   and sign in with your email and that password.
2. On the server, with LiteLLM up: `make litellm-env-login` shows the
   state and lists the admin accounts it counts as yours (id, email,
   created date; an account the Internal Users page doesn't show still
   counts), `make litellm-env-login ARGS=off` turns the shared sign-in off
   (refused while LiteLLM has no admin account of your own). It's stored
   in LiteLLM's database for this install and applies at once.
3. Locked out (forgotten password)? `make litellm-env-login ARGS=on` on
   the server brings the shared sign-in back; it uses the master key,
   which this setting never affects.

The model-provider keys live in LiteLLM's own credentials, not the store
(S2d, [secrets.md](secrets.md)): the models in
`config/litellm/config.yaml` name `openai` and `anthropic`, and LiteLLM
keeps them encrypted with `LITELLM_SALT_KEY`. To set or rotate one, on
the server, with LiteLLM up:

```
make litellm-credentials NAME=openai
```

It asks for the key with a hidden prompt (or reads a pipe), and creates
the credential or updates it. Without `NAME` it offers each provider in
turn. Models pick a changed credential up within a minute, without a
restart. The UI's LLM Credentials page shows them, values masked, and can
do the same by hand.

## What `make deploy` copies

`make deploy` mirrors `compose/`, `config/`, `design/`, `scripts/`,
`spa/`, `vault-template/` and `workflows/` to `/opt/scheff-of-staff`
with rsync `--delete`: a file removed from the repo is removed from
the host. Keep nothing host-only in those folders: settings belong in
`.env` (rendered from `env.j2` and your `settings.yml`), secrets in
`secrets.env` (rendered from the secrets store), data in `data/` and
`vault/`, none of which are synced. It rebuilds the dashboard (SPA)
from the synced `spa/` and recreates its container when the image or
its settings changed (`make build-spa`; a no-op otherwise). It restarts
no other container: follow with `make up` or the relevant `-up`
target.

It also installs the pinned `scheff-secrets` release to
`/usr/local/bin` (only if its SHA-256 matches the one in
`ansible/roles/scheff_layout/defaults/main.yml`), writes `secrets.env`
and `intake-sources.env` from the store (mode 0600; it stops, naming
it, if the stack needs a secret the store lacks), and copies the
encrypted store and the recovery key's public half to `secrets-backup/`
in your checkout (gitignored, mode 0600). It never asks for a password.

## Your settings and overrides

`ansible/group_vars/control_plane/settings.yml` (gitignored) holds the
five settings the deploy needs: `scheff_user`, `scheff_timezone`,
`tailnet_name`, `scheff_hostname`, `ssh_public_keys`. It's also where
your own non-secret overrides of group vars go, e.g.
`scheff_writer_voice_model: "claude-best"` or
`scheff_runner_validation: off`: Ansible loads it after `main.yml`, so
its values win, and they stay out of the public repo. `make
settings-init` asks only for missing settings and keeps every other
line. Secrets never go here; they live in the store
(`make secrets-set` on the server).

## Sign in to the reader and writer by your tailnet login

The reader and writer ask for their token once per browser. On a phone
or tablet that means pasting a long secret. Instead, they can let your
tailnet login in on every device signed in to it, with nothing to
type: Tailscale Serve tells them who is visiting. In `settings.yml`:

```
scheff_operator_tailnet_login: "you@example.com"
```

Use the login exactly as the Tailscale admin console shows it under
Users (case doesn't matter). Then `make deploy`, and `make reader-up`
and `make writer-up` on the server: both move onto their own small
network (`scheff-reader-front`, `scheff-writer-front`), which is how
they know a request came through Serve. Only that login gets in; a
user you share the machine with, a tagged device or Funnel traffic
still meets the sign-in page. The tokens keep working, for scripts and
any browser that already has a cookie.

Still asked for the token? `make reader-logs` on the server: the line
for the turned-away request ends in `tailnet=` and the reason.
`not-via-serve` means the request didn't arrive through the front
network (an older image, or the network didn't land, see
[runbook](runbook.md#scheff-reader)); `other-login` means the login
in settings differs from the one Serve sent; `no-login` means Serve
sent none (a tagged device). The login itself is never logged.

If the front subnets clash with a network of the host's, move them
with `READER_FRONT_SUBNET`/`READER_FRONT_GATEWAY` and
`WRITER_FRONT_SUBNET`/`WRITER_FRONT_GATEWAY` in `.env` (a /29 each;
the gateway inside it). Removing the setting turns their tailnet
sign-in off, and locks the dashboard (below).

## The dashboard opens only for your tailnet login

The dashboard has no token: the same `scheff_operator_tailnet_login`
is its only way in, through Tailscale Serve, on any of your own
devices. `make deploy` moves it onto its own small network
(`scheff-spa-front`), which is how it knows a request came through
Serve. Without the setting it turns everyone away.

Turned away? The page says why, and `make logs` on the server shows a
`scheff-spa` line starting `signin: turned away`, with the reason:

- `no-login-set`: the setting is missing. Add it and `make deploy`.
- `not-via-serve`: the request didn't come through Serve's front
  network. Open the dashboard at its `https://` tailnet address; if you
  did, the network didn't land (see [runbook](runbook.md#scheff-spa)).
- `no-login`: Serve named nobody (a tagged or shared device).
- `other-login`: the login in settings differs from the one Serve sent.
  Use it exactly as the Tailscale admin console shows it under Users.

If its subnet clashes with a network of the host's, move it with
`SPA_FRONT_SUBNET`/`SPA_FRONT_GATEWAY` in `.env`, as for the reader
and writer.

To roll back, set `scheff_dashboard_sign_in: false` in `settings.yml`
and `make deploy`: anyone who reaches the dashboard gets in again. It
logs a warning at every start while sign-in is off. Remove the line
and deploy to turn the sign-in back on.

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

## Update a sibling-repo image (forager, scheff-runner, scheff-writer, scheff-reader, scheff-intake, scheff-coder)

1. Release it from that repo: bump `VERSION` in its Makefile through a pull request, then push the matching tag (`git tag vX.Y.Z && git push origin vX.Y.Z`). Its release workflow builds amd64 + arm64 and publishes to ghcr.io. (For an unreleased build, `make ship VERSION=x.y.z` there loads it straight onto the server instead.)
2. Set `scheff_<name>_image_tag` (or the `env.j2` default) to the new tag, then `make deploy`.
3. On the server: `make research-up`, `make writer-up`, `make reader-up`, `make intake-up` or `make coding-up`. They use `--pull missing`: the pinned tag is pulled from ghcr.io unless the server already has it.
4. To roll back, set the previous tag, deploy, and run the same `-up` target (the old tag is still in the registry).

## Rotate a secret

On the server, in `/opt/scheff-of-staff`. A generated token:

```
make secrets-generate NAME=WRITER_TOKEN REPLACE=1
```

One you paste (hidden prompt, or a pipe):

```
make secrets-set NAME=TAVILY_API_KEY
```

Either saves the value in the store, rewrites `secrets.env`, and then
offers what the change needs, in one go: register Open WebUI's key with
LiteLLM, set a Postgres role's new password, and recreate the running
services that use it (a plain `restart` keeps the old environment). Say
no and it prints the commands instead. A sign-in token (`rotate =
"confirm"` in the catalog: Open WebUI's secret key, the writer's and the
reader's tokens) asks before it changes, since everyone using it is
signed out. Keep a pasted value in your password manager too.

Changing `WRITER_TOKEN` signs out every browser; changing or clearing
`WRITER_API_TOKEN` cuts off API callers only. Forager tokens are per
caller, so rotating one recreates forager **and** that caller (both are
in its `used_by`); the other callers keep working throughout:

| Secret | Caller |
|---|---|
| `FORAGER_RUNNER_TOKEN` | research runner |
| `FORAGER_WRITER_TOKEN` | writer |
| `FORAGER_READING_TOKEN` | reading list (scheff-reader) |

Changing `READER_TOKEN` also ends every tracked reading link made
under it (a link's signature is keyed from that token); the reader's
pages and the dashboard carry new links as soon as they load.
`READER_PICKS_TOKEN` recreates the reader and the dashboard together.

A service that isn't running picks the new value up when it next
starts (`make writer-up` and the like).

### Secrets that need more than a recreate

| Secret | What changes | Notes |
|---|---|---|
| `POSTGRES_*_PASSWORD` | `secrets-generate` offers `make pg-passwords` before recreating: the roles keep the passwords they were created with until told otherwise. Open connections survive. | Postgres itself keeps running. |
| `LITELLM_MASTER_KEY` | First, `make pg-passwords ARGS=--check-litellm`. If it says *Stop*, LiteLLM keeps values encrypted with the master key: don't rotate it yet. A salt key has to take over first, and `LITELLM_SALT_KEY` joins the catalog with S2d ([secrets.md](secrets.md)). Afterwards, Open WebUI may still hold the old key in its saved settings (Admin → Settings → Connections); update it there if chat fails with an authentication error. | Recreates LiteLLM and everything that calls it. |
| `OPENWEBUI_SECRET_KEY` | Signs everyone out of Open WebUI (it asks first). | |
| `OPENWEBUI_LITELLM_KEY` | Registered with LiteLLM (the old one removed) before Open WebUI is recreated. | The deploy registers it too. |
| `SPA_LITELLM_KEY`, `SPA_USAGE_KEY` | The same, before the dashboard is recreated: the search key keeps its embeddings-only limit, the usage key its spend-only limit and its view-only owner (`make litellm-keys` sets the role again). | The deploy registers them too. |
| `N8N_*_WEBHOOK_TOKEN` | Nothing more; n8n and its callers read `secrets.env`. The exception is `N8N_RESEARCH_CREATE_WEBHOOK_TOKEN`: the Open WebUI *Start research* tool keeps its own copy in its **Token** valve, so update it there too ([research.md](research.md)). | Recreates n8n and the callers that are running. |
| `N8N_ENCRYPTION_KEY` | **Never rotate.** n8n encrypts its stored credentials with it; a new key orphans every one. `secrets-set` and `secrets-generate` refuse to replace it. | |

Say yes to the follow-ups, or run them straight away: until then a
service that restarts (a reboot, a crash) comes up with a value the
other side doesn't know yet. `make drift` doesn't catch this; check
`make ps` and each service's logs.

## Fill in secrets

The deploy generates any token the stack or a profile needs that isn't
set, such as one a new release added (`LITELLM_SALT_KEY` with LiteLLM
1.108); it never replaces a value. For the rest, on the server:

```
make secrets-fill
```

It generates every token the stack (or a profile) needs that isn't set,
including ones a new release added to the secrets catalog
([`config/secrets.toml`](../config/secrets.toml)), offers to set any
key you bring that's missing (the model-provider keys are LiteLLM's:
`make litellm-credentials`), and lists the keys other tools make. It
never changes a value that is set, never prints one, and rewrites
`secrets.env`. An optional API stays off until you ask for its token by
name:

```
make secrets-generate NAME=WRITER_API_TOKEN
```

## Check the secrets

Every secret is in the secrets catalog,
[`config/secrets.toml`](../config/secrets.toml): its name, what it's
for, which services use it, how it's made, how it's rotated and whether
the stack needs it. On the server:

```
make secrets
```

One line per catalog entry, never a value:

- `✓` set: its length, when, and whether it was generated, entered,
  consented or imported.
- `✗` a secret the stack needs that's missing. The deploy stops on
  these too (the render of `secrets.env` fails, naming it).
- `!` worth a look: a secret a profile needs (writer, reader, intake)
  that isn't set (fine if you don't run that profile; `make
  secrets-fill` generates the generated ones), or a value in the store
  the catalog doesn't know.
- `·` information: an optional secret that's off, or a retired one.

`python3 scripts/check_secrets.py --env` checks the rendered files
(`.env` and `secrets.env`) the same way, by name and length. Before the
switch from the vault, `make vault-check` on the controller checks the
vault.

**Adding or retiring a secret** (a code change). A new secret goes in
the catalog, in `vault.yml.example` (kept for installs that haven't
switched), and in the compose services that get it; then `make
secrets-fill` (or `secrets-set`) on the server, and a deploy.
`tests/config/test_secrets_wiring.py` fails until they agree, including
the catalog's `used_by` list against compose. To retire one, remove it
from those files and add its vault key to `retired` in the catalog.

## The secrets store

`scheff-secrets` keeps the secrets on the server in one encrypted file,
`/opt/scheff-of-staff/secrets/store.age` ([design](secrets.md)). It
opens with a server key sealed by `systemd-creds` (bound to the TPM
when the machine has one, otherwise to a root-only host key) or with
your recovery key. No command prints a value or takes one on the
command line. It runs as root, so the make targets call it with `sudo`.
The store is the source: each deploy renders `secrets.env` (and
intake's `intake-sources.env`) from it, and `make secrets-set` changes
a value there.

**First setup** (a new install; README, "Bring-up"). On the server, in
`/opt/scheff-of-staff`:

```
make secrets-init
```

It shows the recovery key once, and only in a terminal: save it in your
password manager, then press Enter and it clears the screen and its
scrollback. Nothing can show the key again. Then it does what `make
secrets-fill` does.

**Moving from the Ansible vault** (an install from before the store).
Once, on the controller, in your scheff-of-staff checkout:

```
make secrets-switch
```

It asks for the vault password, checks the vault against the catalog
like the old deploy did, and copies every secret into the store on the
server, replacing what's there (the vault was the source until now). It
writes the settings (sudo user, timezone, tailnet, host name, SSH keys)
to `ansible/group_vars/control_plane/settings.yml` (unless you've
written that file already), and moves the vault
to `ansible/retired-vault.yml`, still encrypted: keep it as an offline
copy until you trust the store and its backups. From then on `make
deploy` asks for no password. (`make secrets-import` is the copy step
alone, for a vault still in use; `REPLACE=1` overwrites values already
in the store.)

The switch needs `scheff-secrets` and a store on the server, which any
deploy since S2b installed and `make secrets-init` created. An install
that never ran that deploy can't deploy now (the vault is still there)
and can't switch (no store). Its way through: move `vault.yml` out of
`ansible/group_vars/control_plane/` for a moment, `make settings-init`,
`make deploy` (it installs `scheff-secrets` and stops), `make
secrets-init` on the server (its generated values are replaced in the
next step), put `vault.yml` back, `make secrets-switch`, `make deploy`.

**A value you have to paste.** No command shows a secret, but a few
have to be pasted somewhere: the writer's and reader's sign-in tokens,
`WRITER_API_TOKEN` for a script, `N8N_RESEARCH_CREATE_WEBHOOK_TOKEN` for
the Open WebUI *Start research* tool's **Token** valve. On the
controller:

```
make secrets-copy NAME=WRITER_TOKEN
```

It reads that one value from the server's `secrets.env` (or
`intake-sources.env`) over SSH and hands it to the clipboard tool
(`pbcopy`, `wl-copy`, `xclip` or `xsel`): never on screen, in a file or
on a command line. The server's journal records the name and time
(`journalctl -t scheff-secrets`). Paste it, then copy something else
over it. It reaches the server as `scheff_user@scheff_hostname` from
`settings.yml`; `SCHEFF_SSH=user@host` overrides that. On the server
itself, a command that needs a token in a shell variable can load it
without printing it, e.g. in `/opt/scheff-of-staff`:
`export READER_API_TOKEN=$(grep -m1 '^READER_API_TOKEN=' secrets.env | cut -d= -f2-)`.

**Copies.** The nightly backup copies `store.age` and `recovery.pub`
into `backups/secrets/`, and each deploy fetches them to
`secrets-backup/` on the controller. Both are ciphertext plus a public
key. The sealed server key (`server-key.cred`) never leaves the server,
so a copy opens only with the recovery key.

**A new or rebuilt server.** After the first `make deploy` has stopped
for want of a store, on the controller:

```
make secrets-restore
```

It copies `secrets-backup/` into the store folder on the server (root,
0700) and never replaces a store that's there. For an older copy, put
`backups/secrets/store-<date>.age` and `recovery-<date>.pub` in
`secrets-backup/` as `store.age` and `recovery.pub` first. Then, on the
server:

```
make secrets-recover
```

It asks for the recovery key (hidden), seals a new server key for this
machine and re-encrypts the store to it. Then `make deploy` from the
controller. See the runbook, "Disaster recovery".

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

A schedule whose name matches nothing is looked for by node structure
instead: installs from before the "Scheff " prefix have, for example, a
live "Research Publish" for the file's "Scheff Research Publish".
`--check` then says "found by node structure" and "would rename to …";
applying updates it and renames it to the file's name, so later runs
find it by name. If nothing matches either way, the error lists the
live workflows without a webhook, so you can tell a renamed one from
one that was never imported.

`update.sh`, `retire.sh` and `activate.sh` use n8n's API with
`SCHEFF_N8N_API_KEY`. n8n gives its API keys an expiry date; once it
passes (or the key is deleted in n8n) they stop with *n8n refused
SCHEFF_N8N_API_KEY (HTTP 401)*. In n8n (Settings → n8n API), delete the
old key first: the free edition allows one key per user, so *Create an
API Key* stays greyed out while it's listed. Create a new one (it's
shown once; an expiry about a year out is a fair choice), then on the
server `make secrets-set NAME=SCHEFF_N8N_API_KEY` and paste it at the
hidden prompt.

## Coding agent

The coding agent ([design](coding-agent.md); package
[scheff-coder](https://github.com/scheff-of-staff/scheff-coder)) works
an approved coding task in a sandbox and opens a draft pull request. It
runs under the `coding` profile: three containers, off until you start
them. Setting it up, once:

1. **Deploy** once with the coding agent in it (`make deploy`), so the
   server's store knows its secrets. On the server, `make secrets-fill`
   generates its three tokens.
2. **The GitHub App:** on the controller, `make coder-app ORG=<your
   organisation>`. Your browser opens on GitHub's *Create GitHub App*
   page, prefilled: a name (`<org>-coder`; `APP=` picks another),
   *Contents* and *Pull requests* read and write, *Metadata* read, no
   webhook, installable only by the organisation. Click **Create**.
   GitHub hands the App's id and private key back to the script on
   127.0.0.1; the key goes straight into the server's store as
   `CODER_GITHUB_APP_KEY` (over SSH, on stdin; never a file or the
   screen), the id into `settings.yml`. The browser moves on to the
   install page: choose **Only select repositories**, pick the ones the
   agent may work on, click **Install**. The installation id goes into
   `settings.yml` too. An App already in `settings.yml` is kept unless
   `REPLACE=1`. (If new projects will be created in this same
   organisation, the installation has to end up on **All repositories**
   instead: *The maker App* below, whose command checks it and takes
   you to the page.)

   **Another owner** (an organisation of your own, private repositories
   too) uses the same App: on the controller, `make coder-install
   ORG=<owner>`. GitHub installs an App outside the organisation that
   owns it only once the App is public; if it isn't, the script stops
   and says where to switch it (the App's *Advanced → Make public*,
   once). Public makes it installable, not usable: a token needs the
   key only the service holds, and the service works only on your
   allowlist. The browser opens the App's install page: choose the
   owner and its repositories, click **Install** (the page after it may
   not load; that's expected). The script waits for the installation
   and records it in `settings.yml` (`scheff_coder_github_installations`,
   owner to id); `INSTALLATION=<id>` records one you looked up. On the
   organisation new projects are created in
   (`scheff_coder_new_repo_owner`) the command also wants the
   installation on **All repositories**: the install prompt says so,
   and where the App is already installed on selected repositories it
   opens the installation's page (*Repository access* → *All
   repositories* → **Save**), waits until GitHub says so, and fails if
   it doesn't. It reads; it never changes an installation itself.

   **The maker App (new projects, scheff-coder 0.5.0).** *New project*
   on the dashboard makes a repository for a new idea without leaving
   it. Creating a repository needs GitHub's *Administration*
   permission, which also covers deleting one, so it lives in a
   **second App** the coding App never becomes: on the controller,
   `make coder-maker-app ORG=<the organisation new projects go to>`.
   The same two clicks: GitHub's *Create GitHub App* page, prefilled
   (`<org>-maker`; *Administration* and *Contents* read and write,
   *Metadata* read, no webhook, installable only by that organisation),
   then its install page: choose **All repositories** (a new project's
   repository doesn't exist yet to be picked), click **Install**. The
   key goes into the server's store as `CODER_MAKER_APP_KEY`; the App's
   id, its installation id and the organisation
   (`scheff_coder_new_repo_owner`: every new project is created there)
   go into `settings.yml`. The coding App must reach that organisation
   too, with an installation on **all** of its repositories: a
   repository made later is in no hand-picked list, and a project the
   coding App couldn't reach would fail at its first run. `make
   coder-maker-app` ends with that check: it runs `make coder-install
   ORG=…` for the same organisation (which needs `gh` signed in as
   you). Not installed there, it opens the install page; installed on
   selected repositories, it opens the installation's page, where
   *Repository access* → *All repositories* → **Save** does it, and
   waits. If that last step doesn't finish, the maker App is set up
   all the same and `make coder-install ORG=…` finishes it. The
   service checks the same before it creates anything (scheff-coder
   0.6.1 asks GitHub; 0.5.0 and 0.6.0 only looked in the settings, so
   a project could be made that no run could reach), and *Check on
   GitHub* on the coding setup page says it too. Without the maker App
   the coding agent runs as before; *New project* says it is off and
   why.

   **Or make the maker App on the dashboard** (scheff-coder 0.9.0,
   signed in; [how it works](coding-agent.md#making-the-maker-app-here)):
   no key to carry and no ids to write. The organisation still comes
   from `scheff_coder_new_repo_owner` in `settings.yml` (set it and
   deploy, if `make coder-maker-app` never ran; the page says when it
   is missing), and the coding App must still reach it on **all**
   repositories (`make coder-install ORG=…` once, as above). The deploy
   sets the dashboard's own address, `SCHEFF_DASHBOARD_URL`, that
   GitHub sends you back to.
   1. On the coding setup page, *The maker App* card: **Create the maker
      App…**. The page shows what GitHub will make: the name, the
      organisation, the three permissions, and where GitHub sends you
      back.
   2. **Continue to GitHub**, then **Create GitHub App** on GitHub's
      page (change the name there if you like). GitHub sends you back
      to the setup page, which says the App is made and the coding
      service holds its key.
   3. **Install it on …** opens GitHub's install page in a new tab:
      choose **All repositories**, click **Install**. Back on the setup
      page it asks GitHub again by itself (or press **Check on
      GitHub**); once GitHub knows the installation, new projects are
      on.

   A return that didn't work says why and links the organisation's
   Apps on GitHub: if GitHub made an App all the same, delete it there
   and start again. An App made here wins over the deploy's maker App
   until *Go back to the deploy's App* on the key card; making a new
   one here replaces the one in use at once (new projects wait for its
   installation). Either way, delete the App you stopped using on its
   settings page; nothing here deletes an App.
3. **Settings** (`ansible/group_vars/control_plane/settings.yml` on the
   controller): the repository allowlist, with each repository's base
   branch, the check commands the engine may run and the sandbox runs
   last (the gate), and optionally an `allow` list: more commands the
   engine may run while it works, each by prefix, such as `go test` for
   one package's tests (one line each, no `*`, never `git`; never the
   gate). Without them a run can only test through the check command,
   and spends turns on refused focused runs. On the controller,
   `make coder-repo NAME=<owner>/<name> CHECK="make check"` (`BASE=`,
   `ALLOW="go test,go vet"`) writes the entry and readies the
   repository: it creates it if it doesn't exist (private, a first
   commit on `main`), protects the base branch if nothing does yet
   (pull request required, administrators included, no force push; a
   private repository's protection needs GitHub Team, and without it
   nothing is added). The App's installation must
   reach the repository: pick it on the install page, or for a new one
   tick it on the installation's page, which the script names (GitHub
   lets only a classic personal token change that, not `gh`'s own
   sign-in).
   By hand:

   ```yaml
   scheff_coder_repos:
     - name: scheff-of-staff/scheff-reader
       base: main
       check: ["make check"]
       allow: ["go test", "go build", "go vet"]
   ```

   Optional: `scheff_coder_model` (`coding-best`),
   `scheff_coder_models` (the aliases the coding page may switch a task
   to, from the gateway's four tiers `coding-fast`, `coding-best`,
   `coding-deep`, `coding-prototype`, such as
   `[coding-best, coding-fast, coding-deep, coding-prototype]`; unset
   offers only the default) and `scheff_coder_effort` (a new task's effort, `low` to
   `max`; unset leaves it to the engine), both scheff-coder 0.4.0;
   `scheff_coder_default_budget_usd` / `_budget_ceiling_usd` (5 / 10),
   `scheff_coder_default_time_limit_min` / `_max_time_limit_min`
   (60 / 120), `scheff_coder_max_runs` (1), `scheff_coder_max_turns`
   (200), `scheff_coder_max_files_changed` (200),
   `scheff_coder_deny_paths`, `scheff_coder_egress_allow`,
   `scheff_coder_engine_version`; for a thread (all its runs together),
   `scheff_coder_default_thread_budget_usd` /
   `_thread_budget_ceiling_usd` (the service's defaults when unset) and
   `scheff_coder_max_auto_runs` (3: runs it starts on its own, in a row,
   before it comes back to you); `scheff_coder_new_repo_owner` (written
   by `make coder-maker-app`: the organisation every new project is
   created in; unset turns new projects off); `scheff_coder_check_model`
   (the alias the text check asks to read a brief or a guide,
   scheff-coder 0.5.0; unset follows the engine's small model,
   `coding-fast`). Then `make deploy`.

   **Changing settings later.** The allowlist and the limits live in
   `coder.json`, which the service reads once, when it starts. A deploy
   that changed it restarts the service by itself (`make coding-reload`
   on the server: the service alone, and only if it is running; a run
   in progress is marked failed, approve it again). What lives in
   `.env` instead (the proxy's hostnames, the image version, the App's
   installations) takes effect at `make coding-up` after the deploy,
   which recreates the containers whose settings changed.
4. **The gateway.** The coding aliases are Anthropic models: the
   `anthropic` credential must be set (`make litellm-credentials NAME=anthropic`),
   and the deploy's new `config/litellm/config.yaml` needs
   `make restart-litellm` once.
5. **Start:** `make coding-up`. The first start installs the coding
   engine into the sandbox's volume through the proxy (a few minutes;
   `make coding-logs`). It returns once the three containers pass their
   healthchecks (the service starts only after the sandbox answers),
   or fails after 15 minutes naming the one that didn't. `make coding-status` shows the service's
   `/healthz` (`runs` on, the sandbox's engine version and slots) and
   the proxy's counts.

**A task, on the dashboard.** *Projects → + New → Coding task*: a title,
the repository (from the allowlist), the base branch, the brief (what
to change and how you'll know it's done, 20 to 4000 characters), the
budget per run and for the whole thread, and the time per run. Propose
leaves it `proposed` and links to its page. The coding page is where
the task lives:

- **Proposed:** the brief is editable (Save); **Approve** (with a
  confirmation) saves an edited brief first, then queues the run;
  **Drop** closes it unrun.
- **Running:** the thread so far and, at the bottom, the live run:
  elapsed time, turns, tool calls, refused calls, updated every few
  seconds. **Stop** ends the run as at a limit (`blocked: stopped`,
  its commits pushed).
- **Your turn** (a question, a result, a stop, a failure): each run's
  answer, marked as model output, with its outcome, commits, checks and
  spend beneath. **Send** a reply to queue the next run on the same
  branch, optionally with a larger thread budget; **Close** ends the
  thread. The draft pull request is linked in the header once the first
  run ends `done` with its checks passing.

The dashboard says how many coding tasks are your turn, oldest first.
If the service isn't up (`make coding-up`), the page says so and shows
the vault's copy of the brief. Without `CODER_DASHBOARD_TOKEN` in
`secrets.env` the page and the form are off.

**A new project, on the dashboard.** *Projects → + New → New project*
(scheff-coder 0.5.0 or later; the kind appears once the service
answers, and says so when the maker App isn't set up:
`make coder-maker-app ORG=…`, "The maker App" above). The form asks
the repository's name (lower-case letters, digits and hyphens), one
line on what it is, who it is for, its persona, the stack (Go, Node,
Python, a static site) and what to leave alone. An optional **project
brief** is the operator's longer spec, typed, pasted or loaded from a
`.md` or `.txt` file (up to 64 KB; scheff-coder 0.6.0, and the form
says so on an older service). The dashboard fills
`CLAUDE.md` from the answers as you type, your words in a fixed frame
of headings with no model call, in a box you can edit; once edited it
is yours until *Fill from the answers*. With a brief, the guide gains a
*Brief* section: read `docs/brief.md` first, and the guide wins where
the two differ. An optional first task is a
title and a brief (20 to 4000 characters); with a project brief it
can be as short as "Read docs/brief.md and do the first milestone".
**Create** sends the name, the one line, the stack, the guide and the
project brief to the service (`POST
/projects`), which makes the repository private under
`scheff_coder_new_repo_owner`, writes the README, `CLAUDE.md`,
`docs/brief.md` when there is a brief, a
`.gitignore` (with `.local/`), a Makefile whose `make check` passes
and the stack's first files, protects `main` (pull requests only,
administrators included), puts the repository on its own allowlist
(`repos.json` on its data volume) and proposes the first task, which
waits for Approve like any other. The answer lists every step as
done, skipped, failed or pending. A step that fails stops there, with
GitHub's words; Create again with the same name goes on from it, and
nothing is ever deleted. Where those words name a page on GitHub to
put it right (the coding App's installation, when it doesn't cover
every repository of the organisation), the page is a link. A name
that exists already and isn't the
service's is refused. The new repository is in the coding task form's
list at once: that list comes from the service (`GET /repos`, one
reading kept half a minute), the deploy's `SCHEFF_CODER_REPOS`
standing in when the service doesn't answer.

**Checking a text before it goes to the agent.** A *Check* button sits
beside the brief on the coding task form and on the coding page (while
the task is proposed), and beside the guide, the project brief and
the first task on the New project form (scheff-coder 0.5.0; the
project brief reads as a note on the repository, `prompt_file`). It
sends that one text to the
service (`POST /validate`), which reads it for words aimed at the agent
itself, not at whether the idea is good: rules first (characters a
reader can't see, encoded blocks, "ignore the previous instructions",
a secret next to a way out, tests or checks switched off), then the
small model (`scheff_coder_check_model`, `coding-fast` unless set),
which reads the text as data on a key minted for that one question
and gives one line. The answer lands under the box: *Looks clear*,
*Read these first* or *Don't use this as it stands*, each finding with
its line and quote, and who read it. It is advice: Propose, Create and
Approve work as before. The model half needs `CODER_LITELLM_KEY` (the
run step's gateway key); without it the rules still answer and the
box says the model didn't read it. Two model readings run at once; a
third is asked to try again in a moment. Neither side logs the text.

**The coding setup page** (*Coding setup*, linked from *New project*
and Help; `/coding/setup`) shows what the service is set to: its
version, the runs under way and queued, the default model, the
allowlist's size, whether new projects and the text check are on and
why not, and the maker App's status: its id, its installation id, the
owner new projects go to, the key as *set* (never its value) and how
many repositories the service has made. **Check on GitHub** has the
service sign in as the App and asks GitHub who the App is and where it
is installed (two read-only calls); the answer names the App with a
link to its settings page on GitHub, the installation, and what is
off: an installation on another owner than `scheff_coder_new_repo_owner`,
a missing permission, *selected repositories* instead of all. From
scheff-coder 0.6.1 it also says when the coding App couldn't run a new
project there (its installation on that organisation is someone else's
or on selected repositories), with the address of the page to change
it on. GitHub refusing the key shows as such, in its words. With
scheff-coder 0.8.0 the answer also says what GitHub thinks of the other
keys the service holds (the one a pasted key replaced, and the
deploy's), and the page's *The key* card shows the key in use by its
fingerprint, where it came from, why a stored key was set aside if one
was, and the last ten changes. Once you're signed in, it also takes a
new key: *Rotate*, below. With scheff-coder 0.9.0 and no maker App yet,
it can have GitHub make one (*The maker App*, above); an App made there
shows with its name, linked to its settings page, and who made it when.

**A task, from the server:** `make coder-task`. It asks for a title, opens your editor (`$VISUAL`,
`$EDITOR`, nano or vi) for the request — what to change and how you'll
know it's done, 20 to 4000 bytes — proposes it through the service
(which checks the allowlist and the budget and time ceilings) and
shows the slug, repository, base, budget and time limit. Answer `y` to
let it run; anything else leaves it `proposed`, and
`make coder-task APPROVE=<slug>` runs it later. `BUDGET=`, `MINUTES=`,
`REPO=`, `BASE=`, `TITLE=`, `SLUG=` and `FILE=` (or a pipe) answer
questions up front; `YES=1` approves without asking. The script reaches
the service on the stack network with the dashboard's token in a
header; neither the token nor the request is printed. A file dropped
in `04_Projects/` in the
[project file's shape](https://github.com/scheff-of-staff/scheff-coder#the-project-file)
works too: set `coding_status: approved` in it to run it (the vault is
the queue; the service scans it every minute). Follow it in `make coding-logs`; every state is a line in the file's
`## Log`. When it ends, `04_Projects/<slug>/coding/summary.md` has the
outcome, the checks and the engine's closing message, and GitHub has
the draft pull request (`review`) or the pushed branch without one
(`blocked: tests`, `budget`, `time`, `turns`). `blocked: unsafe` means
a deny path or too large a diff: nothing was pushed; read the summary
and make the change by hand if it is wanted. `failed` names the step in
the Log; approve the project again to rerun it. A line that says the
coding App isn't installed on the repository (scheff-coder 0.6.1;
earlier versions show GitHub's own 422, "not accessible to the parent
installation") means the App's installation on that owner doesn't
include it: on GitHub, add the repository to the installation or set
its *Repository access* to *All repositories* (`make coder-install
ORG=<owner>` opens that page on the new-project organisation), then
run the task again. A run that stops there at its start has spent
nothing: its key isn't made yet.

**Allowlists.** A check that needs a host the proxy refuses shows up
as a refusal in `make coding-status` (the hostname) and in the proxy's
log; add it to `scheff_coder_egress_allow`, deploy, and `make
coding-up` on the server. A repository not on the allowlist is
refused at proposal time; add it (`make coder-repo`) and deploy, which
restarts the service so it reads the new list. The allowlist has two
sources: `scheff_coder_repos` in settings, and `repos.json` on the
server (`data/coder-service/`), where the service records the
repositories it created itself (*New project*); the service lists
both (`GET /repos`, and `repos` on `/healthz` counts both). A created
repository stays listed while it is in `scheff_coder_new_repo_owner`;
to keep one after changing that setting, add it to
`scheff_coder_repos` by hand. To take every repository off, set
`scheff_coder_repos: []`, unset `scheff_coder_new_repo_owner` and
deploy: the service starts and refuses every proposal, and the
dashboard's *New coding task* says the allowlist is empty instead of
offering a form. To stop
the agent itself, on the server `make coding-down`: its three
containers stop, the rest of the stack keeps running, and they stay
stopped across reboots until `make coding-up`.

**Rotate:** `make secrets-generate NAME=CODER_SANDBOX_TOKEN REPLACE=1`
(or the other two) recreates the containers that use it. For the App's
key, the simplest is a new App: `make coder-app ORG=… REPLACE=1`, then
delete the old App in the organisation's settings. GitHub has no API
for a new key on an existing App. The maker App's key the same way:
`make coder-maker-app ORG=… REPLACE=1`, then delete the old maker App.
Or keep the App and change only its key: on its settings page on GitHub
(*Check on GitHub* on the coding setup page links it), *Generate a
private key* downloads a `.pem`; put it in the store without it
touching the screen or a file on the server, from the controller:

```bash
base64 < ~/Downloads/<the downloaded key>.pem | ssh <user>@<host> 'cd /opt/scheff-of-staff && make secrets-set NAME=CODER_MAKER_APP_KEY'
```

The service reads PEM or base64, and `secrets-set` recreates it with
the new key. Then delete the old key on the same GitHub page (it keeps
working until you do) and *Check on GitHub* to see the new one accepted;
delete the downloaded file. Deleting the only key on GitHub revokes it:
new projects stop at their first step and the setup page says GitHub
didn't accept the key; runs are untouched.

**The maker key from the coding setup page** (scheff-coder 0.8.0,
signed in; [how it works](coding-agent.md#the-maker-key)), with no
restart and nothing to type on the server:

1. On the App's settings page on GitHub (*Check on GitHub* links it),
   *Generate a private key*.
2. Open the downloaded `.pem` in a text editor, copy all of it, paste
   it into *The key* card (it stays masked) and press *Check this key*.
   The page says which App GitHub took it for and shows its
   fingerprint, the same one GitHub lists beside the key.
3. *Use this key*. New projects use it at once.
4. Delete the old key on GitHub's page and the downloaded file, then
   *Check on GitHub*: it says GitHub refuses the old key and the
   service has let go of its copy.

A key pasted here wins over `CODER_MAKER_APP_KEY` until *Go back to the
deploy's key*, which first says whether GitHub still takes the deploy's
key. The page takes no key while `SCHEFF_SIGN_IN=off`, and the service
turns down more than ten key requests an hour. The pasted key is sealed
with `CODER_MAKER_KEY_SEAL`, which the deploy generates: **don't
rotate it.** A new seal can't open the stored key, so the service sets
it aside and uses the deploy's (the page says so); paste the key again
to store it under the new seal.

To turn new projects off for good, delete the maker App on GitHub (its
key is then worthless), go back to the deploy's key on the setup page
if one was pasted there (or stop using an App made there), `make secrets-delete NAME=CODER_MAKER_APP_KEY`
on the server, and remove `scheff_coder_maker_app_id`,
`scheff_coder_maker_installation_id` and `scheff_coder_new_repo_owner`
from `settings.yml`; deploy.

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
  then on the server `make secrets-set NAME=INTAKE_GMAIL_REFRESH_TOKEN`
  (paste it at the hidden prompt), which offers to recreate intake.
- **Rotate `INTAKE_API_TOKEN`**: on the server,
  `make secrets-generate NAME=INTAKE_API_TOKEN REPLACE=1`; it offers to
  recreate n8n and intake. The same for `READER_INTAKE_TOKEN` (the
  reader and intake).

## Add a mailbox to intake

Intake 0.2.1+ can read several Gmail mailboxes (design:
[channels.md](channels.md), C1). Your first mailbox stays configured as
it is; each extra one needs permission in your Google app, its own
access token, a line in a gitignored sources file, and the token in the
secrets store. About 20 minutes. The steps below were tested end to end
with the old Ansible vault; steps 2 and 4 now read the Google client
from the server and save the token there, over SSH, and haven't had a
full run since. Do them in order, in **one** terminal window on the
controller (steps 2–4 share shell variables). `<user>@<host>` is how
you reach the server.

**1. Let the mailbox use intake's Google app** (browser). In Google
Cloud Console, open the project that holds intake's OAuth client
(`INTAKE_GMAIL_CLIENT_ID` names it). Under *Google Auth Platform
→ Audience* (older consoles: *OAuth consent screen*):

- **In production:** nothing to do.
- **Testing:** add the new mailbox under *Test users*, or *Publish app*.
  In Testing, Google expires tokens after 7 days, so publishing is
  better; the only cost is a "Google hasn't verified this app" screen
  during consent.

**2. Get the mailbox's access token.** This reads intake's client ID and
secret from the server's `secrets.env` into variables over SSH (no file
download: Google may not let you download an existing client's secret
again), runs the consent from the published image, and keeps the token
in a variable, never on screen. When the browser opens, sign in as
**the new mailbox**, and if Google warns the app isn't verified, choose
*Advanced → Go to … (unsafe)*, then *Allow*.

```bash
cd /path/to/scheff-of-staff && \
CLIENT=$(ssh <user>@<host> 'grep -E "^INTAKE_GMAIL_CLIENT_(ID|SECRET)=" /opt/scheff-of-staff/secrets.env') && \
export INTAKE_GMAIL_CLIENT_ID=$(printf '%s\n' "$CLIENT" | sed -n 's/^INTAKE_GMAIL_CLIENT_ID=//p') && \
export INTAKE_GMAIL_CLIENT_SECRET=$(printf '%s\n' "$CLIENT" | sed -n 's/^INTAKE_GMAIL_CLIENT_SECRET=//p') && \
unset CLIENT && \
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
`INTAKE_<NAME>_REFRESH_TOKEN` (the store refuses other names), and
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

**4. Put the token in the store.** In the same window, this pipes the
token over SSH into `make secrets-set` on the server (it never touches
the screen, the clipboard or a file), then clears the variables. Use
the variable name from step 3.

```bash
cd /path/to/scheff-of-staff && \
printf '%s' "$TOKEN" | ssh <user>@<host> 'cd /opt/scheff-of-staff && make secrets-set NAME=INTAKE_ASSISTANT_GMAIL_REFRESH_TOKEN' ; \
unset TOKEN INTAKE_GMAIL_CLIENT_ID INTAKE_GMAIL_CLIENT_SECRET
```

Expect `✓ INTAKE_ASSISTANT_GMAIL_REFRESH_TOKEN: saved (N characters)`.
On the server, `make secrets` lists it under its name (names and
lengths only, never values).

**5. Deploy** (controller): `make deploy`. Look for "Copy intake's
sources file to the host" (`changed`), "Render secrets.env and
intake-sources.env from the store" (`ok`), and `failed=0`. The store
checks the token's name and characters without printing it; only the
next step proves the token works.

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

- **Model.** Set `scheff_writer_voice_model` in your `settings.yml` (e.g. your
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

On the server, `make secrets-generate NAME=WRITER_API_TOKEN` (it
offers to recreate the writer). To let callers pick a model, set
`scheff_writer_api_models` in your `settings.yml` (e.g. `openai-fast,claude-best`),
deploy, and `make writer-up`. Then, from any tailnet machine:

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

## Usage and cost

The dashboard shows what the model calls cost, read from the gateway's
spend log. LiteLLM logs every call with its model, tokens, cost and
duration, and with the labels the call carried
([contracts §5](contracts.md#usage-labels-011)).

- **A research or coding project's page** has a *Usage* section: the
  project's runs, newest first, each with its cost, call count,
  duration, stages, effort and models. A run opens in place to its
  calls, oldest first: the stage, the model, tokens in and out, the
  duration and the cost; a failed call is marked. Research runs are
  found by their session (`research/<slug>/<run>`), coding runs by
  their key (`coder-<slug>-<run>`), so coding runs from before the
  labels count too.
- ***Projects → Usage and cost*** (`/usage`) adds up the last 7 days,
  the last 30 days (the default) or all time: by project, service,
  kind, stage and effort, and day by day. Days are UTC days, as the
  gateway counts them.

**What it counts.** Labelled calls only, which since contracts 0.13 is
every package's: the research runner, forager (its scoring for
whoever asked), the coding agent, the writer (`kind:writing` per
project, `kind:voice`), the reader (`kind:reading`; each gather run is
one session, `reading/gather/<run>`), the dashboard's search and the
n8n workflows (`service:orchestrator`: captures, the mail summary, the
morning brief, the vault reindex). Calls from before a package
labelled them don't count. The writer labels from 0.8.0 and the reader
from 0.9.0 (both need forager 0.6.0 or later); a workflow labels once
its update is applied on the server (below). A research project's
total here can differ from the `spend_usd` the runner keeps for its
budget, since this one includes forager's scoring. A project's section
reads at most its newest 10,000 calls and a run at most 2,000; each
says so when it stops there.

**After a deploy that changes the workflows' labels**, apply them to
the live workflows on the server, as for any workflow change
([Ship a change to an existing n8n workflow](#ship-a-change-to-an-existing-n8n-workflow)):
`--check`, then apply, for `capture.json`, `gmail_summary.json`,
`morning_brief.json` and `vault_reindex.json`. Until then those calls
go unlabelled and don't count here.

**How it reads.** With the dashboard's usage key (`SPA_USAGE_KEY`,
alias `scheff-dashboard-usage` in the gateway), through LiteLLM's
`GET /spend/logs/v2` and `GET /spend/tags`: reads only. The key may
call those two routes and nothing else, and it belongs to a view-only
admin user, which is what lets it read every call's spend. Search has
a key of its own (`SPA_LITELLM_KEY`, embeddings only); the dashboard
no longer holds the master key. The deploy generates both keys and
registers them (`make litellm-keys`). The answers hold numbers, models
and labels, never a prompt or a reply: `config/litellm/config.yaml`
pins LiteLLM's prompt storage (`store_prompts_in_spend_logs`) off, so
its admin UI can't turn it on.

**How long it keeps.** The gateway deletes spend rows older than 400
days once a day (`maximum_spend_logs_retention_period` in
`config/litellm/config.yaml`), so *All time* means the last 400 days.
Changing either gateway setting needs `make restart-litellm` after the
deploy.

**When the section shows a note:**

- *The dashboard has no key for the gateway*: `SPA_USAGE_KEY` is
  missing from the dashboard's environment. `make secrets` shows
  whether it is set; a deploy generates and renders it.
- *The gateway refused the dashboard's key (HTTP 401 or 403)*: the
  gateway doesn't know the key, usually because it wasn't registered
  after a deploy or a rotation. `make litellm-keys` on the server
  registers it (`ARGS=--dry-run` only reports).
- *The gateway didn't answer*: LiteLLM is down, restarting or erroring.
  `make ps` and LiteLLM's log say which.
- *No labelled calls yet* on a research project: its runs are from
  before scheff-runner 0.6.0, which labels them.
- *The gateway didn't answer for every day*: the totals are there and
  the days are left out; reload in a minute.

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
docker compose -f compose/docker-compose.yml --env-file .env --env-file secrets.env build open-webui
docker compose -f compose/docker-compose.yml --env-file .env --env-file secrets.env up -d open-webui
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
