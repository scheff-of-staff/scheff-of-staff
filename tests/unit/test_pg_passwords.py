"""make pg-passwords: set each Postgres role's password to the value in
.env, after a rotation.

2026-12-05: make vault-check found eight secrets sharing one value,
including all four Postgres passwords. The roles were created once, at
first start, from .env; a new value in .env alone never reaches them.
Values must go to psql on stdin, never on a command line, and never be
printed.
"""
from __future__ import annotations

import importlib.util
import pathlib

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]

ENV = """\
TZ=UTC
POSTGRES_SUPERUSER=postgres
POSTGRES_SUPERUSER_PASSWORD=super-secret-value-0001
POSTGRES_OPENWEBUI_USER=openwebui
POSTGRES_OPENWEBUI_PASSWORD=it's-quoted-0002
POSTGRES_LITELLM_USER=litellm
POSTGRES_LITELLM_PASSWORD=litellm-secret-0003
POSTGRES_N8N_USER=n8n
POSTGRES_N8N_PASSWORD=n8n-secret-0004
"""
VALUES = ["super-secret-value-0001", "it's-quoted-0002", "litellm-secret-0003", "n8n-secret-0004"]


@pytest.fixture(scope="module")
def pg():
    spec = importlib.util.spec_from_file_location("pg_passwords", ROOT / "scripts" / "pg_passwords.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


class FakeRun:
    """Records each command and its stdin instead of running docker."""

    def __init__(self, stdout=""):
        self.calls = []
        self.stdout = stdout

    def __call__(self, cmd, stdin=""):
        self.calls.append((cmd, stdin))
        return self.stdout


def test_roles_come_from_env(pg):
    roles = pg.roles(pg.parse_env(ENV))
    assert [r for r, _ in roles] == ["postgres", "openwebui", "litellm", "n8n"]


def test_sql_quotes_the_password(pg):
    sql = pg.alter_sql([("openwebui", "it's-quoted-0002")])
    assert "ALTER ROLE \"openwebui\" WITH PASSWORD 'it''s-quoted-0002';" in sql


@pytest.mark.parametrize("bad", ["drop table x", "a;b", "Robert'); --", ""])
def test_bad_role_names_are_refused(pg, bad):
    env = ENV.replace("POSTGRES_N8N_USER=n8n", f"POSTGRES_N8N_USER={bad}")
    with pytest.raises(pg.Refused):
        pg.roles(pg.parse_env(env))


def test_missing_password_is_refused(pg):
    env = ENV.replace("POSTGRES_LITELLM_PASSWORD=litellm-secret-0003", "POSTGRES_LITELLM_PASSWORD=")
    with pytest.raises(pg.Refused):
        pg.roles(pg.parse_env(env))


def test_values_go_on_stdin_never_argv_and_are_never_printed(pg, capsys):
    run = FakeRun()
    assert pg.set_passwords(pg.parse_env(ENV), run) == 0
    assert len(run.calls) == 1
    cmd, stdin = run.calls[0]
    for v in VALUES:
        assert not any(v in part for part in cmd), "a password reached the command line"
    assert "ALTER ROLE \"postgres\"" in stdin and "ALTER ROLE \"n8n\"" in stdin
    out = capsys.readouterr().out
    for v in VALUES:
        assert v not in out and v.replace("'", "''") not in out
    for role in ("postgres", "openwebui", "litellm", "n8n"):
        assert role in out


def test_dry_run_runs_nothing(pg, capsys):
    run = FakeRun()
    assert pg.set_passwords(pg.parse_env(ENV), run, dry_run=True) == 0
    assert run.calls == []
    assert "would set" in capsys.readouterr().out


def test_litellm_preflight_reports_counts(pg, capsys):
    run = FakeRun(stdout="models|0\ncredentials|2\nconfig|-\n")
    assert pg.check_litellm(pg.parse_env(ENV), run) == 1
    out = capsys.readouterr().out
    assert "credentials: 2" in out and "stop" in out.lower()


def test_litellm_preflight_clear(pg, capsys):
    run = FakeRun(stdout="models|0\ncredentials|-\nconfig|-\n")
    assert pg.check_litellm(pg.parse_env(ENV), run) == 0
    assert "safe" in capsys.readouterr().out.lower()
