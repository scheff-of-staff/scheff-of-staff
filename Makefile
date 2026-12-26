.PHONY: help up down logs ps restart test security-scan backup restore-check healthcheck drift pg-passwords litellm-keys litellm-upgrade litellm-credentials litellm-env-login coder-spike deploy build-spa restart-litellm research-up research-logs writer-up writer-logs reader-up reader-logs intake-up intake-logs intake-status intake-poll intake-check intake-switch coding-up coding-down coding-reload coding-logs coding-status coder-task coder-app coder-maker-app coder-install coder-repo pii-scan demo demo-check demo-down demo-reset vault-init vault-fill vault-edit vault-check release-export \
	secrets secrets-set secrets-generate secrets-render secrets-init secrets-fill secrets-recover secrets-import \
	secrets-switch secrets-restore secrets-copy secrets-delete settings-init

# Settings in .env, secrets in secrets.env (rendered from the secrets
# store; docs/secrets.md).
COMPOSE := docker compose -f compose/docker-compose.yml --env-file .env --env-file secrets.env

# Targets that act on the running stack run only on the server. The
# deploy writes .scheff-server into the server's copy; anywhere else
# these stop before touching Docker (a server command pasted into a
# laptop's terminal once started a stray container there).
# SCHEFF_ANY_HOST=1 overrides, for a stack you run elsewhere on purpose.
SERVER_ONLY := up down logs ps restart restart-litellm build-spa backup restore-check healthcheck drift pg-passwords litellm-keys litellm-upgrade litellm-credentials litellm-env-login coder-spike \
	research-up research-logs writer-up writer-logs reader-up reader-logs \
	intake-up intake-logs intake-status intake-poll intake-check intake-switch \
	coding-up coding-down coding-reload coding-logs coding-status coder-task \
	secrets secrets-set secrets-generate secrets-render secrets-init secrets-fill secrets-recover secrets-delete

.PHONY: on-server
on-server:
	@test -f .scheff-server || test "$(SCHEFF_ANY_HOST)" = 1 || { \
		echo "✗ 'make $(MAKECMDGOALS)' runs on the server: it acts on the running stack."; \
		echo "  This folder ($(CURDIR)) isn't the server's copy, so nothing was run."; \
		echo "  Run it in your server's terminal, in its scheff-of-staff folder."; \
		exit 1; }

$(SERVER_ONLY): on-server

