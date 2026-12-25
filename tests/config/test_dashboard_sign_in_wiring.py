"""The dashboard opens only for the operator's tailnet login.

Until now the dashboard had no sign-in of its own: anyone who reached its
address on the tailnet could use it. It now works like the reader and
writer (test_tailnet_login_wiring.py): Tailscale Serve puts the visitor's
login in Tailscale-User-Login, and the dashboard believes it only on a
connection from its own front network's gateway (the host, where Serve
runs), arriving on that network. These tests pin the wiring:

- the dashboard has a front network of its own, small, apart from the
  other networks, joined by nothing else;
- the published port lands on it (highest gw_priority) and stays on the
  host's loopback;
- the dashboard is told the gateway and subnet compose built, and the
  login from the deploy's settings;
- sign-in is on unless the setting is plainly false; only the demo, which
  has no Serve in front, turns it off.
"""
from __future__ import annotations

import ipaddress
import pathlib
import re
from typing import Any

import pytest
import yaml

FRONT = "spa-front"


def _env(svc: dict[str, Any]) -> dict[str, str]:
    env = svc.get("environment") or {}
    if isinstance(env, list):
        return dict(e.split("=", 1) for e in env)
    return {k: str(v) for k, v in env.items()}


def _nets(svc: dict[str, Any]) -> dict[str, dict[str, Any]]:
    n = svc.get("networks") or {}
    if isinstance(n, list):
        return {k: {} for k in n}
    return {k: (v or {}) for k, v in n.items()}


def _value(expr: str) -> str:
    """The default of ${VAR:-default}, or the literal."""
    m = re.fullmatch(r"\$\{([A-Z_]+):-([^}]+)\}", expr)
    return m.group(2) if m else expr


def test_the_dashboard_has_a_front_network_of_its_own(compose_doc: dict[str, Any]) -> None:
    networks = compose_doc["networks"]
    assert FRONT in networks, f"no {FRONT} network"
    net = networks[FRONT]
    assert net.get("name") == "scheff-spa-front"
    assert net.get("driver") == "bridge" and not net.get("internal"), "a plain bridge: the host must reach it"
    cfg = net["ipam"]["config"]
    assert len(cfg) == 1 and "subnet" in cfg[0] and "gateway" in cfg[0], "fixed subnet and gateway"
    assert cfg[0]["subnet"].startswith("${SPA_FRONT_SUBNET:-"), "movable if it clashes with the host's"
    assert cfg[0]["gateway"].startswith("${SPA_FRONT_GATEWAY:-")
    members = [n for n, s in compose_doc["services"].items() if FRONT in _nets(s)]
    assert members == ["spa"], f"{FRONT} is shared with {members}"


def test_its_subnet_is_small_and_apart_from_the_others(compose_doc: dict[str, Any]) -> None:
    networks = compose_doc["networks"]
    cfg = networks[FRONT]["ipam"]["config"][0]
    subnet = ipaddress.ip_network(_value(cfg["subnet"]))
    gateway = ipaddress.ip_address(_value(cfg["gateway"]))
    assert subnet.prefixlen >= 28, f"{subnet}: room for the dashboard and the gateway, not a crowd"
    assert gateway in subnet
    for name, net in networks.items():
        if name == FRONT:
            continue
        for other in (((net or {}).get("ipam") or {}).get("config") or []):
            if "subnet" in other:
                assert not subnet.overlaps(ipaddress.ip_network(_value(other["subnet"]))), f"overlaps {name}"


def test_the_published_port_lands_on_it(compose_doc: dict[str, Any]) -> None:
    spa = compose_doc["services"]["spa"]
    nets = _nets(spa)
    prio = nets[FRONT].get("gw_priority", 0)
    others = [v.get("gw_priority", 0) for k, v in nets.items() if k != FRONT]
    assert prio > max(others, default=0), f"{FRONT} must have the highest gw_priority"
    assert "scheff-net" in nets, "the dashboard still reaches the stack on scheff-net"
    assert spa["ports"] == ["127.0.0.1:8444:8444"], "published on the host's loopback only: Serve fronts it"


def test_the_dashboard_is_told_what_compose_built(compose_doc: dict[str, Any]) -> None:
    env = _env(compose_doc["services"]["spa"])
    cfg = compose_doc["networks"][FRONT]["ipam"]["config"][0]
    assert env["SCHEFF_TAILNET_PROXY"] == cfg["gateway"], "the same expression, so they can't drift"
    assert env["SCHEFF_TAILNET_NETWORK"] == cfg["subnet"]
    assert env["SCHEFF_TAILNET_LOGIN"] == "${OPERATOR_TAILNET_LOGIN:-}"
    assert env["SCHEFF_SIGN_IN"] == "${SCHEFF_SIGN_IN:-tailnet}", "on unless the deploy says off"


def _sign_in_expr(repo_root: pathlib.Path) -> str:
    env_j2 = (repo_root / "ansible/roles/scheff_layout/templates/env.j2").read_text()
    lines = [line for line in env_j2.splitlines() if line.startswith("SCHEFF_SIGN_IN=")]
    assert len(lines) == 1, "env.j2 renders SCHEFF_SIGN_IN once"
    return lines[0].split("=", 1)[1]


def test_only_a_plain_false_turns_sign_in_off(repo_root: pathlib.Path) -> None:
    jinja2 = pytest.importorskip("jinja2")
    t = jinja2.Environment().from_string(_sign_in_expr(repo_root))
    assert t.render() == "tailnet", "unset: on"
    cases = [
        (True, "tailnet"),
        ("tailnet", "tailnet"),
        ("yes", "tailnet"),
        # A typo keeps the lock: only a plain false opens the dashboard.
        ("disabled", "tailnet"),
        # `scheff_dashboard_sign_in: false`, and an unquoted `off`, which
        # YAML reads as false.
        (False, "off"),
        ("off", "off"),
        ("Off", "off"),
        ("no", "off"),
        ("false", "off"),
    ]
    for setting, want in cases:
        got = t.render(scheff_dashboard_sign_in=setting)
        assert got == want, f"scheff_dashboard_sign_in={setting!r} rendered {got!r}, want {want!r}"


def test_sign_in_is_documented_where_it_is_set(repo_root: pathlib.Path) -> None:
    lines = (repo_root / ".env.example").read_text().splitlines()
    at = next(i for i, line in enumerate(lines) if line.startswith("SCHEFF_SIGN_IN="))
    assert lines[at] == "SCHEFF_SIGN_IN=tailnet"
    comment = " ".join(line for line in lines[max(0, at - 6):at] if line.startswith("#")).lower()
    assert "dashboard" in comment and "off" in comment, ".env.example doesn't say what the switch does"

    settings = (repo_root / "ansible/group_vars/control_plane/settings.yml.example").read_text()
    assert "scheff_dashboard_sign_in" in settings, "the switch is documented where the operator would flip it"
    loaded = yaml.safe_load(settings) or {}
    assert "scheff_dashboard_sign_in" not in loaded, "the example leaves sign-in on: the switch stays a comment"
    login_at = settings.index("scheff_operator_tailnet_login")
    assert "dashboard" in settings[max(0, login_at - 600):login_at].lower(), "the login's comment says the dashboard needs it"


def test_only_the_demo_turns_it_off(repo_root: pathlib.Path) -> None:
    demo = yaml.safe_load((repo_root / "demo/compose.yml").read_text())
    assert _env(demo["services"]["spa"]).get("SCHEFF_SIGN_IN") == "off", "the demo has no Serve in front"
