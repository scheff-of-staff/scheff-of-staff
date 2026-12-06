#!/usr/bin/env bash
# Cron-triggered morning-brief refresh.
#
# Hits n8n's morning-brief webhook on the host's loopback so the brief
# is regenerated every morning without the operator having to click
# Refresh on the SPA. Invoked by `scheff-morning-brief.service`,
# scheduled by `scheff-morning-brief.timer` (see the
# morning_brief_cron Ansible role).
#
# The token is read from /opt/scheff-of-staff/secrets.env, which the
# compose stack reads too (written from the secrets store). We extract
# only the one variable we need rather than sourcing the whole file —
# keeps the other secrets out of this script's environment.

set -euo pipefail

ENV_FILE="${SCHEFF_ENV_FILE:-/opt/scheff-of-staff/secrets.env}"
WEBHOOK_URL="${SCHEFF_BRIEF_URL:-http://127.0.0.1:5678/webhook/morning-brief}"
HOURS="${SCHEFF_BRIEF_HOURS:-24}"

log() { printf '%s morning-brief-cron: %s\n' "$(date -Iseconds)" "$*"; }

if [ ! -r "$ENV_FILE" ]; then
    log "env file missing or unreadable: $ENV_FILE"
    exit 1
fi

TOKEN=$(grep -E '^N8N_MORNING_BRIEF_WEBHOOK_TOKEN=' "$ENV_FILE" \
    | head -1 | cut -d= -f2-)
if [ -z "$TOKEN" ]; then
    log "N8N_MORNING_BRIEF_WEBHOOK_TOKEN not set in $ENV_FILE"
    exit 1
fi

# --max-time slightly above n8n's workflow executionTimeout so the
# curl doesn't kill a still-running workflow on the last LLM hop.
resp=$(curl -sS -X POST "$WEBHOOK_URL" \
    -H "X-Scheff-Token: $TOKEN" \
    -H "Content-Type: application/json" \
    -d "{\"hours\": $HOURS}" \
    --max-time 200 \
    --write-out '\nHTTP %{http_code} in %{time_total}s' \
    || true)

log "$resp"