help:
	@echo "Scheff of Staff control plane"
	@echo ""
	@echo "  ── Ship changes ─────────────────────────────────────────"
	@echo "  make deploy         [controller]  Ansible-sync code to the server; renders secrets.env there"
	@echo "  make settings-init  [controller]  The deploy's settings (user, host, tailnet, timezone, SSH key)"
	@echo "  make build-spa      [server]     Rebuild + recreate the SPA container"
	@echo "  make restart-litellm [server]     Restart LiteLLM (picks up config.yaml edits)"
	@echo "  make drift          [server]     Which containers don't match what's pinned, and the fix"
	@echo "  make pg-passwords   [server]     Set Postgres role passwords from secrets.env (after a rotation)"
	@echo "  make litellm-keys   [server]     Register the services' own LiteLLM keys from secrets.env"
	@echo "  make litellm-upgrade [server]    One-time: LiteLLM 1.59 → 1.108 on a fresh database (ARGS=--rollback)"
	@echo "  make litellm-credentials [server] Set the provider keys in LiteLLM (hidden prompt; NAME=openai|anthropic)"
	@echo "  make litellm-env-login   [server] LiteLLM's shared admin sign-in: ARGS=off (after making your own admin), on, status"
	@echo "  make coder-spike    [server]     C0 for the coding agent: the engine headless through LiteLLM in a throwaway container (spends cents)"
	@echo "  make research-up    [server]     Pull + start forager and scheff-runner (research profile)"
	@echo "  make research-logs  [server]     Follow forager + runner logs"
	@echo "  make writer-up      [server]     Start scheff-writer (writer profile, :8445)"
	@echo "  make writer-logs    [server]     Follow scheff-writer logs"
	@echo "  make reader-up      [server]     Start scheff-reader (reader profile, :8446)"
	@echo "  make reader-logs    [server]     Follow scheff-reader logs"
	@echo "  make intake-switch  [server]     One-time move of mail intake from n8n to scheff-intake (P4d)"
	@echo "  make intake-up      [server]     Start scheff-intake (intake profile, compose network only)"
	@echo "  make intake-logs    [server]     Follow scheff-intake logs"
	@echo "  make intake-status  [server]     Last intake poll: counts per label and errors"
	@echo "  make intake-poll    [server]     Poll the mailbox now and wait for it"
	@echo "  make intake-check   [server]     Per mailbox and route: matching mail, and how much isn't handled yet"
	@echo "  make coding-up      [server]     Start the coding agent: service, sandbox, egress proxy (coding profile)"
	@echo "  make coding-down    [server]     Stop the coding agent's three containers; the rest of the stack keeps running"
	@echo "  make coding-reload  [server]     Restart the coding service alone, if running, so it reads coder.json again (the deploy runs it when it changed the file)"
	@echo "  make coding-logs    [server]     Follow the coding agent's logs"
	@echo "  make coding-status  [server]     The coding agent's health: runs on or off, the sandbox, the proxy's counts"
	@echo "  make coder-task     [server]     A coding task: title, request in your editor, approve to run (APPROVE=<slug> for one left proposed)"
	@echo "  make coder-app ORG=… [controller] The coding agent's GitHub App: two clicks in the browser; key to the store, ids to settings.yml"
	@echo "  make coder-maker-app ORG=… [controller] The maker App for new projects: a second App with Administration on that organisation; key to the store, ids and the new-project owner to settings.yml; then coder-install for that organisation"
	@echo "  make coder-install ORG=… [controller] The same App on another organisation; its installation id to settings.yml. Where new projects are created it must be on All repositories: opens the page and waits"
	@echo "  make coder-repo NAME=owner/repo CHECK=… [controller] A repository ready for the agent: created if new (private), base protected, allowlist; check the App's access on the page it names"
	@echo "  make vault-fill     [controller]  Before the switch: generate missing keys in the vault"
	@echo "  make vault-edit     [controller]  Before the switch: edit the encrypted vault by hand"
	@echo "  make vault-check    [controller]  Before the switch: every vault key against the catalog"
	@echo ""
	@echo "  ── Secrets store (docs/secrets.md; never prints a value) ─"
	@echo "  make secrets        [server]     Every secret: set or missing, length, when and how"
	@echo "  make secrets-set NAME=…      [server]  Save a value (hidden prompt or a pipe), then apply it"
	@echo "  make secrets-generate NAME=… [server]  Generate a token (REPLACE=1 replaces one), then apply it"
	@echo "  make secrets-render [server]     Write secrets.env and intake-sources.env from the store"
	@echo "  make secrets-init   [server]     First setup: the store (recovery key shown once), then secrets-fill"
	@echo "  make secrets-fill   [server]     Generate the tokens the stack needs; offer to set provider keys"
	@echo "  make secrets-recover [server]    New server key, opened with the recovery key"
	@echo "  make secrets-delete NAME=… [server]  Remove a value the catalog no longer lists (retired)"
	@echo "  make secrets-restore [controller] Put secrets-backup/'s store on a server that has none (rebuild)"
	@echo "  make secrets-copy NAME=… [controller]  One secret onto the clipboard (a token you paste), never on screen"
	@echo "  make secrets-switch [controller]  One-time: vault → store, settings.yml; deploy needs no vault after"
	@echo "  make secrets-import [controller]  Before the switch: copy the vault's secrets into the store (REPLACE=1)"
	@echo "  make pii-scan       [controller]  Count personal-data matches per file (release gate)"
	@echo "  make release-export [controller]  Fresh-history copy of a repo, private files left out (OUT=… AUTHOR_NAME=… AUTHOR_EMAIL=… [REPO=…])"
	@echo ""
	@echo "  ── Demo (any machine with Docker; fictional data, no API key) ─"
	@echo "  make demo           Start the demo on 127.0.0.1 (first run sets up + seeds)"
	@echo "  make demo-check     Smoke-test the running demo"
	@echo "  make demo-down      Stop the demo, keeping its data"
	@echo "  make demo-reset     Stop the demo and delete demo/run"
	@echo ""
	@echo "  ── Local stack ──────────────────────────────────────────"
	@echo "  make up             Start the stack"
	@echo "  make down           Stop the stack"
	@echo "  make logs           Follow service logs"
	@echo "  make ps             Show service status"
	@echo "  make restart        Restart all services"
	@echo "  make test           Run unit + config tests"
	@echo "  make security-scan  Run secret/dep/image scans"
	@echo "  make healthcheck    Probe stack health (exit non-zero on failure)"
	@echo "  make backup         Run scripted backup"
	@echo "  make restore-check  Validate latest backup restores"

