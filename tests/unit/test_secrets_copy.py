"""scripts/secrets_copy.py: `make secrets-copy NAME=…` on the controller.
A value you have to paste (a sign-in token, the Open WebUI tool's
valve) comes from the server's rendered file over SSH straight into
the clipboard: never on screen, in a file or on a command line, and
the server's journal records the name."""
from __future__ import annotations

import importlib.util
import pathlib
import sys

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
VALUE = "s3cr3t-0123456789abcdef0123456789abcdef"


@pytest.fixture(scope="module")
def sc():
    spec = importlib.util.spec_from_file_location("secrets_copy", ROOT / "scripts" / "secrets_copy.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["secrets_copy"] = mod
    spec.loader.exec_module(mod)
    return mod


@pytest.mark.parametrize("name, file", [
    ("WRITER_TOKEN", "secrets.env"),
    ("N8N_RESEARCH_CREATE_WEBHOOK_TOKEN", "secrets.env"),
    ("INTAKE_WORK_GMAIL_REFRESH_TOKEN", "intake-sources.env"),
])
def test_which_file_holds_it(sc, name, file):
    assert sc.source_file(name) == file


@pytest.mark.parametrize("name", ["NOT_A_SECRET", "TAILSCALE_AUTHKEY", "GEMINI_API_KEY", "lower", "A;id", ""])
def test_refuses_what_isnt_rendered_on_the_server(sc, name):
    """Unknown names, the deploy-only auth key and unused entries aren't
    in either file; a bad name never reaches the shell."""
    with pytest.raises(sc.Refused):
        sc.source_file(name)


def test_remote_command_reads_one_line_and_logs_the_name(sc):
    cmd = sc.remote_command("WRITER_TOKEN", "secrets.env")
    assert "grep -m1 '^WRITER_TOKEN=' /opt/scheff-of-staff/secrets.env" in cmd
    assert "logger -t scheff-secrets" in cmd and "WRITER_TOKEN" in cmd


def test_ssh_target_from_the_settings(sc, monkeypatch):
    monkeypatch.delenv("SCHEFF_SSH", raising=False)
    assert sc.ssh_target({"scheff_user": "ops", "scheff_hostname": "box"}) == "ops@box"
    monkeypatch.setenv("SCHEFF_SSH", "ops@10.0.0.5")
    assert sc.ssh_target({"scheff_user": "ops", "scheff_hostname": "box"}) == "ops@10.0.0.5"


def test_clipboard_tool_by_what_is_installed(sc):
    have = {"wl-copy"}
    assert sc.clipboard_tool(lambda t: t in have) == ["wl-copy"]
    assert sc.clipboard_tool(lambda t: t == "pbcopy") == ["pbcopy"]
    assert sc.clipboard_tool(lambda t: False) is None


class Runs:
    """Stands in for subprocess.run: the SSH call returns the value; the
    clipboard tool records what it got on stdin."""
    def __init__(self, value):
        self.value, self.clipboard, self.argv = value, None, []

    def __call__(self, argv, input=None, **kw):
        self.argv.append(argv)
        class R:
            returncode = 0
            stderr = ""
        r = R()
        if argv[0] == "ssh":
            r.stdout = self.value + "\n"
        else:
            self.clipboard, r.stdout = input, ""
        return r


def test_copy_puts_the_value_on_the_clipboard_only(sc, capsys):
    runs = Runs(VALUE)
    assert sc.copy("WRITER_TOKEN", "ops@box", runs, ["pbcopy"]) == 0
    assert runs.clipboard == VALUE
    assert all(VALUE not in " ".join(a) for a in runs.argv), "the value never goes on a command line"
    out = capsys.readouterr().out
    assert "WRITER_TOKEN" in out and str(len(VALUE)) in out and VALUE not in out


def test_an_unset_value_copies_nothing(sc, capsys):
    runs = Runs("")
    assert sc.copy("WRITER_API_TOKEN", "ops@box", runs, ["pbcopy"]) == 1
    assert runs.clipboard is None
    assert "isn't set" in capsys.readouterr().out
