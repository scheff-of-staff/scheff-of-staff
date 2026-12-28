"""make litellm-keys: the dashboard's own gateway keys.

2026-12-27: the dashboard embedded search queries and read the usage
pages with the gateway's master key, which can create and delete keys
and users. It now has two keys of its own, each held to what it does:

  - scheff-dashboard-search (SPA_LITELLM_KEY): embeddings only;
  - scheff-dashboard-usage (SPA_USAGE_KEY): the spend log and the tag
    totals only, owned by a view-only admin user (proxy_admin_viewer),
    whom LiteLLM refuses every model call and every write.

The registration program runs inside the litellm container. These tests
run it here, against a stand-in gateway that records every call.
"""
from __future__ import annotations

import importlib.util
import json
import pathlib
import urllib.error
import urllib.request

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
WEBUI = "0123456789abcdef0123456789abcdef0123456789abcdef"
SEARCH = "searchsearchsearchsearchsearchsearch0123456789ab"
USAGE = "usage_usage-usage_usage-usage_usage-0123456789ab"
MASTER = "should-never-be-read-here"
ENV_ALL = (f"TZ=UTC\nOPENWEBUI_LITELLM_KEY={WEBUI}\nSPA_LITELLM_KEY={SEARCH}\n"
           f"SPA_USAGE_KEY={USAGE}\nLITELLM_MASTER_KEY={MASTER}\n")
ENV_WEBUI_ONLY = f"TZ=UTC\nOPENWEBUI_LITELLM_KEY={WEBUI}\nSPA_LITELLM_KEY=\nLITELLM_MASTER_KEY={MASTER}\n"

SEARCH_ALIAS = "scheff-dashboard-search"
USAGE_ALIAS = "scheff-dashboard-usage"


