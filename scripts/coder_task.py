#!/usr/bin/env python3
"""make coder-task: give the coding agent a task, from the server's
terminal (docs/operations.md, "Coding agent"). Until the dashboard's form
(C2) this is the way in; a file dropped in 04_Projects/ still works.

  make coder-task                      asks for a title, opens your editor
                                       for the request, proposes it, then
                                       asks before it runs
  make coder-task APPROVE=<slug>       approves a task left proposed

Make variables, all optional: TITLE, REPO (one of scheff_coder_repos;
asked when there are several), BASE (the repository's base branch by
default), BUDGET (USD) and MINUTES (the service's defaults otherwise,
capped by its ceilings), SLUG (from the title by default), FILE (the
request from a file instead of the editor; piped stdin works too, then
TITLE is required), YES=1 (approve without asking; without a terminal
the task is otherwise left proposed).

The editor is $VISUAL, $EDITOR, nano or vi, on a private temporary file
that is deleted afterwards. The request is checked here first (20 to
4000 bytes, no "## Log" line) and again by the service, which also
holds the allowlist and the budget and time ceilings.

The service publishes no port. The script finds its address on the
stack network (docker inspect) and calls POST /propose and POST /approve
with the dashboard's token (CODER_DASHBOARD_TOKEN, from secrets.env) in
the X-Coder-Token header: never on a command line, never in the output.
The request's text isn't printed either. Standard library only.
"""
from __future__ import annotations

import argparse
import ipaddress
import json
import os
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import urllib.error
import urllib.request
from dataclasses import dataclass
from pathlib import Path
from typing import Callable

sys.path.insert(0, str(Path(__file__).resolve().parent))
import stack_env  # noqa: E402  (scripts/stack_env.py: .env + secrets.env)

ROOT = Path(__file__).resolve().parent.parent
CONFIG = ROOT / "data" / "coder-config" / "coder.json"
CONTAINER = "scheff-coder"
NETWORK = "scheff-net"
PORT = 8080
HEADER = "X-Coder-Token"
MIN_REQUEST, MAX_REQUEST = 20, 4000  # the service's limits (scheff-coder internal/config), in bytes
SLUG_RE = re.compile(r"^[a-z0-9][a-z0-9-]{0,39}$")
SCISSORS = "------------------------ >8 ------------------------"


class Refused(Exception):
    """Something the operator has to fix; the message says what."""


@dataclass
class Options:
    title: str = ""
    repo: str = ""
    base: str = ""
    budget: str = ""
    minutes: str = ""
    slug: str = ""
    file: str = ""
    yes: bool = False
    approve: str = ""


def token(env: dict[str, str]) -> str:
    tok = env.get("CODER_DASHBOARD_TOKEN", "").strip()
    if not tok:
        raise Refused("CODER_DASHBOARD_TOKEN isn't set in secrets.env: `make secrets-fill`, then `make coding-up`")
    return tok


def service_url(run: Callable) -> str:
    r = run(["docker", "inspect", "-f", "{{json .NetworkSettings.Networks}}", CONTAINER],
            capture_output=True, text=True)
    if r.returncode != 0:
        raise Refused("the coding agent isn't running: `make coding-up`, then `make coding-status`")
    try:
        ip = ipaddress.ip_address(json.loads(r.stdout)[NETWORK]["IPAddress"])
    except (ValueError, KeyError, TypeError):
        raise Refused(f"{CONTAINER} has no address on {NETWORK}: `make coding-up` recreates it") from None
    if not ip.is_private:
        raise Refused(f"{CONTAINER}'s address on {NETWORK} isn't a private one; not calling it")
    return f"http://{ip}:{PORT}"


def http_call(method: str, url: str, headers: dict[str, str], body: bytes | None) -> tuple[int, dict]:
    """One request to the service, never through a proxy."""
    req = urllib.request.Request(url, data=body, method=method, headers=headers)
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    try:
        with opener.open(req, timeout=15) as resp:
            status, raw = resp.status, resp.read()
    except urllib.error.HTTPError as e:
        status, raw = e.code, e.read()
    except (urllib.error.URLError, OSError) as e:
        raise Refused(f"can't reach the coding service ({getattr(e, 'reason', e)}): `make coding-status`") from None
    try:
        data = json.loads(raw or b"{}")
    except ValueError:
        data = {}
    return status, data if isinstance(data, dict) else {}


