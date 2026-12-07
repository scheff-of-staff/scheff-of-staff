#!/usr/bin/env python3
"""make litellm-env-login ARGS=off|on|status: turn LiteLLM's shared admin
sign-in (user LITELLM_UI_USERNAME, password LITELLM_UI_PASSWORD) off, back
on, or show whether it's on.

Once you have your own admin account in LiteLLM (admin UI → Internal
Users → Invite User, role Admin (All Permissions), then the invitation
link to set its password), turn the shared sign-in off: anyone holding
that one static password could otherwise sign in as admin.

The setting (general_settings.disable_env_credential_login) is stored in
LiteLLM's database for this install, not in config/litellm/config.yaml:
in the shared config it would lock a new install out before its owner had
an account, and LiteLLM refuses database changes to keys the config file
sets. It applies at once, no restart.

`off` is refused unless LiteLLM has a proxy admin other than the shared
one (`default_user_id`) with an email. `status` lists the ones it counts
(id, email, created), so you can tell which accounts those are. Locked out anyway? `on` brings the
shared sign-in back: it uses the master key, which this setting never
affects.

Run on the server, from the scheff-of-staff folder, with LiteLLM up. It
runs inside the litellm container, where the master key already is; only
outcomes are printed.
"""
from __future__ import annotations

import json
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import stack_env  # noqa: E402  (scripts/stack_env.py: .env + secrets.env)

COMPOSE = stack_env.COMPOSE
ACTIONS = ("off", "on", "status")


class Refused(Exception):
    pass


def program(action: str) -> str:
    """The Python run inside the litellm container (stdlib only)."""
    return f'''import json, os, urllib.error, urllib.parse, urllib.request
MASTER = os.environ.get("LITELLM_MASTER_KEY", "")
ACTION = {json.dumps(action)}
FIELD = "disable_env_credential_login"

def call(method, path, body=None):
    req = urllib.request.Request("http://127.0.0.1:4000" + path, method=method,
        data=None if body is None else json.dumps(body).encode(),
        headers={{"Authorization": "Bearer " + MASTER, "Content-Type": "application/json"}})
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            return r.status, json.loads(r.read() or b"null")
    except urllib.error.HTTPError as e:
        try:
            return e.code, json.loads(e.read() or b"null")
        except Exception:
            return e.code, None
    except Exception:
        return 0, None

def out(**kw):
    print(json.dumps(kw))
    raise SystemExit

if not MASTER:
    out(ok=False, error="no LITELLM_MASTER_KEY in the litellm container")

st, body = call("GET", "/user/list?role=proxy_admin&page_size=100")
if st != 200:
    out(ok=False, error="listing admins answered " + str(st))
admins = [u for u in (body or {{}}).get("users", [])
          if u.get("user_id") != "default_user_id" and u.get("user_role", "proxy_admin") == "proxy_admin"
          and (u.get("user_email") or "").strip()]
admin_list = [{{"id": str(u.get("user_id") or ""), "email": str(u.get("user_email") or "").strip(),
                "created": str(u.get("created_at") or "")[:10]}} for u in admins]

def state():
    st, body = call("GET", "/config/field/info?field_name=" + FIELD)
    if st == 400 and "is not set" in json.dumps(body):
        return False, "unset"
    if st != 200:
        out(ok=False, error="reading the setting answered " + str(st))
    return (body or {{}}).get("field_value") is True, (body or {{}}).get("source", "")

if ACTION == "status":
    disabled, source = state()
    out(ok=True, disabled=disabled, source=source, admins=len(admins), admin_list=admin_list)
if ACTION == "off":
    if not admins:
        out(ok=False, admins=0, error="no personal admin account")
    st, body = call("POST", "/config/field/update",
                    {{"field_name": FIELD, "field_value": True, "config_type": "general_settings"}})
    if st != 200:
        detail = (body or {{}}).get("detail") if isinstance(body, dict) else None
        out(ok=False, admins=len(admins), error="setting it answered " + str(st) + (": " + json.dumps(detail)[:200] if detail else ""))
if ACTION == "on":
    disabled, source = state()
    if disabled:
        st, body = call("POST", "/config/field/delete", {{"field_name": FIELD, "config_type": "general_settings"}})
        if st != 200:
            out(ok=False, error="removing it answered " + str(st))
disabled, source = state()
out(ok=(disabled == (ACTION == "off")), disabled=disabled, source=source, admins=len(admins), admin_list=admin_list)
'''


def docker_run(argv: list[str], stdin: str = "") -> str:
    res = subprocess.run(argv, input=stdin, text=True, capture_output=True)
    if res.returncode != 0:
        raise Refused(f"running in the litellm container failed (exit {res.returncode}); is litellm up?")
    return res.stdout


def clean(value) -> str:
    """A field from LiteLLM's database, safe to print: no control
    characters (no terminal escapes, no fake extra lines), 100 at most."""
    return "".join(c for c in str(value or "") if c.isprintable())[:100]


def apply(action: str, run=docker_run) -> int:
    raw = run(COMPOSE + ["exec", "-T", "litellm", "python3", "-"], stdin=program(action))
    try:
        r = json.loads(raw.strip().splitlines()[-1])
    except (ValueError, IndexError):
        print("✗ no answer from the litellm container")
        return 1
    if not r.get("ok"):
        if action == "off" and r.get("admins") == 0:
            print("✗ Not turning the shared sign-in off: LiteLLM has no admin account of your own yet.\n"
                  "  In the admin UI: Internal Users → Invite User, role Admin (All Permissions);\n"
                  "  open the invitation link it shows, set a password, sign in with it, then run this again.")
        else:
            print(f"✗ {r.get('error', 'failed')}")
        return 1
    word = "off" if r.get("disabled") else "on"
    if action == "status":
        print(f"· shared admin sign-in is {word}"
              f"{' (set in the database)' if r.get('source') == 'db' else ''}; personal admin accounts: {r.get('admins', 0)}")
        for a in r.get("admin_list") or []:
            created = clean(a.get("created"))
            print(f"    {clean(a.get('id'))}  {clean(a.get('email'))}" + (f"  created {created}" if created else ""))
    elif action == "off":
        print("✓ shared admin sign-in is off. Sign in with your own account from now on.\n"
              "  Locked out? make litellm-env-login ARGS=on brings it back.")
    else:
        print("✓ shared admin sign-in is on (user from LITELLM_UI_USERNAME, password: make secrets-copy NAME=LITELLM_UI_PASSWORD)")
    return 0


def main(argv: list[str]) -> int:
    action = argv[0] if argv and argv[0] else "status"
    if action not in ACTIONS:
        print("✗ make litellm-env-login ARGS=off, on or status")
        return 1
    try:
        return apply(action)
    except Refused as e:
        print(f"✗ {e}")
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
