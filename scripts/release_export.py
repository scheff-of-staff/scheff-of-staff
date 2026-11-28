#!/usr/bin/env python3
"""Build a fresh-history copy of a repo for public release (P6d).

    python3 scripts/release_export.py --repo PATH --out DIR \
        --author-name NAME --author-email EMAIL [--message MSG]

Takes the committed HEAD of --repo (never the working tree), leaves out
every path matching the repo's .release-exclude (fnmatch, the same
matching as `scripts/pii_scan.py --release`), and writes it to the empty
directory --out as a new git repository on `main` with a single commit
by the given identity. The private history, authors and excluded files
do not reach the export.

It never adds a remote and never pushes: publishing is a separate,
approved step. Works on any of the release repos (the hub or a package);
a repo without .release-exclude is exported whole.

Standard library only; runs git as a subprocess. Prints file counts and
excluded paths, never file contents.
"""
from __future__ import annotations

import argparse
import fnmatch
import io
import os
import subprocess
import sys
import tarfile
from pathlib import Path


class ExportError(Exception):
    pass


def parse_excludes(text: str) -> list[str]:
    out = []
    for line in text.splitlines():
        line = line.strip()
        if line and not line.startswith("#"):
            out.append(line)
    return out


def select_files(tracked: list[str], excludes: list[str]) -> tuple[list[str], list[str]]:
    kept, dropped = [], []
    for f in tracked:
        (dropped if any(fnmatch.fnmatch(f, g) for g in excludes) else kept).append(f)
    return kept, dropped


def _git(cwd: Path, *args: str, env: dict | None = None, binary: bool = False):
    cmd = ["git", "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false", *args]
    full_env = {**os.environ, "GIT_LITERAL_PATHSPECS": "1", **(env or {})}
    res = subprocess.run(cmd, cwd=cwd, capture_output=True, text=not binary, env=full_env)
    if res.returncode != 0:
        err = res.stderr if isinstance(res.stderr, str) else res.stderr.decode(errors="replace")
        raise ExportError(f"git {args[0]} failed in {cwd}: {err.strip()}")
    return res.stdout


def _check_identity(name: str, email: str) -> None:
    def bad(s: str) -> bool:
        return not s.strip() or any(c in s for c in "\n\r<>")
    if bad(name) or bad(email) or "@" not in email:
        raise ExportError("author identity needs a one-line name and an email address")


def _check_paths(repo: Path, dest: Path) -> None:
    if not (repo / ".git").exists():
        raise ExportError(f"{repo} is not a git repository")
    if dest == repo or repo in dest.parents:
        raise ExportError(f"destination {dest} is inside the repo {repo}")
    if dest.exists() and any(dest.iterdir()):
        raise ExportError(f"destination {dest} is not empty")


def export(repo, dest, author_name: str, author_email: str, message: str) -> dict:
    repo, dest = Path(repo).resolve(), Path(dest).resolve()
    _check_identity(author_name, author_email)
    _check_paths(repo, dest)
    if _git(repo, "status", "--porcelain", "--untracked-files=no").strip():
        raise ExportError(f"{repo} has uncommitted changes; commit or stash them first")

    tracked = [f for f in _git(repo, "ls-tree", "-r", "-z", "--name-only", "HEAD").split("\0") if f]
    excludes = []
    if ".release-exclude" in tracked:
        excludes = parse_excludes(_git(repo, "show", "HEAD:.release-exclude"))
    kept, dropped = select_files(tracked, excludes)
    if not kept:
        raise ExportError("nothing left to export")

    blob = _git(repo, "archive", "--format=tar", "HEAD", "--", *kept, binary=True)
    dest.mkdir(parents=True, exist_ok=True)
    with tarfile.open(fileobj=io.BytesIO(blob)) as tar:
        tar.extractall(dest, filter="data")

    who = {"GIT_AUTHOR_NAME": author_name, "GIT_AUTHOR_EMAIL": author_email,
           "GIT_COMMITTER_NAME": author_name, "GIT_COMMITTER_EMAIL": author_email}
    _git(dest, "init", "-q", "-b", "main")
    _git(dest, "add", "-A", "-f")
    _git(dest, "commit", "-q", "-m", message, env=who)

    exported = sorted(f for f in _git(dest, "ls-files", "-z").split("\0") if f)
    if exported != sorted(kept):
        raise ExportError(f"export has {len(exported)} files, expected {len(kept)}; not safe to use")
    return {"kept": len(kept), "dropped": dropped, "commit": _git(dest, "rev-parse", "HEAD").strip()}


def main(argv: list[str]) -> int:
    p = argparse.ArgumentParser(description="Build a fresh-history copy of a repo for public release.")
    p.add_argument("--repo", required=True)
    p.add_argument("--out", required=True)
    p.add_argument("--author-name", required=True)
    p.add_argument("--author-email", required=True)
    p.add_argument("--message", default="Initial public release")
    a = p.parse_args(argv)
    try:
        r = export(a.repo, a.out, a.author_name, a.author_email, a.message)
    except ExportError as e:
        print(f"release-export: {e}", file=sys.stderr)
        return 1
    print(f"release-export: {r['kept']} files -> {a.out} (commit {r['commit'][:12]}, no remote)")
    for f in r["dropped"]:
        print(f"  left out: {f}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
