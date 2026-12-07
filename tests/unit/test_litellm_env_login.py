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


def run_program(el, action, users, monkeypatch, capsys):
    """Runs the in-container program with LiteLLM's answers faked."""
    import io
    import urllib.request

    answers = {"/user/list": {"users": users},
               "/config/field/info": {"field_value": True, "source": "db"}}

    class Resp(io.BytesIO):
        status = 200

        def __enter__(self):
            return self

        def __exit__(self, *a):
            return False

    def urlopen(req, timeout=0):
        path = req.full_url.replace("http://127.0.0.1:4000", "").split("?")[0]
        return Resp(json.dumps(answers.get(path, {})).encode())

    monkeypatch.setattr(urllib.request, "urlopen", urlopen)
    monkeypatch.setenv("LITELLM_MASTER_KEY", "test")
    with pytest.raises(SystemExit):
        exec(compile(el.program(action), "program", "exec"), {})
    return json.loads(capsys.readouterr().out.strip().splitlines()[-1])


def test_program_lists_the_admins_it_counts(el, monkeypatch, capsys):
    users = [
        {"user_id": "default_user_id", "user_email": None, "user_role": "proxy_admin"},
        {"user_id": "u-1", "user_email": "one@example.org", "user_role": "proxy_admin", "created_at": "2026-12-06T22:10:00Z"},
        {"user_id": "u-2", "user_email": "", "user_role": "proxy_admin"},
        {"user_id": "u-3", "user_email": "three@example.org", "user_role": "internal_user"},
    ]
    r = run_program(el, "status", users, monkeypatch, capsys)
    assert r["admins"] == 1
    assert r["admin_list"] == [{"id": "u-1", "email": "one@example.org", "created": "2026-12-06"}]


def test_status_prints_each_counted_admin(el, capsys):
    run, _ = fake({"ok": True, "disabled": True, "source": "db", "admins": 2,
                   "admin_list": [{"id": "u-1", "email": "one@example.org", "created": "2026-12-06"},
                                  {"id": "u-2", "email": "two@example.org", "created": ""}]})
    assert el.apply("status", run) == 0
    out = capsys.readouterr().out
    assert "personal admin accounts: 2" in out
    assert "u-1  one@example.org  created 2026-12-06" in out
    assert "u-2  two@example.org" in out


def test_printed_admin_fields_lose_control_characters(el, capsys):
    run, _ = fake({"ok": True, "disabled": False, "admins": 1,
                   "admin_list": [{"id": "u-1\x1b[2J", "email": "a@example.org\r\nfake line", "created": ""}]})
    assert el.apply("status", run) == 0
    out = capsys.readouterr().out
    assert "\x1b" not in out and "\r" not in out
    assert "fake line" in out.splitlines()[-1]