# Ship changes from the controller to the server. No vault password:
# settings come from settings.yml, secrets from the store on the server,
# which the deploy renders into secrets.env (docs/secrets.md). A vault
# still in group_vars would make Ansible ask for its password, so the
# one-time switch comes first. Idempotent — most roles are no-ops on rerun.
deploy:
	@test ! -f ansible/group_vars/control_plane/vault.yml || { \
		echo "✗ The Ansible vault is still in use. Once: make secrets-switch (it moves the"; \
		echo "  secrets into the store on the server and writes settings.yml), then deploy."; exit 1; }
	@test -f ansible/group_vars/control_plane/settings.yml || { \
		echo "✗ No ansible/group_vars/control_plane/settings.yml. New install: make settings-init."; exit 1; }
	ansible-playbook -i ansible/inventory/hosts.yml ansible/site.yml

# Rebuild + recreate ONLY the SPA container. Runs on the server
# after `make deploy` has synced fresh source. Postgres/n8n/litellm
# stay running. This is the minimum-blast-radius flow for a template
# or Go code change.
build-spa:
	$(COMPOSE) build spa
	$(COMPOSE) up -d spa

# Restart LiteLLM after edits to config/litellm/config.yaml. The
# config is mounted read-only into the container; LiteLLM reads it
# at process start and holds the model list in memory. A file sync
# (via `make deploy`) alone does not reload it — the container
# process has to restart. `restart` is safe here because config
# changes don't require re-reading .env or secrets.env; if we ever change LiteLLM
# env vars, use `$(COMPOSE) up -d --force-recreate litellm` instead.
restart-litellm:
	$(COMPOSE) restart litellm

# Package images (forager, scheff-runner, scheff-writer, scheff-reader,
# scheff-intake) are released from their own repos to ghcr.io by a
# GitHub Actions workflow on a version tag. --pull missing pulls the
# pinned tag when this host doesn't have it, and uses a local image when
# one is present (e.g. an unreleased build loaded with `make ship` in
# that repo). Run on the server after `make deploy`.
#
# Research network (docs/research-network.md): forager + scheff-runner.
research-up:
	$(COMPOSE) --profile research up -d --pull missing forager scheff-runner

# The encrypted Ansible vault (scripts/vault_keys.py), for an install
# that hasn't run make secrets-switch yet. Since S2c (docs/secrets.md)
# new installs don't make one: settings go in settings.yml (make
# settings-init) and secrets in the store on the server (make
# secrets-init there). vault-fill generates keys that are missing or
# still placeholders and never changes a set value. KEYS names optional
# tokens to generate, e.g. KEYS=vault_writer_api_token.
NEEDS_VAULT = @test -f ansible/group_vars/control_plane/vault.yml || { \
	echo "✗ No vault: make secrets-switch retired it (ansible/retired-vault.yml, still encrypted)."; \
	echo "  Change secrets on the server now: make secrets-set NAME=… (or secrets-generate)."; exit 1; }

vault-init:
	@echo "✗ New installs don't use a vault any more (docs/secrets.md). Instead:"
	@echo "  make settings-init here, make deploy (it stops and asks for the store),"
	@echo "  make secrets-init on the server, then make deploy again (README, Bring-up)."
	@exit 1

vault-fill:
	$(NEEDS_VAULT)
	python3 scripts/vault_keys.py fill $(if $(KEYS),--keys $(KEYS))

vault-edit:
	$(NEEDS_VAULT)
	ansible-vault edit ansible/group_vars/control_plane/vault.yml

# Every vault key against the secrets catalog (config/secrets.toml):
# names and lengths, never values. The decrypted text reaches the
# script through a pipe only.
vault-check:
	$(NEEDS_VAULT)
	ansible-vault view ansible/group_vars/control_plane/vault.yml | python3 scripts/check_secrets.py --vault

