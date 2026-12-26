#!/usr/bin/env python3
"""make coder-install ORG=… and make coder-repo NAME=…: the coding agent's
GitHub App on another owner, and a repository made ready for it
(docs/operations.md, "Coding agent"; docs/coding-agent.md, "GitHub").

Run on the controller, where `gh` is signed in as you, an owner of the
organisations involved. Standard library only.

  coder_github.py install --org ORG [--app SLUG] [--installation ID]
      One App serves every owner. This installs it on ORG: it opens the
      App's install page (you pick ORG and its repositories), waits for
      the installation to appear and records it in settings.yml under
      scheff_coder_github_installations. An App installed outside the
      organisation that owns it must be public on GitHub; anyone could
      then install it, which gives them nothing (the service works only on
      the allowlist, and settings pin each owner's installation). The
      script checks and says where to switch it. --installation records
      an id you looked up yourself. On the organisation new projects are
      created in (scheff_coder_new_repo_owner) the installation must be
      on All repositories: a repository New project makes is in no
      hand-picked list, and the service refuses to create one the App
      couldn't reach. The script can't change an installation, so it
      opens the installation's page and waits until GitHub says All.

  coder_github.py repo --name OWNER/NAME --check CMD [--base BRANCH] [--allow CMD,CMD]
      Makes a repository ready: creates it (private, a first commit on
      main) when it doesn't exist, protects its base branch (pull request
      required, administrators included, no force push, no deletion;
      a branch already protected keeps its own rule),
      asks GitHub to give the App's installation on OWNER access to it
      (gh's own sign-in can't, so it usually names the installation's
      page to check instead), and adds it to scheff_coder_repos in
      settings.yml. Refuses, and adds nothing, when
      GitHub won't protect the branch (a private repository needs GitHub
      Team).

Then `make deploy`, and on the server `make coding-up`.
"""
from __future__ import annotations

import argparse
import importlib.util
import json
import re
import subprocess
import sys
import time
import urllib.error
import urllib.request
import webbrowser
from pathlib import Path
from typing import Any, Callable

ROOT = Path(__file__).resolve().parent.parent
SETTINGS = ROOT / "ansible" / "group_vars" / "control_plane" / "settings.yml"
APP_ID = "scheff_coder_github_app_id"
APP_SLUG = "scheff_coder_github_app_slug"
INSTALLATIONS = "scheff_coder_github_installations"
NEW_REPO_OWNER = "scheff_coder_new_repo_owner"  # where New project creates repositories (make coder-maker-app)
REPOS = "scheff_coder_repos"
WAIT = 15 * 60  # seconds for the install click
POLL = 5

OWNER_RE = re.compile(r"[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?")
REPO_RE = re.compile(r"([A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?)/([A-Za-z0-9_.-]{1,100})")
SLUG_RE = re.compile(r"[a-z0-9][a-z0-9-]{0,99}")
ID_RE = re.compile(r"[0-9]{1,20}")
BRANCH_RE = re.compile(r"[A-Za-z0-9][A-Za-z0-9._/-]{0,99}")

# The base branch's protection: the same rule as the project's own
# repositories. The agent pushes only coder/<slug>; this keeps a bug in
# it from landing code.
PROTECTION = {
    "required_status_checks": None,
    "enforce_admins": True,
    "required_pull_request_reviews": {"required_approving_review_count": 0},
    "restrictions": None,
    "allow_force_pushes": False,
    "allow_deletions": False,
}


class Refused(Exception):
    pass


class GhError(Exception):
    def __init__(self, code: int, text: str):
        super().__init__(text)
        self.code = code


def _load(name: str):
    if name not in sys.modules:
        spec = importlib.util.spec_from_file_location(name, ROOT / "scripts" / f"{name}.py")
        mod = importlib.util.module_from_spec(spec)
        sys.modules[name] = mod
        spec.loader.exec_module(mod)
    return sys.modules[name]


# ── GitHub, through gh ────────────────────────────────────────────────

Gh = Callable[..., Any]


def gh_cli(method: str, path: str, body: dict | None = None, run=subprocess.run) -> Any:
    """`gh api` as you. A body goes on stdin. An error carries the HTTP
    status gh reports; a machine without gh is refused in words."""
    args = ["gh", "api", "-X", method, path, "-H", "Accept: application/vnd.github+json"]
    if body is not None:
        args += ["--input", "-"]
    try:
        p = run(args, input=json.dumps(body) if body is not None else None, capture_output=True, text=True)
    except FileNotFoundError:
        raise Refused("this needs the GitHub CLI (gh) on this machine, signed in as you: gh auth login")
    if p.returncode != 0:
        m = re.search(r"HTTP (\d{3})", p.stderr or "")
        raise GhError(int(m.group(1)) if m else 0, (p.stderr or "").strip()[:300])
    return json.loads(p.stdout) if (p.stdout or "").strip() else None


