#!/usr/bin/env python3
"""make coder-app ORG=<organisation>: the coding agent's GitHub App, in
two clicks (docs/coding-agent.md, "GitHub"; docs/operations.md, "Coding
agent").

Run on the controller, where your browser is. It uses GitHub's App
manifest flow:

  1. Checks the server is ready for the key (reachable, deployed with
     the coding agent's catalog entry) before anything is created.
  2. Opens a page on 127.0.0.1 that hands GitHub the App's manifest: a
     name, Contents and Pull requests read/write, Metadata read, no
     webhook, installable only by its owner. You click **Create**.
  3. GitHub sends the browser back to 127.0.0.1 with a one-time code;
     the script exchanges it for the App's id and private key, then
     sends the browser on to the App's install page.
  4. The key goes to the server's secrets store as CODER_GITHUB_APP_KEY
     (base64, on stdin over SSH; never a file, a command line or the
     output). The App's id goes into settings.yml.
  5. You choose **Only select repositories**, pick the public ones the
     agent may work on, and click **Install**. GitHub sends the browser
     back with the installation id, which goes into settings.yml.

Then `make deploy` and, on the server, `make coding-up`.

  python3 scripts/coder_app.py --org ORG [--name NAME] [--replace]
  python3 scripts/coder_app.py --maker --org ORG [--name NAME] [--replace]

--maker (make coder-maker-app) runs the same flow for the maker App
(new projects, C7): a second App with Administration and Contents
read/write and Metadata read, installed on all of ORG's repositories
(a new project's repository doesn't exist yet to be picked). Its key
goes to the store as CODER_MAKER_APP_KEY; its ids and ORG, as the
organisation every new project is created in
(scheff_coder_new_repo_owner), go into settings.yml. The coding App's
settings are not touched.

The server is scheff_user@scheff_hostname from settings.yml (SCHEFF_SSH
overrides it). An App already named in settings.yml is kept unless
--replace (REPLACE=1). The App remembers 127.0.0.1 as its setup URL; it
matters only if you install it again later. Standard library only.
"""
from __future__ import annotations

import argparse
import base64
import hmac
import html
import importlib.util
import json
import os
import re
import secrets
import subprocess
import sys
import threading
import urllib.error
import urllib.request
import webbrowser
from dataclasses import dataclass
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Callable
from urllib.parse import parse_qs, urlparse

ROOT = Path(__file__).resolve().parent.parent
SETTINGS = ROOT / "ansible" / "group_vars" / "control_plane" / "settings.yml"
SERVER_ROOT = "/opt/scheff-of-staff"  # scheff_root in group_vars/control_plane/main.yml
GITHUB = "https://github.com"
API = "https://api.github.com"
HOMEPAGE = "https://github.com/scheff-of-staff/scheff-coder"
WAIT = 15 * 60  # seconds for each click


@dataclass(frozen=True)
class Role:
    """Which App: the coding App, which runs tasks, or the maker, which
    makes a new project's repository (C7). Each has its own secret,
    settings keys, permissions and install advice; the flow is one."""
    key: str
    what: str  # for messages
    suffix: str  # the default name's ending
    secret: str
    app_id: str
    installation_id: str
    permissions: dict
    description: str
    install_hint: str
    target: str  # the make target, for messages


CODER = Role(
    key="coder", what="the coding agent's GitHub App", suffix="-coder",
    secret="CODER_GITHUB_APP_KEY", app_id="scheff_coder_github_app_id", installation_id="scheff_coder_github_installation_id",
    permissions={"contents": "write", "pull_requests": "write", "metadata": "read"},
    description="Scheff of Staff's coding agent: pushes coder/<slug> branches and opens draft pull requests.",
    install_hint="choose Only select repositories, pick the public ones the agent may work on",
    target="make coder-app")
MAKER = Role(
    key="maker", what="the coding agent's maker App", suffix="-maker",
    secret="CODER_MAKER_APP_KEY", app_id="scheff_coder_maker_app_id", installation_id="scheff_coder_maker_installation_id",
    permissions={"administration": "write", "contents": "write", "metadata": "read"},
    description="Scheff of Staff's coding agent, the maker: creates a new project's repository and protects its main branch.",
    install_hint="choose All repositories (a new project's repository doesn't exist yet to be picked)",
    target="make coder-maker-app")
# The coding App's, by their old names.
SECRET, APP_ID, INSTALLATION_ID, PERMISSIONS = CODER.secret, CODER.app_id, CODER.installation_id, CODER.permissions
# How GitHub's settings page names them.
LABELS = {"contents": "Contents", "pull_requests": "Pull requests", "metadata": "Metadata", "administration": "Administration"}
# The setting the maker also writes: the organisation every new project
# is created in (coder.json's new_repo_owner).
NEW_REPO_OWNER = "scheff_coder_new_repo_owner"

