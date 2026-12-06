#!/usr/bin/env python3
"""make drift: compare running containers with what compose would start
now (every profile), and say which make target brings each one in line.

A deploy changes .env (image tags) and synced files, but nothing
restarts a service, so a new pin can sit unused. Three kinds of drift:

  stale        the container runs a different image than is pinned
  rebuilt      a locally built image was rebuilt after its container
               started (docker shows the old image's ID, not its name)
  not-running  a service compose defines has no running container

Run on the server, from the scheff-of-staff folder. Output names
services and images only.
"""

import json
import re
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import stack_env  # noqa: E402  (scripts/stack_env.py: .env + secrets.env)

COMPOSE = stack_env.COMPOSE

# The make target that (re)starts each service; anything else: make up.
FIX = {
    "spa": "make build-spa",
    "scheff-writer": "make writer-up",
    "scheff-reader": "make reader-up",
    "scheff-intake": "make intake-up",
    "forager": "make research-up",
    "scheff-runner": "make research-up",
}

IMAGE_ID = re.compile(r"^(sha256:)?[0-9a-f]{12,64}$")


@dataclass
class Row:
    service: str
    kind: str      # stale | rebuilt | not-running
    running: str   # image the container runs ("" when not running)
    pinned: str    # image compose would start
    fix: str


def parse_config(text: str) -> dict[str, dict]:
    """`docker compose config --format json` -> service -> {image, container}."""
    services = json.loads(text).get("services", {})
    return {name: {"image": svc.get("image", ""), "container": svc.get("container_name", name)}
            for name, svc in services.items()}


def parse_ps(text: str) -> dict[str, dict]:
    """`docker ps -a --format '{{json .}}'` (one object per line) -> container -> {image, state}."""
    out = {}
    for line in text.splitlines():
        if line.strip():
            r = json.loads(line)
            out[r["Names"]] = {"image": r.get("Image", ""), "state": r.get("State", "")}
    return out


def compare(config: dict[str, dict], ps: dict[str, dict]) -> list[Row]:
    rows = []
    for service, want in sorted(config.items()):
        fix = FIX.get(service, "make up")
        have = ps.get(want["container"])
        if not have or have["state"] != "running":
            rows.append(Row(service, "not-running", "", want["image"], fix))
        elif have["image"] == want["image"]:
            continue
        elif IMAGE_ID.match(have["image"]):
            rows.append(Row(service, "rebuilt", have["image"], want["image"], fix))
        else:
            rows.append(Row(service, "stale", have["image"], want["image"], fix))
    return rows


def report(rows: list[Row]) -> str:
    if not rows:
        return "✓ every service runs the image that's pinned."
    words = {"stale": "runs a different image than the pin", "rebuilt": "image rebuilt since it started", "not-running": "not running"}
    lines = []
    for r in rows:
        lines.append(f"✗ {r.service}: {words[r.kind]}")
        if r.running:
            lines.append(f"    running {r.running}")
        lines.append(f"    pinned  {r.pinned}")
        lines.append(f"    fix:    {r.fix}")
    if any(r.kind == "not-running" for r in rows):
        lines.append("Services you don't use (an optional profile you never started) show as not running; that's fine.")
    return "\n".join(lines)


def main() -> int:
    try:
        cfg = subprocess.run(COMPOSE + ["--profile", "*", "config", "--format", "json"],
                             capture_output=True, text=True, check=True).stdout
        ps = subprocess.run(["docker", "ps", "-a", "--format", "{{json .}}"],
                            capture_output=True, text=True, check=True).stdout
    except subprocess.CalledProcessError as e:
        print(f"✗ couldn't read compose or docker state: {e.stderr.strip().splitlines()[-1] if e.stderr else e}")
        return 1
    print(report(compare(parse_config(cfg), parse_ps(ps))))
    return 0


if __name__ == "__main__":
    sys.exit(main())