def app_is_public(slug: str) -> bool:
    """A public App answers GET /apps/<slug> without a token; a private one
    is a 404."""
    try:
        with urllib.request.urlopen(f"https://api.github.com/apps/{slug}", timeout=15) as r:
            return r.status == 200
    except urllib.error.HTTPError as e:
        if e.code == 404:
            return False
        raise Refused(f"GitHub answered {e.code} about the App {slug}")
    except OSError as e:
        raise Refused(f"couldn't reach GitHub: {e}")


def find_installation(owner: str, app_id: str, gh: Gh) -> dict | None:
    """The App's installation on an organisation, or None. Listing needs
    you to own the organisation; a personal account isn't listed."""
    try:
        data = gh("GET", f"/orgs/{owner}/installations?per_page=100")
    except GhError as e:
        if e.code in (403, 404):
            return None
        raise Refused(f"listing {owner}'s installations: {e}")
    for inst in (data or {}).get("installations", []):
        if str(inst.get("app_id")) == str(app_id):
            return inst
    return None


def discover_slug(app_id: str, gh: Gh) -> str | None:
    """The App's slug, from an installation of it on an organisation you
    belong to."""
    try:
        orgs = gh("GET", "/user/orgs?per_page=100") or []
    except GhError:
        return None
    for org in orgs:
        inst = find_installation(org.get("login", ""), app_id, gh)
        if inst and SLUG_RE.fullmatch(inst.get("app_slug", "")):
            return inst["app_slug"]
    return None


# ── settings.yml ──────────────────────────────────────────────────────

_TOP_KEY = re.compile(r"^([a-z_][a-z0-9_]*):[ \t]*(.*)$")


def _block(lines: list[str], i: int) -> int:
    """The end of the indented block under the top-level key on line i."""
    end = i + 1
    while end < len(lines) and not (lines[end].strip() and not lines[end].startswith((" ", "\t", "#"))):
        end += 1
    # Trailing blank and comment lines belong to what follows.
    while end > i + 1 and (not lines[end - 1].strip() or lines[end - 1].lstrip().startswith("#")):
        end -= 1
    return end


def _find(lines: list[str], key: str) -> int | None:
    for i, line in enumerate(lines):
        m = _TOP_KEY.match(line)
        if m and m.group(1) == key:
            return i
    return None


def read_mapping(text: str, key: str) -> dict[str, str]:
    """A mapping setting, inline ({"a": "1"}) or as a block (a: "1")."""
    lines = text.splitlines()
    i = _find(lines, key)
    if i is None:
        return {}
    rest = _TOP_KEY.match(lines[i]).group(2).strip()
    if rest:
        try:
            value = json.loads(rest)
        except json.JSONDecodeError:
            raise Refused(f"{key} in settings.yml isn't a mapping I can read; write it as {{\"owner\": \"id\"}}")
        if not isinstance(value, dict):
            raise Refused(f"{key} in settings.yml isn't a mapping")
        return {str(k): str(v) for k, v in value.items()}
    out = {}
    for line in lines[i + 1:_block(lines, i)]:
        s = line.strip()
        if not s or s.startswith("#"):
            continue
        k, sep, v = s.partition(":")
        if not sep:
            raise Refused(f"{key} in settings.yml isn't a mapping")
        out[k.strip().strip('"')] = v.strip().strip('"')
    return out


def set_mapping(text: str, key: str, mapping: dict[str, str]) -> str:
    """Writes a mapping setting as one line of JSON (valid YAML), in place
    of the old one and its block, or at the end."""
    line = f"{key}: {json.dumps(dict(sorted(mapping.items())))}"
    lines = text.splitlines()
    i = _find(lines, key)
    if i is None:
        return (text.rstrip("\n") + "\n" if text.strip() else "") + line + "\n"
    lines[i:_block(lines, i)] = [line]
    return "\n".join(lines) + "\n"


