#!/usr/bin/env python3
"""make secrets-copy NAME=…: put one secret on the controller's clipboard.

No command shows a secret's value (docs/secrets.md), but some generated
values have to be pasted somewhere: the writer's and reader's sign-in
tokens, WRITER_API_TOKEN for a script, the research-create token for the
Open WebUI tool's Token valve. This reads that one value from the
server's rendered file (secrets.env, or intake-sources.env for an extra
mailbox's token) over SSH and hands it to the clipboard tool on its
stdin. It never prints the value, writes it to a file or puts it on a
command line, and the server's journal records the name (`journalctl -t
scheff-secrets`). Paste it, then copy something else over it.

The server is `scheff_user@scheff_hostname` from settings.yml, the same
host the deploy reaches; SCHEFF_SSH=user@host overrides it. Clipboard:
pbcopy (macOS), wl-copy, xclip or xsel. Standard library only.
"""
from __future__ import annotations

import importlib.util
import os
import re
import shutil
import subprocess
import sys
from pathlib import Path
from typing import Callable

ROOT = Path(__file__).resolve().parent.parent
SETTINGS = ROOT / "ansible" / "group_vars" / "control_plane" / "settings.yml"
SERVER_ROOT = "/opt/scheff-of-staff"  # scheff_root in group_vars/control_plane/main.yml
NAME_RE = re.compile(r"[A-Z][A-Z0-9_]*")
CLIPBOARDS = [["pbcopy"], ["wl-copy"], ["xclip", "-selection", "clipboard"], ["xsel", "--clipboard", "--input"]]


class Refused(Exception):
    pass


def _load(name: str):
    if name not in sys.modules:
        spec = importlib.util.spec_from_file_location(name, ROOT / "scripts" / f"{name}.py")
        mod = importlib.util.module_from_spec(spec)
        sys.modules[name] = mod
        spec.loader.exec_module(mod)
    return sys.modules[name]


def source_file(name: str) -> str:
    """The server file that holds NAME, or Refused."""
    if not NAME_RE.fullmatch(name or ""):
        raise Refused("usage: make secrets-copy NAME=SOME_SECRET (a name from 'make secrets' on the server)")
    catalog = _load("secrets_catalog").load()
    s = catalog.secrets.get(name)
    if s is not None and not s.many:
        if "deploy" in s.used_by:
            raise Refused(f"{name} isn't kept: the deploy asks for it when it's needed")
        if s.unused or not s.used_by:
            raise Refused(f"{name} isn't used by anything, so it isn't on the server")
        return "secrets.env"
    for s in catalog.secrets.values():
        if s.many:
            head, tail = s.name.split("*")
            if re.fullmatch(re.escape(head) + r"[A-Z0-9_]+" + re.escape(tail), name):
                return "intake-sources.env"
    raise Refused(f"{name} isn't in the secrets catalog (config/secrets.toml)")


def remote_command(name: str, file: str) -> str:
    """NAME is checked against NAME_RE before it gets here."""
    return (f"logger -t scheff-secrets 'secrets-copy: {name} copied to a controller clipboard' 2>/dev/null; "
            f"grep -m1 '^{name}=' {SERVER_ROOT}/{file} | cut -d= -f2-")


def ssh_target(settings: dict) -> str:
    override = os.environ.get("SCHEFF_SSH", "").strip()
    if override:
        return override
    user, host = settings.get("scheff_user"), settings.get("scheff_hostname")
    if not user or not host:
        raise Refused("no scheff_user/scheff_hostname in settings.yml (make settings-init), or set SCHEFF_SSH=user@host")
    return f"{user}@{host}"


def clipboard_tool(which: Callable[[str], object]) -> list[str] | None:
    for tool in CLIPBOARDS:
        if which(tool[0]):
            return tool
    return None


def copy(name: str, target: str, run=subprocess.run, clip: list[str] | None = None) -> int:
    file = source_file(name)
    r = run(["ssh", target, remote_command(name, file)], capture_output=True, text=True)
    if r.returncode != 0:
        why = (r.stderr or "").strip().splitlines()
        print(f"✗ couldn't read it from {target}: {why[-1] if why else 'ssh failed'}")
        return 1
    value = r.stdout.rstrip("\n")
    if not value:
        print(f"✗ {name} isn't set on the server (make secrets there; make secrets-set or secrets-generate)")
        return 1
    if run(clip, input=value, text=True).returncode != 0:
        print(f"✗ the clipboard tool ({clip[0]}) failed; nothing copied")
        return 1
    print(f"✓ {name}: copied to the clipboard ({len(value)} characters). Paste it, then copy something else over it.")
    return 0


def main(argv: list[str]) -> int:
    try:
        name = argv[0] if argv else ""
        source_file(name)  # check the name before anything else
        clip = clipboard_tool(shutil.which)
        if clip is None:
            raise Refused("no clipboard tool (pbcopy, wl-copy, xclip or xsel); nothing copied")
        settings = _load("settings_file").parse(SETTINGS.read_text(encoding="utf-8")) if SETTINGS.exists() else {}
        return copy(name, ssh_target(settings), clip=clip)
    except Refused as e:
        print(f"✗ {e}")
        return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