# ─── Secrets store (docs/secrets.md, S2) ─────────────────────────────
# scheff-secrets runs as root: its key is sealed with systemd-creds. It
# gets the catalog as JSON (names and rules, no values) from
# secrets_catalog.py; values come from a hidden prompt or a pipe, never
# the command line, and no command prints one. scripts/secrets_setup.py
# runs it for init, fill, set, generate and render, checks NAME, and
# after a change writes secrets.env and offers what the change needs
# (recreate the services that use it, a Postgres password, LiteLLM).
SECRETS := sudo /usr/local/bin/scheff-secrets -dir $(CURDIR)/secrets
SECRETS_CATALOG := python3 scripts/secrets_catalog.py --json

secrets:
	@$(SECRETS_CATALOG) | $(SECRETS) status -catalog -

secrets-set:
	@python3 scripts/secrets_setup.py set "$$NAME"

secrets-generate:
	@python3 scripts/secrets_setup.py generate "$$NAME" $(if $(REPLACE),--replace)

secrets-render:
	@python3 scripts/secrets_setup.py render

secrets-init:
	@python3 scripts/secrets_setup.py init

secrets-fill:
	@python3 scripts/secrets_setup.py fill

secrets-recover:
	@$(SECRETS) recover

# A value the catalog no longer lists (a retired name), never a live one.
secrets-delete:
	@python3 scripts/secrets_setup.py delete "$$NAME"

# On the controller: put secrets-backup/'s copy of the store on a server
# that has none (a rebuild), then make secrets-recover there.
secrets-restore:
	@test -f ansible/group_vars/control_plane/settings.yml || { \
		echo "✗ No ansible/group_vars/control_plane/settings.yml: make settings-init first."; exit 1; }
	ansible-playbook -i ansible/inventory/hosts.yml ansible/secrets-restore.yml

# On the controller: one secret onto the clipboard, for the few you paste
# (a sign-in token, the Open WebUI tool's valve). Over SSH from the
# server's secrets.env; never on screen or in a file.
secrets-copy:
	@python3 scripts/secrets_copy.py "$$NAME"

# On the controller. The deploy's settings, asked for and checked.
settings-init:
	python3 scripts/settings_file.py init

# On the controller, once: the vault's secrets into the store (replacing
# what's there), settings.yml from the vault, and the vault moved to
# ansible/retired-vault.yml (ansible/secrets-switch.yml).
secrets-switch:
	$(NEEDS_VAULT)
	ansible-playbook -i ansible/inventory/hosts.yml ansible/secrets-switch.yml --ask-vault-pass

# On the controller, before the switch: the vault's values into the
# server's store, over SSH on scheff-secrets' stdin.
secrets-import:
	$(NEEDS_VAULT)
	ansible-playbook -i ansible/inventory/hosts.yml ansible/secrets-import.yml --ask-vault-pass $(if $(REPLACE),-e scheff_secrets_import_replace=true)

# One-command demo (demo/README.md): fictional data, the stub model,
# every port on 127.0.0.1. scripts/demo.py does the work.
demo:
	python3 scripts/demo.py up

demo-check:
	python3 scripts/demo.py check

demo-down:
	python3 scripts/demo.py down

demo-reset:
	python3 scripts/demo.py reset

# Scan tracked files for personal data (patterns in gitignored
# .pii-patterns). Gates the open-source release; see
# CONTRIBUTING.md.
pii-scan:
	python3 scripts/pii_scan.py --summary --release

# One-commit copy of a repo's committed HEAD for public release, leaving
# out .release-exclude paths. REPO defaults to this repo; any package
# repo works too. Never adds a remote or pushes.
REPO ?= .
release-export:
	@test -n "$(OUT)" -a -n "$(AUTHOR_NAME)" -a -n "$(AUTHOR_EMAIL)" || { echo "usage: make release-export OUT=<empty dir> AUTHOR_NAME=<name> AUTHOR_EMAIL=<email> [REPO=<path>]"; exit 2; }
	python3 scripts/release_export.py --repo "$(REPO)" --out "$(OUT)" --author-name "$(AUTHOR_NAME)" --author-email "$(AUTHOR_EMAIL)"

research-logs:
	$(COMPOSE) --profile research logs -f --tail=100 forager scheff-runner

