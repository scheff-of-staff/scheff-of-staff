"""scripts/release_export.py: build a one-commit, fresh-history copy of a
repo's HEAD for public release (P6d), leaving out .release-exclude paths.
Never adds a remote or pushes."""
from __future__ import annotations

import importlib.util
import os
import pathlib
import stat
import subprocess

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
NAME = "Release Bot"
EMAIL = "bot@example.invalid"


@pytest.fixture(scope="module")
def rx():
    spec = importlib.util.spec_from_file_location("release_export", ROOT / "scripts" / "release_export.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def git(cwd, *args, env=None):
    return subprocess.run(["git", "-c", "core.hooksPath=/dev/null", *args], cwd=cwd, check=True,
                          capture_output=True, text=True, env=env).stdout


@pytest.fixture()
def repo(tmp_path):
    r = tmp_path / "src"
    r.mkdir()
    git(r, "init", "-q", "-b", "main")
    git(r, "config", "user.name", "Private Person")
    git(r, "config", "user.email", "private@example.invalid")
    (r / "README.md").write_text("public\n")
    (r / "PRD.md").write_text("private\n")
    (r / "docs").mkdir()
    (r / "docs" / "guide.md").write_text("public\n")
    (r / "docs" / "bake-in-1.md").write_text("private\n")
    run = r / "run.sh"
    run.write_text("#!/bin/sh\necho hi\n")
    run.chmod(0o755)
    (r / ".release-exclude").write_text("# private files\n\nPRD.md\ndocs/bake-in-*.md\n")
    git(r, "add", "-A")
    git(r, "commit", "-q", "-m", "first")
    (r / "README.md").write_text("public v2\n")
    git(r, "commit", "-q", "-am", "second, mentions private stuff")
    return r


# --- pure parts ---------------------------------------------------------

def test_parse_excludes_skips_comments_and_blanks(rx):
    assert rx.parse_excludes("# c\n\nPRD.md\n  docs/*.md  \n") == ["PRD.md", "docs/*.md"]


def test_select_files_matches_like_pii_scan(rx):
    kept, dropped = rx.select_files(
        ["README.md", "PRD.md", "docs/a.md", "docs/sub/b.md", "src/x.go"],
        ["PRD.md", "docs/*.md"])
    assert kept == ["README.md", "src/x.go"]
    # fnmatch's * crosses "/", same as scripts/pii_scan.py --release
    assert dropped == ["PRD.md", "docs/a.md", "docs/sub/b.md"]


def test_select_files_no_excludes_keeps_all(rx):
    assert rx.select_files(["a", "b"], []) == (["a", "b"], [])


# --- export -------------------------------------------------------------

def test_export_makes_one_commit_without_excluded_files(rx, repo, tmp_path):
    dest = tmp_path / "out"
    rx.export(repo, dest, NAME, EMAIL, "Initial public release")
    assert git(dest, "rev-list", "--count", "HEAD").strip() == "1"
    files = set(git(dest, "ls-files").split())
    assert files == {"README.md", "docs/guide.md", "run.sh", ".release-exclude"}
    assert (dest / "README.md").read_text() == "public v2\n"
    assert not (dest / "PRD.md").exists()
    assert git(dest, "log", "-1", "--format=%s").strip() == "Initial public release"


def test_export_uses_given_identity_for_author_and_committer(rx, repo, tmp_path):
    dest = tmp_path / "out"
    rx.export(repo, dest, NAME, EMAIL, "msg")
    who = git(dest, "log", "-1", "--format=%an|%ae|%cn|%ce").strip()
    assert who == f"{NAME}|{EMAIL}|{NAME}|{EMAIL}"
    assert "private" not in git(dest, "log", "--all", "--format=%an %ae %cn %ce %B").lower()


def test_export_has_no_remote_and_main_branch(rx, repo, tmp_path):
    dest = tmp_path / "out"
    rx.export(repo, dest, NAME, EMAIL, "msg")
    assert git(dest, "remote").strip() == ""
    assert git(dest, "branch", "--show-current").strip() == "main"


def test_export_keeps_executable_bit(rx, repo, tmp_path):
    dest = tmp_path / "out"
    rx.export(repo, dest, NAME, EMAIL, "msg")
    assert os.stat(dest / "run.sh").st_mode & stat.S_IXUSR
    assert git(dest, "ls-files", "-s", "run.sh").startswith("100755")


def test_export_takes_committed_head_not_working_tree(rx, repo, tmp_path):
    (repo / "untracked.txt").write_text("not committed\n")
    dest = tmp_path / "out"
    rx.export(repo, dest, NAME, EMAIL, "msg")
    assert not (dest / "untracked.txt").exists()


def test_export_refuses_uncommitted_changes(rx, repo, tmp_path):
    (repo / "README.md").write_text("edited\n")
    with pytest.raises(rx.ExportError, match="uncommitted"):
        rx.export(repo, tmp_path / "out", NAME, EMAIL, "msg")


def test_export_refuses_non_empty_destination(rx, repo, tmp_path):
    dest = tmp_path / "out"
    dest.mkdir()
    (dest / "keep.txt").write_text("x")
    with pytest.raises(rx.ExportError, match="not empty"):
        rx.export(repo, dest, NAME, EMAIL, "msg")
    assert (dest / "keep.txt").read_text() == "x"


def test_export_refuses_destination_inside_repo(rx, repo):
    with pytest.raises(rx.ExportError, match="inside"):
        rx.export(repo, repo / "export", NAME, EMAIL, "msg")


@pytest.mark.parametrize("name,email", [("", EMAIL), (NAME, ""), (NAME, "no-at-sign"), ("A\nB", EMAIL)])
def test_export_rejects_bad_identity(rx, repo, tmp_path, name, email):
    with pytest.raises(rx.ExportError, match="identity"):
        rx.export(repo, tmp_path / "out", name, email, "msg")


def test_export_rejects_non_repo(rx, tmp_path):
    (tmp_path / "plain").mkdir()
    with pytest.raises(rx.ExportError, match="git repository"):
        rx.export(tmp_path / "plain", tmp_path / "out", NAME, EMAIL, "msg")
