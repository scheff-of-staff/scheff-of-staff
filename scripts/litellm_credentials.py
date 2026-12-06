#!/usr/bin/env python3
"""make litellm-credentials: copy the model-provider keys from the
secrets store into LiteLLM's own credentials (S2d, docs/secrets.md,
"Provider keys stay with the gateway").

For each provider key set in secrets.env (OPENAI_API_KEY,
ANTHROPIC_API_KEY) it creates a LiteLLM credential with a fixed name
(openai, anthropic), or updates it if it exists, so running it again
after a rotation brings LiteLLM up to date. LiteLLM keeps the values
encrypted with LITELLM_SALT_KEY in its database.

Run on the server, from the scheff-of-staff folder, with LiteLLM up. It
runs inside the litellm container, where the master key already is; the
keys travel only in the program sent on python3's stdin, never on a
command line, and only names and outcomes are printed.

Until the models in config/litellm/config.yaml name these credentials
(S2d step 2b), LiteLLM still uses the keys from secrets.env; copying them
first means the switch never leaves a model without a key.
"""
from __future__ import annotations

import json
import subprocess
import sys
from pathlib import Path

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


def docker_run(argv: list[str], stdin: str = "") -> str:
    res = subprocess.run(argv, input=stdin, text=True, capture_output=True)
    if res.returncode != 0:
        raise Refused(f"running in the litellm container failed (exit {res.returncode}); is litellm up?")
    return res.stdout


def sync(env: dict[str, str], run=docker_run) -> int:
    creds = wanted(env)
    if not creds:
        print("· nothing to copy: no provider key is set in secrets.env")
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
        return sync(stack_env.load())
    except stack_env.Missing as e:
        print(f"✗ {e}")
        return 2
    except Refused as e:
        print(f"✗ {e}")
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
