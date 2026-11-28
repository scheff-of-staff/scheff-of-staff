#!/usr/bin/env bash
# Scripted backup of Scheff of Staff service data and vault.
#
# Run via `make backup` or the scheff-backup.service systemd unit
# (which sets WorkingDirectory and User correctly). Output lands under
# ./backups/{postgres,data,vault}/ as date-stamped files. Retention:
# files older than $RETENTION_DAYS are pruned at the end of each run.
#
# All output is plain text — no prompt or response content (docs/security.md, Logging).
# systemd appends stdout/stderr to logs/backup.log per scheff-backup.service.

set -euo pipefail

cd "$(dirname "$0")/.."

COMPOSE_FILE="compose/docker-compose.yml"
ENV_FILE=".env"
BACKUP_ROOT="backups"
RETENTION_DAYS=14
DATE=$(date +%Y-%m-%d)

log() { printf '[%s] %s\n' "$(date -Iseconds)" "$*"; }

mkdir -p "$BACKUP_ROOT/postgres" "$BACKUP_ROOT/data" "$BACKUP_ROOT/vault"

log "backup starting"

# ─── Postgres dumps ───────────────────────────────────────────────────
# Each pair is "db_name:user_env_var". The container has these env vars
# from compose, so we reference them inside the sh -c.
PG_DUMPS=(
    "openwebui:POSTGRES_OPENWEBUI_USER"
    "litellm:POSTGRES_LITELLM_USER"
    "n8n:POSTGRES_N8N_USER"
)

for pair in "${PG_DUMPS[@]}"; do
    db="${pair%:*}"
    user_var="${pair#*:}"
    out="$BACKUP_ROOT/postgres/${db}-${DATE}.sql.gz"
    log "pg_dump $db -> $out"
    docker compose -f "$COMPOSE_FILE" --env-file "$ENV_FILE" exec -T postgres \
        sh -c "pg_dump -U \"\$$user_var\" -d \"$db\" --no-owner --no-acl" \
        | gzip -c > "$out"
done

# ─── Service data directories ─────────────────────────────────────────
for svc in open-webui n8n; do
    if [[ ! -d "data/$svc" ]]; then
        log "skip data/$svc (does not exist)"
        continue
    fi
    out="$BACKUP_ROOT/data/${svc}-${DATE}.tar.gz"
    log "tar data/$svc -> $out"
    tar -czf "$out" -C data "$svc"
done

# ─── Vault ────────────────────────────────────────────────────────────
if [[ -d vault/ScheffVault ]]; then
    out="$BACKUP_ROOT/vault/ScheffVault-${DATE}.tar.gz"
    log "tar vault/ScheffVault -> $out"
    tar -czf "$out" -C vault ScheffVault
else
    log "skip vault/ScheffVault (does not exist)"
fi

# ─── Retention prune ──────────────────────────────────────────────────
log "pruning backups older than $RETENTION_DAYS days"
find "$BACKUP_ROOT" -type f \
    \( -name '*.sql.gz' -o -name '*.tar.gz' \) \
    -mtime +"$RETENTION_DAYS" -print -delete

log "backup complete"
