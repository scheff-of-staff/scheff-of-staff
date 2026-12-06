#!/usr/bin/env python3
"""make litellm-keys: register the services' own LiteLLM keys. Run on
the server, from the scheff-of-staff folder, after a deploy that
rendered a new key into .env.

Open WebUI used to talk to LiteLLM with the master key, which can
create and delete keys and users. It now has its own ordinary key
(OPENWEBUI_LITELLM_KEY; compose adds LiteLLM's required "sk-" prefix).
The value is generated into the vault like any secret; this makes
LiteLLM accept it:

  - look the key up by its hash (/key/info): registered already, done;
  - otherwise delete the service's previous key by alias (a rotation)
    and register this one under that alias (/key/generate).

It runs inside the litellm container, where the master key already is.
The key travels on stdin, never on a command line, and only the alias
and the outcome are printed.

  make litellm-keys                  register what's missing
  make litellm-keys ARGS=--dry-run   only report what's registered
"""
from __future__ import annotations

import hashlib
import json
import re
import subprocess
import sys

COMPOSE = ["docker", "compose", "-f", "compose/docker-compose.yml", "--env-file", ".env"]
# (LiteLLM key alias, .env variable holding the value without "sk-")
MANAGED = [("scheff-open-webui", "OPENWEBUI_LITELLM_KEY")]
VALUE_RE = re.compile(r"^[A-Za-z0-9_-]{32,128}$")


class Refused(Exception):
    pass


def parse_env(text: str) -> dict[str, str]:
    out = {}
    for line in text.splitlines():
        m = re.match(r"^([A-Za-z_][A-Za-z0-9_]*)=(.*)$", line)
        if m:
            out[m.group(1)] = m.group(2).strip()
    return out


def managed_keys(env: dict[str, str]) -> list[tuple[str, str]]:
    keys = []
    for alias, var in MANAGED:
        value = env.get(var, "")
        if value.startswith("sk-"):
            raise Refused(f"{var} should be the bare value; compose adds the sk- prefix")
        if not VALUE_RE.match(value):
            raise Refused(f"{var} is missing or unusable in .env (make vault-fill, then make deploy)")
        keys.append((alias, "sk-" + value))
    return keys


def program(keys: list[tuple[str, str]], dry_run: bool) -> str:
    """The Python run inside the litellm container (stdlib only)."""
    entries = [[alias, key, hashlib.sha256(key.encode()).hexdigest()] for alias, key in keys]
    register = "" if dry_run else '''
    call("POST", "/key/delete", {"key_aliases": [alias]})
    st = call("POST", "/key/generate", {"key": key, "key_alias": alias,
                                        "metadata": {"managed_by": "make litellm-keys"}})
    report(alias, "registered" if st == 200 else "error", "" if st == 200 else str(st))
'''
    return f'''import json, os, urllib.error, urllib.request
MASTER = os.environ.get("LITELLM_MASTER_KEY", "")
KEYS = {json.dumps(entries)}

def call(method, path, body=None):
    req = urllib.request.Request("http://127.0.0.1:4000" + path, method=method,
        data=None if body is None else json.dumps(body).encode(),
        headers={{"Authorization": "Bearer " + MASTER, "Content-Type": "application/json"}})
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            return r.status
    except urllib.error.HTTPError as e:
        return e.code
    except Exception:
        return 0

def report(alias, status, detail=""):
    print(json.dumps({{"alias": alias, "status": status, "detail": detail}}))

for alias, key, digest in KEYS:
    if not MASTER:
        report(alias, "error", "no LITELLM_MASTER_KEY in the litellm container")
        continue
    st = call("GET", "/key/info?key=" + digest)
    if st == 200:
        report(alias, "already registered")
        continue
    if st != 404:
        report(alias, "error", "key lookup answered " + str(st))
        continue
    {"report(alias, 'not registered')" if dry_run else "pass"}{register}
'''


def docker_run(cmd: list[str], stdin: str = "") -> str:
    res = subprocess.run(cmd, input=stdin, text=True, capture_output=True)
    if res.returncode != 0:
        raise Refused(f"running in the litellm container failed (exit {res.returncode}); is litellm up?")
    return res.stdout


def register(env: dict[str, str], run=docker_run, dry_run: bool = False) -> int:
    keys = managed_keys(env)
    out = run(COMPOSE + ["exec", "-T", "litellm", "python3", "-"], stdin=program(keys, dry_run))
    failed = False
    for line in out.splitlines():
        try:
            r = json.loads(line)
        except ValueError:
            continue
        detail = f" ({r['detail']})" if r.get("detail") else ""
        mark = "✗" if r.get("status") == "error" else "✓"
        failed = failed or r.get("status") == "error"
        print(f"{mark} {r.get('alias')}: {r.get('status')}{detail}")
    return 1 if failed else 0


def main(argv: list[str]) -> int:
    try:
        env = parse_env(open(".env", encoding="utf-8").read())
    except OSError:
        print("No .env here: run this on the server, from the scheff-of-staff folder.")
        return 2
    try:
        return register(env, dry_run="--dry-run" in argv)
    except Refused as e:
        print(f"✗ {e}")
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
