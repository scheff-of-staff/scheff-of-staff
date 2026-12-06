#!/usr/bin/env python3
"""The server's secrets commands around scheff-secrets (docs/secrets.md,
S2c). Run on the server, from the scheff-of-staff folder, through make:

    make secrets-init      first setup: the store (the recovery key is
                           shown once), then everything secrets-fill does
    make secrets-fill      generate the tokens the stack needs, offer to
                           set the keys you bring, list what comes later
    make secrets-set NAME=…        save a value (hidden prompt or a pipe)
    make secrets-generate NAME=…   generate a token (REPLACE=1 replaces)
    make secrets-render    write secrets.env and intake-sources.env
    make secrets-delete NAME=…     remove a value the catalog no longer
                           lists (retired); never a live secret
    (the deploy) generate-missing: generate any token the stack or a
                           profile needs that isn't set, e.g. one a new
                           release added; asks nothing, replaces nothing

After a set or generate, it writes secrets.env again and offers to do
what the change needs: recreate the running services that use the value,
set a Postgres role's new password, register a key with LiteLLM. A value
marked rotate = "confirm" (a sign-in token) asks first.

scheff-secrets asks for values itself and never prints one, so this
script never holds a value. It runs scheff-secrets with sudo (its key is
sealed with systemd-creds, root only). Standard library only.
"""
from __future__ import annotations

import contextlib
import importlib.util
import json
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BIN = "/usr/local/bin/scheff-secrets"
STORE = ROOT / "secrets"
NAME_RE = re.compile(r"[A-Z][A-Z0-9_]*")
NOT_SERVICES = {"host", "deploy"}


def _load(name: str):
    if name not in sys.modules:
        spec = importlib.util.spec_from_file_location(name, ROOT / "scripts" / f"{name}.py")
        mod = importlib.util.module_from_spec(spec)
        sys.modules[name] = mod
        spec.loader.exec_module(mod)
    return sys.modules[name]


catalog_mod = _load("secrets_catalog")
stack_env = _load("stack_env")
litellm_keys = _load("litellm_keys")


# ── the plan and the follow-ups (pure) ────────────────────────────────

def valid_name(name: str) -> bool:
    return NAME_RE.fullmatch(name) is not None


def plan(catalog, have: set[str]) -> list[tuple[str, object]]:
    """(action, secret) for each secret the stack reads that isn't set:
    generate (the stack or a profile needs it), off (an optional token:
    off until asked for by name), ask (a provider key), later (made in
    another tool). Per-item, deploy-only and unused entries (kept in the
    catalog with a reason, read by nothing) aren't part of it."""
    out = []
    for s in catalog.secrets.values():
        if not s.in_env or s.unused or s.name in have:
            continue
        if s.kind == "generated":
            out.append(("off" if s.required == "optional" else "generate", s))
        elif s.prompt and not s.where:
            out.append(("ask", s))
        else:
            out.append(("later", s))
    return out


def first_sentence(line: str) -> str:
    """scheff-secrets ends a change with "Render, then recreate …",
    which this script does itself."""
    line = line.strip()
    head, sep, _ = line.partition(". Render, then")
    return head + "." if sep else line


def missing_generated(catalog, have: set[str]) -> list:
    """The tokens generate-missing makes: plan()'s "generate" entries."""
    return [s for action, s in plan(catalog, have) if action == "generate"]


def set_names(status_doc: dict) -> set[str]:
    return {s["name"] for s in status_doc.get("secrets", []) if s.get("set")}


def entry_for(catalog, name: str):
    s = catalog.secrets.get(name)
    if s is not None and not s.many:
        return s
    for s in catalog.secrets.values():
        if s.many:
            head, tail = s.name.split("*")
            if re.fullmatch(re.escape(head) + r"[A-Z0-9_]+" + re.escape(tail), name):
                return s
    return None


