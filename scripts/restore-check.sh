#!/usr/bin/env bash
# Validates that the latest Postgres dumps restore cleanly into a fresh
# throwaway container. Required by CONTRIBUTING.md "Backup tests" — a
# backup you cannot restore is not a backup.
#
# Run via `make restore-check`. Does not touch the live stack.

set -euo pipefail

cd "$(dirname "$0")/.."

BACKUP_DIR="backups/postgres"
DBS=(openwebui litellm n8n)

if [[ ! -d "$BACKUP_DIR" ]]; then
    echo "✗ no postgres backups at $BACKUP_DIR"
    exit 1
fi

# Generate a throwaway password — never persisted, container lives <1m.
TEMP_PWD=$(LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c 32)
CONTAINER="scheff-restore-check-$$"

cleanup() {
    docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "─── starting throwaway postgres ($CONTAINER) ───"
docker run --rm -d \
    --name "$CONTAINER" \
    -e POSTGRES_PASSWORD="$TEMP_PWD" \
    postgres:16-alpine >/dev/null

for _ in $(seq 1 30); do
    if docker exec "$CONTAINER" pg_isready -U postgres -q; then break; fi
    sleep 1
done

fail=0

for db in "${DBS[@]}"; do
    dump=$(find "$BACKUP_DIR" -maxdepth 1 -name "${db}-*.sql.gz" -print \
        | sort | tail -1 || true)
    if [[ -z "$dump" ]]; then
        echo "✗ $db: no dump found"
        fail=1
        continue
    fi

    target="${db}_restore_test"
    echo "─── restoring $db from $(basename "$dump") ───"
    docker exec "$CONTAINER" psql -U postgres -c "DROP DATABASE IF EXISTS \"$target\";" >/dev/null
    docker exec "$CONTAINER" psql -U postgres -c "CREATE DATABASE \"$target\";" >/dev/null

    if gunzip -c "$dump" | docker exec -i "$CONTAINER" psql -U postgres -d "$target" >/dev/null 2>&1; then
        count=$(docker exec "$CONTAINER" psql -U postgres -d "$target" \
            -tAc "SELECT count(*) FROM information_schema.tables WHERE table_schema='public';")
        echo "✓ $db: restored, ${count} tables in public schema"
    else
        echo "✗ $db: restore failed"
        fail=1
    fi
done

if [[ $fail -ne 0 ]]; then
    echo "restore-check: one or more restores failed"
    exit 1
fi
echo "restore-check: ok"
