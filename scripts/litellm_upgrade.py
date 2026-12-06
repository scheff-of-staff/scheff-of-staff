#!/usr/bin/env python3
"""make litellm-upgrade: move LiteLLM from 1.59 to the 1.108 LTS line.

1.108 can't migrate a database that 1.59 created (it refuses to baseline
it, and a stepping-stone release left it half-migrated in testing), so
LiteLLM starts on a fresh database instead. What the old one held is
either in config (the models) or recreated here (the services' own
virtual keys); its spend history stays in the old database.

Run on the server, in the scheff-of-staff folder, after the `make deploy`
that pinned the new image:

  1. dump the old database to backups/litellm-1.59-final.dump (pg_dump
     custom format, which the 14-day backup pruning leaves alone);
  2. stop LiteLLM;
  3. rename the old database to <name>_v1_59 (kept for a rollback) and
     create an empty one under the old name, so nothing else changes;
  4. start LiteLLM on it (it applies its migrations);
  5. register the services' own keys again (scripts/litellm_keys.py).

LiteLLM is down for about a minute. `make litellm-upgrade ARGS=--rollback`
puts the old database back under its name (the new one is kept, renamed);
pin the old image again and `make up` (docs/runbook.md, LiteLLM).

Values travel only through the compose environment: no password or key is
on a command line or printed. Standard library only.
"""
from __future__ import annotations

import datetime
import importlib.util
import os
import re
import subprocess
import sys
from pathlib import Path
from typing import Callable

ROOT = Path(__file__).resolve().parent.parent
BACKUPS = ROOT / "backups"
OLD_SUFFIX = "_v1_59"
NEW_IMAGE = re.compile(r"litellm-database:v1\.108\.\d+-lts")
NAME = re.compile(r"[a-z_][a-z0-9_]{0,62}")


class Refused(Exception):
    pass


def _load(name: str):
    if name not in sys.modules:
        spec = importlib.util.spec_from_file_location(name, ROOT / "scripts" / f"{name}.py")
        mod = importlib.util.module_from_spec(spec)
        sys.modules[name] = mod
        spec.loader.exec_module(mod)
    return sys.modules[name]


stack_env = _load("stack_env")
COMPOSE = stack_env.COMPOSE


def _names(env: dict) -> tuple[str, str, str]:
    su = env.get("POSTGRES_SUPERUSER") or "postgres"
    db = env.get("POSTGRES_LITELLM_DB") or "litellm"
    owner = env.get("POSTGRES_LITELLM_USER") or "litellm"
    for n in (su, db, owner):
        if not NAME.fullmatch(n):
            raise Refused(f"{n!r} isn't a plain Postgres name")
    return su, db, owner


def _psql(su: str, *extra: str) -> list[str]:
    return COMPOSE + ["exec", "-T", "postgres", "psql", "-U", su, "-d", "postgres", "-v", "ON_ERROR_STOP=1", *extra]


def db_exists(run, su: str, name: str) -> bool:
    rc, out = run(_psql(su, "-tAc", f"select 1 from pg_database where datname = '{name}'"))
    if rc != 0:
        raise Refused("couldn't ask Postgres which databases exist (is the stack up?)")
    return out.strip() == "1"


def _check_image(run) -> None:
    rc, out = run(COMPOSE + ["config", "--images"])
    if rc != 0 or not NEW_IMAGE.search(out):
        raise Refused("the compose file doesn't pin LiteLLM 1.108 yet: make deploy from the controller first")


def upgrade_steps(env: dict, run, backups: Path) -> list[tuple[str, object]]:
    su, db, owner = _names(env)
    _check_image(run)
    if db_exists(run, su, db + OLD_SUFFIX):
        raise Refused(f"{db + OLD_SUFFIX} exists already: the upgrade has run (ARGS=--rollback undoes it)")
    return [
        ("dump", {"argv": COMPOSE + ["exec", "-T", "postgres", "pg_dump", "-Fc", "-U", owner, "-d", db],
                  "file": backups / "litellm-1.59-final.dump"}),
        ("stop", COMPOSE + ["stop", "litellm"]),
        ("sql", f'ALTER DATABASE "{db}" RENAME TO "{db + OLD_SUFFIX}";\nCREATE DATABASE "{db}" OWNER "{owner}";\n'),
        ("start", COMPOSE + ["up", "-d", "--wait", "--wait-timeout", "300", "litellm"]),
        ("keys", None),
    ]