ORG_RE = re.compile(r"[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?")
NAME_RE = re.compile(r"[A-Za-z0-9][A-Za-z0-9 ._-]{0,33}")  # GitHub allows 34 characters
CODE_RE = re.compile(r"[A-Za-z0-9_-]{1,200}")
ID_RE = re.compile(r"[0-9]{1,20}")
SLUG_RE = re.compile(r"[a-z0-9][a-z0-9-]{0,99}")


class Refused(Exception):
    pass


def _load(name: str):
    if name not in sys.modules:
        spec = importlib.util.spec_from_file_location(name, ROOT / "scripts" / f"{name}.py")
        mod = importlib.util.module_from_spec(spec)
        sys.modules[name] = mod
        spec.loader.exec_module(mod)
    return sys.modules[name]


# ── what goes to GitHub ───────────────────────────────────────────────

def check_org(org: str, role: Role = CODER) -> str:
    if not ORG_RE.fullmatch(org or ""):
        what = "that owns the repositories" if role is CODER else "every new project is created in"
        raise Refused(f"usage: {role.target} ORG=<the GitHub organisation {what}>")
    return org


def check_name(name: str) -> str:
    if not NAME_RE.fullmatch(name or ""):
        raise Refused("APP= must be 1 to 34 letters, digits, spaces, dots, dashes or underscores")
    return name


def default_name(org: str, role: Role = CODER) -> str:
    """App names are unique across GitHub; the org's name makes it likely."""
    return (org[:34 - len(role.suffix)] + role.suffix).strip("-")


def manifest(name: str, base: str, role: Role = CODER) -> dict:
    """The webhook is declared inactive: GitHub delivers nothing (the
    agent polls nothing either in C1). Not public: only the account that
    owns it can install it."""
    return {
        "name": name,
        "url": HOMEPAGE,
        "description": role.description,
        "public": False,
        "hook_attributes": {"url": HOMEPAGE, "active": False},
        "redirect_url": base + "/created",
        "setup_url": base + "/installed",
        "setup_on_update": False,
        "default_permissions": dict(role.permissions),
        "default_events": [],
    }


def permissions_text(role: Role) -> str:
    """"Contents and Pull requests read and write, Metadata read"."""
    write = [LABELS[k] for k, v in role.permissions.items() if v == "write"]
    read = [LABELS[k] for k, v in role.permissions.items() if v == "read"]
    return " and ".join(write) + " read and write, " + " and ".join(read) + " read"


def new_app_url(org: str, state: str) -> str:
    return f"{GITHUB}/organizations/{org}/settings/apps/new?state={state}"


def install_url(slug: str) -> str:
    return f"{GITHUB}/apps/{slug}/installations/new"


def page(title: str, body: str) -> str:
    return (f"<!doctype html><meta charset=utf-8><title>{html.escape(title)}</title>"
            "<body style=\"font:16px/1.5 system-ui,sans-serif;max-width:36rem;margin:4rem auto;padding:0 1rem\">"
            f"<h1 style=\"font-size:1.3rem\">{html.escape(title)}</h1>{body}</body>")


def start_page(action: str, m: dict, role: Role = CODER) -> str:
    form = (f'<form method="post" action="{html.escape(action)}" id="f">'
            f'<input type="hidden" name="manifest" value="{html.escape(json.dumps(m))}">'
            f"<p>GitHub will show the App's name and permissions: {html.escape(permissions_text(role))}, "
            "no webhook. Check them, then click <b>Create GitHub App</b>.</p>"
            '<button type="submit">Continue to GitHub</button></form>'
            "<script>document.getElementById('f').submit()</script>")
    return page(f"Creating {role.what}", form)


# ── what comes back ───────────────────────────────────────────────────

@dataclass
class App:
    id: str
    slug: str
    owner: str
    pem: str | None


def github_post(url: str) -> dict:
    req = urllib.request.Request(url, data=b"", method="POST", headers={
        "Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28",
        "User-Agent": "scheff-of-staff-coder-app"})
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            return json.load(r)
    except urllib.error.HTTPError as e:
        raise Refused(f"GitHub answered {e.code} to the code exchange; nothing was stored") from None
    except (urllib.error.URLError, TimeoutError, json.JSONDecodeError) as e:
        raise Refused(f"couldn't reach GitHub for the code exchange: {e}") from None


