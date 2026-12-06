"""make litellm-keys: register the services' own LiteLLM keys.

2026-12-05: Open WebUI talked to LiteLLM with the master key, which can
create and delete keys and users. It now gets its own ordinary key
(chat only). The value lives in the vault like any generated secret;
this registers it with LiteLLM. The key travels on stdin into the
litellm container, never on a command line, and is never printed.
"""
from __future__ import annotations

import hashlib
import importlib.util
import json
import pathlib

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
VALUE = "0123456789abcdef0123456789abcdef0123456789abcdef"
ENV = f"TZ=UTC\nOPENWEBUI_LITELLM_KEY={VALUE}\nLITELLM_MASTER_KEY=should-never-be-read-here\n"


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


def test_keys_come_from_env_with_the_sk_prefix(lk):
    keys = lk.managed_keys(lk.parse_env(ENV))
    assert keys == [("scheff-open-webui", "sk-" + VALUE)]


@pytest.mark.parametrize("bad", ["", "short", "has space in it 0123456789abcdef", "sk-" + VALUE])
def test_unusable_values_are_refused(lk, bad):
    with pytest.raises(lk.Refused):
        lk.managed_keys(lk.parse_env(f"OPENWEBUI_LITELLM_KEY={bad}\n"))


def test_program_checks_by_hash_then_replaces_by_alias(lk):
    prog = lk.program([("scheff-open-webui", "sk-" + VALUE)], dry_run=False)
    digest = hashlib.sha256(("sk-" + VALUE).encode()).hexdigest()
    assert digest in prog, "the lookup should use the key's hash"
    assert "/key/info?key=" in prog and "/key/delete" in prog and "/key/generate" in prog
    assert '"key_aliases"' in prog
    compile(prog, "<program>", "exec")


def test_dry_run_program_changes_nothing(lk):
    prog = lk.program([("scheff-open-webui", "sk-" + VALUE)], dry_run=True)
    assert "/key/info?key=" in prog
    assert "/key/delete" not in prog and "/key/generate" not in prog


def test_key_goes_on_stdin_never_argv_and_is_never_printed(lk, capsys):
    out = "\n".join(json.dumps(x) for x in [{"alias": "scheff-open-webui", "status": "registered"}])
    run = FakeRun(stdout=out)
    assert lk.register(lk.parse_env(ENV), run) == 0
    cmd, stdin = run.calls[0]
    assert not any(VALUE in part for part in cmd), "the key reached the command line"
    assert VALUE in stdin
    assert "litellm" in cmd and "-T" in cmd
    printed = capsys.readouterr().out
    assert VALUE not in printed and "scheff-open-webui: registered" in printed


def test_failure_from_the_container_is_reported(lk, capsys):
    run = FakeRun(stdout=json.dumps({"alias": "scheff-open-webui", "status": "error", "detail": "401"}))
    assert lk.register(lk.parse_env(ENV), run) == 1
    assert "scheff-open-webui: error (401)" in capsys.readouterr().out
