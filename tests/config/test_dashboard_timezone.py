"""The dashboard shows dates in the operator's time zone.

Its container had no TZ, so "today" was UTC's: in a zone west of UTC
the masthead showed tomorrow's date in the evening, and "due today"
flipped early. The dashboard now gets the same TZ setting n8n has; the
binary carries the zone data (see spa/access_basics_test.go), since the
image has none.
"""
from __future__ import annotations

import pathlib
from typing import Any

import yaml


def _env(svc: dict[str, Any]) -> dict[str, str]:
    env = svc.get("environment") or {}
    if isinstance(env, list):
        return dict(e.split("=", 1) for e in env)
    return {k: str(v) for k, v in env.items()}


def test_the_dashboard_gets_the_time_zone(compose_doc: dict[str, Any]) -> None:
    services = compose_doc["services"]
    assert _env(services["spa"]).get("TZ") == "${TZ}", "the dashboard has no TZ"
    assert _env(services["spa"])["TZ"] == _env(services["n8n"])["TZ"], "one setting for both"


def test_the_demo_dashboard_gets_it_too(repo_root: pathlib.Path) -> None:
    demo = yaml.safe_load((repo_root / "demo/compose.yml").read_text())
    assert _env(demo["services"]["spa"]).get("TZ") == "${TZ}"


def test_the_setting_is_documented(repo_root: pathlib.Path) -> None:
    lines = (repo_root / ".env.example").read_text().splitlines()
    at = next(i for i, line in enumerate(lines) if line.startswith("TZ="))
    comment = " ".join(line for line in lines[max(0, at - 4):at] if line.startswith("#")).lower()
    assert "dashboard" in comment, ".env.example doesn't say the dashboard uses TZ"
