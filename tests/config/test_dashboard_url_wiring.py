"""The dashboard's own address, SCHEFF_DASHBOARD_URL (contract 0.16).

Making the maker App from the Coding setup page (scheff-coder 0.9.0)
uses GitHub's App manifest flow: GitHub sends the browser back to the
dashboard with a one-time code. The return address is built from this
setting, never from a request's Host header, so it must be the
dashboard's https address on the tailnet, as Serve publishes it.
"""
from __future__ import annotations

import pathlib
import re
from typing import Any

NAME = "SCHEFF_DASHBOARD_URL"


def _env(svc: dict[str, Any]) -> dict[str, str]:
    env = svc.get("environment") or {}
    if isinstance(env, list):
        return dict(e.split("=", 1) for e in env)
    return {k: str(v) for k, v in env.items()}


def test_the_deploy_sets_the_dashboards_own_address(repo_root: pathlib.Path) -> None:
    env_j2 = (repo_root / "ansible/roles/scheff_layout/templates/env.j2").read_text()
    lines = [line for line in env_j2.splitlines() if line.startswith(NAME + "=")]
    assert lines == [NAME + "=https://{{ scheff_hostname }}.{{ tailnet_name }}:8444"], "the dashboard's Serve address, once"


def test_the_dashboard_gets_it(compose_doc: dict[str, Any]) -> None:
    spa = _env(compose_doc["services"]["spa"])
    assert spa[NAME] == "${SCHEFF_DASHBOARD_URL:-}", "unset only turns making the App here off"


def test_only_the_dashboard_gets_it(compose_doc: dict[str, Any]) -> None:
    for name, svc in compose_doc["services"].items():
        if name != "spa":
            assert NAME not in _env(svc), name


def test_the_example_shows_a_placeholder(repo_root: pathlib.Path) -> None:
    text = (repo_root / ".env.example").read_text()
    assert re.findall(rf"^{NAME}=(.*)$", text, re.M) == ["https://your-host.your-tailnet.ts.net:8444"]
