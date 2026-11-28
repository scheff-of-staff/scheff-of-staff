#!/usr/bin/env bash
# Runs only on first init of the Postgres data volume (when $PGDATA is
# empty). The official postgres image executes *.sh and *.sql files in
# /docker-entrypoint-initdb.d alphabetically as the superuser.
#
# Creates per-service users and databases (least privilege) so each
# service has access to its own schema only.
#
# Constraint: per-service passwords MUST NOT contain a single quote (')
# — they're interpolated into SQL string literals here. The render
# pipeline (ansible-vault -> .env -> docker compose) does not escape.

set -euo pipefail

psql -v ON_ERROR_STOP=1 \
    --username "$POSTGRES_USER" \
    --dbname "$POSTGRES_DB" <<EOSQL
CREATE USER "$POSTGRES_OPENWEBUI_USER" WITH PASSWORD '$POSTGRES_OPENWEBUI_PASSWORD';
CREATE DATABASE "$POSTGRES_OPENWEBUI_DB" OWNER "$POSTGRES_OPENWEBUI_USER";

CREATE USER "$POSTGRES_LITELLM_USER" WITH PASSWORD '$POSTGRES_LITELLM_PASSWORD';
CREATE DATABASE "$POSTGRES_LITELLM_DB" OWNER "$POSTGRES_LITELLM_USER";

CREATE USER "$POSTGRES_N8N_USER" WITH PASSWORD '$POSTGRES_N8N_PASSWORD';
CREATE DATABASE "$POSTGRES_N8N_DB" OWNER "$POSTGRES_N8N_USER";
EOSQL
