"""make coder-install and make coder-repo (scripts/coder_github.py): the
coding agent's one GitHub App on another owner, and a repository made
ready for it. GitHub is a fake standing in for `gh api`; settings.yml is
a temporary file, checked to stay valid YAML with every other line kept."""
from __future__ import annotations

import importlib.util
import json
import pathlib
import sys

import pytest
import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]

SETTINGS = """# The deploy's settings.
scheff_user: "ops"
scheff_coder_github_app_id: "4242"
scheff_coder_github_installation_id: "77"
# Empty until the organisation exists:
#   - name: "public-org/old"
scheff_coder_repos: []
other_setting: "kept"
"""


@pytest.fixture(scope="module")
def cg():
    spec = importlib.util.spec_from_file_location("coder_github", ROOT / "scripts" / "coder_github.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["coder_github"] = mod
    spec.loader.exec_module(mod)
    return mod


class FakeGitHub:
    """`gh api` as the operator: installations, repositories, protection,
    installation access. Records every call."""

    def __init__(self, cg, installations=None, repos=None, protect_code=0, selection="selected", protected=(), access_code=0):
        self.cg = cg
        self.calls: list[tuple[str, str, dict | None]] = []
        self.installations = installations if installations is not None else {"public-org": 77}
        self.repos = repos if repos is not None else {}
        self.protect_code = protect_code
        self.selection = selection
        self.protected = set(protected)  # "owner/repo:branch" already protected
        self.access_code = access_code  # gh's own sign-in can't change an installation's repositories

    def __call__(self, method, path, body=None):
        self.calls.append((method, path, body))
        path_only = path.split("?")[0]
        parts = path_only.strip("/").split("/")
        if method == "GET" and path_only == "/user/orgs":
            return [{"login": o} for o in self.installations]
        if method == "GET" and parts[0] == "orgs" and parts[2] == "installations":
            org = parts[1].lower()  # GitHub ignores case in owner names
            if org == "personal":
                raise self.cg.GhError(404, "gh: Not Found (HTTP 404)")
            inst = self.installations.get(org)
            found = [{"id": inst, "app_id": 4242, "app_slug": "acme-coder", "repository_selection": self.selection}] if inst else []
            return {"total_count": len(found), "installations": found + [{"id": 1, "app_id": 1, "app_slug": "other"}]}
        if method == "GET" and parts[0] == "repos" and path_only.endswith("/protection"):
            if f"{parts[1]}/{parts[2]}:{parts[4]}" in self.protected:
                return {"required_status_checks": {"contexts": ["test"]}, "enforce_admins": {"enabled": True}}
            raise self.cg.GhError(404, "gh: Branch not protected (HTTP 404)")
        if method == "GET" and parts[0] == "repos":
            full = f"{parts[1]}/{parts[2]}"
            if full not in self.repos:
                raise self.cg.GhError(404, "gh: Not Found (HTTP 404)")
            return self.repos[full]
        if method == "POST" and parts[0] == "orgs" and parts[2] == "repos":
            full = f"{parts[1]}/{body['name']}"
            self.repos[full] = {"id": 900, "private": True, "default_branch": "main"}
            return self.repos[full]
        if method == "PUT" and path_only.endswith("/protection"):
            if self.protect_code:
                raise self.cg.GhError(self.protect_code, "gh: Upgrade to GitHub Pro or make this repository public (HTTP 403)")
            return {}
        if method == "PUT" and parts[0] == "user" and parts[1] == "installations":
            if self.access_code:
                raise self.cg.GhError(self.access_code, "gh: You do not have permission to modify this app on private-org. (HTTP 403)")
            return None
        raise AssertionError(f"unexpected call {method} {path}")


def settings_file(tmp_path, text=SETTINGS):
    p = tmp_path / "settings.yml"
    p.write_text(text)
    return p


def quiet(*_):
    pass


# ── settings.yml edits ────────────────────────────────────────────────

def test_mapping_round_trip_keeps_the_rest(cg):
    text = cg.set_mapping(SETTINGS, cg.INSTALLATIONS, {"Private-Org": "88"})
    assert cg.read_mapping(text, cg.INSTALLATIONS) == {"Private-Org": "88"}
    text = cg.set_mapping(text, cg.INSTALLATIONS, {"private-org": "88", "public-org": "77"})
    data = yaml.safe_load(text)
    assert data[cg.INSTALLATIONS] == {"private-org": "88", "public-org": "77"}
    assert data["other_setting"] == "kept" and data["scheff_user"] == "ops"
    assert text.count(cg.INSTALLATIONS) == 1


def test_a_block_mapping_is_read_and_replaced_whole(cg):
    text = SETTINGS + f'{cg.INSTALLATIONS}:\n  public-org: "77"\n  other: "5"\nlast: "x"\n'
    assert cg.read_mapping(text, cg.INSTALLATIONS) == {"public-org": "77", "other": "5"}
    out = cg.set_mapping(text, cg.INSTALLATIONS, {"public-org": "77"})
    data = yaml.safe_load(out)
    assert data[cg.INSTALLATIONS] == {"public-org": "77"} and data["last"] == "x"


def test_add_repo_to_an_empty_inline_list(cg):
    entry = {"name": "private-org/widget", "base": "main", "check": ["make check"]}
    text, added = cg.add_repo(SETTINGS, entry)
    assert added
    data = yaml.safe_load(text)
    assert data[cg.REPOS] == [entry]
    assert data["other_setting"] == "kept"
    assert "#   - name: \"public-org/old\"" in text, "comments stay"
    assert cg.add_repo(text, entry) == (text, False), "listed once"


def test_add_repo_to_a_block_list_written_by_hand(cg):
    hand = SETTINGS.replace("scheff_coder_repos: []\n", 'scheff_coder_repos:\n  - name: "public-org/tool"\n    check: ["make check"]\n    allow: ["go test"]\n')
    entry = {"name": "private-org/widget", "base": "main", "check": ["true"]}
    text, added = cg.add_repo(hand, entry)
    data = yaml.safe_load(text)
    assert added and [r["name"] for r in data[cg.REPOS]] == ["public-org/tool", "private-org/widget"]
    assert data[cg.REPOS][0]["allow"] == ["go test"]
    _, again = cg.add_repo(text, {"name": "Public-Org/Tool", "check": ["x"]})
    assert again is False, "a listed repository, in any case, is not added twice"


def test_a_commented_entry_does_not_count(cg):
    _, added = cg.add_repo(SETTINGS, {"name": "public-org/old", "check": ["make check"]})
    assert added


# ── make coder-install ────────────────────────────────────────────────

def test_install_records_an_existing_installation(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = FakeGitHub(cg, installations={"public-org": 77, "private-org": 88})
    assert cg.install("Private-Org", settings_path=p, gh=gh, out=quiet) == 0
    assert yaml.safe_load(p.read_text())[cg.INSTALLATIONS] == {"private-org": "88"}
    assert all(m == "GET" for m, _, _ in gh.calls), "nothing changes on GitHub"


def test_install_stops_on_a_private_app_with_the_way_to_switch_it(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = FakeGitHub(cg)
    opened = []
    with pytest.raises(cg.Refused, match="Make public"):
        cg.install("private-org", settings_path=p, gh=gh, is_public=lambda s: False, open_browser=opened.append, out=quiet)
    assert not opened
    assert yaml.safe_load(p.read_text())[cg.APP_SLUG] == "acme-coder", "the App's name, found through its installation, is kept"


def test_install_opens_the_page_and_waits_for_the_installation(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = FakeGitHub(cg)
    opened = []
    polls = []

    def sleep(_):
        polls.append(1)
        if len(polls) == 2:
            gh.installations["private-org"] = 88  # the operator clicked Install

    assert cg.install("private-org", settings_path=p, gh=gh, is_public=lambda s: True, open_browser=opened.append,
                      sleep=sleep, poll=0, out=quiet) == 0
    assert opened == ["https://github.com/apps/acme-coder/installations/new"]
    assert yaml.safe_load(p.read_text())[cg.INSTALLATIONS] == {"private-org": "88"}


def test_install_times_out_with_the_manual_way(cg, tmp_path):
    p = settings_file(tmp_path)
    said = []
    assert cg.install("private-org", settings_path=p, gh=FakeGitHub(cg), is_public=lambda s: True, open_browser=quiet,
                      wait=0, out=said.append) == 1
    assert "INSTALLATION=<id>" in said[-1]
    assert cg.INSTALLATIONS not in yaml.safe_load(p.read_text())


def test_install_with_a_known_id_and_the_refusals(cg, tmp_path):
    p = settings_file(tmp_path)
    assert cg.install("private-org", installation="88", settings_path=p, gh=FakeGitHub(cg), out=quiet) == 0
    assert yaml.safe_load(p.read_text())[cg.INSTALLATIONS] == {"private-org": "88"}
    for org, inst in (("", None), ("-bad", None), ("a/b", None), ("private-org", "8a")):
        with pytest.raises(cg.Refused):
            cg.install(org, installation=inst, settings_path=p, gh=FakeGitHub(cg), out=quiet)
    no_app = settings_file(tmp_path, SETTINGS.replace('scheff_coder_github_app_id: "4242"\n', ""))
    with pytest.raises(cg.Refused, match="make coder-app"):
        cg.install("private-org", settings_path=no_app, gh=FakeGitHub(cg), out=quiet)


# ── make coder-repo ───────────────────────────────────────────────────

def test_repo_creates_protects_gives_access_and_lists_it(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = FakeGitHub(cg, installations={"private-org": 88})
    assert cg.repo("private-org/widget", "make check", allow="go test, go vet", settings_path=p, gh=gh, out=quiet) == 0
    calls = [(m, path.split("?")[0]) for m, path, _ in gh.calls]
    assert ("POST", "/orgs/private-org/repos") in calls
    created = next(b for m, path, b in gh.calls if m == "POST")
    assert created == {"name": "widget", "private": True, "auto_init": True}
    protection = next(b for m, path, b in gh.calls if m == "PUT" and path.endswith("/protection"))
    assert protection["enforce_admins"] is True and protection["allow_force_pushes"] is False and protection["allow_deletions"] is False
    assert protection["required_pull_request_reviews"]["required_approving_review_count"] == 0
    assert ("PUT", "/repos/private-org/widget/branches/main/protection") in calls
    assert ("PUT", "/user/installations/88/repositories/900") in calls
    data = yaml.safe_load(p.read_text())
    assert data[cg.REPOS] == [{"name": "private-org/widget", "base": "main", "check": ["make check"], "allow": ["go test", "go vet"]}]
    assert data[cg.INSTALLATIONS] == {"private-org": "88"}
    assert data["other_setting"] == "kept"


def test_repo_takes_an_existing_repository_as_it_is(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = FakeGitHub(cg, installations={"private-org": 88}, repos={"private-org/widget": {"id": 5, "private": True, "default_branch": "trunk"}},
                    selection="all")
    assert cg.repo("private-org/widget", "true", settings_path=p, gh=gh, out=quiet) == 0
    assert not any(m == "POST" for m, _, _ in gh.calls), "an existing repository is not created again"
    assert not any("/user/installations/" in path for _, path, _ in gh.calls), "an installation on all repositories needs nothing"
    assert ("PUT", "/repos/private-org/widget/branches/trunk/protection", cg.PROTECTION) in gh.calls
    assert yaml.safe_load(p.read_text())[cg.REPOS][0]["base"] == "trunk"


def test_repo_leaves_a_protected_branch_as_it_is(cg, tmp_path):
    """GitHub's protection call replaces the whole rule: on a repository
    that already requires CI it would drop the required checks."""
    p = settings_file(tmp_path)
    gh = FakeGitHub(cg, repos={"public-org/tool": {"id": 6, "private": False, "default_branch": "main"}},
                    protected={"public-org/tool:main"})
    lines: list[str] = []
    assert cg.repo("public-org/tool", "make check", settings_path=p, gh=gh, out=lines.append) == 0
    assert not any(m == "PUT" and path.endswith("/protection") for m, path, _ in gh.calls), "the existing rule is kept"
    assert any("already protected" in line for line in lines)
    assert yaml.safe_load(p.read_text())[cg.REPOS][0]["name"] == "public-org/tool"


def test_repo_lists_it_when_gh_cannot_change_the_apps_access(cg, tmp_path):
    """Adding a repository to an installation needs a classic personal
    token; gh's own sign-in gets a 403. The repository was most likely
    picked on the install page, so this is a note with the page to check,
    not a stop: a stop would say "run this again" and fail the same way."""
    p = settings_file(tmp_path)
    gh = FakeGitHub(cg, installations={"private-org": 88}, repos={"private-org/widget": {"id": 5, "private": True, "default_branch": "main"}},
                    access_code=403)
    lines: list[str] = []
    assert cg.repo("private-org/widget", "true", settings_path=p, gh=gh, out=lines.append) == 0
    note = next(line for line in lines if "installation" in line and "private-org/widget" in line and not line.startswith("✓"))
    assert "https://github.com/organizations/private-org/settings/installations/88" in note
    assert "run this again" not in " ".join(lines)
    assert yaml.safe_load(p.read_text())[cg.REPOS][0]["name"] == "private-org/widget"


def test_repo_adds_nothing_when_github_wont_protect_the_branch(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = FakeGitHub(cg, installations={"private-org": 88}, protect_code=403)
    with pytest.raises(cg.Refused, match="GitHub Team"):
        cg.repo("private-org/widget", "make check", settings_path=p, gh=gh, out=quiet)
    assert p.read_text() == SETTINGS, "settings.yml untouched"
    assert not any("/user/installations/" in path for _, path, _ in gh.calls)


def test_repo_needs_the_app_on_the_owner(cg, tmp_path):
    p = settings_file(tmp_path)
    with pytest.raises(cg.Refused, match="make coder-install ORG=private-org"):
        cg.repo("private-org/widget", "make check", settings_path=p, gh=FakeGitHub(cg), out=quiet)
    with pytest.raises(cg.Refused, match="coder-install ORG=personal"):
        cg.repo("personal/widget", "make check", settings_path=p, gh=FakeGitHub(cg), out=quiet)


REFUSED = [
    ("", "make check", None, None),
    ("widget", "make check", None, None),
    ("o/../x", "make check", None, None),
    ("o/r.git", "make check", None, None),
    ("private-org/widget", "", None, None),
    ("private-org/widget", "make check\nrm -rf /", None, None),
    ("private-org/widget", "make check", "coder/x", None),
    ("private-org/widget", "make check", "a b", None),
    ("private-org/widget", "make check", None, "go *"),
    ("private-org/widget", "make check", None, "git push"),
]


def test_repo_refusals(cg, tmp_path):
    p = settings_file(tmp_path)
    for name, check, base, allow in REFUSED:
        gh = FakeGitHub(cg, installations={"private-org": 88})
        with pytest.raises(cg.Refused):
            cg.repo(name, check, base=base, allow=allow, settings_path=p, gh=gh, out=quiet)
        assert not gh.calls, f"{name!r} {check!r} {base!r} {allow!r} reached GitHub"
    assert p.read_text() == SETTINGS


def test_gh_cli_sends_the_body_on_stdin_and_reads_the_status(cg):
    seen = {}

    class P:
        def __init__(self, rc, out, err):
            self.returncode, self.stdout, self.stderr = rc, out, err

    def run(args, input=None, capture_output=None, text=None):
        seen["args"], seen["input"] = args, input
        return P(0, '{"ok": true}', "")

    assert cg.gh_cli("PUT", "/x", {"a": 1}, run=run) == {"ok": True}
    assert seen["args"][:5] == ["gh", "api", "-X", "PUT", "/x"] and "--input" in seen["args"]
    assert json.loads(seen["input"]) == {"a": 1}
    with pytest.raises(cg.GhError) as e:
        cg.gh_cli("GET", "/y", run=lambda *a, **k: P(1, "", "gh: Not Found (HTTP 404)"))
    assert e.value.code == 404


def test_make_targets_run_on_the_controller(cg):
    mk = (ROOT / "Makefile").read_text()
    assert "coder-install:" in mk and "coder-repo:" in mk
    assert 'scripts/coder_github.py install --org "$$ORG"' in mk, "values reach the script through the environment"
    assert 'scripts/coder_github.py repo --name "$$NAME" --check "$$CHECK"' in mk
    server_only = mk.split("SERVER_ONLY :=", 1)[1].split("\n\n", 1)[0]
    assert "coder-install" not in server_only and "coder-repo" not in server_only, "they run where the browser and gh are"
