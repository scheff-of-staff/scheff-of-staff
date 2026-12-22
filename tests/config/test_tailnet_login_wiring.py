"""The reader and writer let the operator in by their tailnet login
(scheff-reader 0.8.0, scheff-writer 0.7.0), so a phone needs no token.

Tailscale Serve puts the visitor's login in Tailscale-User-Login. Any
container that can reach a package can send that header too, so a
package believes it only on a connection from its own front network's
gateway (the host, where Serve runs), arriving on that network. These
tests pin the wiring that makes that true:

- each of the two has a front network of its own, with a fixed subnet
  and gateway, and nothing else joins it (a container on the same
  bridge could answer for the gateway);
- the front network has the highest gw_priority, so the published
  port lands on it;
- the package is told the same gateway and subnet compose gives the
  network, and the login from the deploy's settings;
- the login is a setting, never a value in a tracked file, and only
  these two services and the dashboard get it (the dashboard's wiring:
  test_dashboard_sign_in_wiring.py).
"""
from __future__ import annotations

import ipaddress
import pathlib
import re
from typing import Any

import yaml

PACKAGES = {"scheff-reader": "READER", "scheff-writer": "WRITER"}
LOGIN = "OPERATOR_TAILNET_LOGIN"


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


def _default(expr: str) -> str:
    m = re.fullmatch(r"\$\{([A-Z_]+):-([^}]+)\}", expr)
    assert m, f"{expr!r} should be ${{VAR:-default}}"
    return m.group(2)


def _front(service: str) -> str:
    return service.removeprefix("scheff-") + "-front"


def test_each_package_has_a_front_network_of_its_own(compose_doc: dict[str, Any]) -> None:
    networks = compose_doc["networks"]
    for service in PACKAGES:
        front = _front(service)
        assert front in networks, f"no {front} network"
        net = networks[front]
        assert net.get("driver") == "bridge" and not net.get("internal"), "a plain bridge: the host must reach it"
        cfg = net["ipam"]["config"]
        assert len(cfg) == 1 and "subnet" in cfg[0] and "gateway" in cfg[0], "fixed subnet and gateway"
        members = [n for n, s in compose_doc["services"].items() if front in _nets(s)]
        assert members == [service], f"{front} is shared with {members}"


def test_the_front_networks_are_small_and_apart(compose_doc: dict[str, Any]) -> None:
    subnets = []
    for service in PACKAGES:
        cfg = compose_doc["networks"][_front(service)]["ipam"]["config"][0]
        subnet = ipaddress.ip_network(_default(cfg["subnet"]))
        gateway = ipaddress.ip_address(_default(cfg["gateway"]))
        assert subnet.prefixlen >= 28, f"{subnet}: room for the package and the gateway, not a crowd"
        assert gateway in subnet
        subnets.append(subnet)
    assert not subnets[0].overlaps(subnets[1])


def test_the_published_port_lands_on_the_front_network(compose_doc: dict[str, Any]) -> None:
    for service in PACKAGES:
        nets = _nets(compose_doc["services"][service])
        front = _front(service)
        prio = nets[front].get("gw_priority", 0)
        others = [v.get("gw_priority", 0) for k, v in nets.items() if k != front]
        assert prio > max(others, default=0), f"{service}: {front} must have the highest gw_priority"
        assert "scheff-net" in nets, f"{service} still reaches the stack on scheff-net"


def test_the_package_is_told_what_compose_built(compose_doc: dict[str, Any]) -> None:
    for service, prefix in PACKAGES.items():
        env = _env(compose_doc["services"][service])
        cfg = compose_doc["networks"][_front(service)]["ipam"]["config"][0]
        assert env[f"{prefix}_TAILNET_PROXY"] == cfg["gateway"], "the same expression, so they can't drift"
        assert env[f"{prefix}_TAILNET_NETWORK"] == cfg["subnet"]
        assert env[f"{prefix}_TAILNET_LOGIN"] == "${" + LOGIN + ":-}", "unset leaves the tailnet sign-in off"


def test_only_the_signed_in_services_get_the_login(compose_doc: dict[str, Any]) -> None:
    for name, svc in compose_doc["services"].items():
        if name in PACKAGES or name == "spa":
            continue
        env = _env(svc)
        assert not any(LOGIN in v for v in env.values()), f"{name} gets the operator's login"


def test_the_login_is_a_setting(repo_root: pathlib.Path) -> None:
    env_j2 = (repo_root / "ansible/roles/scheff_layout/templates/env.j2").read_text()
    assert f"{LOGIN}={{{{ scheff_operator_tailnet_login | default('') }}}}" in env_j2
    example = (repo_root / ".env.example").read_text()
    assert re.search(rf"^{LOGIN}=$", example, re.M), ".env.example keeps it empty"
    settings = (repo_root / "ansible/group_vars/control_plane/settings.yml.example").read_text()
    assert "scheff_operator_tailnet_login" in settings, "documented where the operator fills it in"
    assert yaml.safe_load(settings).get("scheff_operator_tailnet_login") in (None, ""), "no value in the example"


def test_the_images_have_the_tailnet_sign_in(repo_root: pathlib.Path) -> None:
    env_j2 = (repo_root / "ansible/roles/scheff_layout/templates/env.j2").read_text()
    for var, least in (("READER_IMAGE_TAG", (0, 8, 0)), ("WRITER_IMAGE_TAG", (0, 7, 0))):
        m = re.search(rf"^{var}=\{{\{{ scheff_[a-z]+_image_tag \| default\('([0-9.]+)'\) \}}\}}$", env_j2, re.M)
        assert m, var
        assert tuple(int(x) for x in m.group(1).split(".")) >= least, f"{var} {m.group(1)} predates the tailnet sign-in"
