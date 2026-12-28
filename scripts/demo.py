#!/usr/bin/env python3
"""The one-command demo (P6b): `make demo`, `make demo-check`,
`make demo-down`, `make demo-reset`. See demo/README.md.

    python3 scripts/demo.py up      start (first run: set up and seed)
    python3 scripts/demo.py check   smoke-test a running demo
    python3 scripts/demo.py down    stop, keeping the data
    python3 scripts/demo.py reset   stop and delete the demo data

First run: writes demo/.env with fresh random tokens (mode 0600, never
printed), copies vault-template plus the fictional demo vault into
demo/run/vault, starts demo/compose.yml, imports the demo's n8n
workflows, and seeds data through the real endpoints (captures through
the capture workflow, a newsletter issue and saved links through
scheff-reader, a writer chat, a morning brief, a search index).

Standard library only. Talks to the demo's own loopback ports and to
Docker; nothing else.
"""
from __future__ import annotations

import json
import os
import secrets
import shutil
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
DEMO = ROOT / "demo"
RUN = DEMO / "run"
ENV_FILE = DEMO / ".env"
SEEDED = RUN / ".seeded"

SECRET_KEYS = [
    "DEMO_MODEL_KEY",
    "N8N_ENCRYPTION_KEY",
    "N8N_CAPTURE_WEBHOOK_TOKEN",
    "N8N_CAPTURE_RESOLVE_WEBHOOK_TOKEN",
    "N8N_CAPTURE_UPDATE_WEBHOOK_TOKEN",
    "N8N_MORNING_BRIEF_WEBHOOK_TOKEN",
    "N8N_PROJECT_UPDATE_WEBHOOK_TOKEN",
    "N8N_PROJECT_RENAME_WEBHOOK_TOKEN",
    "N8N_VAULT_REINDEX_WEBHOOK_TOKEN",
    "WRITER_API_TOKEN",
    "READER_API_TOKEN",
    "READER_INTAKE_TOKEN",
    "READER_PICKS_TOKEN",
]

# The workflows the demo runs. Left out: mail (gmail_summary,
# intake_schedule), research (research_create, research_publish) and
# the nightly reading gather (reading_schedule), which need accounts or
# the live web.
WORKFLOWS = [
    "capture",
    "capture_resolve",
    "capture_update",
    "morning_brief",
    "project_rename",
    "project_update",
    "vault_reindex",
]

SPA = "http://127.0.0.1:8444"
N8N = "http://127.0.0.1:5678"
WRITER = "http://127.0.0.1:8445"
READER = "http://127.0.0.1:8446"


# ── pure parts (unit-tested) ─────────────────────────────────────────

def make_env(uid: int, gid: int, tz: str) -> str:
    lines = [
        "# Demo-only settings, written by scripts/demo.py. Random per",
        "# install; they protect a stack that listens on 127.0.0.1 only.",
        f"DEMO_UID={uid}",
        f"DEMO_GID={gid}",
        f"TZ={tz}",
    ]
    lines += [f"{k}={secrets.token_urlsafe(32)}" for k in SECRET_KEYS]
    return "\n".join(lines) + "\n"


def write_env(path: Path, uid: int, gid: int, tz: str) -> bool:
    """Writes the env file unless it exists. Returns True if written."""
    if path.exists():
        return False
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w") as f:
        f.write(make_env(uid, gid, tz))
    return True


def prepare_vault(template: Path, overlay: Path, dest: Path) -> bool:
    """Copies the template vault, then the demo files over it. Never
    touches an existing demo vault. Returns True if created."""
    if dest.exists():
        return False
    shutil.copytree(template, dest)
    shutil.copytree(overlay, dest, dirs_exist_ok=True)
    return True


def stage_workflows(src: Path, names: list[str], dest: Path) -> None:
    """Leaves exactly the named workflow files in dest."""
    dest.mkdir(parents=True, exist_ok=True)
    for old in dest.glob("*.json"):
        old.unlink()
    for name in names:
        shutil.copyfile(src / f"{name}.json", dest / f"{name}.json")


# ── docker and http ──────────────────────────────────────────────────

def read_env() -> dict[str, str]:
    env = {}
    for line in ENV_FILE.read_text().splitlines():
        if line and not line.startswith("#") and "=" in line:
            k, _, v = line.partition("=")
            env[k] = v
    return env


def compose(*args: str, check: bool = True, quiet: bool = False) -> subprocess.CompletedProcess:
    cmd = ["docker", "compose", "-f", str(DEMO / "compose.yml"), "--env-file", str(ENV_FILE), *args]
    result = subprocess.run(cmd, text=True, capture_output=quiet)
    if check and result.returncode != 0:
        detail = short(result.stderr or "") if quiet else ""
        fail(f"`docker compose {' '.join(args)}` failed{': ' + detail if detail else ''}\n"
             "  logs: docker compose -f demo/compose.yml --env-file demo/.env logs --tail 50")
    return result


