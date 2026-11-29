"""The Tailscale role mustn't delete the apt repo file it then writes.

Until 2026-11-29 the residue task removed sources.list.d/tailscale.list
and apt_repository (filename: tailscale) wrote it back, so every deploy
reported two changes and refreshed apt for nothing.
"""
from __future__ import annotations

import pathlib

import yaml


def test_managed_repo_file_isnt_stripped(repo_root: pathlib.Path) -> None:
    tasks = yaml.safe_load((repo_root / "ansible/roles/tailscale/tasks/main.yml").read_text())
    stripped = next(t for t in tasks if t["name"].startswith("Strip install-script"))["loop"]
    repo = next(t for t in tasks if t["name"] == "Add Tailscale apt repo")["ansible.builtin.apt_repository"]
    managed = f"/etc/apt/sources.list.d/{repo['filename']}.list"
    assert managed not in stripped, f"{managed} is deleted and re-added on every deploy"