class Service:
    def __init__(self, url: str, tok: str, http: Callable):
        self.url, self._tok, self.http = url, tok, http

    def health(self) -> dict:
        status, data = self.http("GET", self.url + "/healthz", {}, None)
        if status != 200:
            raise Refused(f"the coding service answered {status} on /healthz: `make coding-logs`")
        return data

    def post(self, path: str, body: dict) -> dict:
        status, data = self.http("POST", self.url + path, {HEADER: self._tok, "Content-Type": "application/json"},
                                 json.dumps(body).encode())
        if status == 401:
            raise Refused("the service didn't accept the dashboard token: the running container has an older "
                          "one; `make coding-up` recreates it")
        if not 200 <= status < 300:
            raise Refused(f"the service refused it ({status}): {data.get('error', 'no reason given')}")
        return data


def load_config(path: Path) -> dict:
    try:
        return json.loads(Path(path).read_text(encoding="utf-8"))
    except FileNotFoundError:
        raise Refused(f"no {path}: `make deploy` renders it from scheff_coder_repos") from None
    except ValueError:
        raise Refused(f"{path} isn't JSON: `make deploy` renders it again") from None


def pick_repo(cfg: dict, given: str, ask: Callable | None, out: Callable) -> str:
    names = [r.get("name", "") for r in cfg.get("repos") or []]
    if not names:
        raise Refused("no repositories allowed: set scheff_coder_repos in settings.yml, then `make deploy`")
    if given:
        if given not in names:
            raise Refused(f"{given} isn't in scheff_coder_repos (allowed: {', '.join(names)})")
        return given
    if len(names) == 1:
        return names[0]
    if ask is None:
        raise Refused(f"several repositories are allowed; name one with REPO= ({', '.join(names)})")
    for i, n in enumerate(names, 1):
        out(f"  {i}. {n}")
    choice = ask("Repository (number): ").strip()
    if not choice.isdigit() or not 1 <= int(choice) <= len(names):
        raise Refused("no repository chosen; nothing was proposed")
    return names[int(choice) - 1]


def check_request(text: str) -> str:
    text = text.strip()
    n = len(text.encode("utf-8"))
    if not MIN_REQUEST <= n <= MAX_REQUEST:
        raise Refused(f"the request must be {MIN_REQUEST} to {MAX_REQUEST} bytes, it is {n}; nothing was proposed")
    if "\x00" in text:
        raise Refused("the request contains a NUL byte; nothing was proposed")
    if any(line.strip() == "## Log" for line in text.splitlines()):
        raise Refused('the request may not have a line reading "## Log" (it ends the request in the project file)')
    return text


def template(repo: str) -> str:
    return (f"\n\n{SCISSORS}\nWrite the request above the line: what to change in {repo}, and how\n"
            f"you'll know it's done. Everything from the line down is dropped.\n"
            f"{MIN_REQUEST} to {MAX_REQUEST} bytes. Save it empty to cancel.\n")


def strip_template(text: str) -> str:
    return text.split(SCISSORS, 1)[0].strip()


def edit_request(repo: str, env: dict[str, str], run: Callable) -> str:
    editor = env.get("VISUAL") or env.get("EDITOR") or shutil.which("nano") or shutil.which("vi")
    if not editor:
        raise Refused("no editor: set EDITOR, or give the request with FILE=")
    d = tempfile.mkdtemp(prefix="coder-task-")  # 0700
    path = Path(d) / "request.md"
    try:
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            f.write(template(repo))
        r = run(shlex.split(editor) + [str(path)])
        if r.returncode != 0:
            raise Refused(f"the editor exited with {r.returncode}; nothing was proposed")
        return strip_template(path.read_text(encoding="utf-8"))
    finally:
        shutil.rmtree(d, ignore_errors=True)


def _budget(s: str) -> float:
    try:
        v = float(s)
    except ValueError:
        raise Refused(f"BUDGET must be a number of US dollars, not {s!r}") from None
    if not 0 < v < 1e6:
        raise Refused("BUDGET must be more than 0")
    return v