def fail(msg: str) -> None:
    print(f"✗ {msg}", file=sys.stderr)
    sys.exit(1)


def http(method: str, url: str, body: dict | None = None, headers: dict | None = None,
         timeout: float = 60) -> tuple[int, str]:
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(url, data=data, method=method, headers=headers or {})
    if data is not None:
        req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.status, resp.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace")
    except (urllib.error.URLError, OSError) as e:
        return 0, str(e)


def wait_for(url: str, seconds: int = 120) -> None:
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        status, _ = http("GET", url, timeout=5)
        if status == 200:
            return
        time.sleep(2)
    fail(f"{url} did not come up within {seconds}s; see: docker compose -f demo/compose.yml logs")


def short(text: str) -> str:
    return " ".join(text.split())[:200]


def step(label: str, method: str, url: str, body: dict | None, headers: dict,
         ok: tuple[int, ...] = (200, 201), retry_404: int = 0) -> str:
    """One seed request. A 404 from n8n means the webhook isn't
    registered yet (it registers shortly after a restart): retried."""
    deadline = time.monotonic() + retry_404
    while True:
        status, text = http(method, url, body, headers, timeout=180)
        if status == 404 and time.monotonic() < deadline:
            time.sleep(2)
            continue
        break
    if status not in ok:
        fail(f"{label}: HTTP {status} {short(text)}")
    print(f"  ✓ {label}")
    return text


# ── commands ─────────────────────────────────────────────────────────

PACKAGE_IMAGES = ("scheff-writer", "scheff-reader")


def ensure_package_images() -> None:
    cfg = json.loads(compose("config", "--format", "json", quiet=True).stdout)
    missing = []
    for svc in PACKAGE_IMAGES:
        image = cfg["services"][svc]["image"]
        if subprocess.run(["docker", "image", "inspect", image], capture_output=True).returncode != 0:
            missing.append((svc, image))
    if not missing:
        return
    print("Pulling the package images…")
    if compose("pull", *[s for s, _ in missing], check=False).returncode != 0:
        names = ", ".join(i for _, i in missing)
        fail(f"couldn't pull {names}. Build them from the package repos (`make build` in "
             "scheff-writer and scheff-reader) or check your network, then run `make demo` again.")


def seed(env: dict[str, str]) -> None:
    data = json.loads((DEMO / "seed.json").read_text())
    reader_api = {"Authorization": "Bearer " + env["READER_API_TOKEN"]}
    print("Seeding the demo through the real endpoints…")
    wait_for(READER + "/healthz")
    wait_for(WRITER + "/healthz")
    for item in data["saved"]:
        step(f"saved link: {item['title']}", "POST", READER + "/api/v1/saved", item, reader_api)
    step("newsletter issue → reading queue", "POST", READER + "/api/v1/newsletter", data["newsletter"],
         {"Authorization": "Bearer " + env["READER_INTAKE_TOKEN"]})
    capture_hdr = {"X-Scheff-Token": env["N8N_CAPTURE_WEBHOOK_TOKEN"]}
    for text in data["captures"]:
        step(f"capture: {text[:50]}", "POST", N8N + "/webhook/capture", {"text": text}, capture_hdr, retry_404=60)
    chat = data["writer_chat"]
    step("writer chat", "POST", f"{WRITER}/api/v1/projects/{chat['project']}/chat",
         {"message": chat["message"], "persist": True},
         {"Authorization": "Bearer " + env["WRITER_API_TOKEN"]})
    step("morning brief", "POST", N8N + "/webhook/morning-brief", {"hours": 24},
         {"X-Scheff-Token": env["N8N_MORNING_BRIEF_WEBHOOK_TOKEN"]}, retry_404=60)
    step("search index", "POST", N8N + "/webhook/vault-reindex", {},
         {"X-Scheff-Token": env["N8N_VAULT_REINDEX_WEBHOOK_TOKEN"]}, retry_404=60)


def first_run_n8n() -> None:
    print("Importing the demo workflows into n8n…")
    compose("exec", "-T", "n8n", "n8n", "import:workflow", "--separate", "--input=/demo-import", quiet=True)
    compose("exec", "-T", "n8n", "n8n", "update:workflow", "--all", "--active=true", quiet=True)
    compose("restart", "n8n", quiet=True)
    compose("up", "-d", "--wait", "--wait-timeout", "180", "n8n", quiet=True)


