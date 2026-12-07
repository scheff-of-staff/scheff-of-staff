"""make coder-task: a coding task for the coding agent from the server's
terminal (scripts/coder_task.py), until the dashboard's form (C2).

The script asks for a title, takes the request from an editor, a file or
stdin, proposes it through the service's POST /propose and approves it
only when the operator says so. It reaches the service on the stack
network from the host; the dashboard token travels in a header only,
never on a command line or in the output, and the request's text is
never printed."""
from __future__ import annotations

import importlib.util
import io
import json
import re
import subprocess
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
TOKEN = "dash-token-0123456789abcdef"
REQUEST = "Add a keyboard shortcut to collapse the current card, with a test."
NETWORKS = {"scheff-coder-net": {"IPAddress": "172.20.0.5"}, "scheff-net": {"IPAddress": "172.18.0.13"}}


@pytest.fixture(scope="module")
def ct():
    spec = importlib.util.spec_from_file_location("coder_task", ROOT / "scripts" / "coder_task.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["coder_task"] = mod
    spec.loader.exec_module(mod)
    return mod


def inspect_ok(cmd, **kw):
    assert cmd[:2] == ["docker", "inspect"] and cmd[-1] == "scheff-coder"
    return subprocess.CompletedProcess(cmd, 0, stdout=json.dumps(NETWORKS) + "\n", stderr="")


class FakeService:
    """Stands in for scheff-coder's API; records every call."""

    def __init__(self, sandbox="ok · engine 2.1.337 · 0/1 running", propose=None, approve=None):
        self.calls = []
        self.sandbox = sandbox
        self.propose = propose or (201, {"slug": "reader-collapse-shortcut", "coding_status": "proposed",
                                         "repo": "scheff-of-staff/scheff-reader", "base": "main",
                                         "budget_usd": 5, "time_limit_min": 60})
        self.approve = approve or (200, {"slug": "reader-collapse-shortcut", "coding_status": "approved", "queued": True})

    def __call__(self, method, url, headers, body):
        self.calls.append((method, url, dict(headers), body))
        if url.endswith("/healthz"):
            return 200, {"ok": True, "repos": 1, "sandbox": self.sandbox}
        if headers.get("X-Coder-Token") != TOKEN:
            return 401, {"error": "unauthorized"}
        if url.endswith("/propose"):
            return self.propose
        if url.endswith("/approve"):
            return self.approve
        return 404, {"error": "not found"}

    def posted(self, path):
        return [json.loads(b) for m, u, h, b in self.calls if m == "POST" and u.endswith(path)]


def config(tmp_path, repos=None):
    p = tmp_path / "coder.json"
    p.write_text(json.dumps({"repos": repos if repos is not None else [{"name": "scheff-of-staff/scheff-reader", "base": "main", "check": ["make check"]}],
                             "default_budget_usd": 5, "budget_ceiling_usd": 10,
                             "default_time_limit_min": 60, "max_time_limit_min": 120}))
    return p


class TTY(io.StringIO):
    def isatty(self):
        return True


def go(ct, tmp_path, *, opts=None, svc=None, answers=(), stdin=None, edit=None, cfg=None):
    """Runs the script's flow with every outside dependency replaced."""
    svc = svc or FakeService()
    answers = list(answers)
    lines = []
    o = ct.Options(**(opts or {}))
    rc = ct.run(o, env={"CODER_DASHBOARD_TOKEN": TOKEN, "CODER_TOKEN": "service-token"},
                run=inspect_ok, http=svc, ask=lambda q: answers.pop(0),
                edit=edit or (lambda repo: REQUEST), stdin=stdin if stdin is not None else TTY(""),
                out=lines.append, config_path=cfg or config(tmp_path))
    return rc, svc, "\n".join(map(str, lines))


def test_the_service_address_comes_from_the_stack_network(ct):
    assert ct.service_url(inspect_ok) == "http://172.18.0.13:8080"

    def stopped(cmd, **kw):
        return subprocess.CompletedProcess(cmd, 1, stdout="", stderr="Error: No such object: scheff-coder\n")
    with pytest.raises(ct.Refused) as e:
        ct.service_url(stopped)
    assert "make coding-up" in str(e.value)

    def odd(cmd, **kw):
        return subprocess.CompletedProcess(cmd, 0, stdout=json.dumps({"scheff-net": {"IPAddress": "evil.example"}}), stderr="")
    with pytest.raises(ct.Refused):
        ct.service_url(odd)


def test_the_token_is_the_dashboard_s(ct):
    assert ct.token({"CODER_DASHBOARD_TOKEN": TOKEN, "CODER_TOKEN": "x"}) == TOKEN
    with pytest.raises(ct.Refused) as e:
        ct.token({"CODER_TOKEN": "x", "CODER_DASHBOARD_TOKEN": ""})
    assert "CODER_DASHBOARD_TOKEN" in str(e.value) and "secrets-fill" in str(e.value)


def test_the_request_is_checked_before_it_is_sent(ct):
    assert ct.check_request("  " + REQUEST + "\n\n") == REQUEST
    for bad in ("", "too short", "x" * 4001, "fine text that is long enough\n## Log\nmore", "nul\x00 in a long enough request"):
        with pytest.raises(ct.Refused):
            ct.check_request(bad)
    assert len(ct.check_request("é" * 2000)) == 2000, "4000 bytes is the service's limit"
    with pytest.raises(ct.Refused):
        ct.check_request("é" * 2001)


def test_the_editor_template_is_dropped(ct):
    text = "My request, long enough to send.\n\n" + ct.SCISSORS + "\nanything below\n"
    assert ct.strip_template(text) == "My request, long enough to send."
    assert ct.strip_template(ct.template("acme/repo")).strip() == "", "saving the untouched template cancels"


def test_the_repository(ct, tmp_path):
    one = {"repos": [{"name": "acme/a", "base": "main"}]}
    assert ct.pick_repo(one, "", ask=None, out=print) == "acme/a"
    two = {"repos": [{"name": "acme/a", "base": "main"}, {"name": "acme/b", "base": "dev"}]}
    assert ct.pick_repo(two, "acme/b", ask=None, out=print) == "acme/b"
    assert ct.pick_repo(two, "", ask=lambda q: "2", out=lambda *a: None) == "acme/b"
    with pytest.raises(ct.Refused):
        ct.pick_repo(two, "acme/c", ask=None, out=print)
    with pytest.raises(ct.Refused):
        ct.pick_repo(two, "", ask=None, out=print)
    with pytest.raises(ct.Refused) as e:
        ct.pick_repo({"repos": []}, "", ask=None, out=print)
    assert "scheff_coder_repos" in str(e.value)


def test_propose_then_approve(ct, tmp_path):
    rc, svc, text = go(ct, tmp_path, answers=["Reader: collapse shortcut", "y"])
    assert rc == 0, text
    (body,) = svc.posted("/propose")
    assert body == {"title": "Reader: collapse shortcut", "repo": "scheff-of-staff/scheff-reader", "prompt": REQUEST}
    assert svc.posted("/approve") == [{"slug": "reader-collapse-shortcut"}]
    assert "reader-collapse-shortcut" in text and "make coding-logs" in text
    assert "04_Projects/reader-collapse-shortcut/coding/summary.md" in text


def test_left_proposed_unless_the_operator_says_yes(ct, tmp_path):
    rc, svc, text = go(ct, tmp_path, answers=["Reader: collapse shortcut", ""])
    assert rc == 0
    assert svc.posted("/approve") == []
    assert "make coder-task APPROVE=reader-collapse-shortcut" in text


def test_settings_from_make_variables(ct, tmp_path, ):
    req = tmp_path / "req.md"
    req.write_text(REQUEST)
    rc, svc, text = go(ct, tmp_path, opts={"title": "T one", "base": "dev", "budget": "1.5", "minutes": "20",
                                           "file": str(req), "slug": "t-one", "yes": True})
    assert rc == 0, text
    (body,) = svc.posted("/propose")
    assert body == {"title": "T one", "repo": "scheff-of-staff/scheff-reader", "prompt": REQUEST, "base": "dev",
                    "budget_usd": 1.5, "time_limit_min": 20, "slug": "t-one"}
    assert len(svc.posted("/approve")) == 1, "YES=1 approves without asking"
    for bad in ({"budget": "lots"}, {"budget": "-1"}, {"minutes": "1.5"}, {"minutes": "0"}):
        with pytest.raises(ct.Refused):
            go(ct, tmp_path, opts={"title": "T", **bad})


def test_piped_request_needs_a_title_and_never_asks(ct, tmp_path):
    with pytest.raises(ct.Refused) as e:
        go(ct, tmp_path, stdin=io.StringIO(REQUEST))
    assert "TITLE" in str(e.value)
    rc, svc, text = go(ct, tmp_path, opts={"title": "Piped"}, stdin=io.StringIO(REQUEST))
    assert rc == 0
    assert svc.posted("/propose")[0]["prompt"] == REQUEST
    assert svc.posted("/approve") == [], "no terminal to ask on: left proposed"


def test_an_empty_editor_cancels(ct, tmp_path):
    rc, svc, text = go(ct, tmp_path, answers=["A title"], edit=lambda repo: "")
    assert rc == 1 and svc.posted("/propose") == []
    assert "nothing was proposed" in text.lower()


def test_approve_a_proposed_task(ct, tmp_path):
    rc, svc, text = go(ct, tmp_path, opts={"approve": "reader-collapse-shortcut"})
    assert rc == 0 and svc.posted("/propose") == []
    assert svc.posted("/approve") == [{"slug": "reader-collapse-shortcut"}]
    with pytest.raises(ct.Refused):
        go(ct, tmp_path, opts={"approve": "../etc"})


def test_the_service_s_refusal_is_shown(ct, tmp_path):
    svc = FakeService(propose=(400, {"error": "budget_usd must be between 0 and 10"}))
    with pytest.raises(ct.Refused) as e:
        go(ct, tmp_path, svc=svc, answers=["T"], opts={"budget": "50"})
    assert "between 0 and 10" in str(e.value)
    svc = FakeService(approve=(409, {"error": "project is approved, not proposed"}))
    with pytest.raises(ct.Refused) as e:
        go(ct, tmp_path, svc=svc, opts={"approve": "x"})
    assert "not proposed" in str(e.value)


def test_runs_off_is_said_up_front(ct, tmp_path):
    rc, svc, text = go(ct, tmp_path, svc=FakeService(sandbox="unconfigured"), answers=["T", ""])
    assert rc == 0
    assert "runs are off" in text.lower() and "make coding-logs" in text


def test_secrets_and_the_request_stay_out_of_sight(ct, tmp_path):
    seen_cmds = []

    def run(cmd, **kw):
        seen_cmds.append(cmd)
        return inspect_ok(cmd, **kw)
    lines = []
    svc = FakeService()
    ct.run(ct.Options(), env={"CODER_DASHBOARD_TOKEN": TOKEN}, run=run, http=svc,
           ask=lambda q, it=iter(["T", "y"]): next(it), edit=lambda repo: REQUEST, stdin=TTY(""),
           out=lines.append, config_path=config(tmp_path))
    text = "\n".join(map(str, lines))
    assert TOKEN not in text and REQUEST not in text
    assert all(TOKEN not in " ".join(c) for c in seen_cmds), "the token is never on a command line"
    for method, url, headers, body in svc.calls:
        assert TOKEN not in url
        if not url.endswith("/healthz"):
            assert headers["X-Coder-Token"] == TOKEN


def test_the_editor_runs_on_a_private_temp_file(ct, monkeypatch):
    seen = {}

    def run(cmd, **kw):
        path = Path(cmd[-1])
        seen["cmd"], seen["mode"], seen["dir_mode"] = cmd, path.stat().st_mode & 0o777, path.parent.stat().st_mode & 0o777
        seen["template"] = path.read_text()
        path.write_text(REQUEST + "\n\n" + path.read_text())
        seen["path"] = path
        return subprocess.CompletedProcess(cmd, 0)
    text = ct.edit_request("acme/repo", env={"EDITOR": "nano -R"}, run=run)
    assert text.strip().startswith(REQUEST)
    assert seen["cmd"][:2] == ["nano", "-R"]
    assert seen["mode"] == 0o600 and seen["dir_mode"] == 0o700
    assert "acme/repo" in seen["template"]
    assert not seen["path"].exists() and not seen["path"].parent.exists(), "the request's text doesn't stay on disk"


def test_make_target(ct):
    mk = (ROOT / "Makefile").read_text()
    m = re.search(r"^coder-task:\n\t@python3 scripts/coder_task\.py(.*)$", mk, re.M)
    assert m, "coder-task runs scripts/coder_task.py"
    recipe = m.group(1)
    for var in ("TITLE", "REPO", "BASE", "BUDGET", "MINUTES", "FILE", "SLUG", "YES", "APPROVE"):
        assert f"$(if $({var})," in recipe, var
    assert '"$(TITLE)"' not in recipe, "values reach the script through the environment, not re-quoted by make"
    so = re.search(r"^SERVER_ONLY\s*:=\s*((?:.*\\\n)*.*)$", mk, re.M).group(1).replace("\\\n", " ").split()
    assert "coder-task" in so, "it talks to the running stack: server only"
