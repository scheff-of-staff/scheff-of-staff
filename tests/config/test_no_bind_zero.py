"""Host port publishing must be loopback-only.

Ingress is handled by `tailscale serve` on the host, which proxies
into the stack via `127.0.0.1:<port>`. So:

  - Only services that need to be reachable by tailscale serve may
    publish a host port.
  - Any published port must bind to 127.0.0.1 — never 0.0.0.0 — so a
    misconfigured firewall doesn't accidentally leak the service to
    the LAN.

Cockpit is outside the docker stack entirely (systemd socket on
tailscale0:9090) and is not validated here.
"""
from __future__ import annotations

from typing import Any, Iterator

# Services that are allowed to publish a host port, and the target
# container ports they may publish.
ALLOWED_PUBLISHERS = {
    "open-webui": {"8080"},
    "n8n": {"5678"},
    "spa": {"8444"},
    # scheff-writer behind Tailscale Serve :8445 (approved 2026-11-19, P2b).
    "scheff-writer": {"8445"},
    # scheff-reader behind Tailscale Serve :8446 (approved 2026-11-22, P3b).
    "scheff-reader": {"8446"},
    # LiteLLM (container port 4000) on host 127.0.0.1:8448, behind Tailscale
    # Serve :8448, for its admin UI (approved 2026-12-06, S2d).
    "litellm": {"4000"},
}

# Every published port must start with this loopback address.
REQUIRED_BIND_PREFIX = "127.0.0.1:"


def _iter_port_strings(svc: dict[str, Any]) -> Iterator[str]:
    """Yields each `ports:` entry as a normalised string ('A:B' or 'A:B:C')."""
    for entry in svc.get("ports", []) or []:
        if isinstance(entry, str):
            yield entry
        elif isinstance(entry, dict):
            # Long-form: {target, published, host_ip, protocol}.
            host_ip = entry.get("host_ip", "")
            published = entry.get("published", "")
            target = entry.get("target", "")
            parts = [str(p) for p in (host_ip, published, target) if str(p)]
            yield ":".join(parts)


def _target_port(port_string: str) -> str:
    """Container-side port (the last colon-separated piece)."""
    return port_string.split(":")[-1].split("/")[0]


def test_only_allowed_services_publish_host_ports(
    compose_doc: dict[str, Any],
) -> None:
    """No service outside the allow-list may publish a host port.

    Anything new that publishes pokes a hole through the Tailscale-only
    boundary and is a security regression. The test fails on add, not
    on remove — so reducing the surface is always fine.
    """
    offenders = []
    for name, svc in compose_doc["services"].items():
        ports = list(_iter_port_strings(svc))
        if not ports:
            continue
        if name not in ALLOWED_PUBLISHERS:
            offenders.append((name, ports))
    assert offenders == [], (
        f"Services outside the allow-list publish host ports: {offenders}. "
        f"Only {sorted(ALLOWED_PUBLISHERS)} may publish."
    )


def test_published_ports_bind_to_loopback(
    compose_doc: dict[str, Any],
) -> None:
    """Every published port must explicitly bind 127.0.0.1.

    Catches the easy slip of writing `5678:5678` instead of
    `127.0.0.1:5678:5678`. The former binds 0.0.0.0 and the service
    becomes reachable on the LAN if UFW is ever disabled.
    """
    offenders = []
    for name in ALLOWED_PUBLISHERS:
        svc = compose_doc["services"].get(name)
        if svc is None:
            continue
        for port_string in _iter_port_strings(svc):
            if not port_string.startswith(REQUIRED_BIND_PREFIX):
                offenders.append((name, port_string))
    assert offenders == [], (
        f"Published ports not bound to 127.0.0.1: {offenders}. "
        "Use '127.0.0.1:<port>:<port>' so a firewall lapse doesn't "
        "expose the service to the LAN."
    )


def test_allowed_publishers_target_only_their_listed_ports(
    compose_doc: dict[str, Any],
) -> None:
    """A service in the allow-list may only publish its listed ports.

    e.g. open-webui can publish 8080 but not 1234. Catches drift if
    someone adds a new published port without updating the allow-list.
    """
    offenders = []
    for name, allowed_targets in ALLOWED_PUBLISHERS.items():
        svc = compose_doc["services"].get(name)
        if svc is None:
            continue
        for port_string in _iter_port_strings(svc):
            target = _target_port(port_string)
            if target not in allowed_targets:
                offenders.append((name, port_string, allowed_targets))
    assert offenders == [], (
        "Allowed publishers expose unexpected target ports: "
        f"{offenders}. Update ALLOWED_PUBLISHERS or remove the port."
    )
