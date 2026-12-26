"""make coder-install on the organisation new projects are created in
(scripts/coder_github.py): the coding App's installation there must be on
All repositories, because a repository New project makes is in no
hand-picked list. The script can't change an installation (gh's own
sign-in is refused), so it opens the page where the operator does and
waits for GitHub to say it is done. Any other owner keeps its selected
repositories. GitHub is a fake standing in for `gh api`."""
from __future__ import annotations

import importlib.util
import pathlib
import re
import sys

import pytest
import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]

SETTINGS = """scheff_user: "ops"
scheff_coder_github_app_id: "4242"
scheff_coder_github_installation_id: "77"
scheff_coder_github_app_slug: "acme-coder"
scheff_coder_new_repo_owner: "Private-Org"
scheff_coder_repos: []
"""
PAGE = "https://github.com/organizations/private-org/settings/installations/88"
INSTALL = "https://github.com/apps/acme-coder/installations/new"


@pytest.fixture(scope="module")
def cg():
    spec = importlib.util.spec_from_file_location("coder_github_scope", ROOT / "scripts" / "coder_github.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["coder_github_scope"] = mod
    spec.loader.exec_module(mod)
    return mod


class Orgs:
    """`gh api` as the operator: each organisation's installation of the
    App and its repository selection. Records every call."""

    def __init__(self, cg, installed=None, listable=True):
        self.cg = cg
        self.installed = dict(installed or {})  # org -> (installation id, selection)
        self.listable = listable
        self.calls: list[tuple[str, str]] = []

    def __call__(self, method, path, body=None):
        self.calls.append((method, path))
        m = re.fullmatch(r"/orgs/([^/]+)/installations\?per_page=100", path)
        assert method == "GET" and m, f"unexpected call {method} {path}"
        if not self.listable:
            raise self.cg.GhError(403, "gh: Resource not accessible (HTTP 403)")
        found = []
        if m.group(1).lower() in self.installed:
            inst_id, selection = self.installed[m.group(1).lower()]
            found = [{"id": inst_id, "app_id": 4242, "app_slug": "acme-coder", "repository_selection": selection}]
        return {"installations": found + [{"id": 1, "app_id": 1, "app_slug": "other", "repository_selection": "all"}]}


def settings_file(tmp_path, text=SETTINGS):
    p = tmp_path / "settings.yml"
    p.write_text(text)
    return p


def run(cg, p, gh, org="private-org", wait=5, sleep=lambda _: None, **kw):
    """install() with nothing real behind it: no browser, no sleeping, and a
    short wait so a check that never comes true fails soon."""
    said, opened = [], []
    code = cg.install(org, settings_path=p, gh=gh, is_public=lambda s: True, open_browser=opened.append, wait=wait, poll=0,
                      sleep=sleep, out=said.append, **kw)
    return code, said, opened


def test_all_repositories_passes_without_a_click(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = Orgs(cg, {"private-org": (88, "all")})
    code, said, opened = run(cg, p, gh)
    assert code == 0 and not opened
    assert any("every repository of private-org" in line for line in said)
    assert said[-1].startswith("Next: make deploy")
    assert yaml.safe_load(p.read_text())[cg.INSTALLATIONS] == {"private-org": "88"}


def test_selected_repositories_opens_the_page_and_waits_for_all(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = Orgs(cg, {"private-org": (88, "selected")})
    polls = []

    def sleep(_):
        polls.append(1)
        if len(polls) == 2:
            gh.installed["private-org"] = (88, "all")  # the operator saved All repositories

    code, said, opened = run(cg, p, gh, sleep=sleep)
    assert code == 0
    assert len(polls) == 2, "it goes on only when GitHub says All"
    assert opened == [PAGE], "the installation's own page, where its repositories are chosen"
    text = "\n".join(said)
    assert "selected repositories" in text and "All repositories" in text and "Save" in text
    assert PAGE in text, "the address is printed for a browser that didn't open"
    assert said[-1].startswith("Next: make deploy")
    assert yaml.safe_load(p.read_text())[cg.INSTALLATIONS] == {"private-org": "88"}
    assert all(method == "GET" for method, _ in gh.calls), "the script reads; it never edits an installation"


def test_still_selected_when_the_wait_ends_is_a_failure_that_names_the_page(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = Orgs(cg, {"private-org": (88, "selected")})
    code, said, opened = run(cg, p, gh, wait=0)
    assert code == 1 and opened == [PAGE]
    assert PAGE in said[-1] and "make coder-install ORG=private-org" in said[-1]
    assert not any(line.startswith("Next:") for line in said), "nothing to deploy for yet"
    assert yaml.safe_load(p.read_text())[cg.INSTALLATIONS] == {"private-org": "88"}, "the installation itself is recorded"


def test_a_selection_github_does_not_name_is_not_all(cg, tmp_path):
    p = settings_file(tmp_path)
    code, _, opened = run(cg, p, Orgs(cg, {"private-org": (88, "")}), wait=0)
    assert code == 1 and opened == [PAGE]


def test_another_owner_keeps_its_selected_repositories(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = Orgs(cg, {"public-org": (77, "selected")})
    code, said, opened = run(cg, p, gh, org="public-org")
    assert code == 0 and not opened
    assert not any("All repositories" in line for line in said)
    assert yaml.safe_load(p.read_text())[cg.INSTALLATIONS] == {"public-org": "77"}


def test_without_a_new_project_owner_nothing_changes(cg, tmp_path):
    p = settings_file(tmp_path, SETTINGS.replace('scheff_coder_new_repo_owner: "Private-Org"\n', ""))
    code, said, opened = run(cg, p, Orgs(cg, {"private-org": (88, "selected")}))
    assert code == 0 and not opened
    assert not any("All repositories" in line for line in said)


def test_a_first_install_there_asks_for_all_and_checks_what_was_chosen(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = Orgs(cg)
    polls = []

    def sleep(_):
        polls.append(1)
        if len(polls) == 1:
            gh.installed["private-org"] = (88, "selected")  # installed, on a hand-picked list all the same
        if len(polls) == 3:
            gh.installed["private-org"] = (88, "all")

    code, said, opened = run(cg, p, gh, sleep=sleep)
    assert code == 0
    assert opened == [INSTALL, PAGE]
    first = next(line for line in said if "Opening your browser to install" in line)
    assert "All repositories" in first and "Only select repositories" not in first
    assert yaml.safe_load(p.read_text())[cg.INSTALLATIONS] == {"private-org": "88"}


def test_a_first_install_on_another_owner_keeps_its_advice(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = Orgs(cg)

    def sleep(_):
        gh.installed["public-org"] = (77, "selected")

    code, said, opened = run(cg, p, gh, org="public-org", sleep=sleep)
    assert code == 0 and opened == [INSTALL]
    assert any("Only select repositories (or All)" in line for line in said)


def test_a_known_id_there_is_checked_when_github_lists_it(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = Orgs(cg, {"private-org": (88, "selected")})
    code, said, opened = run(cg, p, gh, wait=0, installation="88")
    assert code == 1 and opened == [PAGE]
    assert yaml.safe_load(p.read_text())[cg.INSTALLATIONS] == {"private-org": "88"}
    gh.installed["private-org"] = (88, "all")
    code, said, opened = run(cg, p, gh, installation="88")
    assert code == 0 and not opened


def test_a_known_id_is_not_judged_by_another_installation(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = Orgs(cg, {"private-org": (88, "selected")})
    code, said, opened = run(cg, p, gh, wait=0, installation="99")
    assert code == 0 and not opened, "GitHub lists 88, the operator named 99: nothing is known about 99"
    assert "https://github.com/organizations/private-org/settings/installations/99" in "\n".join(said)
    assert yaml.safe_load(p.read_text())[cg.INSTALLATIONS] == {"private-org": "99"}


def test_a_known_id_on_another_owner_is_recorded_without_asking_github(cg, tmp_path):
    p = settings_file(tmp_path)
    gh = Orgs(cg, {"public-org": (77, "selected")})
    code, said, opened = run(cg, p, gh, org="public-org", installation="77")
    assert code == 0 and not opened and not gh.calls
    assert not any("All repositories" in line for line in said)
    assert yaml.safe_load(p.read_text())[cg.INSTALLATIONS] == {"public-org": "77"}


def test_a_known_id_there_that_github_wont_list_says_what_to_check(cg, tmp_path):
    p = settings_file(tmp_path)
    code, said, opened = run(cg, p, Orgs(cg, listable=False), installation="88")
    assert code == 0 and not opened, "it can't be checked from here, so it is recorded and the service's own check decides"
    assert yaml.safe_load(p.read_text())[cg.INSTALLATIONS] == {"private-org": "88"}
    text = "\n".join(said)
    assert "All repositories" in text and PAGE in text


def test_the_maker_target_ends_with_the_coding_apps_check(cg):
    mk = (ROOT / "Makefile").read_text()
    recipe = re.search(r"^coder-maker-app:\n((?:\t.*\n)+)", mk, re.M).group(1).splitlines()
    assert len(recipe) == 2, "the maker App, then the coding App's reach of that organisation"
    assert recipe[0].startswith("\t@python3 scripts/coder_app.py --maker")
    check, _, otherwise = recipe[1].partition(" || ")
    assert check == '\t@python3 scripts/coder_github.py install --org "$$ORG"', \
        "a separate line: it runs only when the maker App is in place"
    assert "make coder-install ORG=$$ORG" in otherwise and otherwise.rstrip().endswith("exit 1; }"), \
        "a check that didn't finish says which command finishes it (not the maker's, which would refuse), and fails"


def test_a_machine_without_gh_is_said_in_words(cg, tmp_path):
    def no_gh(*args, **kwargs):
        raise FileNotFoundError(2, "No such file or directory: 'gh'")

    with pytest.raises(cg.Refused, match="GitHub CLI"):
        cg.gh_cli("GET", "/orgs/private-org/installations?per_page=100", run=no_gh)
