"""Aggregate security-scan runner shape contract (Sub-project G).

`tests/security/run-all.sh` is the surface that `make security-scan`
calls. CONTRIBUTING.md ('Security checks') enumerates the scanners the MVP must run; these
tests pin the contract so the runner can't silently drop one in a
future refactor, and they confirm the STRICT toggle behaves correctly:

  - STRICT=1 (default, what CI wants) — every scanner must be installed
    and clean, or the run fails.
  - STRICT=0 — missing scanners turn into skip lines with install hints
    so a laptop with a partial toolset can still get useful output.
"""
from __future__ import annotations

import os
import pathlib
import re
import subprocess

import pytest


# CONTRIBUTING.md ('Security checks') baseline. trivy image is deferred (slow, network-heavy)
# and exercised manually rather than wired into every local scan.
EXPECTED_SCANNERS = (
    "gitleaks",
    "semgrep",
    "hadolint",
    "trivy",
    "checkov",
    "osv-scanner",
    "shellcheck",
)


@pytest.fixture(scope="module")
def runner_path(repo_root: pathlib.Path) -> pathlib.Path:
    return repo_root / "tests" / "security" / "run-all.sh"


@pytest.fixture(scope="module")
def runner_text(runner_path: pathlib.Path) -> str:
    return runner_path.read_text()


@pytest.mark.parametrize("scanner", EXPECTED_SCANNERS)
def test_runner_references_scanner(runner_text: str, scanner: str) -> None:
    """Each scanner must appear at least twice in the runner.

    Once in the install-hint branch ("brew install <scanner>") and once
    in the actual invocation. A single occurrence would mean we're
    either telling the user to install something we don't run, or we're
    running something with no help message when it's missing.
    """
    occurrences = len(re.findall(rf"\b{re.escape(scanner)}\b", runner_text))
    assert occurrences >= 2, (
        f"run-all.sh references '{scanner}' only {occurrences} time(s); "
        "expected at least 2 (install hint + invocation)."
    )


def test_runner_is_executable(runner_path: pathlib.Path) -> None:
    """Marked +x so `make security-scan` can invoke it directly."""
    assert runner_path.stat().st_mode & 0o111, (
        f"{runner_path} must be executable"
    )


def _path_without_scanners() -> str:
    """A PATH that has core utilities but none of the scanners.

    /usr/bin and /bin are guaranteed-present on macOS and Linux and
    contain `find`, `command`, etc. Homebrew (/opt/homebrew/bin,
    /usr/local/bin) and pipx (~/.local/bin) — where every scanner is
    installed — are deliberately excluded.
    """
    return "/usr/bin:/bin"


def test_runner_strict_off_skips_missing_tools(
    runner_path: pathlib.Path, repo_root: pathlib.Path
) -> None:
    """STRICT=0 must exit 0 even when no scanners are installed.

    This is the path a contributor takes on a fresh laptop before
    they've installed the full toolset.
    """
    env = {
        "PATH": _path_without_scanners(),
        "STRICT": "0",
        "HOME": os.environ.get("HOME", "/tmp"),
    }
    result = subprocess.run(
        ["bash", str(runner_path)],
        cwd=repo_root,
        env=env,
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert result.returncode == 0, (
        "STRICT=0 should not fail on missing scanners. "
        f"exit={result.returncode}\nstdout:\n{result.stdout}"
        f"\nstderr:\n{result.stderr}"
    )
    # And it must actually produce skip lines, not silently no-op.
    assert "skip:" in result.stdout, (
        "STRICT=0 run produced no 'skip:' lines; the script may not "
        "be exercising the install-hint branch."
    )


def test_runner_strict_default_fails_without_scanners(
    runner_path: pathlib.Path, repo_root: pathlib.Path
) -> None:
    """STRICT=1 (default) must fail when scanners are missing.

    This is the CI path. If a scanner gets uninstalled or removed from
    the runner image, we want CI to flag it loudly rather than silently
    pass with reduced coverage.
    """
    env = {
        "PATH": _path_without_scanners(),
        "HOME": os.environ.get("HOME", "/tmp"),
    }
    result = subprocess.run(
        ["bash", str(runner_path)],
        cwd=repo_root,
        env=env,
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert result.returncode != 0, (
        "STRICT=1 (default) should fail when scanners are missing; "
        f"got exit 0.\nstdout:\n{result.stdout}\nstderr:\n{result.stderr}"
    )
