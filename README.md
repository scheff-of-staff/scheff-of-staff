# Scheff of Staff Control Plane

Local-first, containerized assistant control plane. Runs on a small Ubuntu Server host, uses cloud LLM APIs for inference, and is reached only over Tailscale.

See [docs/architecture.md](docs/architecture.md) for how it fits together, [CONTRIBUTING.md](CONTRIBUTING.md) for development rules and [docs/roadmap.md](docs/roadmap.md) for what's next.

## Status

What runs today:
- **Chat:** Open WebUI in front of a LiteLLM gateway.
- **Capture:** from the dashboard, a phone shortcut or email.
- **Morning brief:** with a read-only Gmail summary.
- **Dashboard:** inbox, projects, search and brief.
- **Usage and cost:** what each research and coding run's model calls
  cost, call by call, from the gateway's log.
- **Research network:** ask a question by email, form or chat, and get
  a cited, independently reviewed report.
- **Writer** ([scheff-writer](https://github.com/scheff-of-staff/scheff-writer),
  `:8445`) and **reader** ([scheff-reader](https://github.com/scheff-of-staff/scheff-reader),
  `:8446`).

**Mail is Gmail-only for now:** mail intake and the brief's email
summary use Gmail's read-only API. Everything else is independent of
the mail provider. Other providers (IMAP first) are on the
[roadmap](docs/roadmap.md#mail-beyond-gmail), with the rest of what's next.

## Try it: the one-command demo

```
make demo
```

Runs Scheff of Staff on your own machine with fictional data and a stub
model: no API key, no server, every port on `127.0.0.1`. It needs Docker
and Python 3. See [demo/README.md](demo/README.md).

## Research network

Email `yourname+research@…`, use **Projects → + New → Research**, or the
OpenWebUI **Start Research** tool. An agent gathers sources and writes a
cited report into the project, and the report is published to OpenWebUI
as chat context. When the request is unclear, or its reviewer still
disputes findings, the agent stops and asks: the dashboard shows what's
waiting and you answer on its **Questions** page.

- How to use and operate it: [docs/research.md](docs/research.md)
- Demo scripts: [docs/demo-research.md](docs/demo-research.md)
- Design and roadmap: [docs/research-network.md](docs/research-network.md)
- Services (separate repos, shipped as images):
  [forager](https://github.com/scheff-of-staff/scheff-forager) (gathers evidence) and
  [scheff-runner](https://github.com/scheff-of-staff/scheff-runner) (runs the research)

## Coding agent

A coding task in the vault (`kind: coding`), approved by you, is worked
by [scheff-coder](https://github.com/scheff-of-staff/scheff-coder) in a
sandbox: the service fetches the repository (public or private) and
hands the sandbox a copy; the sandbox edits it and runs the
repository's own checks; the service pushes `coder/<slug>` and opens a
**draft pull request**. Never `main`, never a merge. Budget, time, tools and
network are limited outside the model.

A task is a thread: you propose it on the dashboard (*Projects → New
coding task*) and approve it on its page; it works run after run until
it has a question, a result or a reason it stopped, and your reply on
the same page sends it on, on the same branch. The dashboard says when
a task is your turn. An idea that needs a repository of its own starts
from *Projects → + New → New project*: the dashboard fills its
`CLAUDE.md` from your answers and the service makes the repository,
private, with a `make check` that passes and `main` protected. A
*Check* button beside a brief and the guide has the service read the
text for words aimed at the agent itself before you propose or create:
advice, not a gate. *Coding setup* shows what the service and its maker
App are set to and asks GitHub whether the App's key works. A new key
is made on GitHub and pasted there once you're signed in: the service
uses it only after GitHub says it is the App's, keeps it sealed out of
the sandbox's reach, and records each change (scheff-coder 0.8.0); the
server's secrets store stays the other way in. Signed in, the page can
also have GitHub make the maker App itself (scheff-coder 0.9.0): GitHub
shows it on its own page, sends you back, and hands its key straight to
the service; you install it on GitHub and the page asks GitHub again.

- Design and security model: [docs/coding-agent.md](docs/coding-agent.md)
- Setting it up: [docs/operations.md, "Coding agent"](docs/operations.md#coding-agent)

## Usage and cost

Every package labels its model calls with the kind of work and the
stage, and with the project and the run when there are ones: the
research runner, forager, the coding agent, the writer, the reader,
search and the n8n workflows. The gateway (LiteLLM) logs each call's
model, tokens, cost and duration. A research
or coding project's page has a **Usage** section: its runs, newest
first, each opening in place to its calls. *Projects → Usage and cost*
adds up the last 7 days, 30 days or all time by project, service, kind,
stage, effort and day. The dashboard reads the log with a gateway key
of its own that can only read spend, and the log holds no prompts or
replies (the gateway's config pins that off). It keeps 400 days. Nothing
to set up: the deploy generates and registers the key, and after the
deploy that brings these settings, `make restart-litellm` once on the
server.

- What it counts and what its notes mean: [docs/operations.md, "Usage and cost"](docs/operations.md#usage-and-cost)
- The labels: [docs/contracts.md, §5](docs/contracts.md#usage-labels-011)

## Bring-up (clean install)

There are three layers: a one-time **host bootstrap** that prepares the box, the **Ansible run** that does all the heavy lifting, and a few **browser steps** for things that can't be IaC'd (OAuth consent, admin signup).

### 1. Host bootstrap (manual, one-time per host)

On a fresh Ubuntu 24.04+ install with your sudo user created during OOBE:

```bash
# from your controller, SSH to the box (LAN IP since Tailscale isn't up yet):
ssh <user>@<lan-ip>

# on the box: drop the bootstrap sudoers file (Ansible's become needs it)
echo "<user> ALL=(ALL) NOPASSWD: ALL" | sudo tee /etc/sudoers.d/00-bootstrap
sudo chmod 440 /etc/sudoers.d/00-bootstrap

# install + join Tailscale (browser auth)
curl -fsSL https://tailscale.com/install.sh | sh
sudo tailscale up --reset --ssh --hostname=<your-host-name>
# click the URL it prints, approve on tailscale.com

exit
```

### 2. Settings, the first deploy, the secrets

On the controller, in your checkout, write the deploy's settings:

```bash
make settings-init
```

It asks for your sudo user, timezone, tailnet, host name (the
`<your-host-name>` above) and SSH public key, checks each, and writes
`ansible/group_vars/control_plane/settings.yml` (gitignored, since it
names your machines). No secrets go there. Add your tailnet login to
the same file, as the Tailscale admin console shows it under Users:
`scheff_operator_tailnet_login: "you@example.com"`. The dashboard opens
only for that login, through Tailscale Serve, and turns everyone away
until it is set ([security](docs/security.md), *Dashboard sign-in*).
Then provision:

```bash
make deploy
```

The first run sets up the host, syncs the repo to `/opt/scheff-of-staff/`
and installs `scheff-secrets`, the command that keeps the secrets
encrypted on the server ([docs/secrets.md](docs/secrets.md)). Then it
stops: there's no secrets store yet. On the server, in
`/opt/scheff-of-staff`:

```bash
make secrets-init
```

It creates the store and shows its **recovery key once**: keep it in
your password manager, since it's the only way to open the store on
another machine. Then it generates every token and password the stack
needs (about 25), and offers to set the few keys you bring (Tavily's,
intake's Google client) with hidden typing; say no to one and that
feature stays off. It never prints a secret. A few keys come from other tools after the first deploy
(n8n's and Open WebUI's API keys, the Gmail tokens); it lists them, and
you add each later with `make secrets-set NAME=…` on the server.

Every secret is listed, by name and with what it's for, in the secrets
catalog, [`config/secrets.toml`](config/secrets.toml). `make secrets` on
the server shows each one: set or missing, its length and when it was
set, never a value. Back on the controller, deploy again:

```bash
make deploy
```

This time it writes `secrets.env` on the server from the store (it stops,
naming it, if the stack needs a secret the store lacks), runs all the
roles (`base_os`, `tailscale`, `cockpit`, `docker`, `scheff_layout`,
`backup_cron`, `morning_brief_cron`), starts the stack, and configures
Tailscale Serve. End state: containers are healthy, URLs are live.
`make deploy` never asks for a password.

**The model-provider keys** (OpenAI, Anthropic) live in the model
gateway, not the store. On the server:

```bash
make litellm-credentials
```

It offers each provider in turn; paste its key at the hidden prompt.
LiteLLM keeps them encrypted, as the credentials `openai` and `anthropic`
that the models in `config/litellm/config.yaml` name. (The admin UI at
`:8448/ui` does the same by hand, under Models + Endpoints → LLM
Credentials.) Until a provider has a key, its models answer with an
authentication error.

An install from before the secrets store keeps its secrets in an Ansible
vault; `make secrets-switch` moves it over once (operations, "The
secrets store").

### 3. Browser steps (one-time per host)

| Where | What |
|---|---|
| `https://<host>.<tailnet>.ts.net/` | Open WebUI — create your admin account, then Settings → Admin Settings → Users → "Enable New Sign Up" **off** |
| `https://<host>.<tailnet>.ts.net:8443/` | n8n — create the owner account; import workflows from `/opt/scheff-of-staff/workflows/*.json` |
| https://console.cloud.google.com | One-time Google OAuth client setup for Gmail (see [workflows/README.md](workflows/README.md) "Gmail OAuth setup") |
| n8n credentials | Create a **Google OAuth2 API** credential named `Gmail (read-only)` with scope `https://www.googleapis.com/auth/gmail.readonly` |

After the credential exists, activate the three workflows in n8n. Smoke-test them via the curl commands in [workflows/README.md](workflows/README.md).

### 4. Optional services (shipped as images from sibling repos)

These run under compose profiles and are not started by the playbook.
Each image is released from its own repo to `ghcr.io/scheff-of-staff/`
(a GitHub Actions workflow on a version tag); the `-up` targets pull the
pinned tag. `make ship` in a package repo still loads an unreleased
build straight onto the host. `make secrets-init` has already generated
their tokens; a token a newer release adds is generated by
`make secrets-fill` on the server. Then `make deploy`.

| Service | Secrets (in the store; `make secrets` on the server) | Image | Start (server, `/opt/scheff-of-staff`) |
|---|---|---|---|
| Research network ([forager](https://github.com/scheff-of-staff/scheff-forager), [scheff-runner](https://github.com/scheff-of-staff/scheff-runner)) | `FORAGER_RUNNER_TOKEN`, `FORAGER_WRITER_TOKEN`, `FORAGER_READING_TOKEN`, `RUNNER_TOKEN`, `RUNNER_ANSWER_TOKEN`, `N8N_RESEARCH_CREATE_WEBHOOK_TOKEN`, optional `TAVILY_API_KEY` | pulled from ghcr.io on start | `make research-up` |
| Writer ([scheff-writer](https://github.com/scheff-of-staff/scheff-writer)) | `WRITER_TOKEN` (generated); optional `WRITER_API_TOKEN` for the JSON API (`make secrets-generate NAME=WRITER_API_TOKEN`). Adding sources by URL also needs the research network running (forager 0.4.0+). Optional for the voice builder: `scheff_writer_voice_model` and a gitignored `.voice-patterns` file ([operations](docs/operations.md#build-your-voice-in-the-writer)) | pulled from ghcr.io on start | `make writer-up` |
| Reader ([scheff-reader](https://github.com/scheff-of-staff/scheff-reader)) | `READER_TOKEN` (generated), `READER_API_TOKEN` (the 06:30 schedule), `READER_INTAKE_TOKEN` (newsletters from intake) and `READER_PICKS_TOKEN` (the dashboard's reading strip) | pulled from ghcr.io on start | `make reader-up` (needs the research profile for forager) |
| Coding agent ([scheff-coder](https://github.com/scheff-of-staff/scheff-coder): service, sandbox, egress proxy) | `CODER_TOKEN`, `CODER_DASHBOARD_TOKEN`, `CODER_SANDBOX_TOKEN`, `CODER_MAKER_KEY_SEAL` (generated; the seal is never rotated); the GitHub App, its key and ids from `make coder-app ORG=…` on the controller (two clicks in the browser), and `make coder-install ORG=…` for each further owner; the repository allowlist `scheff_coder_repos` in settings, one entry each from `make coder-repo NAME=… CHECK=…`; optional, for *New project*: the maker App from `make coder-maker-app ORG=…` ([operations](docs/operations.md#coding-agent)) | pulled from ghcr.io on start | `make coding-up` |
| Intake ([scheff-intake](https://github.com/scheff-of-staff/scheff-intake)) | `INTAKE_API_TOKEN` (generated); `INTAKE_GMAIL_CLIENT_ID` / `INTAKE_GMAIL_CLIENT_SECRET` (a Desktop OAuth client, `gmail.readonly` only) and `INTAKE_GMAIL_REFRESH_TOKEN` (`make auth` in that repo, once), each set with `make secrets-set NAME=…` | pulled from ghcr.io on start | first time `make intake-switch`, then `make intake-up` |

Research setup and n8n imports: [docs/research.md](docs/research.md).
The writer is then at `https://<host>.<tailnet>.ts.net:8445/`; sign in
with its token: `make secrets-copy NAME=WRITER_TOKEN` on the controller
puts it on your clipboard (it's never shown; keep it in your password
manager). Or set `scheff_operator_tailnet_login` in settings, and your
own devices, phone and tablet included, go straight in with no token
([operations](docs/operations.md#sign-in-to-the-reader-and-writer-by-your-tailnet-login)). With `WRITER_API_TOKEN` set, scripts can also
call its JSON API at `https://<host>.<tailnet>.ts.net:8445/api/v1/`
(see the [writer README](https://github.com/scheff-of-staff/scheff-writer#json-api)).
The reader is at `https://<host>.<tailnet>.ts.net:8446/` (sign in with
its token, `make secrets-copy NAME=READER_TOKEN`, or by your tailnet
login, as the writer): the reading list. The dashboard's `/reading`
redirects there, and n8n's *Reading Schedule* starts its gather at
06:30 (needs `READER_API_TOKEN`). The dashboard's *Reading* strip shows
the queue's three best unopened items; their links go through the
reader, which records what you opened, so the next one comes up. With
the reader down, the strip shows saved items instead.

Mail intake runs in scheff-intake: it reads the mailbox with
its own read-only Gmail client and routes mail labelled
`Scheff/Capture` to the capture pipeline, `Scheff/Research` to a new
research project and `Scheff/Reading` (newsletters) to the reader.
n8n's *Intake Schedule* polls it every 5 minutes. It has no URL (compose
network only); `make intake-status` shows the last poll. Intake only
reads labels, so Gmail has to apply them. In Gmail, under Settings →
Filters and Blocked Addresses, create one filter per address, matching
on **To** (not From):

| Filter: To | Apply the label |
|---|---|
| `yourname+capture@…` | `Scheff/Capture` |
| `yourname+research@…` | `Scheff/Research` |
| `yourname+reading@…` | `Scheff/Reading` |

Label names must match intake's routes (case doesn't matter). Leave
"Also apply filter to matching conversations" off for research, or
older research emails from the last 14 days each start a run.

Setting it up the first time: create the OAuth client and run `make auth` (see the
[intake README](https://github.com/scheff-of-staff/scheff-intake#gmail-access-one-time)),
set the intake secrets in the store (`make secrets-set NAME=…` on the
server; the generated tokens are there already), `make deploy`,
ship both images, then `make intake-switch` on the server, which retires
the old n8n mail workflows and takes over without re-delivering mail
they already handled.

## Burn-down and rebuild

To prove the IaC has zero drift, nuke the target's runtime state back to the bootstrap baseline and let Ansible rebuild from scratch.

**First, while the server still works:** run `make deploy` (it refreshes `secrets-backup/` with the store as it is now, including any `make secrets-set` since the last deploy) and make sure you have the recovery key. Teardown deletes the live store and `backups/secrets/` with it; without that copy and the key, every secret is gone.

```bash
# on the box (or via ssh):
ssh <user>@<hostname> 'sudo bash /opt/scheff-of-staff/scripts/teardown.sh'

# then from your controller:
make deploy
```

Teardown removes containers, volumes, images, `/opt/scheff-of-staff/` (the secrets store included), and `tailscale serve` config. It **keeps** the sudo user, SSH config, Tailscale join, and the Docker engine. The first deploy stops at the missing store: run `make secrets-restore` on the controller (it copies `secrets-backup/` back), `make secrets-recover` on the server with your recovery key ([runbook](docs/runbook.md#disaster-recovery-full-host-rebuild)), then deploy again. After that you redo the browser steps (admin signup, OAuth credential).

## Layout

| Path | Contents |
|---|---|
| [ansible/](ansible/) | Host provisioning roles (base OS, Tailscale, Cockpit, Docker, layout, backup cron) |
| [compose/](compose/) | `docker-compose.yml` for the application stack |
| [config/](config/) | Per-service config (LiteLLM, Open WebUI, n8n, Postgres) |
| [workflows/](workflows/) | n8n workflow exports (capture, briefs, reading, projects, research) |
| [spa/](spa/) | Scheff SPA (Go + htmx): dashboard, inbox, projects, writing, reading, research reports |
| [vault-template/](vault-template/) | Initial Obsidian vault structure, copied to `/opt/scheff-of-staff/vault/` on first deploy |
| [scripts/](scripts/) | Backup, restore-check, healthcheck |
| [tests/](tests/) | Unit, integration, config, and security tests |
| [docs/](docs/) | Architecture, security, operations, runbook |

## Make targets

Targets marked **[server]** act on the running stack and only run on the
server: the deploy marks the server's copy (`.scheff-server`), and
anywhere else they stop before touching Docker and say where to run
them. `SCHEFF_ANY_HOST=1` overrides that for a stack you run elsewhere
on purpose.

| Target | What it does |
|---|---|
| `make deploy` | **[controller]** Ansible-sync code and config to the server, write `secrets.env` there from the store, and rebuild the SPA if it changed; no password |
| `make settings-init` | **[controller]** The deploy's settings (sudo user, timezone, tailnet, host name, SSH key) in the gitignored `settings.yml`; asks only for what's missing |
| `make build-spa` | **[server]** Rebuild + recreate the SPA after a `spa/` change (`make deploy` runs it) |
| `make restart-litellm` | **[server]** Reload LiteLLM after a `config/litellm` change |
| `make research-up` | **[server]** Start/upgrade forager + scheff-runner (`research` profile) |
| `make research-logs` | **[server]** Follow forager + runner logs |
| `make writer-up` | **[server]** Start/upgrade scheff-writer (`writer` profile, `:8445`) |
| `make writer-logs` | **[server]** Follow scheff-writer logs |
| `make reader-up` | **[server]** Start/upgrade scheff-reader (`reader` profile, `:8446`) |
| `make reader-logs` | **[server]** Follow scheff-reader logs |
| `make intake-switch` | **[server]** One-time: move mail intake from n8n to scheff-intake (re-runnable) |
| `make intake-up` | **[server]** Start/upgrade scheff-intake (`intake` profile, no port) |
| `make intake-logs` | **[server]** Follow scheff-intake logs |
| `make intake-status` | **[server]** Last intake poll: counts per label, totals, per-message errors |
| `make intake-poll` | **[server]** Poll the mailbox now and wait for the result |
| `make intake-check` | **[server]** Per mailbox and route: how many messages match and how many intake hasn't handled yet (read-only, counts only) |
| `make coding-up` | **[server]** Start/upgrade the coding agent: service, sandbox, egress proxy (`coding` profile, no port); returns once all three pass their healthchecks (up to 15 minutes; the first start installs the coding engine) |
| `make coding-logs` | **[server]** Follow the coding agent's logs |
| `make coding-down` | **[server]** Stop the coding agent's three containers; the rest of the stack keeps running. They stay stopped across reboots until `make coding-up` |
| `make coding-reload` | **[server]** Restart the coding service alone, if it is running, so it reads `coder.json` (allowlist, limits) again; a run in progress is marked failed. The deploy runs it when it changed the file |
| `make coder-app ORG=…` | **[controller]** Create the coding agent's GitHub App through GitHub's manifest flow: you click Create and Install; the private key goes to the server's store over SSH, the App and installation ids into `settings.yml` (`APP=` names it, `REPLACE=1` makes a new one) |
| `make coder-maker-app ORG=…` | **[controller]** The maker App for *New project* (scheff-coder 0.5.0): a second GitHub App with *Administration* and *Contents* on the organisation new repositories are created in, installed on all of its repositories; the key goes to the server's store as `CODER_MAKER_APP_KEY` (later keys can also be pasted on the coding setup page), the ids and the organisation (`scheff_coder_new_repo_owner`) into `settings.yml` (`APP=`, `REPLACE=1` as above). It ends with `make coder-install` for that organisation: the coding App must be on all of its repositories too |
| `make coder-install ORG=…` | **[controller]** The same GitHub App on another owner (an organisation of yours, private repositories too): checks the App is public (says where to switch it if not), opens its install page, waits for the installation and records its id in `settings.yml` (`INSTALLATION=` records a known one). On the organisation new projects are created in it wants *All repositories*: it opens the installation's page and waits until GitHub says so |
| `make coder-repo NAME=owner/repo CHECK=…` | **[controller]** A repository ready for the agent: created if it doesn't exist (private), its base branch protected if nothing protects it yet (needs GitHub Team for a private one), the entry added to `scheff_coder_repos`; it names the App's installation page, where the repository must be among the selected ones (`BASE=`, `ALLOW=` comma-separated) |
| `make coding-status` | **[server]** The coding agent's health: runs on or off and why, the sandbox's engine and slots, the proxy's tunnel and refusal counts |
| `make coder-task` | **[server]** A coding task: asks for a title, opens your editor for the request, proposes it to the service and asks before it runs. `TITLE=`, `REPO=`, `BASE=`, `BUDGET=` (USD), `MINUTES=`, `SLUG=`, `FILE=` (or piped stdin) skip a question; `YES=1` approves without asking; `APPROVE=<slug>` approves one left proposed |
| `make drift` | **[server]** Which running containers don't match what's pinned (after a deploy), and the target that fixes each |
| `make litellm-upgrade` | **[server]** One-time, after the deploy that pins LiteLLM 1.108: dump and keep the 1.59 database, start LiteLLM on a fresh one (`ARGS=--rollback` undoes it); see [runbook](docs/runbook.md#litellm) |
| `make litellm-env-login [ARGS=off\|on\|status]` | **[server]** LiteLLM's shared `admin` sign-in: `off` once you have your own admin account (refused otherwise), `on` if you're locked out, `status` (default; lists the admin accounts it counts). Stored in LiteLLM's database for this install |
| `make coder-spike [ARGS=--model … --engine …]` | **[server]** C0 for the coding agent ([design](docs/coding-agent.md)): two budget-capped LiteLLM keys, the engine headless in a throwaway container, a metadata-only report. Spends a few cents |
| `make litellm-credentials [NAME=openai\|anthropic]` | **[server]** Set a model-provider key in LiteLLM's credentials (`openai`, `anthropic`), which the models name: hidden prompt, or a pipe with `NAME=`; created, or updated (a rotation); never shown |
| `make litellm-keys` | **[server]** Register the services' own LiteLLM keys (Open WebUI's, the dashboard's search and usage keys) from `secrets.env`; the deploy and `secrets-set` do this too (`ARGS=--dry-run` only reports) |
| `make pg-passwords` | **[server]** After rotating Postgres passwords: set each role's password to its value in `secrets.env` (`ARGS=--dry-run`, `ARGS=--check-litellm`); `secrets-generate` offers it; see [operations](docs/operations.md#rotate-a-secret) |
| `make demo` | Start the one-command demo on `127.0.0.1` (first run sets up and seeds; [demo/README.md](demo/README.md)) |
| `make demo-check` | Smoke-test the running demo |
| `make demo-down` | Stop the demo, keeping its data |
| `make demo-reset` | Stop the demo and delete its data (`demo/run/`) |
| `make up` | Start the stack |
| `make down` | Stop the stack |
| `make logs` | Follow service logs |
| `make ps` | Show service status |
| `make test` | Run unit + config tests |
| `make security-scan` | Run secret/dep/image scans |
| `make secrets` | **[server]** Every secret in the store: set or missing, length, when and how it was set; never a value |
| `make secrets-init` | **[server]** First setup: the store (recovery key shown once), then everything `secrets-fill` does |
| `make secrets-fill` | **[server]** Generate the tokens the stack needs, offer to set the keys you bring (hidden typing), list the ones other tools make; never changes a set value |
| `make secrets-set NAME=…` | **[server]** Save a value (hidden prompt, or a pipe), rewrite `secrets.env`, offer what the change needs (recreate the services that use it, a Postgres role password, LiteLLM registration) |
| `make secrets-generate NAME=…` | **[server]** Generate a token, then the same as `secrets-set` (`REPLACE=1` replaces one that's set; refused for `rotate = "never"`) |
| `make secrets-render` | **[server]** Write `secrets.env` and `intake-sources.env` (0600) from the store; the deploy does this too |
| `make secrets-delete NAME=…` | **[server]** Remove a value the catalog no longer lists (a retired name); never a live secret; asks first |
| `make secrets-recover` | **[server]** Open the store with the recovery key and seal a new server key (a new or rebuilt server) |
| `make secrets-copy NAME=…` | **[controller]** Put one secret on the clipboard, for the few you paste (sign-in tokens, the Open WebUI tool's valve): read over SSH from the server's `secrets.env`, never shown, the name logged in the server's journal |
| `make secrets-restore` | **[controller]** Put `secrets-backup/` back on a server that has no store (a rebuild), then `make secrets-recover` there; never replaces a store |
| `make secrets-switch` | **[controller]** Once, for an install that kept its secrets in the Ansible vault: copy them into the store, write `settings.yml`, move the vault to `ansible/retired-vault.yml` (still encrypted) |
| `make secrets-import` | **[controller]** Before the switch: copy the vault's secrets into the server's store, over SSH on stdin (`REPLACE=1` overwrites values already there) |
| `make vault-fill`, `vault-edit`, `vault-check` | **[controller]** Before the switch only: top up, edit or check the Ansible vault. `make vault-init` now points new installs at `settings-init` |
| `make pii-scan` | Check tracked files for personal data before release (patterns in the gitignored `.pii-patterns`) |
| `make release-export OUT=… AUTHOR_NAME=… AUTHOR_EMAIL=… [REPO=…]` | Build a one-commit, fresh-history copy of a repo's committed `HEAD` with the `.release-exclude` paths left out; no remote, no push |
| `make backup` | Run scripted backup |
| `make restore-check` | Validate the latest backup restores |

CI (`.github/workflows/ci.yml`) runs on every push to `main` and every pull request: the unit and config tests (`tests/requirements.txt`), `go vet`, `go test` and `govulncheck` for the dashboard (`spa/`) and the demo's stub model (`demo/stub-model/`), gitleaks over the whole history, and `pii-scan --release` with patterns from the `PII_PATTERNS` repository secret.

## Access

The stack is reachable only over Tailscale. No public ingress. URLs use the host's bare Tailscale MagicDNS name — substitute your own tailnet name for `<tailnet>`.

| URL | Service |
|---|---|
| `https://<host>.<tailnet>.ts.net/` | Open WebUI |
| `https://<host>.<tailnet>.ts.net:8443/` | n8n |
| `https://<host>.<tailnet>.ts.net:8444/` | Scheff SPA, the dashboard (opens only for your tailnet login, `scheff_operator_tailnet_login`) |
| `https://<host>.<tailnet>.ts.net:8445/` | scheff-writer (when `make writer-up` has run; token sign-in, or your tailnet login with `scheff_operator_tailnet_login` set). JSON API under `/api/v1/` with the API token |
| `https://<host>.<tailnet>.ts.net:8446/` | scheff-reader (when `make reader-up` has run; token sign-in, or your tailnet login with `scheff_operator_tailnet_login` set) |
| `https://<host>.<tailnet>.ts.net:8448/ui` | LiteLLM admin UI. First sign-in: user `admin`, password `make secrets-copy NAME=LITELLM_UI_PASSWORD`; then make your own admin account and turn that off ([operations](docs/operations.md#litellms-admin-ui-and-provider-credentials)) |
| `https://<host>:9090` | Cockpit |

TLS is handled by `tailscale serve` (see [scripts/tailscale-serve-setup.sh](scripts/tailscale-serve-setup.sh)). Certs are Tailscale-issued and trusted by every tailnet device automatically.

## Third-party software

Scheff of Staff is built on Open WebUI, LiteLLM, n8n, PostgreSQL, Tailscale, and a few smaller libraries. See [ATTRIBUTIONS.md](ATTRIBUTIONS.md) for the full credit list, license slugs, and any obligations each license places on this deployment. Update that file in the same commit when you add a new dependency.
