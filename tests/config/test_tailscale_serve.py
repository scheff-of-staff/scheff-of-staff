"""The Tailscale Serve task reports a change only when the Serve config
changed.

Until 2026-11-29 the task counted "Serve started" in the script's output
as a change, but `tailscale serve --bg` prints that on every run, so
every deploy reported the task as changed. The script now compares the
Serve config before and after and says which.
"""
from __future__ import annotations

import os
import pathlib
import re
import stat
import subprocess

import yaml

SCRIPT = "scripts/tailscale-serve-setup.sh"

# A stand-in for the tailscale CLI: serve rules live in $FAKE_TS_STATE;
# `serve status --json` fails when $FAKE_TS_NO_STATUS is set.
FAKE_TAILSCALE = r"""#!/usr/bin/env bash
set -eu
state="$FAKE_TS_STATE"
touch "$state"
if [ "$1" = "status" ]; then exit 0; fi
if [ "$1" = "serve" ] && [ "$2" = "status" ]; then
    if [ "${3:-}" = "--json" ]; then
        [ -z "${FAKE_TS_NO_STATUS:-}" ] || exit 1
        printf '{"rules":"%s"}\n' "$(sort "$state" | tr '\n' ' ')"
    fi
    exit 0
fi
if [ "$1" = "serve" ] && [ "$2" = "--bg" ]; then
    grep -qxF -e "$3 $4" "$state" || echo "$3 $4" >> "$state"
    echo "Serve started and running in the background."
    exit 0
fi
echo "fake tailscale: unexpected $*" >&2
exit 2
"""


def _serve_task(repo_root: pathlib.Path) -> dict:
    tasks = yaml.safe_load((repo_root / "ansible/roles/scheff_layout/tasks/main.yml").read_text())
    return next(t for t in tasks if SCRIPT in str(t.get("ansible.builtin.command", "")))


def test_task_uses_the_scripts_verdict(repo_root: pathlib.Path) -> None:
    changed_when = _serve_task(repo_root)["changed_when"]
    assert "serve config changed" in changed_when
    assert "Serve started" not in changed_when, "tailscale prints that on every run"


def _runner(repo_root: pathlib.Path, tmp_path: pathlib.Path) -> tuple[pathlib.Path, dict]:
    """A copy of the script without its root check, and an environment
    whose PATH starts with the fake tailscale."""
    text = (repo_root / SCRIPT).read_text()
    root_check = re.compile(r'if \[ "\$EUID" -ne 0 \]; then\n.*?\nfi\n', re.S)
    assert root_check.search(text), "the script's root check moved; update this test"
    script = tmp_path / "serve-setup.sh"
    script.write_text(root_check.sub("", text, count=1))
    bin_dir = tmp_path / "bin"
    bin_dir.mkdir()
    fake = bin_dir / "tailscale"
    fake.write_text(FAKE_TAILSCALE)
    fake.chmod(fake.stat().st_mode | stat.S_IXUSR)
    env = {**os.environ, "PATH": f"{bin_dir}:{os.environ['PATH']}", "FAKE_TS_STATE": str(tmp_path / "rules")}
    return script, env


def _run(script: pathlib.Path, env: dict) -> str:
    r = subprocess.run(["bash", str(script)], env=env, capture_output=True, text=True)
    assert r.returncode == 0, r.stderr
    return r.stdout


def test_reports_change_only_when_config_moves(repo_root: pathlib.Path, tmp_path: pathlib.Path) -> None:
    script, env = _runner(repo_root, tmp_path)
    first = _run(script, env)
    assert "serve config changed" in first, "first run adds the rules"
    second = _run(script, env)
    assert "serve config unchanged" in second and "serve config changed" not in second
    (tmp_path / "rules").write_text("--https=443 http://localhost:9999\n")
    assert "serve config changed" in _run(script, env), "a rule that differs is put back"


def test_unreadable_status_counts_as_changed(repo_root: pathlib.Path, tmp_path: pathlib.Path) -> None:
    """If the config can't be read, say changed rather than hide a change."""
    script, env = _runner(repo_root, tmp_path)
    _run(script, env)
    assert "serve config changed" in _run(script, {**env, "FAKE_TS_NO_STATUS": "1"})