# scheff-writer (image: see "Package images" above).
writer-up:
	$(COMPOSE) --profile writer up -d --pull missing scheff-writer

writer-logs:
	$(COMPOSE) --profile writer logs -f --tail=100 scheff-writer

# scheff-reader (image: see "Package images" above).
reader-up:
	$(COMPOSE) --profile reader up -d --pull missing scheff-reader

reader-logs:
	$(COMPOSE) --profile reader logs -f --tail=100 scheff-reader

# scheff-intake (image: see "Package images" above).
intake-up:
	$(COMPOSE) --profile intake up -d --pull missing scheff-intake

intake-logs:
	$(COMPOSE) --profile intake logs -f --tail=100 scheff-intake

intake-status:
	bash scripts/intake.sh status

intake-poll:
	bash scripts/intake.sh poll

# Read-only: lists each route's mail and counts what intake hasn't
# handled, without fetching or delivering anything. Counts, never
# addresses or content.
intake-check:
	$(COMPOSE) --profile intake exec scheff-intake /scheff-intake check

intake-switch:
	bash scripts/intake-switch.sh

# On the controller (the browser is here): the coding agent's GitHub App
# through GitHub's manifest flow. You click Create and Install; the key
# goes to the server's store over SSH, the ids into settings.yml.
coder-app:
	@python3 scripts/coder_app.py --org "$(ORG)" $(if $(APP),--name "$(APP)") $(if $(REPLACE),--replace)

# The maker App (new projects, C7): the same flow for a second App with
# Administration, installed on all repositories of the organisation new
# projects are created in. Its key to the store as CODER_MAKER_APP_KEY;
# its ids and the organisation (scheff_coder_new_repo_owner) to settings.yml.
# Then the coding App on that organisation (coder-install, below; needs
# gh): it must be installed there on All repositories, or a project the
# maker creates is one no run can reach.
coder-maker-app:
	@python3 scripts/coder_app.py --maker --org "$(ORG)" $(if $(APP),--name "$(APP)") $(if $(REPLACE),--replace)
	@python3 scripts/coder_github.py install --org "$$ORG" || { echo "The maker App is set up. The coding App's check on that organisation didn't finish; when the line above is sorted: make coder-install ORG=$$ORG"; exit 1; }

# On the controller, with gh signed in as you: one App serves every
# owner (scripts/coder_github.py). coder-install puts it on another
# organisation (APP= its name if it can't be found; INSTALLATION= an id
# you looked up); coder-repo makes a repository ready for the agent
# (BASE=, ALLOW="go test,go vet"). Values reach the script through the
# environment ("$$NAME"), so quotes and semicolons in them stay text.
coder-install:
	@python3 scripts/coder_github.py install --org "$$ORG" $(if $(APP),--app "$$APP") $(if $(INSTALLATION),--installation "$$INSTALLATION")

coder-repo:
	@python3 scripts/coder_github.py repo --name "$$NAME" --check "$$CHECK" $(if $(BASE),--base "$$BASE") $(if $(ALLOW),--allow "$$ALLOW")

# scheff-coder (image: see "Package images" above; docs/coding-agent.md).
# Three containers. Set scheff_coder_repos and run make coder-app first
# (docs/operations.md, "Coding agent").
# Returns once all three answer their healthchecks (the first start
# installs the coding engine: a few minutes), so coding-status right
# after it is accurate.
coding-up:
	$(COMPOSE) --profile coding up -d --pull missing scheff-coder-egress scheff-coder-sandbox scheff-coder --wait --wait-timeout 900

# Stops the three coding containers, named. Without the names, compose
# stops every service it sees: the whole stack, not just the profile.
# They stay stopped across reboots (restart: unless-stopped) until
# coding-up.
coding-down:
	$(COMPOSE) --profile coding stop scheff-coder scheff-coder-sandbox scheff-coder-egress

# The service reads coder.json (allowlist, limits) once, at start, and
# compose leaves a running container alone when only a mounted file
# changed. This restarts the service alone, and only if it is running:
# a stopped one reads the file at coding-up. The deploy runs it when it
# changed coder.json. A run in progress is marked failed by the restart.
coding-reload:
	@if [ -n "$$(docker ps -q --filter name=^scheff-coder$$ --filter status=running)" ]; then \
		$(COMPOSE) --profile coding restart scheff-coder && echo "scheff-coder restarted: it reads coder.json again"; \
	else echo "scheff-coder isn't running: coding-up reads coder.json when it starts"; fi