def follow_up(s) -> str:
    """What a new value needs: recreate, postgres (set the role's
    password, then recreate), or none."""
    if s.rotate == "never" or not set(s.used_by) - NOT_SERVICES:
        return "none"
    return "postgres" if s.rotate == "postgres-role" else "recreate"


def to_recreate(s, running: set[str]) -> list[str]:
    users = set(s.used_by) - NOT_SERVICES
    if s.rotate == "postgres-role":
        users.discard("postgres")  # takes the new password with ALTER ROLE
    return sorted(users & running)


def registers_with_litellm(name: str) -> bool:
    return name in {var for _, var in litellm_keys.MANAGED}


def needs_confirm(s, already_set: bool) -> bool:
    return s.rotate == "confirm" and already_set


# ── running things ────────────────────────────────────────────────────

def bin_run(*args: str, **kw) -> subprocess.CompletedProcess:
    return subprocess.run(["sudo", BIN, "-dir", str(STORE), *args], cwd=ROOT, **kw)


def bin_change(*args: str) -> int:
    """A set or generate: the hidden prompt (stderr) and stdin pass
    through; of its stdout, only what happened is shown."""
    r = bin_run(*args, stdout=subprocess.PIPE, text=True)
    if r.stdout.strip():
        print(first_sentence(r.stdout))
    return r.returncode


@contextlib.contextmanager
def catalog_file():
    """The catalog as JSON (names and rules, no values) in a temporary
    file: set, generate and import read their stdin themselves."""
    fd, path = tempfile.mkstemp(prefix="scheff-catalog.", suffix=".json")
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            json.dump(catalog_mod.to_json(catalog_mod.load()), f)
        yield path
    finally:
        os.unlink(path)


def store_exists() -> bool:
    return subprocess.run(["sudo", "test", "-f", str(STORE / "store.age")]).returncode == 0


def status_doc(cat: str) -> dict:
    r = bin_run("status", "-catalog", cat, "-json", capture_output=True, text=True)
    if r.returncode not in (0, 1):
        raise SystemExit(f"✗ scheff-secrets status: {r.stderr.strip()}")
    return json.loads(r.stdout)


def render(cat: str) -> int:
    return bin_run("render", "-catalog", cat,
                   "-env-out", str(ROOT / "secrets.env"),
                   "-many-out", str(ROOT / "intake-sources.env"),
                   "-owner", f"{os.getuid()}:{os.getgid()}").returncode


def running_services() -> set[str]:
    r = subprocess.run(stack_env.COMPOSE + ["ps", "--services", "--status", "running"],
                       cwd=ROOT, capture_output=True, text=True)
    return set(r.stdout.split()) if r.returncode == 0 else set()


def ask_yes(question: str) -> bool:
    if not sys.stdin.isatty():
        return False
    return input(f"{question} [y/N] ").strip().lower() in ("y", "yes")


# ── commands ──────────────────────────────────────────────────────────

def cmd_init() -> int:
    if store_exists():
        print("The store exists already; filling in what's missing.")
        return cmd_fill()
    if bin_run("init").returncode != 0:
        return 1
    if sys.stdin.isatty():
        input("\nSaved it in your password manager? Press Enter to clear the screen and go on. ")
        print("\033[H\033[2J\033[3J", end="", flush=True)  # the screen and its scrollback
    return cmd_fill()


def cmd_fill() -> int:
    with catalog_file() as cat:
        catalog = catalog_mod.load()
        off, later = [], []
        for action, s in plan(catalog, set_names(status_doc(cat))):
            if action == "generate":
                bin_change("generate", "-catalog", cat, s.name)
            elif action == "ask":
                print(f"\n{s.name}: {s.about}")
                if ask_yes(f"Set {s.prompt or s.name} now?"):
                    bin_change("set", "-catalog", cat, s.name)
                else:
                    print(f"· skipped; that feature stays off (later: make secrets-set NAME={s.name})")
            elif action == "off":
                off.append(s.name)
            else:
                later.append(s)
        if off:
            print("\n· Off until you turn them on (make secrets-generate NAME=…): " + ", ".join(off))
        if later:
            print("\nLater, once the tool that makes them is running (make secrets-set NAME=…):")
            for s in later:
                print(f"  {s.name}: {s.where or s.about}")
        print()
        rc = render(cat)
        print()
        bin_run("status", "-catalog", cat)
    print("\nNext: make deploy on the controller. Running services pick new values up when they're recreated.")
    return rc