def convert(code: str, post: Callable[[str], dict]) -> App:
    """The one-time code for the App's id, slug, owner and private key.
    The client secret and webhook secret in the same answer are dropped."""
    if not CODE_RE.fullmatch(code or ""):
        raise Refused("GitHub's code doesn't look like one")
    d = post(f"{API}/app-manifests/{code}/conversions")
    app_id, slug, pem = d.get("id"), d.get("slug"), d.get("pem")
    owner = (d.get("owner") or {}).get("login", "")
    if not (isinstance(app_id, int) and isinstance(slug, str) and SLUG_RE.fullmatch(slug)
            and isinstance(pem, str) and pem.startswith("-----BEGIN") and "PRIVATE KEY-----" in pem):
        raise Refused("GitHub's answer has no App id, slug and private key")
    return App(str(app_id), slug, owner, pem)


class Flow:
    """The loopback pages. handle() is the whole of it, so tests drive it
    directly; the HTTP server only adapts requests to it."""

    def __init__(self, state: str, org: str, name: str, base: str, post: Callable[[str], dict], role: Role = CODER):
        self.state, self.org, self.name, self.base, self.post, self.role = state, org, name, base, post, role
        self.app: App | None = None
        self.installation: str | None = None
        self.error: str | None = None
        self.created, self.installed = threading.Event(), threading.Event()
        self._lock = threading.Lock()

    def _state_ok(self, q: dict, key: str) -> bool:
        return hmac.compare_digest((q.get(key) or [""])[0].encode(), self.state.encode())

    def handle(self, path: str, q: dict) -> tuple[int, dict, str]:
        if path == "/start":
            if not self._state_ok(q, "s"):
                return 400, {}, page("Not this one", "<p>Open the link the terminal printed.</p>")
            return 200, {}, start_page(new_app_url(self.org, self.state), manifest(self.name, self.base, self.role), self.role)
        if path == "/created":
            with self._lock:
                if self.created.is_set() or not self._state_ok(q, "state"):
                    return 400, {}, page("Not expected", "<p>This page isn't part of the current setup.</p>")
                try:
                    self.app = convert((q.get("code") or [""])[0], self.post)
                except Refused as e:
                    self.error = str(e)
                    self.created.set()
                    return 502, {}, page("Something went wrong", f"<p>{html.escape(str(e))}. See the terminal.</p>")
                self.created.set()
                return 302, {"Location": install_url(self.app.slug)}, ""
        if path == "/installed":
            with self._lock:
                iid = (q.get("installation_id") or [""])[0]
                if self.app is None or self.installed.is_set() or not ID_RE.fullmatch(iid):
                    return 400, {}, page("Not expected", "<p>This page isn't part of the current setup.</p>")
                self.installation = iid
                self.installed.set()
                return 200, {}, page("Installed", "<p>Done. Go back to the terminal; you can close this tab.</p>")
        return 404, {}, page("Not found", "")


def serve(flow: Flow, port: int = 0) -> ThreadingHTTPServer:
    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            u = urlparse(self.path)
            status, headers, body = flow.handle(u.path, parse_qs(u.query))
            data = body.encode()
            self.send_response(status)
            for k, v in headers.items():
                self.send_header(k, v)
            self.send_header("Content-Type", "text/html; charset=utf-8")
            self.send_header("Content-Length", str(len(data)))
            self.send_header("Cache-Control", "no-store")
            self.send_header("Referrer-Policy", "no-referrer")
            self.end_headers()
            self.wfile.write(data)

        def log_message(self, *args):  # the query carries GitHub's code
            pass

    return ThreadingHTTPServer(("127.0.0.1", port), Handler)


# ── the server and settings.yml ───────────────────────────────────────

def ssh_target(settings: dict) -> str:
    override = os.environ.get("SCHEFF_SSH", "").strip()
    if override:
        return override
    user, host = settings.get("scheff_user"), settings.get("scheff_hostname")
    if not user or not host:
        raise Refused("no scheff_user/scheff_hostname in settings.yml (make settings-init), or set SCHEFF_SSH=user@host")
    return f"{user}@{host}"


def preflight_command(role: Role = CODER) -> str:
    return (f"test -f {SERVER_ROOT}/.scheff-server && "
            f"grep -q '^\\[secrets.{role.secret}\\]' {SERVER_ROOT}/config/secrets.toml")


def preflight(target: str, run=subprocess.run, role: Role = CODER) -> None:
    r = run(["ssh", target, preflight_command(role)], capture_output=True, text=True)
    if r.returncode == 255:
        why = (r.stderr or "").strip().splitlines()
        raise Refused(f"can't reach {target}: {why[-1] if why else 'ssh failed'}")
    if r.returncode != 0:
        raise Refused(f"the server's copy doesn't know {role.secret} yet: run make deploy first, then this again. Nothing was created.")


def store_command(role: Role = CODER) -> str:
    return f"cd {SERVER_ROOT} && make secrets-set NAME={role.secret}"


