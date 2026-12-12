"""The dashboard's reading strip asks scheff-reader for the queue's
picks (contract 0.9; scheff-reader 0.6.0).

The dashboard gets a token of its own for that, READER_PICKS_TOKEN,
which reads the one list and opens nothing else. These tests pin the
least-privilege wiring: the dashboard holds no other reader token (it
can't start a gather or write to the library), nothing else holds the
picks token, the deploy generates it, and the reader image is one that
has the endpoint.
"""
from __future__ import annotations

import pathlib
import re
import tomllib
from typing import Any

import yaml

OTHER_READER_TOKENS = ("READER_TOKEN", "READER_API_TOKEN", "READER_INTAKE_TOKEN")
PICKS = "READER_PICKS_TOKEN"


def _env(svc: dict[str, Any]) -> dict[str, str]:
    env = svc.get("environment") or {}
    if isinstance(env, list):
        return dict(e.split("=", 1) for e in env)
    return {k: str(v) for k, v in env.items()}


def test_the_dashboard_asks_the_reader_with_the_picks_token(compose_doc: dict[str, Any]) -> None:
    services = compose_doc["services"]
    spa, reader = _env(services["spa"]), _env(services["scheff-reader"])
    assert spa["SCHEFF_READER_API_URL"] == "http://scheff-reader:8446", "inside the stack, not through the public address"
    assert spa[PICKS] == "${READER_PICKS_TOKEN:-}", "unset means the older strip, not an error"
    assert reader[PICKS] == "${READER_PICKS_TOKEN:-}", "unset leaves the endpoint off"
    assert not services["spa"].get("profiles"), "the dashboard runs without the reader profile"
    assert "scheff-net" in services["spa"]["networks"] and "scheff-net" in services["scheff-reader"]["networks"]


def test_the_dashboard_holds_no_other_reader_token(compose_doc: dict[str, Any]) -> None:
    spa = _env(compose_doc["services"]["spa"])
    for tok in OTHER_READER_TOKENS:
        assert tok not in spa, f"the dashboard is given {tok}"
        assert not any(re.search(r"\b" + tok + r"\b", v) for v in spa.values()), f"the dashboard is given {tok} under another name"


def test_nothing_else_holds_the_picks_token(compose_doc: dict[str, Any]) -> None:
    for name, svc in compose_doc["services"].items():
        if name in ("spa", "scheff-reader"):
            continue
        env = _env(svc)
        assert PICKS not in env and not any(PICKS in v for v in env.values()), f"{name} gets the picks token"


def test_the_deploy_generates_the_token(repo_root: pathlib.Path) -> None:
    catalog = tomllib.loads((repo_root / "config/secrets.toml").read_text())["secrets"]
    s = catalog[PICKS]
    assert s["kind"] == "generated", "no manual step: the deploy makes it"
    assert sorted(s["used_by"]) == ["scheff-reader", "spa"]
    assert s["required"] == "profile reader"
    assert s["vault"] == "vault_reader_picks_token"


def test_the_reader_image_has_the_picks_endpoint(compose_doc: dict[str, Any]) -> None:
    image = compose_doc["services"]["scheff-reader"]["image"]
    m = re.search(r"\$\{READER_IMAGE_TAG:-(\d+)\.(\d+)\.(\d+)\}$", image)
    assert m, image
    assert tuple(int(x) for x in m.groups()) >= (0, 6, 0), "picks and tracked links arrived in scheff-reader 0.6.0"


def test_the_demo_shows_the_picks(repo_root: pathlib.Path) -> None:
    demo = yaml.safe_load((repo_root / "demo/compose.yml").read_text())["services"]
    spa, reader = _env(demo["spa"]), _env(demo["scheff-reader"])
    assert spa["SCHEFF_READER_API_URL"] == "http://scheff-reader:8446"
    assert spa[PICKS] == "${READER_PICKS_TOKEN}" and reader[PICKS] == "${READER_PICKS_TOKEN}"
    for tok in OTHER_READER_TOKENS:
        assert tok not in spa, f"the demo's dashboard is given {tok}"
    assert PICKS in (repo_root / "scripts/demo.py").read_text(), "the demo script must generate the token"