def cmd_change(verb: str, name: str, replace: bool) -> int:
    if not valid_name(name):
        print(f"✗ usage: make secrets-{verb} NAME=SOME_SECRET (a name from 'make secrets')", file=sys.stderr)
        return 2
    catalog = catalog_mod.load()
    s = entry_for(catalog, name)
    if s is None:
        print(f"✗ {name} isn't in the secrets catalog (config/secrets.toml)", file=sys.stderr)
        return 2
    with catalog_file() as cat:
        already = name in set_names(status_doc(cat))
        if needs_confirm(s, already):
            print(f"{name}: {s.about}")
            if not ask_yes("Changing it signs you out where it's used. Go ahead?"):
                print("Nothing changed.")
                return 1
        args = [verb, "-catalog", cat] + (["-replace"] if replace else []) + [name]
        if bin_change(*args) != 0:
            return 1
        return apply(s, name, cat)


def apply(s, name: str, cat: str) -> int:
    """After a change: secrets.env again, then what the change needs."""
    if render(cat) not in (0, 1):
        return 1
    action = follow_up(s)
    if action == "none" and not registers_with_litellm(name):
        return 0
    running = running_services()
    services = to_recreate(s, running)
    steps = []
    if registers_with_litellm(name) and "litellm" in running:
        steps.append(("register the new key with LiteLLM", ["python3", "scripts/litellm_keys.py"]))
    if action == "postgres" and "postgres" in running:
        steps.append(("set the role's new password in Postgres", ["python3", "scripts/pg_passwords.py"]))
    if services:
        steps.append((f"recreate {', '.join(services)}",
                      stack_env.COMPOSE + ["up", "-d", "--no-deps", "--force-recreate", *services]))
    if not steps:
        print("Nothing running uses it yet; it's in secrets.env for when it starts.")
        return 0
    question = "Now " + ", then ".join(what for what, _ in steps) + "?"
    if not ask_yes(question):
        print("Not done. To do it later, in this folder:")
        for _, cmd in steps:
            print("  " + " ".join(cmd))
        return 0
    for what, cmd in steps:
        if subprocess.run(cmd, cwd=ROOT).returncode != 0:
            print(f"✗ couldn't {what}; the new value is saved and in secrets.env")
            return 1
    return 0


def cmd_generate_missing() -> int:
    with catalog_file() as cat:
        todo = missing_generated(catalog_mod.load(), set_names(status_doc(cat)))
        for s in todo:
            if bin_change("generate", "-catalog", cat, s.name) != 0:
                return 1
    if not todo:
        print("nothing to generate")
    return 0


def cmd_delete(name: str) -> int:
    if not valid_name(name):
        print("✗ usage: make secrets-delete NAME=SOME_RETIRED_NAME", file=sys.stderr)
        return 2
    with catalog_file() as cat:
        return bin_run("delete", "-catalog", cat, name).returncode


def cmd_render() -> int:
    with catalog_file() as cat:
        return render(cat)


def main(argv: list[str]) -> int:
    sys.stdout.reconfigure(line_buffering=True)  # in order with scheff-secrets' own output
    match argv:
        case ["init"]:
            return cmd_init()
        case ["fill"]:
            return cmd_fill()
        case ["render"]:
            return cmd_render()
        case ["generate-missing"]:
            return cmd_generate_missing()
        case ["delete", name]:
            return cmd_delete(name)
        case ["set", name]:
            return cmd_change("set", name, False)
        case ["generate", name]:
            return cmd_change("generate", name, False)
        case ["generate", name, "--replace"]:
            return cmd_change("generate", name, True)
    print(__doc__, file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
