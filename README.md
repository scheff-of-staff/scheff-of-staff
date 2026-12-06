# Scheff of Staff Control Plane

Local-first, containerized assistant control plane. Runs on a small Ubuntu Server host, uses cloud LLM APIs for inference, and is reached only over Tailscale.

See [docs/architecture.md](docs/architecture.md) for how it fits together, [CONTRIBUTING.md](CONTRIBUTING.md) for development rules and [docs/roadmap.md](docs/roadmap.md) for what's next.

## Status

What runs today:
- **Chat:** Open WebUI in front of a LiteLLM gateway.
- **Capture:** from the dashboard, a phone shortcut or email.
- **Morning brief:** with a read-only Gmail summary.
- **Dashboard:** inbox, projects, search and brief.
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

Email `yourname+research@…`, use **Projects → + New research**, or the
OpenWebUI **Start Research** tool. An agent gathers sources and writes a
cited report into the project, and the report is published to OpenWebUI
as chat context.

- How to use and operate it: [docs/research.md](docs/research.md)
- Demo scripts: [docs/demo-research.md](docs/demo-research.md)
- Design and roadmap: [docs/research-network.md](docs/research-network.md)
- Services (separate repos, shipped as images):
  [forager](https://github.com/scheff-of-staff/scheff-forager) (gathers evidence) and
  [scheff-runner](https://github.com/scheff-of-staff/scheff-runner) (runs the research)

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

### 2. Ansible (from your controller)

Create the encrypted vault that holds your settings and secrets:

```bash
make vault-init
```

It generates every token and password (about 25 of them). It asks for
your sudo user, timezone, tailnet, host name (the `<your-host-name>`
above) and SSH public key, and checks each. It asks for provider keys
such as OpenAI with hidden typing; Enter skips one, and that feature
stays off. Then it encrypts the file with a vault password you choose.
It never prints a secret. A few keys come from other tools after the
first deploy (n8n's and Open WebUI's API keys, the Gmail refresh token);
it lists them, and you add them later with `make vault-edit`.

Every secret is listed, by name and with what it's for, in the secrets
catalog, [`config/secrets.toml`](config/secrets.toml). `make vault-check`
compares the vault with it, by name and length, never value. The
playbook runs the same check first, and stops on a key the catalog
doesn't know (usually a misspelling) or a required one that isn't set.

Then provision:

```bash
ansible-playbook -i ansible/inventory/hosts.yml ansible/site.yml --ask-vault-pass
```

This runs all six roles (`base_os`, `tailscale`, `cockpit`, `docker`, `scheff_layout`, `backup_cron`), syncs the repo to `/opt/scheff-of-staff/`, starts the stack, and configures Tailscale Serve. End state: containers are healthy, URLs are live.

**The secrets store** ([docs/secrets.md](docs/secrets.md), being phased
in). The deploy also installs `scheff-secrets`, the command that keeps
the secrets encrypted on the server. Set it up once: run
`make secrets-init` in the server's `/opt/scheff-of-staff` and keep the
recovery key it shows (once) in your password manager, then run
`make secrets-import` on the controller to copy the vault's secrets in.
`make secrets` on the server lists them, never their values. The stack
still reads `.env` from the vault until the switch-over (S2c).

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
build straight onto the host. `make vault-init` has already generated
their tokens; a key a newer release adds is generated by `make vault-fill`.
Then `make deploy`.

| Service | Secrets in `vault.yml` | Image | Start (server, `/opt/scheff-of-staff`) |
|---|---|---|---|
| Research network ([forager](https://github.com/scheff-of-staff/scheff-forager), [scheff-runner](https://github.com/scheff-of-staff/scheff-runner)) | `vault_forager_runner_token`, `vault_forager_writer_token`, `vault_forager_reading_token`, `vault_runner_token`, `vault_n8n_research_create_webhook_token`, optional `vault_tavily_api_key` | pulled from ghcr.io on start | `make research-up` |
| Writer ([scheff-writer](https://github.com/scheff-of-staff/scheff-writer)) | `vault_writer_token` (generated); optional `vault_writer_api_token` for the JSON API (`make vault-fill KEYS=vault_writer_api_token`). Adding sources by URL also needs the research network running (forager 0.4.0+). Optional for the voice builder: `scheff_writer_voice_model` and a gitignored `.voice-patterns` file ([operations](docs/operations.md#build-your-voice-in-the-writer)) | pulled from ghcr.io on start | `make writer-up` |
| Reader ([scheff-reader](https://github.com/scheff-of-staff/scheff-reader)) | `vault_reader_token` (generated), `vault_reader_api_token` (the 06:30 schedule) and `vault_reader_intake_token` (newsletters from intake) | pulled from ghcr.io on start | `make reader-up` (needs the research profile for forager) |
| Intake ([scheff-intake](https://github.com/scheff-of-staff/scheff-intake)) | `vault_intake_api_token` (min 16 chars); `vault_intake_gmail_client_id` / `_client_secret` (a Desktop OAuth client, `gmail.readonly` only) and `vault_intake_gmail_refresh_token` (`make auth` in that repo, once) | pulled from ghcr.io on start | first time `make intake-switch`, then `make intake-up` |

Research setup and n8n imports: [docs/research.md](docs/research.md).
The writer is then at `https://<host>.<tailnet>.ts.net:8445/`; sign in
with the token. With `vault_writer_api_token` set, scripts can also
call its JSON API at `https://<host>.<tailnet>.ts.net:8445/api/v1/`
(see the [writer README](https://github.com/scheff-of-staff/scheff-writer#json-api)).
The reader is at `https://<host>.<tailnet>.ts.net:8446/` (sign in with
its token): the reading list. The dashboard's `/reading`
redirects there, and n8n's *Reading Schedule* starts its gather at
06:30 (needs `vault_reader_api_token`).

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
put the five intake/reader-intake secrets in the vault, `make deploy`,
ship both images, then `make intake-switch` on the server, which retires
the old n8n mail workflows and takes over without re-delivering mail
they already handled.

## Burn-down and rebuild

To prove the IaC has zero drift, nuke the target's runtime state back to the bootstrap baseline and let Ansible rebuild from scratch:

```bash
# on the box (or via ssh):
ssh <user>@<hostname> 'sudo bash /opt/scheff-of-staff/scripts/teardown.sh'

# then from your controller:
ansible-playbook -i ansible/inventory/hosts.yml ansible/site.yml --ask-vault-pass
```

Teardown removes containers, volumes, images, `/opt/scheff-of-staff/`, and `tailscale serve` config. It **keeps** the sudo user, SSH config, Tailscale join, and the Docker engine. After Ansible re-runs you redo the browser steps (admin signup, OAuth credential).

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
| `make deploy` | **[controller]** Ansible-sync code and config to the server |
| `make build-spa` | **[server]** Rebuild + recreate the SPA after a `spa/` change |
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
| `make drift` | **[server]** Which running containers don't match what's pinned (after a deploy), and the target that fixes each |
| `make litellm-keys` | **[server]** Register the services' own LiteLLM keys (Open WebUI's) from `.env`; the deploy does this too (`ARGS=--dry-run` only reports) |
| `make pg-passwords` | **[server]** After rotating Postgres passwords: set each role's password to its value in `.env` (`ARGS=--dry-run`, `ARGS=--check-litellm`); see [operations](docs/operations.md#rotate-a-secret) |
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
| `make vault-init` | **[controller]** Create the encrypted vault: generate every token, ask for the setup values |
| `make vault-fill` | **[controller]** Generate vault keys that are missing or still placeholders (`KEYS=…` for optional tokens); never changes a set value |
| `make vault-edit` | **[controller]** Edit the encrypted vault by hand |
| `make vault-check` | **[controller]** Every vault key against the secrets catalog (`config/secrets.toml`): set, missing, unknown, retired; names and lengths, never values |
| `make secrets` | **[server]** Every secret in the store: set or missing, length, when and how it was set; never a value |
| `make secrets-set NAME=…` | **[server]** Save a value in the store (hidden prompt, or a pipe) |
| `make secrets-generate NAME=…` | **[server]** Generate a token in the store (`REPLACE=1` replaces one that's set; refused for `rotate = "never"`) |
| `make secrets-render` | **[server]** Write `secrets.env` (0600) from the store; nothing reads it until S2c |
| `make secrets-init` | **[server]** First setup of the store: sealed server key, recovery key (shown once), empty store |
| `make secrets-recover` | **[server]** Open the store with the recovery key and seal a new server key (a new or rebuilt server) |
| `make secrets-import` | **[controller]** One-time move of the vault's secrets into the server's store, over SSH on stdin (`REPLACE=1` overwrites values already there) |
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
| `https://<host>.<tailnet>.ts.net:8444/` | Scheff SPA |
| `https://<host>.<tailnet>.ts.net:8445/` | scheff-writer (when `make writer-up` has run; token sign-in). JSON API under `/api/v1/` with the API token |
| `https://<host>.<tailnet>.ts.net:8446/` | scheff-reader (when `make reader-up` has run; token sign-in) |
| `https://<host>:9090` | Cockpit |

TLS is handled by `tailscale serve` (see [scripts/tailscale-serve-setup.sh](scripts/tailscale-serve-setup.sh)). Certs are Tailscale-issued and trusted by every tailnet device automatically.

## Third-party software

Scheff of Staff is built on Open WebUI, LiteLLM, n8n, PostgreSQL, Tailscale, and a few smaller libraries. See [ATTRIBUTIONS.md](ATTRIBUTIONS.md) for the full credit list, license slugs, and any obligations each license places on this deployment. Update that file in the same commit when you add a new dependency.