def cmd_up() -> None:
    if shutil.which("docker") is None or subprocess.run(
            ["docker", "compose", "version"], capture_output=True).returncode != 0:
        fail("Docker with the compose plugin is required: https://docs.docker.com/get-docker/")
    if write_env(ENV_FILE, os.getuid(), os.getgid(), os.environ.get("TZ") or "UTC"):
        print("✓ wrote demo/.env (random demo-only tokens)")
    if prepare_vault(ROOT / "vault-template" / "ScheffVault", DEMO / "vault" / "ScheffVault",
                     RUN / "vault" / "ScheffVault"):
        print("✓ created the demo vault in demo/run/vault")
    (RUN / "n8n").mkdir(parents=True, exist_ok=True)
    stage_workflows(ROOT / "workflows", WORKFLOWS, RUN / "import")
    ensure_package_images()
    print("Starting the demo stack (first run builds two small images)…")
    compose("up", "-d", "--build", "--wait", "--wait-timeout", "240")
    if not SEEDED.exists():
        first_run_n8n()
        seed(read_env())
        SEEDED.write_text(time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()) + "\n")
    print(f"""
Scheff of Staff demo is running (fictional data, stub model, this machine only):

  Dashboard   {SPA}
  Writer      {WRITER}
  Reader      {READER}
  n8n         {N8N}   (first visit asks you to create a local owner account)

Stop it with `make demo-down`; start over with `make demo-reset`.""")


def cmd_check() -> None:
    if not SEEDED.exists():
        fail("the demo hasn't been started and seeded yet: run `make demo` first")
    failures = []

    def expect(label: str, cond: bool) -> None:
        print(f"  {'✓' if cond else '✗'} {label}")
        if not cond:
            failures.append(label)

    print("Pages:")
    for label, url in [("dashboard", SPA + "/"), ("inbox", SPA + "/inbox"), ("projects", SPA + "/projects"),
                       ("research project", SPA + "/project?slug=bike-lane-uptake"),
                       ("search", SPA + "/search"), ("writer", WRITER + "/"),
                       ("writer project", WRITER + "/article?slug=bike-corral-piece"), ("reader queue", READER + "/"),
                       ("reader saved", READER + "/saved"), ("n8n", N8N + "/healthz")]:
        status, _ = http("GET", url, timeout=15)
        expect(f"{label} {url} → {status}", status == 200)
    status, page = http("GET", SPA + "/projects", timeout=15)
    expect("projects page says research isn't set up", "Research isn" in page)
    # The stub keeps no spend log: the usage pages show their empty
    # states, not a gateway error.
    status, page = http("GET", SPA + "/usage", timeout=15)
    expect(f"usage page {SPA}/usage → {status}, empty", status == 200 and "No labelled calls in this period." in page)
    status, page = http("GET", SPA + "/usage/project?slug=bike-lane-uptake", timeout=15)
    expect(f"research project's usage → {status}, empty", status == 200 and "No labelled calls yet." in page)

    print("Data:")
    vault = RUN / "vault" / "ScheffVault"
    captures = list((vault / "00_Inbox").glob("*.md"))
    # Six seeded captures: the link goes to the reading library, five stay.
    expect(f"captures in the inbox: {len(captures)}", len(captures) >= 5)
    categorised = [p for p in captures if "\ncategory: " in p.read_text()]
    expect(f"captures with a category: {len(categorised)}", len(categorised) == len(captures))
    briefs = list((vault / "05_Briefs").glob("*-morning-brief.md"))
    expect(f"morning briefs: {len(briefs)}", len(briefs) >= 1)
    expect("brief focus payload", any((vault / "05_Briefs").glob("*-focus.json")))
    queue = list((vault / "07_Reading" / "queue").glob("*.md"))
    expect(f"reading queue items: {len(queue)}", len(queue) >= 3)
    saved = list((vault / "07_Reading" / "saved").glob("*.md"))
    expect(f"saved reading items: {len(saved)}", len(saved) >= 4)
    expect("writer chat thread", (vault / "04_Projects" / "bike-corral-piece" / "chat.md").is_file())
    status, text = http("GET", SPA + "/api/index-count", timeout=15)
    count = json.loads(text).get("count", 0) if status == 200 else 0
    expect(f"search index points: {count}", count >= 10)

    if failures:
        fail(f"{len(failures)} check(s) failed")
    print("✓ demo check passed")


def cmd_down() -> None:
    if ENV_FILE.exists():
        compose("down")


def cmd_reset() -> None:
    if ENV_FILE.exists():
        compose("down", "--volumes")
    if RUN.exists():
        shutil.rmtree(RUN)
        print("✓ deleted demo/run (the demo vault and n8n state)")
    print("Run `make demo` to start fresh.")


def main(argv: list[str]) -> None:
    commands = {"up": cmd_up, "check": cmd_check, "down": cmd_down, "reset": cmd_reset}
    if len(argv) != 2 or argv[1] not in commands:
        print(__doc__)
        sys.exit(2)
    commands[argv[1]]()


if __name__ == "__main__":
    main(sys.argv)
