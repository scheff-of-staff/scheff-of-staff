#!/usr/bin/env bash
# Scripted backup of Scheff of Staff service data and vault.
#
# Run via `make backup` or the scheff-backup.service systemd unit
# (which sets WorkingDirectory and User correctly). Output lands under
# ./backups/{postgres,data,vault,secrets}/ as date-stamped files. Retention:
# files older than $RETENTION_DAYS are pruned at the end of each run.
#
# All output is plain text — no prompt or response content (docs/security.md, Logging).
# systemd appends stdout/stderr to logs/backup.log per scheff-backup.service.

set -euo pipefail

cd "$(dirname "$0")/.."

COMPOSE_FILE="compose/docker-compose.yml"
ENV_FILES=(--env-file .env --env-file secrets.env)  # settings, then secrets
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
    docker compose -f "$COMPOSE_FILE" "${ENV_FILES[@]}" exec -T postgres \
        sh -c "pg_dump -U \"\$$user_var\" -d \"$db\" --no-owner --no-acl" \
        | gzip -c > "$out"
done

# ─── Service data directories ─────────────────────────────────────────
for svc in open-webui n8n coder-service; do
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

# ─── Secrets store ────────────────────────────────────────────────────
# The encrypted store and the recovery key's public half (docs/secrets.md,
# S2). Its folder is root-only, so the copy goes through the deploy
# user's passwordless sudo. The sealed server key stays out on purpose:
# opening a backup takes the recovery key.
secrets_ok=1
if ! sudo -n true 2>/dev/null; then
    log "✗ secrets store not copied: sudo here needs a password"
    secrets_ok=0
elif sudo -n test -f secrets/store.age; then
    mkdir -p "$BACKUP_ROOT/secrets"
    for pair in "secrets/store.age:store-${DATE}.age" "secrets/recovery.pub:recovery-${DATE}.pub"; do
        src="${pair%%:*}"
        out="$BACKUP_ROOT/secrets/${pair#*:}"
        log "copy $src -> $out"
        sudo -n install -m 0600 -o "$(id -u)" -g "$(id -g)" "$src" "$out" || secrets_ok=0
    done
else
    log "skip secrets/store.age (no store yet)"
fi

# ─── Retention prune ──────────────────────────────────────────────────
log "pruning backups older than $RETENTION_DAYS days"
find "$BACKUP_ROOT" -type f \
    \( -name '*.sql.gz' -o -name '*.tar.gz' -o -name '*.age' -o -name '*.pub' \) \
    -mtime +"$RETENTION_DAYS" -print -delete

if [[ $secrets_ok -eq 0 ]]; then
    log "backup finished, but the secrets store wasn't copied (see above)"
    exit 1
fi
log "backup complete"