def _minutes(s: str) -> int:
    if not s.isdigit() or int(s) < 1:
        raise Refused(f"MINUTES must be a whole number of minutes, at least 1, not {s!r}")
    return int(s)


def _done(out: Callable, slug: str, queued: bool) -> None:
    out(f"✓ approved: {slug} " + ("runs now" if queued else "waits for a free slot"))
    out("  Follow it: make coding-logs")
    out(f"  The outcome: 04_Projects/{slug}/coding/summary.md, and a draft pull request when its checks pass")


def run(o: Options, *, env: dict[str, str], run: Callable, http: Callable, ask: Callable,
        edit: Callable, stdin, out: Callable, config_path: Path) -> int:
    svc = Service(service_url(run), token(env), http)
    if svc.health().get("sandbox") == "unconfigured":
        out("! Runs are off: the service is missing a setting (its log says which: make coding-logs).")
        out("  A task can still be proposed and approved; it runs once they're on.")

    if o.approve:
        if not SLUG_RE.match(o.approve):
            raise Refused(f"{o.approve!r} isn't a task's slug")
        r = svc.post("/approve", {"slug": o.approve})
        _done(out, r.get("slug", o.approve), bool(r.get("queued")))
        return 0

    interactive = stdin.isatty()
    asker = ask if interactive else None
    repo = pick_repo(load_config(config_path), o.repo, asker, out)
    extra: dict = {}
    if o.base:
        extra["base"] = o.base
    if o.budget:
        extra["budget_usd"] = _budget(o.budget)
    if o.minutes:
        extra["time_limit_min"] = _minutes(o.minutes)
    if o.slug:
        if not SLUG_RE.match(o.slug):
            raise Refused("SLUG must be 1-40 lower-case letters, digits and hyphens")
        extra["slug"] = o.slug

    title = " ".join(o.title.split())
    if not title:
        if asker is None:
            raise Refused("give the task a title with TITLE= when the request comes from a pipe")
        title = " ".join(asker(f"Title of the task for {repo}: ").split())
        if not title:
            raise Refused("no title; nothing was proposed")
    if len(title) > 200:
        raise Refused("the title is longer than 200 characters")

    if o.file:
        try:
            text = Path(o.file).expanduser().read_text(encoding="utf-8")
        except OSError as e:
            raise Refused(f"can't read FILE={o.file}: {e.strerror}") from None
    elif not interactive:
        text = stdin.read()
    else:
        text = edit(repo)
    if not text.strip():
        out("Empty request: nothing was proposed.")
        return 1
    body = {"title": title, "repo": repo, "prompt": check_request(text), **extra}

    p = svc.post("/propose", body)
    slug = p.get("slug", "")
    out(f"Proposed: {slug} · {p.get('repo', repo)} @ {p.get('base', '?')} · budget ${p.get('budget_usd', '?')}"
        f" · {p.get('time_limit_min', '?')} min")
    if o.yes:
        go = True
    elif asker is not None:
        go = asker("Approve it and let it run? [y/N] ").strip().lower() in ("y", "yes")
    else:
        go = False
    if not go:
        out(f"Left proposed. To run it: make coder-task APPROVE={slug}")
        return 0
    r = svc.post("/approve", {"slug": slug})
    _done(out, slug, bool(r.get("queued")))
    return 0


def main(argv: list[str]) -> int:
    p = argparse.ArgumentParser(prog="coder_task.py", description="Give the coding agent a task.")
    for name in ("title", "repo", "base", "budget", "minutes", "slug", "file", "approve"):
        p.add_argument(f"--{name}", default="")
    p.add_argument("--yes", action="store_true")
    a = p.parse_args(argv)
    try:
        env = stack_env.load(ROOT)
        return run(Options(**vars(a)), env=env, run=subprocess.run, http=http_call, ask=input,
                   edit=lambda repo: edit_request(repo, os.environ, subprocess.run), stdin=sys.stdin,
                   out=print, config_path=CONFIG)
    except stack_env.Missing as e:
        print(f"✗ {e}")
        return 2
    except Refused as e:
        print(f"✗ {e}")
        return 2
    except (KeyboardInterrupt, EOFError):
        print("\nStopped; nothing more was sent.")
        return 130


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