def store_key(target: str, pem: str, run=subprocess.run, out=print, role: Role = CODER) -> bool:
    """base64 keeps it one line; the coding service reads PEM or base64."""
    value = base64.b64encode(pem.encode()).decode()
    r = run(["ssh", target, store_command(role)], input=value, capture_output=True, text=True)
    for line in (r.stdout or "").splitlines():  # scheff-secrets prints names, never values
        if line.strip():
            out("  " + line.strip())
    if r.returncode != 0:
        why = (r.stderr or "").strip().splitlines()
        out(f"✗ storing the key failed: {why[-1] if why else 'exit ' + str(r.returncode)}")
    return r.returncode == 0


def save_setting(path: Path, key: str, value: str) -> None:
    sf = _load("settings_file")
    sf.write(path, sf.set_value(path.read_text(encoding="utf-8"), key, value))


# ── the run ───────────────────────────────────────────────────────────

def run(org: str, name: str | None, replace: bool, settings_path: Path = SETTINGS, run=subprocess.run,
        post: Callable[[str], dict] = github_post, open_browser: Callable[[str], object] = webbrowser.open,
        wait: float = WAIT, out: Callable[[str], object] = print, role: Role = CODER) -> int:
    check_org(org, role)
    name = check_name(name or default_name(org, role))
    if not settings_path.exists():
        raise Refused("no settings.yml yet: make settings-init first")
    settings = _load("settings_file").parse(settings_path.read_text(encoding="utf-8"))
    existing = str(settings.get(role.app_id) or "").strip()
    if existing and not replace:
        raise Refused(f"settings.yml names an App already ({role.app_id}: {existing}). REPLACE=1 makes a new one.")
    target = ssh_target(settings)
    preflight(target, run=run, role=role)

    state = secrets.token_urlsafe(24)
    flow = Flow(state, org, name, "", post, role)
    server = serve(flow)
    base = flow.base = f"http://127.0.0.1:{server.server_address[1]}"
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        start = f"{base}/start?s={state}"
        out(f"Opening your browser to create the App \"{name}\" on {org}. If it doesn't open, visit:\n  {start}")
        open_browser(start)
        if not flow.created.wait(wait):
            raise Refused("no answer from GitHub in time; nothing was created")
        if flow.error or flow.app is None:
            raise Refused(flow.error or "GitHub's answer was empty")
        app = flow.app
        if app.owner and app.owner.lower() != org.lower():
            out(f"! the App belongs to {app.owner}, not {org}")
        out(f"✓ created the App {app.slug} (id {app.id})")

        tries = 3 if sys.stdin.isatty() else 1
        stored = False
        for i in range(tries):
            stored = store_key(target, app.pem, run=run, out=out, role=role)
            if stored or i == tries - 1:
                break
            input("Press Enter to try storing the key again. ")
        app.pem = None  # nothing keeps it past this point
        save_setting(settings_path, role.app_id, app.id)
        out(f"✓ {role.app_id} in settings.yml")
        if stored:
            out(f"✓ the private key is in the server's store as {role.secret}")
        else:
            out(f"✗ the key isn't stored. On the App's page ({GITHUB}/organizations/{org}/settings/apps/{app.slug}),"
                f" generate a new private key, delete the old one, then on the server:"
                f" base64 -w0 <file> | make secrets-set NAME={role.secret}")

        out(f"Now install it in the browser: {role.install_hint}, click Install. (If the page didn't open: {install_url(app.slug)})")
        if not flow.installed.wait(wait):
            out(f"✗ no installation in time. Install it at {install_url(app.slug)}; the installation id is the number at "
                f"the end of the page's address afterwards: put it in settings.yml as {role.installation_id}.")
            return 1
        save_setting(settings_path, role.installation_id, flow.installation)
        out(f"✓ {role.installation_id} in settings.yml")
        if role is MAKER:
            # Where every new project goes: the organisation the maker is on.
            save_setting(settings_path, NEW_REPO_OWNER, org)
            out(f"✓ {NEW_REPO_OWNER}: {org} in settings.yml (every new project is created there)")
        out("Next: make deploy here, then make coding-up on the server.")
        return 0 if stored else 1
    finally:
        server.shutdown()
        server.server_close()


def parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(prog="coder_app.py", description="Create the coding agent's GitHub App, or its maker App (--maker).")
    p.add_argument("--org", default="")
    p.add_argument("--name", default="")
    p.add_argument("--replace", action="store_true")
    p.add_argument("--maker", action="store_true", help="the maker App (new projects, C7) instead of the coding App")
    return p


def main(argv: list[str]) -> int:
    a = parser().parse_args(argv)
    try:
        return run(a.org, a.name or None, a.replace, role=MAKER if a.maker else CODER)
    except Refused as e:
        print(f"✗ {e}")
        return 2
    except KeyboardInterrupt:
        print("\nStopped. If the App was created, it's on GitHub; settings.yml says how far it got.")
        return 130


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
