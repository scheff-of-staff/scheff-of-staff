"""scripts/litellm_credentials.py: `make litellm-credentials` copies the
provider keys from the secrets store (secrets.env) into LiteLLM's
credentials, created or updated by name. The values travel only in the
program sent on stdin to python3 inside the litellm container."""
from __future__ import annotations

import importlib.util
import json
import pathlib
import sys

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
ENV = {"OPENAI_API_KEY": "sk-proj-s3cr3tOPENAI", "ANTHROPIC_API_KEY": "sk-ant-s3cr3tANTHROPIC"}


@pytest.fixture(scope="module")
def lc():
    spec = importlib.util.spec_from_file_location("litellm_credentials", ROOT / "scripts" / "litellm_credentials.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["litellm_credentials"] = mod
    spec.loader.exec_module(mod)
    return mod


def test_one_credential_per_provider_key(lc):
    creds = lc.wanted(ENV)
    assert [(c["name"], c["provider"]) for c in creds] == [("openai", "openai"), ("anthropic", "anthropic")]
    assert creds[0]["value"] == ENV["OPENAI_API_KEY"]


def test_an_unset_key_is_skipped(lc, capsys):
    creds = lc.wanted({"OPENAI_API_KEY": "sk-x", "ANTHROPIC_API_KEY": ""})
    assert [c["name"] for c in creds] == ["openai"]


def test_values_go_only_in_the_program_on_stdin(lc):
    calls = []

    def run(argv, stdin=""):
        calls.append((argv, stdin))
        return "\n".join(json.dumps({"name": n, "status": s}) for n, s in [("openai", "created"), ("anthropic", "updated")])

    assert lc.sync(ENV, run) == 0
    (argv, stdin), = calls
    assert argv[-5:] == ["exec", "-T", "litellm", "python3", "-"]
    assert "s3cr3t" not in " ".join(argv)
    assert "s3cr3tOPENAI" in stdin and "/credentials" in stdin and "PATCH" in stdin


def test_output_names_never_values(lc, capsys):
    def run(argv, stdin=""):
        return json.dumps({"name": "openai", "status": "error", "detail": "409"})

    assert lc.sync(ENV, run) == 1
    out = capsys.readouterr().out
    assert "openai" in out and "s3cr3t" not in out


def test_nothing_to_copy_is_said_plainly(lc, capsys):
    assert lc.sync({}, lambda argv, stdin="": "") == 0
    assert "nothing to copy" in capsys.readouterr().out


def test_values_come_from_hidden_prompts_now(lc):
    """Since 2b the keys aren't in the store: each is typed at a hidden
    prompt (or piped for one NAME) and goes straight to LiteLLM."""
    answers = iter(["y", "n"])
    got = lc.ask_values(None, confirm=lambda q: next(answers) == "y", secret=lambda label: "sk-typed-s3cr3t")
    assert got == {"OPENAI_API_KEY": "sk-typed-s3cr3t"}
    assert lc.ask_values("anthropic", confirm=lambda q: True, secret=lambda label: "sk-ant-x") == {"ANTHROPIC_API_KEY": "sk-ant-x"}
    with pytest.raises(lc.Refused):
        lc.ask_values("gemini", confirm=lambda q: True, secret=lambda label: "x")
