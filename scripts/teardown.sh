#!/usr/bin/env bash
# Burn the Scheff of Staff stack back to a clean "Ansible-rebuildable"
# baseline so we can prove the IaC is the single source of truth.
#
# Removes:
#   - docker compose services (containers + networks + named volumes)
#   - all docker images known to the stack (pulled fresh on next up)
#   - /opt/scheff-of-staff/ (config, .env, secrets.env, scripts, workflows, vault,
#     data, backups, logs, and the secrets store in secrets/: the
#     controller's secrets-backup/ copy and the recovery key restore it)
#   - /usr/local/bin/scheff-secrets (the deploy reinstalls it)
#   - tailscale serve config (the serve URLs rebuild from scratch via
#     scripts/tailscale-serve-setup.sh on next ansible run)
#
# Keeps:
#   - the operator sudo user (`ops` or whatever)
#   - SSH config and authorised keys
#   - Tailscale join state (the host stays on the tailnet)
#   - Docker engine itself
#   - Cockpit, UFW, unattended-upgrades — all base_os role outputs
#
# Before it runs: `make deploy` from the controller (it refreshes the
# controller's secrets-backup/ copy of the store) and have the recovery
# key. After it: `make deploy` stops for want of a store; then
# `make secrets-restore` (controller), `make secrets-recover` (here),
# and `make deploy` again rebuild everything end-to-end.
#
# Usage:
#   sudo bash scripts/teardown.sh           # interactive, asks y/N
#   sudo bash scripts/teardown.sh --force   # non-interactive, no prompt
#
# Safety:
#   - On macOS the script DOES NOT refuse, but prints a loud warning
#     and requires typing the magic phrase `YES TEAR DOWN`. This
#     guards against accidental local runs from the controller.
#   - On Linux it asks a normal y/N unless --force.

set -euo pipefail

# ─── Argument parsing ───────────────────────────────────────────────
FORCE=0
for arg in "$@"; do
  case "$arg" in
    --force) FORCE=1 ;;
    -h|--help)
      sed -n '2,/^$/p' "$0"
      exit 0
      ;;
    *)
      echo "unknown argument: $arg" >&2
      echo "usage: $0 [--force]" >&2
      exit 2
      ;;
  esac
done

# ─── Sanity checks ──────────────────────────────────────────────────
if [ "$EUID" -ne 0 ]; then
  echo "must run as root (use sudo)" >&2
  exit 1
fi

# ─── Where am I? ────────────────────────────────────────────────────
# uname distinguishes Darwin (a macOS controller) from Linux (the server).
host_kernel="$(uname -s)"
host_name="$(hostname)"

red='\033[0;31m'
yellow='\033[1;33m'
reset='\033[0m'

if [ "$FORCE" -ne 1 ]; then
  # When invoked via `ssh user@host 'sudo bash teardown.sh'` (no -t),
  # stdin is a pipe, not a TTY. `read` returns EOF immediately and we'd
  # silently abort before the user sees the prompt. Fail loudly instead
  # and point at the two ways to fix it.
  if ! [ -t 0 ]; then
    cat >&2 <<EOF
ERROR: no TTY attached to stdin. The y/N prompt can't be answered.

Re-run with one of:

  # interactive — allocates a pty over ssh, prompt becomes answerable:
  ssh -t <user>@<host> 'sudo bash /opt/scheff-of-staff/scripts/teardown.sh'

  # non-interactive — skip the prompt entirely (destructive, no undo):
  ssh <user>@<host> 'sudo bash /opt/scheff-of-staff/scripts/teardown.sh --force'

EOF
    exit 2
  fi

  if [ "$host_kernel" = "Darwin" ]; then
    printf '%b' "${red}"
    cat <<EOF

============================================================
  WARNING: This script is running on macOS ($host_name).
  Teardown is intended to run on the Scheff server
  (Ubuntu), not on your laptop / controller.

  If this really is the intended target, type the exact phrase:

      YES TEAR DOWN

  Anything else aborts.
============================================================
EOF
    printf '%b' "${reset}"
    read -r -p "> " confirmation
    if [ "$confirmation" != "YES TEAR DOWN" ]; then
      echo "aborted (confirmation phrase not entered)."
      exit 1
    fi
  else
    printf '%b' "${yellow}"
    cat <<EOF

This will destroy the running stack and all on-disk state
($host_name): /opt/scheff-of-staff/ (the secrets store and its
backups included), docker volumes, images, and tailscale serve config.

The operator user, SSH, Tailscale join, and Docker engine remain.
Restoring the secrets needs the controller's secrets-backup/ (refreshed
by your last make deploy) and the recovery key; then make deploy,
make secrets-restore, make secrets-recover, make deploy.

EOF
    printf '%b' "${reset}"
    read -r -p "Proceed? [y/N] " confirmation
    case "$confirmation" in
      y|Y|yes|YES) : ;;
      *) echo "aborted." ; exit 1 ;;
    esac
  fi
fi

# ─── Teardown ───────────────────────────────────────────────────────
SCHEFF_ROOT="${SCHEFF_ROOT:-/opt/scheff-of-staff}"
COMPOSE_FILE="${SCHEFF_ROOT}/compose/docker-compose.yml"
ENV_FILE="${SCHEFF_ROOT}/.env"
SECRETS_ENV="${SCHEFF_ROOT}/secrets.env"

echo "─── stopping scheff-stack systemd unit ───"
systemctl stop scheff-stack.service 2>/dev/null || true
systemctl disable scheff-stack.service 2>/dev/null || true
rm -f /etc/systemd/system/scheff-stack.service
rm -f /usr/local/bin/scheff-secrets

echo "─── docker compose down --volumes ───"
if [ -f "$COMPOSE_FILE" ] && [ -f "$ENV_FILE" ]; then
  env_files=(--env-file "$ENV_FILE")
  [ -f "$SECRETS_ENV" ] && env_files+=(--env-file "$SECRETS_ENV")
  docker compose -f "$COMPOSE_FILE" "${env_files[@]}" down \
    --volumes --remove-orphans 2>/dev/null || true
fi

echo "─── removing stack images ───"
# Match the prefixes used in compose/docker-compose.yml. Adjust if
# the image set changes.
for image in \
    'postgres:16-alpine' \
    'ghcr.io/berriai/litellm-database' \
    'ghcr.io/open-webui/open-webui' \
    'docker.n8n.io/n8nio/n8n'; do
  docker images --format '{{.Repository}}:{{.Tag}}' \
    | grep -F "$image" \
    | xargs -r docker rmi -f 2>/dev/null || true
done

echo "─── resetting tailscale serve ───"
if command -v tailscale >/dev/null 2>&1; then
  tailscale serve reset 2>/dev/null || true
fi

echo "─── removing $SCHEFF_ROOT ───"
rm -rf "$SCHEFF_ROOT"

echo
echo "teardown complete."
echo "next: from your controller, make deploy; it stops and asks for the secrets"
echo "store to be restored (docs/runbook.md, Disaster recovery)."