def add_repo(text: str, entry: dict) -> tuple[str, bool]:
    """Adds an allowlist entry to scheff_coder_repos as one line of JSON (a
    YAML flow mapping), keeping every other line. False when the
    repository is already listed."""
    item = json.dumps(entry)
    lines = text.splitlines()
    i = _find(lines, REPOS)
    if i is None:
        return (text.rstrip("\n") + "\n" if text.strip() else "") + f"{REPOS}:\n  - {item}\n", True
    rest = _TOP_KEY.match(lines[i]).group(2).strip()
    if rest:
        try:
            items = json.loads(rest)
        except json.JSONDecodeError:
            raise Refused(f"{REPOS} in settings.yml is written in a way I can't extend; add the entry by hand: - {item}")
        if not isinstance(items, list):
            raise Refused(f"{REPOS} in settings.yml isn't a list")
        if any(isinstance(x, dict) and str(x.get("name", "")).lower() == entry["name"].lower() for x in items):
            return text, False
        lines[i:i + 1] = [f"{REPOS}:"] + [f"  - {json.dumps(x)}" for x in items + [entry]]
        return "\n".join(lines) + "\n", True
    end = _block(lines, i)
    name = re.compile(r"(^|[\s\"'{:])" + re.escape(entry["name"]) + r"($|[\s\"',}])", re.I)
    if any(name.search(line) and not line.lstrip().startswith("#") for line in lines[i + 1:end]):
        return text, False
    indent = "  "
    for line in lines[i + 1:end]:
        m = re.match(r"^(\s*)- ", line)
        if m and not line.lstrip().startswith("#"):
            indent = m.group(1)
            break
    lines.insert(end, f"{indent}- {item}")
    return "\n".join(lines) + "\n", True


def _settings(path: Path) -> tuple[str, dict]:
    if not path.exists():
        raise Refused("no settings.yml yet: make settings-init first")
    text = path.read_text(encoding="utf-8")
    return text, _load("settings_file").parse(text)


def _write(path: Path, text: str) -> None:
    _load("settings_file").write(path, text)


def _app_id(settings: dict) -> str:
    app_id = str(settings.get(APP_ID) or "").strip()
    if not ID_RE.fullmatch(app_id):
        raise Refused("settings.yml names no App yet: make coder-app ORG=<the organisation that owns it> first")
    return app_id


def record_installation(path: Path, owner: str, inst_id: str) -> None:
    text = path.read_text(encoding="utf-8")
    mapping = read_mapping(text, INSTALLATIONS)
    mapping[owner.lower()] = inst_id
    _write(path, set_mapping(text, INSTALLATIONS, mapping))


def installation_page(owner: str, inst_id: object) -> str:
    """Where an organisation's installation of an App is managed: its
    repositories are chosen there."""
    return f"https://github.com/organizations/{owner}/settings/installations/{inst_id}"


def reaches_new_repositories(org: str, inst: dict, app_id: str, gh: Gh, open_browser: Callable[[str], object],
                             wait: float, poll: float, sleep: Callable[[float], None], out: Callable[[str], object]) -> bool:
    """New projects are created on org, and a repository made later is in
    no hand-picked list: the App's installation there must be on All
    repositories. gh's own sign-in can't change an installation, so this
    opens the page where you do and waits for GitHub to say it is done."""
    if inst.get("repository_selection") == "all":
        out(f"✓ the App reaches every repository of {org}, a new project's included")
        return True
    page = installation_page(org, inst["id"])
    out(f"! New projects are created on {org}, and the App is installed on selected repositories there. A repository"
        " New project makes would be outside them and its first run would fail, so the service won't create one.")
    out("Opening the installation's page: under Repository access choose All repositories, then Save. If it doesn't"
        f" open: {page}")
    open_browser(page)
    deadline = time.monotonic() + wait
    while time.monotonic() < deadline:
        sleep(poll)
        now = find_installation(org, app_id, gh)
        if now and now.get("repository_selection") == "all":
            out(f"✓ the App reaches every repository of {org} now, a new project's included")
            return True
    out("✗ still on selected repositories, so New project will refuse. Set Repository access to All repositories at"
        f" {page} and run this again: make coder-install ORG={org}")
    return False


# ── make coder-install ────────────────────────────────────────────────

