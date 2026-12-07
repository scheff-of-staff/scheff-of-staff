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
SECRET = "CODER_GITHUB_APP_KEY"
APP_ID, INSTALLATION_ID = "scheff_coder_github_app_id", "scheff_coder_github_installation_id"
HOMEPAGE = "https://github.com/scheff-of-staff/scheff-coder"
PERMISSIONS = {"contents": "write", "pull_requests": "write", "metadata": "read"}
WAIT = 15 * 60  # seconds for each click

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

def check_org(org: str) -> str:
    if not ORG_RE.fullmatch(org or ""):
        raise Refused("usage: make coder-app ORG=<the GitHub organisation that owns the repositories>")
    return org


def check_name(name: str) -> str:
    if not NAME_RE.fullmatch(name or ""):
        raise Refused("APP= must be 1 to 34 letters, digits, spaces, dots, dashes or underscores")
    return name


def default_name(org: str) -> str:
    """App names are unique across GitHub; the org's name makes it likely."""
    return (org[:34 - len("-coder")] + "-coder").strip("-")


def manifest(name: str, base: str) -> dict:
    """The webhook is declared inactive: GitHub delivers nothing (the
    agent polls nothing either in C1). Not public: only the account that
    owns it can install it."""
    return {
        "name": name,
        "url": HOMEPAGE,
        "description": "Scheff of Staff's coding agent: pushes coder/<slug> branches and opens draft pull requests.",
        "public": False,
        "hook_attributes": {"url": HOMEPAGE, "active": False},
        "redirect_url": base + "/created",
        "setup_url": base + "/installed",
        "setup_on_update": False,
        "default_permissions": dict(PERMISSIONS),
        "default_events": [],
    }


def new_app_url(org: str, state: str) -> str:
    return f"{GITHUB}/organizations/{org}/settings/apps/new?state={state}"


def install_url(slug: str) -> str:
    return f"{GITHUB}/apps/{slug}/installations/new"


def page(title: str, body: str) -> str:
    return (f"<!doctype html><meta charset=utf-8><title>{html.escape(title)}</title>"
            "<body style=\"font:16px/1.5 system-ui,sans-serif;max-width:36rem;margin:4rem auto;padding:0 1rem\">"
            f"<h1 style=\"font-size:1.3rem\">{html.escape(title)}</h1>{body}</body>")


def start_page(action: str, m: dict) -> str:
    form = (f'<form method="post" action="{html.escape(action)}" id="f">'
            f'<input type="hidden" name="manifest" value="{html.escape(json.dumps(m))}">'
            "<p>GitHub will show the App's name and permissions: Contents and Pull requests "
            "read and write, Metadata read, no webhook. Check them, then click <b>Create GitHub App</b>.</p>"
            '<button type="submit">Continue to GitHub</button></form>'
            "<script>document.getElementById('f').submit()</script>")
    return page("Creating the coding agent's GitHub App", form)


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

    def __init__(self, state: str, org: str, name: str, base: str, post: Callable[[str], dict]):
        self.state, self.org, self.name, self.base, self.post = state, org, name, base, post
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
            return 200, {}, start_page(new_app_url(self.org, self.state), manifest(self.name, self.base))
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


def preflight_command() -> str:
    return (f"test -f {SERVER_ROOT}/.scheff-server && "
            f"grep -q '^\\[secrets.{SECRET}\\]' {SERVER_ROOT}/config/secrets.toml")


def preflight(target: str, run=subprocess.run) -> None:
    r = run(["ssh", target, preflight_command()], capture_output=True, text=True)
    if r.returncode == 255:
        why = (r.stderr or "").strip().splitlines()
        raise Refused(f"can't reach {target}: {why[-1] if why else 'ssh failed'}")
    if r.returncode != 0:
        raise Refused(f"the server's copy doesn't know {SECRET} yet: run make deploy first, then this again. Nothing was created.")


def store_command() -> str:
    return f"cd {SERVER_ROOT} && make secrets-set NAME={SECRET}"


def store_key(target: str, pem: str, run=subprocess.run, out=print) -> bool:
    """base64 keeps it one line; the coding service reads PEM or base64."""
    value = base64.b64encode(pem.encode()).decode()
    r = run(["ssh", target, store_command()], input=value, capture_output=True, text=True)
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
        wait: float = WAIT, out: Callable[[str], object] = print) -> int:
    check_org(org)
    name = check_name(name or default_name(org))
    if not settings_path.exists():
        raise Refused("no settings.yml yet: make settings-init first")
    settings = _load("settings_file").parse(settings_path.read_text(encoding="utf-8"))
    existing = str(settings.get(APP_ID) or "").strip()
    if existing and not replace:
        raise Refused(f"settings.yml names an App already ({APP_ID}: {existing}). REPLACE=1 makes a new one.")
    target = ssh_target(settings)
    preflight(target, run=run)

    state = secrets.token_urlsafe(24)
    flow = Flow(state, org, name, "", post)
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
            stored = store_key(target, app.pem, run=run, out=out)
            if stored or i == tries - 1:
                break
            input("Press Enter to try storing the key again. ")
        app.pem = None  # nothing keeps it past this point
        save_setting(settings_path, APP_ID, app.id)
        out(f"✓ {APP_ID} in settings.yml")
        if stored:
            out(f"✓ the private key is in the server's store as {SECRET}")
        else:
            out(f"✗ the key isn't stored. On the App's page ({GITHUB}/organizations/{org}/settings/apps/{app.slug}),"
                f" generate a new private key, delete the old one, then on the server:"
                f" base64 -w0 <file> | make secrets-set NAME={SECRET}")

        out("Now install it in the browser: choose Only select repositories, pick the public ones the agent may work on, "
            f"click Install. (If the page didn't open: {install_url(app.slug)})")
        if not flow.installed.wait(wait):
            out(f"✗ no installation in time. Install it at {install_url(app.slug)}; the installation id is the number at "
                f"the end of the page's address afterwards: put it in settings.yml as {INSTALLATION_ID}.")
            return 1
        save_setting(settings_path, INSTALLATION_ID, flow.installation)
        out(f"✓ {INSTALLATION_ID} in settings.yml")
        out("Next: make deploy here, then make coding-up on the server.")
        return 0 if stored else 1
    finally:
        server.shutdown()
        server.server_close()


def main(argv: list[str]) -> int:
    p = argparse.ArgumentParser(prog="coder_app.py", description="Create the coding agent's GitHub App.")
    p.add_argument("--org", default="")
    p.add_argument("--name", default="")
    p.add_argument("--replace", action="store_true")
    a = p.parse_args(argv)
    try:
        return run(a.org, a.name or None, a.replace)
    except Refused as e:
        print(f"✗ {e}")
        return 2
    except KeyboardInterrupt:
        print("\nStopped. If the App was created, it's on GitHub; settings.yml says how far it got.")
        return 130


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
