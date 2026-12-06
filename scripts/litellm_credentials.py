#!/usr/bin/env python3
"""make litellm-credentials [NAME=openai|anthropic]: set the model-provider
keys in LiteLLM's own credentials (S2d, docs/secrets.md, "Provider keys
stay with the gateway"). The models in config/litellm/config.yaml name
these credentials (`openai`, `anthropic`); the keys aren't in the secrets
store.

Without NAME it offers each credential in turn; type the key at the
hidden prompt (or answer no to leave it as it is). With NAME it sets that
one, from the hidden prompt or a pipe. It creates the credential, or
updates it if it exists (a rotation). LiteLLM keeps the values encrypted
with LITELLM_SALT_KEY in its database. The admin UI (:8448/ui, Models +
Endpoints → LLM Credentials) does the same by hand.

Run on the server, from the scheff-of-staff folder, with LiteLLM up. It
runs inside the litellm container, where the master key already is; the
keys travel only in the program sent on python3's stdin, never on a
command line, and only names and outcomes are printed.

"""
from __future__ import annotations

import getpass
import json
import subprocess
import sys
from pathlib import Path
from typing import Callable

sys.path.insert(0, str(Path(__file__).resolve().parent))
import stack_env  # noqa: E402  (scripts/stack_env.py: .env + secrets.env)

COMPOSE = stack_env.COMPOSE
# (credential name, secrets.env variable, LiteLLM provider)
MANAGED = [("openai", "OPENAI_API_KEY", "openai"), ("anthropic", "ANTHROPIC_API_KEY", "anthropic")]


class Refused(Exception):
    pass


def wanted(env: dict[str, str]) -> list[dict]:
    return [{"name": name, "value": env[var], "provider": provider}
            for name, var, provider in MANAGED if env.get(var, "").strip()]


def program(creds: list[dict]) -> str:
    """The Python run inside the litellm container (stdlib only)."""
    return f'''import json, os, urllib.error, urllib.request
MASTER = os.environ.get("LITELLM_MASTER_KEY", "")
CREDS = {json.dumps(creds)}

def call(method, path, body=None):
    req = urllib.request.Request("http://127.0.0.1:4000" + path, method=method,
        data=None if body is None else json.dumps(body).encode(),
        headers={{"Authorization": "Bearer " + MASTER, "Content-Type": "application/json"}})
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, b""
    except Exception:
        return 0, b""

def report(name, status, detail=""):
    print(json.dumps({{"name": name, "status": status, "detail": detail}}))

st, body = call("GET", "/credentials")
if not MASTER or st != 200:
    for c in CREDS:
        report(c["name"], "error", "no LITELLM_MASTER_KEY" if not MASTER else "listing credentials answered " + str(st))
    raise SystemExit
have = {{c.get("credential_name") for c in json.loads(body).get("credentials", [])}}
for c in CREDS:
    payload = {{"credential_name": c["name"], "credential_values": {{"api_key": c["value"]}},
               "credential_info": {{"custom_llm_provider": c["provider"], "managed_by": "make litellm-credentials"}}}}
    if c["name"] in have:
        st, _ = call("PATCH", "/credentials/" + c["name"], payload)
        report(c["name"], "updated" if st == 200 else "error", "" if st == 200 else str(st))
    else:
        st, _ = call("POST", "/credentials", payload)
        report(c["name"], "created" if st == 200 else "error", "" if st == 200 else str(st))
'''


def ask_values(only: str | None, confirm: Callable[[str], bool], secret: Callable[[str], str]) -> dict[str, str]:
    """{variable: key} for the credentials to set, from hidden prompts."""
    names = {name: var for name, var, _ in MANAGED}
    if only is not None and only not in names:
        raise Refused(f"no credential {only!r}: make litellm-credentials NAME=openai or NAME=anthropic")
    out = {}
    for name, var, _ in MANAGED:
        if only is not None and name != only:
            continue
        if only is None and not confirm(f"Set the {name} key in LiteLLM now?"):
            continue
        value = secret(f"{name} API key (hidden): ").strip()
        if value:
            out[var] = value
    return out


def _confirm(question: str) -> bool:
    return input(f"{question} [y/N] ").strip().lower() in ("y", "yes")


def _secret(label: str) -> str:
    if sys.stdin.isatty():
        return getpass.getpass(label)
    return sys.stdin.read()


def docker_run(argv: list[str], stdin: str = "") -> str:
    res = subprocess.run(argv, input=stdin, text=True, capture_output=True)
    if res.returncode != 0:
        raise Refused(f"running in the litellm container failed (exit {res.returncode}); is litellm up?")
    return res.stdout


def sync(env: dict[str, str], run=docker_run) -> int:
    creds = wanted(env)
    if not creds:
        print("· nothing to copy: no provider key given")
        return 0
    out = run(COMPOSE + ["exec", "-T", "litellm", "python3", "-"], stdin=program(creds))
    failed = False
    for line in out.splitlines():
        try:
            r = json.loads(line)
        except ValueError:
            continue
        bad = r.get("status") == "error"
        failed = failed or bad
        detail = f" ({r['detail']})" if r.get("detail") else ""
        print(f"{'✗' if bad else '✓'} credential {r.get('name')}: {r.get('status')}{detail}")
    return 1 if failed else 0


def main(argv: list[str]) -> int:
    try:
        only = argv[0] if argv and argv[0] else None
        if only is None and not sys.stdin.isatty():
            raise Refused("without a terminal, name one: make litellm-credentials NAME=openai (the key on stdin)")
        return sync(ask_values(only, _confirm, _secret))
    except Refused as e:
        print(f"✗ {e}")
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