def install(org: str, slug: str | None = None, installation: str | None = None, settings_path: Path = SETTINGS,
            gh: Gh = gh_cli, is_public: Callable[[str], bool] = app_is_public,
            open_browser: Callable[[str], object] = webbrowser.open, wait: float = WAIT, poll: float = POLL,
            sleep: Callable[[float], None] = time.sleep, out: Callable[[str], object] = print) -> int:
    if not OWNER_RE.fullmatch(org or ""):
        raise Refused("usage: make coder-install ORG=<the organisation whose repositories the agent works on>")
    _, settings = _settings(settings_path)
    app_id = _app_id(settings)
    new_projects = str(settings.get(NEW_REPO_OWNER) or "").strip().lower() == org.lower()

    def recorded(inst: dict) -> int:
        """The installation is in settings.yml; where new projects are
        created it must reach every repository too."""
        if new_projects and not reaches_new_repositories(org, inst, app_id, gh, open_browser, wait, poll, sleep, out):
            return 1
        out("Next: make deploy here, then make coding-up on the server.")
        return 0

    if installation:
        if not ID_RE.fullmatch(installation):
            raise Refused("INSTALLATION= is the number at the end of the installation's settings page address")
        record_installation(settings_path, org, installation)
        out(f"✓ {org}: installation {installation} in settings.yml ({INSTALLATIONS})")
        if new_projects:
            # An id given by hand is one GitHub wouldn't list for us, as a
            # rule; when it does list it, check it like any other.
            listed = find_installation(org, app_id, gh)
            if listed and str(listed.get("id")) == installation:
                return recorded(listed)
            out(f"! New projects are created on {org}, and the installation's repositories can't be checked from here."
                f" Its page must say All repositories under Repository access: {installation_page(org, installation)}")
        out("Next: make deploy here, then make coding-up on the server.")
        return 0
    found = find_installation(org, app_id, gh)
    if found:
        record_installation(settings_path, org, str(found["id"]))
        out(f"✓ the App is installed on {org} (installation {found['id']}); recorded in settings.yml")
        return recorded(found)
    slug = slug or str(settings.get(APP_SLUG) or "").strip() or discover_slug(app_id, gh)
    if not slug or not SLUG_RE.fullmatch(slug):
        raise Refused("couldn't tell the App's name: APP=<the end of its address, github.com/apps/<name>>")
    if settings.get(APP_SLUG) != slug:
        _write(settings_path, _load("settings_file").set_value(settings_path.read_text(encoding="utf-8"), APP_SLUG, slug))
    if not is_public(slug):
        raise Refused(
            f"the App {slug} can be installed only by the organisation that owns it. Make it public once: that"
            " organisation's Settings → Developer settings → GitHub Apps → " + slug + " → Advanced → Make public."
            " Anyone could then install it, which gives them nothing: the service works only on the repositories in"
            " your allowlist, and settings.yml pins which installation serves each owner. Then run this again.")
    url = f"https://github.com/apps/{slug}/installations/new"
    pick = ("All repositories (new projects are created there, and a new repository is in no hand-picked list)"
            if new_projects else "Only select repositories (or All)")
    out(f"Opening your browser to install {slug}. Choose {org}, then {pick},"
        f" and click Install. If it doesn't open: {url}")
    out("After Install, the browser may show a page that can't load (the App's old local setup address): that's"
        " expected. Come back here.")
    open_browser(url)
    deadline = time.monotonic() + wait
    while time.monotonic() < deadline:
        found = find_installation(org, app_id, gh)
        if found:
            record_installation(settings_path, org, str(found["id"]))
            out(f"✓ installed on {org} (installation {found['id']}); recorded in settings.yml")
            return recorded(found)
        sleep(poll)
    out(f"✗ no installation on {org} yet. Once it's installed, open its settings page on GitHub; the number at the end"
        f" of the address is the installation id: make coder-install ORG={org} INSTALLATION=<id>")
    return 1


# ── make coder-repo ───────────────────────────────────────────────────

def check_command(cmd: str, what: str) -> str:
    c = (cmd or "").strip()
    if not c or len(c) > 200 or any(ch in c for ch in "\r\n\x00"):
        raise Refused(f"{what}: one line, up to 200 characters")
    return c


def check_allow(cmd: str) -> str:
    c = check_command(cmd, "ALLOW")
    if "*" in c:
        raise Refused("ALLOW: no wildcards (a * would open the shell)")
    if c.split()[0] == "git":
        raise Refused("ALLOW: git is the sandbox's to allow, verb by verb")
    return c


