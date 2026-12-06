#!/usr/bin/env bash
# Imports workflow JSON files into the running n8n container.
#
# Run from the project root (or /opt/scheff-of-staff on the host):
#   bash workflows/_loader/import.sh workflows/reading_schedule.json   # just these
#   bash workflows/_loader/import.sh                                   # all of workflows/*.json
#
# NOT idempotent: the committed exports carry no workflow id, so
# importing a workflow n8n already has creates a second copy (this is
# how "Reading Digest" ended up active twice). Import only new or
# replaced files; deactivate the old copy with retire.sh.
#
# Each file holds one workflow object, which `n8n import:workflow`
# accepts only with --separate (a directory of single-workflow files);
# a plain --input expects an array ("workflows.map is not a function").

set -euo pipefail

cd "$(dirname "$0")/../.."   # repo / scheff-of-staff root

COMPOSE_FILE="compose/docker-compose.yml"
COMPOSE=(docker compose -f "$COMPOSE_FILE" --env-file .env --env-file secrets.env)

shopt -s nullglob
if [[ $# -gt 0 ]]; then
    files=("$@")
else
    files=(workflows/*.json)
fi

if [[ ${#files[@]} -eq 0 ]]; then
    echo "no workflow JSON files in workflows/"
    exit 0
fi

# Make sure n8n is actually running before we try to copy into it.
if ! "${COMPOSE[@]}" ps --status running --services | grep -qx n8n; then
    echo "✗ n8n is not running. Bring the stack up first: make up"
    exit 1
fi

fail=0
for f in "${files[@]}"; do
    basename=$(basename "$f")
    echo "─── importing $basename ───"

    if [[ ! -f "$f" ]]; then
        echo "✗ no such file: $f"
        fail=1
        continue
    fi
    dir="/tmp/scheff-import/${basename%.json}"
    "${COMPOSE[@]}" exec -T n8n sh -c "rm -rf '$dir' && mkdir -p '$dir'" </dev/null
    "${COMPOSE[@]}" cp "$f" "n8n:$dir/$basename"
    if "${COMPOSE[@]}" exec -T n8n n8n import:workflow --separate --input="$dir" </dev/null; then
        echo "✓ imported $basename"
    else
        echo "✗ failed to import $basename"
        fail=1
    fi
    "${COMPOSE[@]}" exec -T n8n rm -rf "$dir" </dev/null
done

if [[ $fail -ne 0 ]]; then
    echo "workflow import: one or more imports failed"
    exit 1
fi
echo "workflow import: ok"
