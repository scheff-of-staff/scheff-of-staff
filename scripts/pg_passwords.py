#!/usr/bin/env python3
"""make pg-passwords: set each Postgres role's password to its value in
.env. Run on the server, from the scheff-of-staff folder, after a
rotation has rendered new passwords into .env.

The roles (the superuser and the Open WebUI, LiteLLM and n8n owners)
were created once, at first start, from .env (config/postgres/init); a
new value in .env never reaches them by itself. This sends ALTER ROLE
to psql inside the postgres container, over its local socket. Values
travel on stdin only, never on a command line, and are never printed.

  make pg-passwords                       set all four
  make pg-passwords ARGS=--dry-run        name the roles, change nothing
  make pg-passwords ARGS=--check-litellm  before rotating the LiteLLM
                                          master key: does LiteLLM's
                                          database hold anything
                                          encrypted with it?

Existing connections stay open; services pick the new passwords up
when they're recreated (make up and the profile targets).
"""
from __future__ import annotations

import re
import subprocess
import sys

COMPOSE = ["docker", "compose", "-f", "compose/docker-compose.yml", "--env-file", ".env"]
ROLE_RE = re.compile(r"^[a-z_][a-z0-9_]{0,62}$")
# (user variable, password variable); the superuser's name defaults to postgres.
PAIRS = [
    ("POSTGRES_SUPERUSER", "POSTGRES_SUPERUSER_PASSWORD"),
    ("POSTGRES_OPENWEBUI_USER", "POSTGRES_OPENWEBUI_PASSWORD"),
    ("POSTGRES_LITELLM_USER", "POSTGRES_LITELLM_PASSWORD"),
    ("POSTGRES_N8N_USER", "POSTGRES_N8N_PASSWORD"),
]
# LiteLLM tables whose rows can hold values encrypted with the salt key,
# which falls back to the master key when LITELLM_SALT_KEY is unset.
LITELLM_TABLES = [("models", "LiteLLM_ProxyModelTable", ""),
                  ("credentials", "LiteLLM_CredentialsTable", ""),
                  ("config", "LiteLLM_Config", " WHERE param_name = ''environment_variables''")]


class Refused(Exception):
    pass


def parse_env(text: str) -> dict[str, str]:
    out = {}
    for line in text.splitlines():
        m = re.match(r"^([A-Za-z_][A-Za-z0-9_]*)=(.*)$", line)
        if m:
            out[m.group(1)] = m.group(2).strip()
    return out


def roles(env: dict[str, str]) -> list[tuple[str, str]]:
    out = []
    for user_var, pw_var in PAIRS:
        role = env.get(user_var, "postgres" if user_var == "POSTGRES_SUPERUSER" else "")
        if not ROLE_RE.match(role):
            raise Refused(f"{user_var} isn't a plain role name")
        pw = env.get(pw_var, "")
        if not pw or "\x00" in pw or "\n" in pw:
            raise Refused(f"{pw_var} is empty or unusable in .env")
        out.append((role, pw))
    return out


def alter_sql(pairs: list[tuple[str, str]]) -> str:
    lines = [f"ALTER ROLE \"{role}\" WITH PASSWORD '{pw.replace(chr(39), chr(39) * 2)}';" for role, pw in pairs]
    return "\n".join(lines) + "\n"


def psql(env: dict[str, str], db: str = "postgres") -> list[str]:
    superuser = env.get("POSTGRES_SUPERUSER", "postgres")
    return COMPOSE + ["exec", "-T", "postgres", "psql", "-U", superuser, "-d", db,
                      "-v", "ON_ERROR_STOP=1", "-q", "-A", "-t"]


def docker_run(cmd: list[str], stdin: str = "") -> str:
    res = subprocess.run(cmd, input=stdin, text=True, capture_output=True)
    if res.returncode != 0:
        # psql echoes the failing statement on some errors; don't pass
        # its output on, it could hold a password.
        raise Refused(f"psql failed (exit {res.returncode}); check that the postgres container is running")
    return res.stdout


def set_passwords(env: dict[str, str], run=docker_run, dry_run: bool = False) -> int:
    pairs = roles(env)
    if dry_run:
        for role, _ in pairs:
            print(f"would set: {role}")
        return 0
    run(psql(env), stdin=alter_sql(pairs))
    for role, _ in pairs:
        print(f"✓ {role}: password set from .env")
    return 0


def check_litellm(env: dict[str, str], run=docker_run) -> int:
    db = env.get("POSTGRES_LITELLM_DB", "litellm")
    sql = "".join(
        f"SELECT '{label}' || '|' || CASE WHEN to_regclass('\"{table}\"') IS NULL THEN '-' "
        f"ELSE (xpath('/row/n/text()', query_to_xml('SELECT count(*) AS n FROM \"{table}\"{where}', false, true, '')))[1]::text END;\n"
        for label, table, where in LITELLM_TABLES)
    out = run(psql(env, db), stdin=sql)
    stored = 0
    for line in out.splitlines():
        label, _, n = line.strip().partition("|")
        if not label:
            continue
        shown = "no such table" if n == "-" else n
        print(f"{label}: {shown}")
        if n not in ("-", "0"):
            stored += int(n)
    if stored:
        print("Stop: LiteLLM stores models, credentials or environment variables in its database, encrypted with the "
              "master key (no LITELLM_SALT_KEY). Set LITELLM_SALT_KEY to the current master key "
              "before rotating it, or they can't be decrypted.")
        return 1
    print("Safe: nothing in LiteLLM's database is encrypted with the master key.")
    return 0


def main(argv: list[str]) -> int:
    try:
        env = parse_env(open(".env", encoding="utf-8").read())
    except OSError:
        print("No .env here: run this on the server, from the scheff-of-staff folder.")
        return 2
    try:
        if "--check-litellm" in argv:
            return check_litellm(env)
        return set_passwords(env, dry_run="--dry-run" in argv)
    except Refused as e:
        print(f"✗ {e}")
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
