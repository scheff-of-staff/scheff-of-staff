# Secrets management (design)

Status: **accepted** (see [Decisions](#decisions)). S1 is live (#23).
S2 is built in four steps (see [Phases](#phases)): S2a (the
`scheff-secrets` repository and its release), S2b (the deploy installs
it; the store is filled from the vault and backed up) and S2c (the
stack reads `secrets.env`; the deploy needs no vault) are done. S2d
(provider keys into LiteLLM) is built in three steps: LiteLLM moved to
the 1.108 LTS line, which has the credentials this needs (1.59 doesn't),
with `LITELLM_SALT_KEY`; its admin UI went on :8448 and the provider keys
were copied into its credentials (`make litellm-credentials`); then the
models were pointed at those credentials and `OPENAI_API_KEY`,
`ANTHROPIC_API_KEY` and `TAILSCALE_AUTHKEY` were retired from the
catalog (`make secrets-delete` clears them from the store). Operating it:
[operations](operations.md#the-secrets-store).

Before S2c, every secret lived in one Ansible vault file on the controller
(`ansible/group_vars/control_plane/vault.yml`, gitignored). `make
vault-init` and `make vault-fill` generated the random tokens,
`scripts/check_secrets.py` reported what's set, and `make deploy`
rendered everything into the server's `.env`. That worked for one
operator who knows the files. It was also where most of the setup pain
landed. This design replaces it with:

- **a catalog:** one declared list of every secret, with what it's for,
  who uses it and how it's made;
- **a store on the server:** one encrypted file the server can open on
  its own, with a recovery key the operator keeps offline;
- **`scheff-secrets`:** a package of its own. Its command runs on the
  server; it sets, generates, rotates and renders secrets, and runs the
  guided steps (connect a mailbox) without a value ever passing
  through the operator's clipboard, terminal or chat.

Model-provider keys (OpenAI, Anthropic, later Gemini and Hugging Face)
are the exception: they stay with the model gateway, LiteLLM, which
keeps them in its own database (see
[Provider keys stay with the gateway](#provider-keys-stay-with-the-gateway)).

## What goes wrong today

- **Typos render empty.** 15 of the 36 vault references in `env.j2`
  default to empty, so a misspelled key deploys fine and the feature
  fails later. The intake switch-over hit this repeatedly.
- **Retired keys pile up.** Seven were removed by hand on 2026-11-22.
  `check_secrets.py --vault` now lists them, but someone has to look.
- **Secrets pass through the clipboard.** Adding a mailbox means
  copying an OAuth token from one command into an editor. Copying the
  next command once overwrote it before it reached the vault.
- **No order, no test.** Nothing stops a step before the step it
  depends on, and the deploy checks a token's shape, not that it works.
- **One encrypted copy.** Backups (`scripts/backup.sh`) cover Postgres,
  service data and the notes vault, not secrets. If the controller is
  lost, the server's plain-text `.env` is the only other copy.
- **Only the controller can change a secret,** with the vault password
  typed at every deploy. That blocks pull-based auto-deploy (the server
  can't render `.env` without the password) and packages on separate
  hosts (each host needs some of the shared tokens).
- **Changing a value needs the right recreate.** `docker compose
  restart` doesn't re-read `.env`; the operator has to know which
  services use a value and recreate them.

## Goals

- **Values are never shown.** Nothing prints, logs or passes a value
  as a command-line argument, and there is no "show" command. Values
  arrive through a hidden prompt, a pipe or a consent flow.
- **One list of every secret.** Its name, what it's for, who uses it,
  how it's made and whether it's required. An unknown name or a missing
  required value stops the render and names the key.
- **Guided steps for the hard ones.** Connecting a mailbox writes the
  token straight into the store and test-reads the mailbox before it
  says done. An entered key with a read-only check is checked before
  it is saved.
- **The server holds the source of truth** and can render on its own:
  after a reboot, unattended, for auto-deploy.
- **A change recreates exactly the services that use it.**
- **A fork's first setup is a guided step,** not a blank file.

Not goals: several operators or teams, short-lived (leased) secrets,
a secret server on the network. And one limit to state plainly: the
running stack still needs the values in plain text when compose starts
it, so anyone with root or the operator's account on the server can
read them, as today.

## At a glance

```
config/secrets.toml (repo: names and rules, never values)
        │
        ▼
make secrets-…  ──►  scheff-secrets  ◄──►  secrets/store.age (server, encrypted)
                          │ render
                          ▼
                     secrets.env (0600) ──► docker compose ──► each service
                                                              gets only its variables
```

Ansible keeps provisioning the host and rendering `.env`, but `.env`
holds only settings. Secrets go into a second file, `secrets.env`,
which only `scheff-secrets` writes. Compose reads both
(`--env-file .env --env-file secrets.env`).

## The catalog

`config/secrets.toml`, in this repo: names and rules only. It's TOML
because the vault tools run with plain `python3`, which reads TOML
(`tomllib`) without installing anything. Entries look like this:

```toml
retired = []   # vault keys of removed secrets: "safe to delete", not unknown

[secrets.INTAKE_API_TOKEN]
vault = "vault_intake_api_token"   # its key in today's vault
about = "Lets n8n's schedule start an intake poll."
kind = "generated"                 # generated | entered | consent
used_by = ["n8n", "scheff-intake"]
required = "profile intake"        # always | "profile NAME" | optional

[secrets.TAVILY_API_KEY]
vault = "vault_tavily_api_key"
about = "Web search for the research network."
kind = "entered"
prompt = "Tavily API key (web search for research)"
used_by = ["forager"]
required = "optional"

[secrets.N8N_ENCRYPTION_KEY]
vault = "vault_n8n_encryption_key"
about = "Encrypts n8n's own credential store."
kind = "generated"
used_by = ["n8n"]
required = "always"
rotate = "never"                   # a new key orphans every n8n credential

[secrets."INTAKE_*_REFRESH_TOKEN"]
vault = "vault_intake_source_tokens"
about = "Each extra mailbox's read-only Gmail access."
kind = "consent"
used_by = ["scheff-intake"]
required = "optional"
```

- **One name everywhere:** the environment name the service sees, not
  a separate `vault_…` name. Until the store replaces the vault, each
  entry carries its vault key too, so today's vault keeps working.
- **`used_by`** drives rotation (which services to recreate) and,
  later, which host gets which value. Besides compose services it can
  name `host` (a script on the server reads `secrets.env`) and `deploy`
  (used while provisioning; not in `secrets.env`).
- **`required`:** the deploy stops on an unset `always` key and lists
  unset profile keys.
- **`rotate`** is `simple` (generate, render, recreate; the default),
  `never`, `postgres-role` (change the database role first) or
  `confirm` (it signs people out, so ask first: Open WebUI's secret
  key, the writer's and reader's sign-in tokens).
- **`prompt`** is what `secrets-init` and `secrets-fill` offer to set; **`where`** says where to
  get a value made in another tool; **`unused`** says why nothing uses
  an entry yet (a later model provider).
- Added with the commands that use them: **`pattern`** (what an
  entered value looks like) and **`check`** (a read-only test, e.g.
  list one message ID for a mailbox token).

Tests keep the catalog honest: every secret variable in compose is in
it, `used_by` matches compose exactly, `env.j2` renders none of them
(since S2c), and `vault.yml.example` declares exactly its keys (for
`make secrets-switch`).

## The store

- **One file,** `/opt/scheff-of-staff/secrets/store.age`: the values
  and, per value, when it was set and how (generated, entered,
  consented). It sits outside the folders the deploy mirrors with
  `--delete`.
- **Encrypted with [age](https://age-encryption.org)** to two keys:
  - the **server key**, sealed with `systemd-creds`. With a TPM2 chip,
    that ties it to this machine, so a copied disk or backup alone
    can't open the store. Without one it falls back to a root-only
    host key.
  - the **recovery key**, which the operator keeps in a password
    manager. It's the only value ever shown: once, at first setup, in
    the operator's own terminal.
- **Written atomically:** to a temporary file, flushed, then renamed.
  A crash mid-write leaves the old store.
- **Backed up** with the rest of `backups/`. It's ciphertext, and
  restoring it on a new server needs the recovery key.
- **A second copy on the controller:** each deploy fetches the
  encrypted store into a gitignored folder there, so a lost server can
  be restored from the controller and the recovery key.
- **Activity log** next to it: name, action, time, result. No values.

## Provider keys stay with the gateway

The model gateway holds the model-provider keys, not the store (since
S2d). That's LiteLLM: the keys are entered with `make
litellm-credentials` or in its admin UI and kept,
encrypted, in its own Postgres database. Changing gateways later moves
the keys with the gateway and doesn't touch the store or the catalog.

- **The store holds what LiteLLM needs to run:** its master key, its
  salt key (`rotate: never`, since it decrypts the stored provider
  keys) and the admin UI login.
- **No provider key in `.env` or the store.** Once each key is in
  LiteLLM, `OPENAI_API_KEY` and `ANTHROPIC_API_KEY` leave the vault,
  `env.j2` and compose.
- **The admin UI** is tailnet-only behind Tailscale Serve, bound to
  loopback, with its own login. It's a new admin surface, so it gets
  its own entry in security.md.
- **Models stay in `config/litellm`,** so the model list stays
  reviewable in git. Each model points at a credential stored in
  LiteLLM; only the keys live in the admin UI.
- **Its port** is 8448 (Tailscale Serve; 8445–8446 are the writer's and
  reader's, and intake uses 8447 inside the compose network).
- **It needs LiteLLM 1.63.11 or later** for credentials that
  `config.yaml` models name (`litellm_credential_name`), with
  `STORE_MODEL_IN_DB` on. S2d's first step moves to the 1.108 LTS line.

## The package

`scheff-secrets` is its own public repository, like the other packages.
It's a Go command rather than a container: it talks to `systemd-creds`
and `docker compose` on the host. A version tag releases static
binaries (linux amd64 and arm64) with their checksums, from the same
kind of release workflow the other packages use. The deploy installs
the pinned version after checking its checksum, and this repository
owns the catalog and the make targets that call it (server-only, like
the others):

| Target | Does |
|---|---|
| `make secrets` | Status of every catalog entry: set, missing, too short, retired but still present; its length, when it was set, who uses it. Never a value. |
| `make secrets-set NAME=…` | Hidden prompt (or a pipe). Checks the pattern, runs the `check`, saves, renders, offers to recreate the services that use it. A value that fails the check is not saved. (S2c: saves, renders, offers the recreate, a Postgres role password and LiteLLM registration; the per-secret `check` comes with S3.) |
| `make secrets-generate NAME=…` | Generates an optional token, e.g. to turn the writer's API on. (S2c: `REPLACE=1` rotates one, with the same follow-ups as `secrets-set`, which covers `secrets-rotate` for now.) |
| `make secrets-rotate NAME=…` | (Planned, S3.) New value, render, recreate everything in `used_by` together, so both ends of a shared token change at once. |
| `make connect-mailbox NAME=… ADDRESS=…` | (Planned, S3.) The guided mailbox flow below. |
| `make secrets-render` | Writes `secrets.env` and intake's per-mailbox token file. The deploy calls it. |
| `make secrets-init` | First setup on a new server. |
| `make secrets-fill` | (S2c) The second half of `secrets-init`: generate, ask, list what comes later. |
| `make secrets-recover` | (S2b) A new server key, opened with the recovery key. |
| `make secrets-restore` | (S2c, controller) Put the controller's copy of the store on a server that has none. |
| `make secrets-switch` | (S2c, controller) The one-time move from the Ansible vault: import, `settings.yml`, the vault retired. `make secrets-import` is the import alone. |

Agents may run `make secrets` (status only). Setting, rotating and
connecting need the operator's approval (CONTRIBUTING.md, "Security").

## Guided flows

### Connect a mailbox

This replaces the hand-run steps in operations.md. One command, run on
the controller:

```bash
ssh -L 8765:127.0.0.1:8765 <server> 'cd /opt/scheff-of-staff && make connect-mailbox NAME=side ADDRESS=…'
```

1. **Checks prerequisites in order** and stops naming the first one
   missing: the OAuth client is set, and the name is free.
2. **Starts the consent** on the server's loopback, which the SSH
   tunnel brings to the controller's browser. Google only lets Desktop
   OAuth clients redirect to loopback. One consent, random state, PKCE,
   then it stops listening (as `scheff-intake auth` does now).
3. **The token goes straight into the store.** It's never displayed
   or copied.
4. **Test-reads the mailbox:** one search per route, reported as
   counts, as `scheff-intake check` does. If that fails, the token is
   not kept.
5. **Adds the source** to intake's sources file on the server, renders
   and recreates intake. From S3 the server owns that file (mailboxes
   and routes: addresses, not secrets); the controller's
   `.intake-sources.json` and the deploy step that copies it go away.

It reports success only after the test read. That covers friction
points 1, 2, 3 and 5 from adding the second mailbox.

### Provider keys

In LiteLLM's admin UI ([above](#provider-keys-stay-with-the-gateway)).
Its Add Model page can test the connection before a model is saved.

### Rotate

Generated tokens rotate with one command, and every service in
`used_by` is recreated together. Values a service's own data depends
on say so instead (`rotate: never`, or a handler).

### First setup on a new server

Setting up the host stays on the controller, because the deploy needs
a few values before the server is on the tailnet: the sudo user, host
name, timezone, SSH public keys and a one-time Tailscale auth key. The
first four aren't secrets; they move to a plain gitignored settings
file. The auth key is asked for when it's needed and not kept. Then,
on the server, `make secrets-init`:

1. creates the server key and the recovery key, and shows the recovery
   key once;
2. generates every `generated` value;
3. asks for the keys other services need (Enter skips; that feature
   stays off);
4. renders and starts the stack, then points at LiteLLM for the
   provider keys (`make litellm-credentials`, or its admin UI).

After the move, `make deploy` no longer asks for a vault password.

As built in S2c: `make settings-init` on the controller writes the
settings file (`ansible/group_vars/control_plane/settings.yml`); the
first `make deploy` installs `scheff-secrets` and stops for want of a
store; `make secrets-init` does steps 1–3 and renders `secrets.env`;
the second `make deploy` starts the stack. Provider keys are still
asked for in step 3 until S2d moves them into LiteLLM.

## How the deploy changes

| Phase | `make deploy` |
|---|---|
| before S1 | asks for the vault password, renders every secret into `.env` |
| S1 | the same, but it first stops on an unknown name, an unset required key or a repeated value, naming the key |
| S2c on | no vault password. Renders settings into `.env`, then runs `scheff-secrets render` on the server for `secrets.env` and `intake-sources.env`; stops, naming it, on a required secret the store lacks |

Pull-based auto-deploy, when it comes, calls the same render.

## Phases

| Phase | What | Fixes |
|---|---|---|
| **S1** (#23) | Catalog. `check_secrets.py` and `vault_keys.py` read it instead of their own lists; the deploy stops on unknown names and unset required keys; `make vault-check`; tests tie compose, `env.j2` and the vault template to the catalog. Works with today's vault. | typos, retired keys |
| **S2** | Store and package. The `scheff-secrets` repository and its release; `store.age` with the sealed server key and a recovery key; `secrets.env`; `make secrets`, `-set`, `-generate`, `-render`, `-import`, `-init`; the store in backups; the deploy stops asking for the vault password. Provider keys move into LiteLLM. Built in four steps: **S2a** the repository and release (done); **S2b** (done) the deploy installs the pinned release (checksum checked), the `make secrets*` targets and `make secrets-recover`, `make secrets-import` from the vault, the store in backups and on the controller (the stack still reads `.env`); **S2c** (done) the stack reads `secrets.env`, the deploy renders it on the server and stops asking for the vault password, `secrets-set` renders and offers recreates, intake's token file comes from the store, settings in a plain `settings.yml`, `secrets-switch` and `secrets-restore`; **S2d** provider keys into LiteLLM and its admin UI. | one copy, controller-only changes |
| **S3** | Guided flows. `connect-mailbox` (consent on the server, test read, sources file on the server), rotation handlers. operations.md's add-a-mailbox steps shrink to one command. | clipboard, order, untested tokens, recreates |
| **S4** | Several hosts. Per-host `secrets.env` with only the values that host's services use (`used_by`), for packages on separate hosts and auto-deploy. | node split |

Later, maybe: a Secrets page in the SPA. It starts as status only (set
or missing, length, when set), never a value and no way to change one.
Setting values there can follow once the web UI has proper sign-in; see
[Security](#security).

## Alternatives considered

| Option | For | Against |
|---|---|---|
| Keep the Ansible vault, add only the catalog (S1 alone) | the smallest change | secrets still change only on the controller, with a typed password; auto-deploy and node split stay blocked; the clipboard handoffs stay |
| SOPS with age | mature; encrypts each value, so diffs work in git | the diff only helps with the file in git, which we don't want; one more binary; the catalog-aware command is still needed on top |
| OpenBao (open fork of Vault) | policies per service, audit, leases; built for many hosts | a server to run, patch and unseal after every reboot unless something else holds its unseal key; more than one host needs |
| 1Password or Bitwarden secrets CLI | a good UI; the operator may already use one | a cloud account and a service token on the server; a network call at every render; a fork needs the same product |
| LiteLLM for every secret | one admin UI | it's a model gateway, not a secret store: it can't hand values to other services or rotate them. Chosen for provider keys only |
| Compose secrets (files in `/run/secrets`) | values out of the environment | still plain-text files on disk, and most images read environment variables |

## Security

- **Never shown:** no value is printed, logged, or put in a
  command-line argument (other users can see those in `ps`). Prompts
  are hidden; values move through pipes. The recovery key is shown
  once at first setup, in the operator's own terminal.
- **At rest:** the store is encrypted (age: X25519 and
  ChaCha20-Poly1305). The server key is sealed by `systemd-creds`
  (TPM2 when present). Backups hold only ciphertext.
- **In use:** `secrets.env` is plain text, mode 0600, owned by the
  operator user: the same exposure as today's `.env`. Compose still
  gives each container only its own variables.
- **Who can change a value:** the operator, on the server, over SSH on
  the tailnet. There's no network API in S2–S3, and the SPA shows
  status only. Setting a value from the web UI isn't ruled out: once
  the UI has proper sign-in (and asks again for this action), an
  endpoint can call the same command, which already takes values on
  stdin and never as arguments. So S2–S4 keep every check in the
  command itself, not in the make targets around it.
- **Consent listener:** server loopback only, one consent, random
  state and PKCE, then it exits.
- **Provider keys:** in LiteLLM's database, encrypted with its salt
  key. Its admin UI is a new surface: tailnet-only, loopback-bound,
  its own login.
- **The package's binary:** installed only at the pinned version and
  after its checksum matches.
- **Dependencies:** `filippo.io/age` (BSD-3-Clause, 1.x since 2021,
  maintained, no network access) and `systemd-creds` from the OS. Both
  pinned and checked (CONTRIBUTING.md, dependencies).
- **Not fixed:** root or the operator account on the running server
  can read the live values, as today.

## Testing

- **Catalog:** every secret variable in compose is in the catalog and
  every entry is used; names are environment-style; old vault names map
  one to one.
- **Store:** round trip; the wrong key fails; a tampered file fails; a
  crash mid-write leaves the old store; the recovery key opens it.
- **Command:** with planted values, no output ever contains one and no
  child process gets one as an argument. A missing required value
  exits non-zero, naming the key.
- **Render:** only catalog names, only set values, mode 0600; per host
  from S4.
- **Connect a mailbox:** against a fake OAuth server and a fake Gmail.
  The token never appears in output, and a failed test read leaves the
  store unchanged.
- **Import:** from a fixture vault, every key maps across and unknown
  keys are reported by name.

## Decisions

2026-11-29:

1. **Storage:** the age-encrypted store on the server.
2. **Package:** `scheff-secrets` is its own package, released as
   binaries, not a tool inside this repository.
3. **Provider keys:** stay with the model gateway (LiteLLM, in its own
   database) for now. A different gateway later takes them along.

2026-12-01:

4. **Recovery key:** kept in the operator's password manager. The
   controller also keeps a copy of the encrypted store, fetched at each
   deploy ([The store](#the-store)).
5. **Intake's sources file** moves to the server in S3, since the
   connect flow writes it ([Connect a mailbox](#connect-a-mailbox)).
6. **The SPA shows status only** for now: no values, no changes. Setting
   values there may come once the web UI has proper sign-in, so the
   design must not rule it out ([Security](#security)).
7. **LiteLLM:** models stay in `config/litellm`; only the keys go in its
   admin UI. Its port is chosen when S2 builds it.