def repo(name: str, check: str, base: str | None = None, allow: str | None = None, settings_path: Path = SETTINGS,
         gh: Gh = gh_cli, out: Callable[[str], object] = print) -> int:
    m = REPO_RE.fullmatch(name or "")
    if not m or ".." in name or name.endswith(".git"):
        raise Refused("usage: make coder-repo NAME=<owner>/<repository> CHECK=\"<the command that says the branch passes>\"")
    owner, short = m.group(1), m.group(2)
    if not (check or "").strip():
        raise Refused("CHECK= is the command the agent's branch must pass (for example CHECK=\"make check\"; CHECK=true"
                      " for a repository without tests yet)")
    checks = [check_command(check, "CHECK")]
    allows = [check_allow(a) for a in (allow or "").split(",") if a.strip()]
    if base and (not BRANCH_RE.fullmatch(base) or ".." in base or base.startswith("coder/")):
        raise Refused("BASE= is a branch name, not one of the agent's coder/ branches")
    _, settings = _settings(settings_path)
    app_id = _app_id(settings)

    inst = find_installation(owner, app_id, gh)
    if not inst:
        raise Refused(f"the App isn't installed on {owner} (or {owner} isn't an organisation you own):"
                      f" make coder-install ORG={owner} first")

    try:
        info = gh("GET", f"/repos/{owner}/{short}")
        out(f"✓ {name} exists ({'private' if info.get('private') else 'public'})")
    except GhError as e:
        if e.code != 404:
            raise Refused(f"reading {name}: {e}")
        info = gh("POST", f"/orgs/{owner}/repos", {"name": short, "private": True, "auto_init": True})
        out(f"✓ created {name} (private, a first commit on {info.get('default_branch', 'main')})")
    branch = base or info.get("default_branch") or "main"

    # GitHub's PUT replaces the whole rule, so a branch that is already
    # protected (required CI, say) is left exactly as it is.
    try:
        gh("GET", f"/repos/{owner}/{short}/branches/{branch}/protection")
        out(f"✓ {branch} is already protected; its rule is left as it is")
    except GhError:
        try:
            gh("PUT", f"/repos/{owner}/{short}/branches/{branch}/protection", PROTECTION)
        except GhError as e:
            raise Refused(f"GitHub wouldn't protect {branch} on {name} ({e.code}): a private repository's branch"
                          " protection needs GitHub Team. Nothing was added to the allowlist.")
        out(f"✓ {branch} protected: pull request required, administrators included, no force push, no deletion")

    if inst.get("repository_selection") == "selected":
        # GitHub takes this only from a classic personal token; gh's own
        # sign-in gets a 403. The repository was most likely picked on the
        # install page, so say where to check and carry on.
        try:
            gh("PUT", f"/user/installations/{inst['id']}/repositories/{info['id']}")
            out(f"✓ the App's installation on {owner} can reach {name}")
        except GhError as e:
            page = installation_page(owner, inst["id"])
            out(f"! couldn't set the App's access to {name} from here ({e.code}: gh's sign-in can't change an"
                f" installation). Check {name} is among the selected repositories on the installation's page:"
                f" {page}")
    else:
        out(f"✓ the App's installation on {owner} reaches every repository")

    record_installation(settings_path, owner, str(inst["id"]))
    entry: dict[str, Any] = {"name": name, "base": branch, "check": checks}
    if allows:
        entry["allow"] = allows
    text, added = add_repo(settings_path.read_text(encoding="utf-8"), entry)
    if added:
        _write(settings_path, text)
        out(f"✓ {name} added to {REPOS} in settings.yml")
    else:
        out(f"✓ {name} is already in {REPOS}; its entry is as you left it")
    out("Next: make deploy here, then make coding-up on the server.")
    return 0


def main(argv: list[str]) -> int:
    p = argparse.ArgumentParser(prog="coder_github.py", description="The coding agent's GitHub: owners and repositories.")
    sub = p.add_subparsers(dest="cmd", required=True)
    i = sub.add_parser("install")
    i.add_argument("--org", default="")
    i.add_argument("--app", default="")
    i.add_argument("--installation", default="")
    r = sub.add_parser("repo")
    r.add_argument("--name", default="")
    r.add_argument("--check", default="")
    r.add_argument("--base", default="")
    r.add_argument("--allow", default="")
    a = p.parse_args(argv)
    try:
        if a.cmd == "install":
            return install(a.org, a.app or None, a.installation or None)
        return repo(a.name, a.check, a.base or None, a.allow or None)
    except (Refused, GhError) as e:
        print(f"✗ {e}")
        return 2
    except KeyboardInterrupt:
        print("\nStopped. settings.yml says how far it got.")
        return 130


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
