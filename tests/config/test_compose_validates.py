"""`docker compose config -q` must succeed against .env.example.

This catches typos in service definitions, references to undeclared
volumes/networks, missing required fields, and unresolvable variable
substitutions.
"""
from __future__ import annotations

import pathlib
import shutil
import subprocess

import pytest


@pytest.mark.skipif(
    shutil.which("docker") is None,
    reason="docker CLI not on PATH",
)
def test_compose_config_parses(repo_root: pathlib.Path) -> None:
    result = subprocess.run(
        [
            "docker",
            "compose",
            "-f",
            str(repo_root / "compose" / "docker-compose.yml"),
            "--env-file",
            str(repo_root / ".env.example"),
            "config",
            "-q",
        ],
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert result.returncode == 0, (
        f"`docker compose config -q` failed:\n"
        f"stdout: {result.stdout}\n"
        f"stderr: {result.stderr}"
    )
