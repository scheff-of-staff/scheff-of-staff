"""Make targets that act on the running stack refuse to run anywhere
but the server.

2026-11-29: a block meant for the server was pasted into the Mac's
terminal; `cd /opt/scheff-of-staff` failed, `make intake-up` ran in the
Mac's checkout anyway and started a crash-looping container in Docker
Desktop. Server-only targets now depend on `on-server`, which checks
for the marker file the deploy writes into the server's copy.
"""
from __future__ import annotations

import pathlib
import re
import subprocess

STACK = re.compile(r"\$\(COMPOSE\)|docker (compose|exec)|scripts/(intake|backup|restore-check|healthcheck)\.sh")


def _targets(makefile: str) -> dict[str, str]:
    """target name -> its recipe text."""
    out: dict[str, str] = {}
    current = None
    for line in makefile.splitlines():
        m = re.match(r"^([A-Za-z0-9_-]+):", line)
        if m and not line.startswith("\t"):
            current = m.group(1)
            out.setdefault(current, "")
        elif current and line.startswith("\t"):
            out[current] += line + "\n"
        elif not line.strip():
            current = None
    return out


def _server_only(makefile: str) -> set[str]:
    m = re.search(r"^SERVER_ONLY\s*:=\s*((?:.*\\\n)*.*)$", makefile, re.M)
    assert m, "Makefile has no SERVER_ONLY list"
    return set(m.group(1).replace("\\\n", " ").split())


def test_every_stack_target_is_server_only(repo_root: pathlib.Path) -> None:
    mk = (repo_root / "Makefile").read_text()
    server_only = _server_only(mk)
    for name, recipe in _targets(mk).items():
        if name.startswith("demo") or name == "on-server":
            continue
        if STACK.search(recipe):
            assert name in server_only, f"`make {name}` acts on the stack but isn't in SERVER_ONLY"
    assert re.search(r"^\$\(SERVER_ONLY\):\s*on-server\s*$", mk, re.M), "SERVER_ONLY targets must depend on on-server"


def test_controller_targets_stay_unguarded(repo_root: pathlib.Path) -> None:
    server_only = _server_only((repo_root / "Makefile").read_text())
    for name in ("deploy", "vault-init", "vault-fill", "vault-edit", "demo", "test", "pii-scan"):
        assert name not in server_only, f"`make {name}` runs on the controller"


def test_refused_off_the_server(repo_root: pathlib.Path, tmp_path: pathlib.Path) -> None:
    """In a copy without the marker, a server-only target stops before
    running anything and says where to run it."""
    (tmp_path / "Makefile").write_text((repo_root / "Makefile").read_text())
    r = subprocess.run(["make", "-s", "intake-up"], cwd=tmp_path, capture_output=True, text=True)
    assert r.returncode != 0
    assert "runs on the server" in (r.stdout + r.stderr)
    assert "docker" not in r.stdout, "it must stop before the docker command"
    (tmp_path / ".scheff-server").write_text("marker\n")
    r = subprocess.run(["make", "-n", "intake-up"], cwd=tmp_path, capture_output=True, text=True)
    assert r.returncode == 0 and "docker compose" in r.stdout


def test_deploy_writes_the_marker(repo_root: pathlib.Path) -> None:
    tasks = (repo_root / "ansible/roles/scheff_layout/tasks/main.yml").read_text()
    assert '{{ scheff_root }}/.scheff-server' in tasks
    assert ".scheff-server" in (repo_root / ".gitignore").read_text()
