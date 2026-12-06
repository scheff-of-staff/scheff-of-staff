#!/usr/bin/env python3
"""make settings-init: the deploy's settings, in a plain file.

Since S2c (docs/secrets.md) the secrets live in the store on the server,
and the deploy needs no Ansible vault. What it still needs from you are
settings, not secrets: the server's sudo user, timezone, tailnet name,
Tailscale host name and your SSH public key. They live in

    ansible/group_vars/control_plane/settings.yml

which is gitignored (it names your machines) and mode 0600. Ansible
loads it with the rest of group_vars.

    python3 scripts/settings_file.py init
        Asks for each setting that's missing or still a placeholder,
        checks it, and writes it into the file. Never changes a set
        value, and keeps every other line: settings.yml is also the place
        for your own non-secret overrides of group vars (it loads after
        main.yml, so it wins).

Moving from the vault, `make secrets-switch` writes this file from the
vault's values instead. The setting names are the catalog's settings
(config/secrets.toml) without their old "vault_" prefix. Standard
library only.
"""
from __future__ import annotations

import importlib.util
import json
import os
import re
import sys
import tempfile
from pathlib import Path
from typing import Callable

ROOT = Path(__file__).resolve().parent.parent
SETTINGS = ROOT / "ansible" / "group_vars" / "control_plane" / "settings.yml"


def _load(name: str):
    if name not in sys.modules:
        spec = importlib.util.spec_from_file_location(name, ROOT / "scripts" / f"{name}.py")
        mod = importlib.util.module_from_spec(spec)
        sys.modules[name] = mod
        spec.loader.exec_module(mod)
    return sys.modules[name]


_catalog = _load("secrets_catalog").load()
_vault_keys = _load("vault_keys")  # the setting checks vault-init used

# settings.yml key -> (what to ask, the catalog's vault key)
KEYS = {vk.removeprefix("vault_"): (prompt, vk) for vk, prompt in _catalog.settings.items()}
LISTS = {"ssh_public_keys"}

_KEY_LINE = re.compile(r"^([a-z_][a-z0-9_]*):[ \t]*(.*)$")
_ITEM_LINE = re.compile(r"^\s+-\s+(.*)$")


def _unquote(raw: str) -> str:
    raw = raw.strip()
    if len(raw) >= 2 and raw[0] == raw[-1] == '"':
        return json.loads(raw)
    return raw


def parse(text: str) -> dict[str, str | list[str]]:
    """Reads the file this module writes (and the example)."""
    out: dict[str, str | list[str]] = {}
    lines = text.splitlines()
    for i, line in enumerate(lines):
        m = _KEY_LINE.match(line)
        if not m:
            continue
        key, rest = m.group(1), m.group(2)
        if rest.strip():
            out[key] = _unquote(rest)
            continue
        items = []
        for nxt in lines[i + 1:]:
            im = _ITEM_LINE.match(nxt)
            if not im:
                break
            items.append(_unquote(im.group(1)))
        out[key] = items
    return out


def render(settings: dict) -> str:
    """JSON strings are valid YAML double-quoted scalars."""
    lines = ["# The deploy's settings (make settings-init). Not secrets, but they",
             "# name your machines: gitignored. Secrets live in the store on the",
             "# server (make secrets on the server).", ""]
    for key, (prompt, _) in KEYS.items():
        value = settings.get(key, "" if key not in LISTS else [])
        lines.append(f"# {prompt}")
        if key in LISTS:
            lines.append(f"{key}:")
            lines += [f"  - {json.dumps(v)}" for v in value]
        else:
            lines.append(f"{key}: {json.dumps(value)}")
    return "\n".join(lines) + "\n"


def set_value(text: str, key: str, value) -> str:
    """Puts one setting into the file's text: replaces its line (and its
    list items), or appends it. Every other line stays as it is."""
    rendered = ([f"{key}:"] + [f"  - {json.dumps(v)}" for v in value]) if isinstance(value, list) \
        else [f"{key}: {json.dumps(value)}"]
    lines = text.splitlines()
    for i, line in enumerate(lines):
        m = _KEY_LINE.match(line)
        if m and m.group(1) == key:
            end = i + 1
            if not m.group(2).strip():
                while end < len(lines) and _ITEM_LINE.match(lines[end]):
                    end += 1
            lines[i:end] = rendered
            return "\n".join(lines) + "\n"
    return (text.rstrip("\n") + "\n" if text.strip() else "") + "\n".join(rendered) + "\n"


def _unset(value) -> bool:
    if value in (None, "", []):
        return True
    return _vault_keys.is_placeholder(value)


def missing(settings: dict) -> list[str]:
    return sorted(k for k in KEYS if _unset(settings.get(k)))


def _ask_valid(key: str, ask: Callable[[str], str]) -> str:
    _, vault_key = KEYS[key]
    for _ in range(5):
        answer = ask(key).strip()
        err = _vault_keys.validate(vault_key, answer)
        if err is None:
            return answer
        print(f"  ✗ {err}", file=sys.stderr)
    raise SystemExit(f"✗ no valid value for {key}")


def write(path: Path, text: str) -> None:
    fd, tmp = tempfile.mkstemp(dir=path.parent, prefix=".settings.")
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            f.write(text)
        os.chmod(tmp, 0o600)
        os.replace(tmp, path)
    except BaseException:
        Path(tmp).unlink(missing_ok=True)
        raise


def init(path: Path, ask: Callable[[str], str]) -> list[str]:
    text = path.read_text(encoding="utf-8") if path.exists() else render({})
    todo = missing(parse(text))
    for key in todo:
        answer = _ask_valid(key, ask)
        text = set_value(text, key, [answer] if key in LISTS else answer)
    write(path, text)
    return todo


def _interactive(key: str) -> str:
    return input(f"{KEYS[key][0]}: ")


def main(argv: list[str]) -> int:
    if argv != ["init"]:
        print(__doc__, file=sys.stderr)
        return 2
    asked = init(SETTINGS, _interactive)
    rel = SETTINGS.relative_to(ROOT)
    print(f"✓ {rel}: " + (f"set {', '.join(asked)}" if asked else "every setting already set"))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
