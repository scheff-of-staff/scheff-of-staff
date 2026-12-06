"""The stack's environment on the server (docs/secrets.md, S2c).

Two files, both mode 0600 in the scheff-of-staff folder:

- `.env`: settings (image tags, host names, model choices). The deploy
  renders it from env.j2.
- `secrets.env`: secrets. `scheff-secrets render` writes it from the
  secrets store, at each deploy and after `make secrets-set`.

COMPOSE is the compose command that reads both; load() returns both as
one dict, for the scripts that need a value (LiteLLM key registration,
Postgres role passwords). Standard library only.
"""
from __future__ import annotations

import re
from pathlib import Path

ENV_FILES = (".env", "secrets.env")
COMPOSE = ["docker", "compose", "-f", "compose/docker-compose.yml",
           "--env-file", ".env", "--env-file", "secrets.env"]
_LINE = re.compile(r"^([A-Za-z_][A-Za-z0-9_]*)=(.*)$")


class Missing(Exception):
    """One of the two files isn't there."""


def parse_env(text: str) -> dict[str, str]:
    out = {}
    for line in text.splitlines():
        m = _LINE.match(line)
        if m:
            out[m.group(1)] = m.group(2).strip()
    return out


def load(root: Path | str = ".") -> dict[str, str]:
    root = Path(root)
    env: dict[str, str] = {}
    for name in ENV_FILES:
        try:
            env |= parse_env((root / name).read_text(encoding="utf-8"))
        except FileNotFoundError:
            raise Missing(f"no {name} in {root.resolve()}: run this on the server, in the "
                          "scheff-of-staff folder, after `make deploy` has written it") from None
    return env