coding-logs:
	$(COMPOSE) --profile coding logs -f --tail=100 scheff-coder scheff-coder-sandbox scheff-coder-egress

# Metadata only: the service's /healthz (runs on or off and why, slots,
# the sandbox's engine) and the proxy's /healthz (tunnels, refusals).
coding-status:
	$(COMPOSE) --profile coding exec scheff-coder wget -qO- http://127.0.0.1:8080/healthz; echo
	$(COMPOSE) --profile coding exec scheff-coder-egress wget -qO- http://127.0.0.1:3128/healthz; echo

# A coding task (scripts/coder_task.py): asks for a title, opens your
# editor for the request, proposes it, asks before it runs. Optional:
# TITLE REPO BASE BUDGET MINUTES SLUG FILE YES=1; APPROVE=<slug> approves
# one left proposed. Values reach the script through the environment
# ("$$TITLE"), so quotes and semicolons in them stay text.
coder-task:
	@python3 scripts/coder_task.py $(if $(TITLE),--title "$$TITLE") $(if $(REPO),--repo "$$REPO") $(if $(BASE),--base "$$BASE") $(if $(BUDGET),--budget "$$BUDGET") $(if $(MINUTES),--minutes "$$MINUTES") $(if $(SLUG),--slug "$$SLUG") $(if $(FILE),--file "$$FILE") $(if $(YES),--yes) $(if $(APPROVE),--approve "$$APPROVE")

up:
	$(COMPOSE) up -d

down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f

ps:
	$(COMPOSE) ps

restart:
	$(COMPOSE) restart

test:
	pytest tests/unit tests/config -v

security-scan:
	bash tests/security/run-all.sh

backup:
	bash scripts/backup.sh

restore-check:
	bash scripts/restore-check.sh

healthcheck:
	bash scripts/healthcheck.sh

# Which running containers don't match what's pinned (a deploy changes
# .env but restarts nothing), and the make target that fixes each.
drift:
	@python3 scripts/drift.py

# Set each Postgres role's password to its value in secrets.env, after a
# rotation (the roles keep the passwords they were created with).
# ARGS=--dry-run names the roles and changes nothing; ARGS=--check-litellm
# checks LiteLLM stores nothing encrypted with its master key, before
# rotating that. Values go to psql on stdin and are never printed.
pg-passwords:
	@python3 scripts/pg_passwords.py $(ARGS)

# Register the services' own LiteLLM keys from secrets.env (the deploy does this
# too). ARGS=--dry-run only reports whether each is registered.
litellm-keys:
	@python3 scripts/litellm_keys.py $(ARGS)

# Set the provider keys in LiteLLM's credentials (openai, anthropic), which
# the models in config/litellm/config.yaml name: hidden prompt, or a pipe
# with NAME=. Created, or updated (a rotation). Values on stdin into the
# litellm container only; the store doesn't hold them.
litellm-credentials:
	@python3 scripts/litellm_credentials.py "$$NAME"

# LiteLLM's shared admin sign-in (LITELLM_UI_USERNAME/_PASSWORD): ARGS=off
# once you have your own admin account (refused otherwise), on to bring it
# back, status (default). Stored in LiteLLM's database for this install
# (scripts/litellm_env_login.py).
litellm-env-login:
	@python3 scripts/litellm_env_login.py $(ARGS)

# C0 spike for the coding agent (docs/coding-agent.md): two budget-capped
# LiteLLM virtual keys made inside the litellm container, the engine run
# headless in a throwaway unprivileged container on the stack network,
# keys deleted, a metadata-only report. Spends a few cents.
# ARGS=--model claude-best --small-model claude-fast --engine 2.1.337
coder-spike:
	@python3 scripts/coder_spike.py $(ARGS)

# One-time, after the deploy that pins LiteLLM 1.108: 1.108 can't migrate
# the 1.59 database, so it's dumped, kept under <name>_v1_59, and LiteLLM
# starts on a fresh one (scripts/litellm_upgrade.py). ARGS=--rollback.
litellm-upgrade:
	@python3 scripts/litellm_upgrade.py $(ARGS)
