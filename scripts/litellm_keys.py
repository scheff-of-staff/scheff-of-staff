#!/usr/bin/env python3
"""make litellm-keys: register the services' own LiteLLM keys. Run on
the server, from the scheff-of-staff folder, after a deploy that
rendered a new key into secrets.env.

Open WebUI and the dashboard used to talk to LiteLLM with the master
key, which can create and delete keys and users. Each now has keys of
its own, held to what it does (the values without LiteLLM's "sk-",
which compose or the dashboard adds):

  - OPENWEBUI_LITELLM_KEY: Open WebUI's chat key, an ordinary key;
  - SPA_LITELLM_KEY: the dashboard's search key, embeddings only;
  - SPA_USAGE_KEY: the dashboard's usage key, the spend log and the
    tag totals only. Its owner is a view-only admin user
    (proxy_admin_viewer): LiteLLM shows that role every call's spend
    and refuses it every model call and every write.

The values are generated into the secrets store like any secret; this
makes LiteLLM accept them:

  - look the key up by its hash (/key/info): registered already, done;
  - otherwise set up its owner if it has one (/user/new, or /user/update
    when the user exists), delete the service's previous key by alias
    (a rotation) and register this one under that alias (/key/generate).

A dashboard key that secrets.env doesn't hold yet is skipped with a
note (the next deploy generates it); Open WebUI's must be there.

It runs inside the litellm container, where the master key already is.
The keys travel on stdin, never on a command line, and only the alias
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
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import stack_env  # noqa: E402  (scripts/stack_env.py: .env + secrets.env)

COMPOSE = stack_env.COMPOSE
parse_env = stack_env.parse_env

# (LiteLLM key alias, variable holding the value without "sk-")
MANAGED = [
    ("scheff-open-webui", "OPENWEBUI_LITELLM_KEY"),
    ("scheff-dashboard-search", "SPA_LITELLM_KEY"),
    ("scheff-dashboard-usage", "SPA_USAGE_KEY"),
]
# Added after the first deploys: skipped with a note until secrets.env
# holds them, so registering Open WebUI's key never waits on them.
LATER = {"SPA_LITELLM_KEY", "SPA_USAGE_KEY"}
# What each key may do beyond an ordinary key: the only routes it may
# call (exact paths; LiteLLM refuses the rest) and the user that owns
# it, whose role LiteLLM applies to the key.
RIGHTS = {
    "scheff-dashboard-search": {"allowed_routes": ["/embeddings", "/v1/embeddings"]},
    "scheff-dashboard-usage": {
        "allowed_routes": ["/spend/logs/v2", "/spend/tags"],
        "user": {"user_id": "scheff-dashboard-usage", "user_role": "proxy_admin_viewer"},
    },
}
VALUE_RE = re.compile(r"^[A-Za-z0-9_-]{32,128}$")


class Refused(Exception):
    pass


def managed_keys(env: dict[str, str]) -> list[tuple[str, str]]:
    keys = []
    for alias, var in MANAGED:
        value = env.get(var, "")
        if not value and var in LATER:
            continue
        if value.startswith("sk-"):
            raise Refused(f"{var} should be the bare value; compose adds the sk- prefix")
        if not VALUE_RE.match(value):
            raise Refused(f"{var} is missing or unusable in secrets.env (make secrets-generate NAME={var})")
        keys.append((alias, "sk-" + value))
    return keys


def not_yet_set(env: dict[str, str]) -> list[tuple[str, str]]:
    """The (alias, variable) of each later key secrets.env doesn't hold yet."""
    return [(alias, var) for alias, var in MANAGED if var in LATER and not env.get(var, "")]


def program(keys: list[tuple[str, str]], dry_run: bool) -> str:
    """The Python run inside the litellm container (stdlib only). The
    keys go in as a JSON string the program decodes, since JSON's true,
    false and null aren't Python."""
    entries = [{"alias": alias, "key": key, "digest": hashlib.sha256(key.encode()).hexdigest(),
                "routes": RIGHTS.get(alias, {}).get("allowed_routes", []),
                "user": RIGHTS.get(alias, {}).get("user")} for alias, key in keys]
    register = "" if dry_run else '''
    user = k["user"]
    if user:
        st = call("POST", "/user/new", dict(user, auto_create_key=False))
        if st != 200:
            st = call("POST", "/user/update", user)
        if st != 200:
            report(alias, "error", "setting up its user answered " + str(st))
            continue
    call("POST", "/key/delete", {"key_aliases": [alias]})
    body = {"key": key, "key_alias": alias, "metadata": {"managed_by": "make litellm-keys"}}
    if k["routes"]:
        body["allowed_routes"] = k["routes"]
    if user:
        body["user_id"] = user["user_id"]
    st = call("POST", "/key/generate", body)
    report(alias, "registered" if st == 200 else "error", "" if st == 200 else str(st))
'''
    return f'''import json, os, urllib.error, urllib.request
MASTER = os.environ.get("LITELLM_MASTER_KEY", "")
KEYS = json.loads({json.dumps(json.dumps(entries))})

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

for k in KEYS:
    alias, key, digest = k["alias"], k["key"], k["digest"]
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
    for alias, var in not_yet_set(env):
        print(f"– {alias}: skipped ({var} isn't in secrets.env yet; the next deploy generates it)")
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
        env = stack_env.load()
    except stack_env.Missing as e:
        print(f"✗ {e}")
        return 2
    try:
        return register(env, dry_run="--dry-run" in argv)
    except Refused as e:
        print(f"✗ {e}")
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
