"""scripts/litellm_env_login.py: `make litellm-env-login ARGS=off|on|status`
turns LiteLLM's shared admin sign-in (UI_USERNAME/UI_PASSWORD) off or back
on for this install. The setting lives in LiteLLM's database, not in the
shared config.yaml, so a new install can still sign in the first time.
Turning it off is refused unless a personal admin account exists."""
from __future__ import annotations

import importlib.util
import json
import pathlib
import sys

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]


@pytest.fixture(scope="module")
def el():
    spec = importlib.util.spec_from_file_location("litellm_env_login", ROOT / "scripts" / "litellm_env_login.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["litellm_env_login"] = mod
    spec.loader.exec_module(mod)
    return mod


def fake(result):
    calls = []

    def run(argv, stdin=""):
        calls.append((argv, stdin))
        return json.dumps(result)

    return run, calls


def test_off_sets_the_database_setting_when_a_personal_admin_exists(el, capsys):
    run, calls = fake({"ok": True, "admins": 1, "disabled": True})
    assert el.apply("off", run) == 0
    (argv, stdin), = calls
    assert argv[-5:] == ["exec", "-T", "litellm", "python3", "-"]
    assert '"off"' in stdin and "/config/field/update" in stdin and "disable_env_credential_login" in stdin
    assert "/user/list" in stdin and "default_user_id" in stdin
    out = capsys.readouterr().out
    assert "off" in out and "✓" in out


def test_off_is_refused_without_a_personal_admin(el, capsys):
    run, _ = fake({"ok": False, "admins": 0, "error": "no personal admin"})
    assert el.apply("off", run) == 1
    out = capsys.readouterr().out
    assert "✗" in out and "Admin (All Permissions)" in out


def test_on_removes_the_database_setting(el):
    run, calls = fake({"ok": True, "disabled": False})
    assert el.apply("on", run) == 0
    assert "/config/field/delete" in calls[0][1]


def test_status_reads_it(el, capsys):
    run, calls = fake({"ok": True, "disabled": True, "source": "db", "admins": 2})
    assert el.apply("status", run) == 0
    assert "/config/field/info" in calls[0][1]
    out = capsys.readouterr().out
    assert "off" in out and "2" in out


def test_unknown_argument(el, capsys):
    assert el.main(["sideways"]) == 1
    assert "off, on or status" in capsys.readouterr().out


def test_the_shared_config_leaves_it_alone():
    """In config.yaml the setting would apply to every install (locking a
    new one out) and LiteLLM would refuse to change it from the database."""
    assert "disable_env_credential_login" not in (ROOT / "config" / "litellm" / "config.yaml").read_text()


def test_make_target_runs_on_the_server():
    mk = (ROOT / "Makefile").read_text()
    assert "litellm-env-login:" in mk
    server_only = mk[mk.index("SERVER_ONLY :="):mk.index(".PHONY: on-server")]
    assert "litellm-env-login" in server_only
