#!/usr/bin/env bash
# Quick health probe of the running stack. Exits non-zero if any
# service is not healthy. Useful as a post-deploy sanity check and
# as the body for an outer monitoring loop.

set -euo pipefail

cd "$(dirname "$0")/.."

COMPOSE_FILE="compose/docker-compose.yml"
COMPOSE=(docker compose -f "$COMPOSE_FILE" --env-file .env --env-file secrets.env)

echo "─── compose ps ───"
"${COMPOSE[@]}" ps --format "table {{.Service}}\t{{.State}}\t{{.Status}}"

echo
echo "─── per-service health ───"

services=(postgres litellm open-webui n8n)
fail=0

for svc in "${services[@]}"; do
    health=$("${COMPOSE[@]}" ps "$svc" --format "{{.Health}}" 2>/dev/null || true)
    state=$("${COMPOSE[@]}" ps "$svc" --format "{{.State}}" 2>/dev/null || true)

    case "$health" in
        healthy)
            echo "✓ $svc"
            ;;
        "")
            if [[ "$state" == "running" ]]; then
                echo "✓ $svc  (running, no healthcheck declared)"
            else
                echo "✗ $svc  (state=$state)"
                fail=1
            fi
            ;;
        *)
            echo "✗ $svc  (health=$health, state=$state)"
            fail=1
            ;;
    esac
done

exit "$fail"