def rollback_steps(env: dict, run, stamp: str) -> list[tuple[str, object]]:
    su, db, _ = _names(env)
    if not db_exists(run, su, db + OLD_SUFFIX):
        raise Refused(f"there's no {db + OLD_SUFFIX} to go back to")
    return [
        ("stop", COMPOSE + ["stop", "litellm"]),
        ("sql", f'ALTER DATABASE "{db}" RENAME TO "{db}_v1_108_{stamp}";\n'
                f'ALTER DATABASE "{db + OLD_SUFFIX}" RENAME TO "{db}";\n'),
    ]


def _execute(steps, env: dict, run, register: Callable[[dict], int]) -> int:
    su, _, _ = _names(env)
    for kind, what in steps:
        if kind == "dump":
            what["file"].parent.mkdir(parents=True, exist_ok=True)
            rc, data = run(what["argv"], binary=True)
            if rc != 0 or not data:
                print("✗ the dump failed; nothing else was done")
                return 1
            fd = os.open(what["file"], os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
            with os.fdopen(fd, "wb") as f:
                f.write(data)
            print(f"✓ dumped the old database to {what['file'].relative_to(ROOT) if what['file'].is_relative_to(ROOT) else what['file']}")
        elif kind == "sql":
            rc, _ = run(_psql(su), stdin=what)
            if rc != 0:
                print("✗ renaming the databases failed (see above); LiteLLM is stopped: make up restarts it")
                return 1
            print("✓ databases renamed")
        elif kind == "keys":
            if register(env) != 0:
                return 1
        else:
            rc, _ = run(what)
            if rc != 0:
                print(f"✗ {kind} failed")
                return 1
            print(f"✓ LiteLLM {'stopped' if kind == 'stop' else 'started and healthy'}")
    return 0


def run_upgrade(env: dict, run, backups: Path, register, confirm) -> int:
    steps = upgrade_steps(env, run, backups)
    if not confirm("This stops LiteLLM for about a minute and starts it on a fresh database. Go ahead?"):
        print("Nothing changed.")
        return 1
    rc = _execute(steps, env, run, register)
    if rc == 0:
        print("✓ upgraded. The old database is kept as "
              f"{_names(env)[1] + OLD_SUFFIX}; ARGS=--rollback puts it back.")
    return rc


def _run(argv: list[str], stdin: str | None = None, binary: bool = False):
    r = subprocess.run(argv, cwd=ROOT, input=stdin if not binary else None,
                       capture_output=True, text=not binary)
    if r.returncode != 0 and r.stderr:
        err = r.stderr if isinstance(r.stderr, str) else r.stderr.decode(errors="replace")
        print(err.strip().splitlines()[-1] if err.strip() else "", file=sys.stderr)
    return r.returncode, r.stdout


def _confirm(question: str) -> bool:
    return sys.stdin.isatty() and input(f"{question} [y/N] ").strip().lower() in ("y", "yes")


def main(argv: list[str]) -> int:
    try:
        env = stack_env.load(ROOT)
        if argv == ["--rollback"]:
            stamp = datetime.datetime.now().strftime("%Y%m%d%H%M")
            steps = rollback_steps(env, _run, stamp)
            if not _confirm("This stops LiteLLM and puts the 1.59 database back under its name. Go ahead?"):
                print("Nothing changed.")
                return 1
            rc = _execute(steps, env, _run, lambda e: 0)
            if rc == 0:
                print("✓ the 1.59 database is back. Pin the 1.59 image again (revert the upgrade), make deploy, then make up.")
            return rc
        if argv:
            print(__doc__, file=sys.stderr)
            return 2
        return run_upgrade(env, _run, BACKUPS, _load("litellm_keys").register, _confirm)
    except (Refused, stack_env.Missing) as e:
        print(f"✗ {e}")
        return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
