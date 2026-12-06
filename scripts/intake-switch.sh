#!/usr/bin/env bash
# P4d: moves mail intake from the three n8n Gmail workflows to
# scheff-intake. Run on the host from /opt/scheff-of-staff after
# `make deploy`. The scheff-intake and scheff-reader images are pulled
# from ghcr.io if this host doesn't have them (or load an unreleased
# build with `make ship` in that repo first):
#
#   make intake-switch
#
# Order matters:
#   1. preflight: secrets in secrets.env, both images present (pulled if needed)
#   2. recreate n8n (gets INTAKE_API_TOKEN) and the reader (0.3.0 with
#      READER_INTAKE_TOKEN)
#   3. retire Scheff Capture Email, Scheff Research Intake, Reading Email
#   4. start intake; on a fresh record, adopt the capture and research
#      routes (mail the old workflows already handled) without delivering
#      it. Newsletters are not adopted: they are delivered, and the reader
#      answers "already seen" for every one the old workflow handled (it
#      keeps the same newsletter_seen.json), so nothing is lost.
#   5. import the Intake Schedule if n8n lacks it, and activate it
#
# Re-runnable: every step is idempotent, and the adopt step is skipped
# once intake has a record (adopting again would swallow new mail).
# Captures or research requests sent in the few minutes before step 3
# and not yet picked up by the old workflows are adopted unprocessed:
# don't send any just before running this.

set -euo pipefail

cd "$(dirname "$0")/.."   # repo / scheff-of-staff root

COMPOSE=(docker compose -f compose/docker-compose.yml --env-file .env --env-file secrets.env)

# Settings are in .env, secrets in secrets.env (the store's render).
env_get() { cat .env secrets.env 2>/dev/null | grep "^$1=" | tail -n 1 | cut -d= -f2- || true; }

echo "── 1. preflight"
fail=0
for k in INTAKE_API_TOKEN READER_INTAKE_TOKEN INTAKE_GMAIL_CLIENT_ID INTAKE_GMAIL_CLIENT_SECRET INTAKE_GMAIL_REFRESH_TOKEN SCHEFF_N8N_API_KEY N8N_CAPTURE_WEBHOOK_TOKEN N8N_RESEARCH_CREATE_WEBHOOK_TOKEN; do
    v=$(env_get "$k")
    if [[ -z "$v" || "$v" == "change-me" ]]; then
        echo "✗ $k is ${v:+still change-me}${v:-empty} in secrets.env: make secrets-set NAME=$k (secrets-generate for a token)"
        fail=1
    fi
done
for k in INTAKE_API_TOKEN READER_INTAKE_TOKEN; do
    v=$(env_get "$k")
    if [[ -n "$v" && ${#v} -lt 16 ]]; then
        echo "✗ $k must be at least 16 characters"
        fail=1
    fi
done
if [[ -n "$(env_get READER_INTAKE_TOKEN)" && ( "$(env_get READER_INTAKE_TOKEN)" == "$(env_get READER_TOKEN)" || "$(env_get READER_INTAKE_TOKEN)" == "$(env_get READER_API_TOKEN)" ) ]]; then
    echo "✗ READER_INTAKE_TOKEN must differ from READER_TOKEN and READER_API_TOKEN"
    fail=1
fi
intake_image="ghcr.io/scheff-of-staff/scheff-intake:$(env_get INTAKE_IMAGE_TAG)"
reader_image="ghcr.io/scheff-of-staff/scheff-reader:$(env_get READER_IMAGE_TAG)"
for img in "$intake_image" "$reader_image"; do
    if ! docker image inspect "$img" >/dev/null 2>&1 && ! docker pull -q "$img" >/dev/null 2>&1; then
        echo "✗ image $img is neither on this host nor pullable from ghcr.io (release that tag, or make ship in that repo)"
        fail=1
    fi
done
[[ $fail -eq 0 ]] || exit 1
echo "✓ preflight"

echo "── 2. n8n and the reader"
"${COMPOSE[@]}" up -d n8n
n8n=$("${COMPOSE[@]}" ps -q n8n)
for _ in $(seq 1 60); do
    [[ "$(docker inspect -f '{{.State.Health.Status}}' "$n8n" 2>/dev/null)" == healthy ]] && break
    sleep 3
done
if [[ "$(docker inspect -f '{{.State.Health.Status}}' "$n8n")" != healthy ]]; then
    echo "✗ n8n is not healthy after 3 minutes: make logs"
    exit 1
fi
echo "✓ n8n healthy"
"${COMPOSE[@]}" --profile reader up -d --pull missing scheff-reader

echo "── 3. retire the n8n Gmail workflows"
bash workflows/_loader/retire.sh

echo "── 4. intake"
"${COMPOSE[@]}" --profile intake up -d --pull missing scheff-intake
seen=""
for _ in $(seq 1 20); do
    if seen=$(bash scripts/intake.sh seen 2>/dev/null); then break; fi
    seen=""
    sleep 2
done
if [[ -z "$seen" ]]; then
    echo "✗ intake is not answering: make intake-logs"
    exit 1
fi
if [[ "$seen" == "0" ]]; then
    bash scripts/intake.sh adopt capture,research
else
    echo "· intake already has a record ($seen messages); not adopting again"
fi

echo "── 5. Intake Schedule"
set +e
bash workflows/_loader/activate.sh "Intake Schedule"
rc=$?
set -e
if [[ $rc -eq 3 ]]; then
    bash workflows/_loader/import.sh workflows/intake_schedule.json
    bash workflows/_loader/activate.sh "Intake Schedule"
elif [[ $rc -ne 0 ]]; then
    exit $rc
fi

echo "✓ intake switch done. In ~5 minutes: make intake-status"