@pytest.fixture(scope="module")
def lk():
    spec = importlib.util.spec_from_file_location("litellm_keys", ROOT / "scripts" / "litellm_keys.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


class FakeRun:
    def __init__(self, stdout=""):
        self.calls = []
        self.stdout = stdout

    def __call__(self, cmd, stdin=""):
        self.calls.append((cmd, stdin))
        return self.stdout


class Answer:
    def __init__(self, status):
        self.status = status

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return False


class Gateway:
    """Stands in for LiteLLM at 127.0.0.1:4000: answers from a table
    ((method, path) -> status, 200 when absent) and records each call as
    (method, path without the query, decoded body)."""

    def __init__(self, answers):
        self.answers = answers
        self.calls = []

    def urlopen(self, req, timeout=None):
        path = req.full_url.removeprefix("http://127.0.0.1:4000").split("?")[0]
        method = req.get_method()
        self.calls.append((method, path, json.loads(req.data) if req.data else None))
        status = self.answers.get((method, path), 200)
        if status >= 400:
            raise urllib.error.HTTPError(req.full_url, status, "refused", {}, None)
        return Answer(status)

    def paths(self):
        return [(m, p) for m, p, _ in self.calls]

    def body(self, method, path):
        bodies = [b for m, p, b in self.calls if (m, p) == (method, path)]
        assert len(bodies) == 1, f"expected one {method} {path}, got {len(bodies)}"
        return bodies[0]


def run_program(lk, monkeypatch, capsys, keys, answers, dry_run=False):
    """Run the container program against a stand-in gateway; return the
    gateway and the program's report lines."""
    gw = Gateway(answers)
    monkeypatch.setattr(urllib.request, "urlopen", gw.urlopen)
    monkeypatch.setenv("LITELLM_MASTER_KEY", "the-master-key-inside-the-container")
    capsys.readouterr()
    exec(compile(lk.program(keys, dry_run), "<program>", "exec"), {"__name__": "__main__"})
    report = [json.loads(line) for line in capsys.readouterr().out.splitlines() if line.strip()]
    return gw, report


def test_the_dashboard_keys_follow_open_webuis(lk):
    assert lk.managed_keys(lk.parse_env(ENV_ALL)) == [
        ("scheff-open-webui", "sk-" + WEBUI),
        (SEARCH_ALIAS, "sk-" + SEARCH),
        (USAGE_ALIAS, "sk-" + USAGE),
    ]


def test_a_dashboard_key_not_generated_yet_is_skipped_with_a_note(lk, capsys):
    """Before the first deploy that generates them, make litellm-keys
    still registers Open WebUI's key, and says what it skipped."""
    run = FakeRun(stdout=json.dumps({"alias": "scheff-open-webui", "status": "already registered"}))
    assert lk.register(lk.parse_env(ENV_WEBUI_ONLY), run) == 0
    _, stdin = run.calls[0]
    assert "scheff-dashboard" not in stdin, "a key that isn't set reached the program"
    printed = capsys.readouterr().out
    for alias, var in ((SEARCH_ALIAS, "SPA_LITELLM_KEY"), (USAGE_ALIAS, "SPA_USAGE_KEY")):
        line = next((ln for ln in printed.splitlines() if alias in ln), "")
        assert "skipped" in line and var in line, f"no note for {alias}: {printed!r}"
    assert "scheff-open-webui: already registered" in printed


@pytest.mark.parametrize("bad", ["short", "sk-" + USAGE, "has space in it 0123456789abcdef0123", "change-me"])
def test_a_malformed_dashboard_key_is_refused(lk, bad):
    with pytest.raises(lk.Refused):
        lk.managed_keys(lk.parse_env(f"OPENWEBUI_LITELLM_KEY={WEBUI}\nSPA_USAGE_KEY={bad}\n"))


def test_the_search_key_may_only_embed(lk, monkeypatch, capsys):
    gw, report = run_program(lk, monkeypatch, capsys, [(SEARCH_ALIAS, "sk-" + SEARCH)],
                             {("GET", "/key/info"): 404})
    assert gw.paths() == [("GET", "/key/info"), ("POST", "/key/delete"), ("POST", "/key/generate")]
    made = gw.body("POST", "/key/generate")
    assert made["key"] == "sk-" + SEARCH and made["key_alias"] == SEARCH_ALIAS
    assert made["allowed_routes"] == ["/embeddings", "/v1/embeddings"]
    assert "user_id" not in made
    assert report == [{"alias": SEARCH_ALIAS, "status": "registered", "detail": ""}]


def test_the_usage_key_belongs_to_a_view_only_user_and_reads_spend_only(lk, monkeypatch, capsys):
    gw, report = run_program(lk, monkeypatch, capsys, [(USAGE_ALIAS, "sk-" + USAGE)],
                             {("GET", "/key/info"): 404})
    assert gw.paths() == [("GET", "/key/info"), ("POST", "/user/new"),
                          ("POST", "/key/delete"), ("POST", "/key/generate")]
    assert gw.body("POST", "/user/new") == {
        "user_id": USAGE_ALIAS, "user_role": "proxy_admin_viewer", "auto_create_key": False}
    made = gw.body("POST", "/key/generate")
    assert made["key"] == "sk-" + USAGE and made["key_alias"] == USAGE_ALIAS
    assert made["user_id"] == USAGE_ALIAS
    assert made["allowed_routes"] == ["/spend/logs/v2", "/spend/tags"]
    assert report == [{"alias": USAGE_ALIAS, "status": "registered", "detail": ""}]


def test_an_existing_usage_user_is_given_the_view_only_role_again(lk, monkeypatch, capsys):
    """A rotation: the user is there already, so /user/new fails and
    /user/update sets the role (in case someone changed it in the UI)."""
    gw, report = run_program(lk, monkeypatch, capsys, [(USAGE_ALIAS, "sk-" + USAGE)],
                             {("GET", "/key/info"): 404, ("POST", "/user/new"): 400})
    assert gw.paths() == [("GET", "/key/info"), ("POST", "/user/new"), ("POST", "/user/update"),
                          ("POST", "/key/delete"), ("POST", "/key/generate")]
    assert gw.body("POST", "/user/update") == {"user_id": USAGE_ALIAS, "user_role": "proxy_admin_viewer"}
    assert report[0]["status"] == "registered"


def test_no_usage_key_is_registered_when_its_user_cant_be_set_up(lk, monkeypatch, capsys):
    """A key without its view-only owner would see only its own spend
    (none), and the usage pages would look empty instead of failing."""
    gw, report = run_program(lk, monkeypatch, capsys, [(USAGE_ALIAS, "sk-" + USAGE)],
                             {("GET", "/key/info"): 404, ("POST", "/user/new"): 400,
                              ("POST", "/user/update"): 500})
    assert ("POST", "/key/generate") not in gw.paths()
    assert ("POST", "/key/delete") not in gw.paths(), "the old key went before the new one could be made"
    assert report[0]["alias"] == USAGE_ALIAS and report[0]["status"] == "error"
    assert "500" in report[0]["detail"]


def test_open_webuis_key_stays_a_plain_chat_key(lk, monkeypatch, capsys):
    gw, report = run_program(lk, monkeypatch, capsys, [("scheff-open-webui", "sk-" + WEBUI)],
                             {("GET", "/key/info"): 404})
    assert not any(p.startswith("/user/") for _, p in gw.paths())
    made = gw.body("POST", "/key/generate")
    assert "allowed_routes" not in made and "user_id" not in made
    assert report[0]["status"] == "registered"


def test_a_registered_key_is_left_alone(lk, monkeypatch, capsys):
    gw, report = run_program(lk, monkeypatch, capsys, [(USAGE_ALIAS, "sk-" + USAGE)], {})
    assert gw.paths() == [("GET", "/key/info")]
    assert report == [{"alias": USAGE_ALIAS, "status": "already registered", "detail": ""}]


def test_the_dry_run_sets_up_no_user_and_makes_no_key(lk, monkeypatch, capsys):
    keys = [(SEARCH_ALIAS, "sk-" + SEARCH), (USAGE_ALIAS, "sk-" + USAGE)]
    prog = lk.program(keys, dry_run=True)
    assert "/user/new" not in prog and "/user/update" not in prog
    gw, report = run_program(lk, monkeypatch, capsys, keys, {("GET", "/key/info"): 404}, dry_run=True)
    assert {m for m, _ in gw.paths()} == {"GET"}
    assert [r["status"] for r in report] == ["not registered", "not registered"]


def test_dashboard_keys_go_on_stdin_and_are_never_printed(lk, capsys):
    out = "\n".join(json.dumps({"alias": a, "status": "registered"})
                    for a in ("scheff-open-webui", SEARCH_ALIAS, USAGE_ALIAS))
    run = FakeRun(stdout=out)
    assert lk.register(lk.parse_env(ENV_ALL), run) == 0
    cmd, stdin = run.calls[0]
    for value in (SEARCH, USAGE):
        assert not any(value in part for part in cmd), "a key reached the command line"
        assert value in stdin
    assert MASTER not in stdin, "the program carries the master key from secrets.env"
    printed = capsys.readouterr().out
    assert SEARCH not in printed and USAGE not in printed
    assert f"{SEARCH_ALIAS}: registered" in printed and f"{USAGE_ALIAS}: registered" in printed
    assert "skipped" not in printed, "a key that is set was reported as skipped"
