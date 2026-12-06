#!/usr/bin/env bash
# Aggregate security scans. Invoked by `make security-scan` and run
# directly from a laptop before committing security-sensitive changes.
#
# Covers gitleaks, semgrep, hadolint, trivy config, checkov,
# osv-scanner, and shellcheck (CONTRIBUTING.md ("Security checks") baseline).
#
# trivy image (image-CVE scanning of every pinned image) is deferred —
# it pulls images and is too slow for the inner loop. Run it manually
# when reviewing image-version bumps.
#
# Modes:
#   STRICT=1 (default) — every scanner must be installed, present, and
#                        clean. Missing tool = failure. This is the CI
#                        contract.
#   STRICT=0           — missing scanners turn into skip lines with
#                        install hints. Use on a fresh laptop while you
#                        roll out the toolset.

set -euo pipefail

repo_root="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$repo_root"

STRICT="${STRICT:-1}"
fail=0

run() {
  local name="$1"; shift
  printf '─── %s ───\n' "$name"
  if "$@"; then
    printf '✓ %s\n' "$name"
  else
    printf '✗ %s\n' "$name"
    fail=1
  fi
}

missing() {
  local name="$1" install_hint="$2"
  if [ "$STRICT" = "1" ]; then
    printf '✗ %s not installed (%s)\n' "$name" "$install_hint"
    fail=1
  else
    printf 'skip: %s not installed (%s)\n' "$name" "$install_hint"
  fi
}

# ── gitleaks ──────────────────────────────────────────────────────────
# Secret detection across the working tree. Config at .gitleaks.toml.
if command -v gitleaks >/dev/null 2>&1; then
  run "gitleaks" gitleaks detect --config .gitleaks.toml --no-banner --redact
else
  missing "gitleaks" "brew install gitleaks | apt install gitleaks"
fi

# ── semgrep ──────────────────────────────────────────────────────────
# Static analysis. Community rule packs are fetched once and cached;
# --metrics=off keeps semgrep from phoning home (CONTRIBUTING.md ("Dependencies")).
# Pack set covers Python tests, future Dockerfiles, generic secret
# detection, and CI/CD anti-patterns. p/bash and p/yaml don't exist in
# the registry — shell is covered by shellcheck below, YAML lint is
# covered by yamllint in pre-commit.
if command -v semgrep >/dev/null 2>&1; then
  run "semgrep" semgrep \
    --config=p/python \
    --config=p/dockerfile \
    --config=p/secrets \
    --config=p/ci \
    --error --quiet --metrics=off .
else
  missing "semgrep" "brew install semgrep | pipx install semgrep"
fi

# ── hadolint ─────────────────────────────────────────────────────────
# Dockerfile linter. The MVP uses public images via docker-compose and
# has no Dockerfiles, so this typically skips cleanly. The block stays
# wired so the day we add a Dockerfile, it gets scanned automatically.
dockerfile_present=$(find . -type f \( -name 'Dockerfile' -o -name 'Dockerfile.*' \) \
  -not -path '*/.git/*' -print -quit)
if [ -z "$dockerfile_present" ]; then
  printf 'skip: hadolint (no Dockerfile in tree)\n'
elif command -v hadolint >/dev/null 2>&1; then
  printf '─── hadolint ───\n'
  rc=0
  while IFS= read -r f; do
    hadolint "$f" || rc=1
  done < <(find . -type f \( -name 'Dockerfile' -o -name 'Dockerfile.*' \) \
    -not -path '*/.git/*')
  if [ "$rc" = 0 ]; then
    printf '✓ hadolint\n'
  else
    printf '✗ hadolint\n'
    fail=1
  fi
else
  missing "hadolint" "brew install hadolint"
fi

# ── trivy config ─────────────────────────────────────────────────────
# Misconfiguration scan. It covers the Dockerfiles (compose and Ansible
# YAML aren't formats trivy config reads; checkov below covers those).
# Accepted findings, with reasons, are in .trivyignore.yaml.
if command -v trivy >/dev/null 2>&1; then
  run "trivy config" trivy config --exit-code 1 --quiet --ignorefile .trivyignore.yaml .
else
  missing "trivy" "brew install trivy"
fi

# ── checkov ──────────────────────────────────────────────────────────
# IaC misconfiguration scan, scoped to the frameworks we actually ship.
# Overlaps with trivy config; defense-in-depth per CONTRIBUTING.md ("Security checks").
# Note: checkov has no dedicated docker_compose framework — the compose
# file is picked up under `yaml`. `dockerfile` stays wired for the day
# we add a Dockerfile.
if command -v checkov >/dev/null 2>&1; then
  run "checkov" checkov \
    --directory . \
    --quiet --compact \
    --framework ansible,dockerfile,yaml,json,secrets \
    --skip-download
else
  missing "checkov" "brew install checkov | pipx install checkov"
fi

# ── osv-scanner ──────────────────────────────────────────────────────
# Dependency-vulnerability scan. --recursive picks up tests/requirements.txt
# today and any future Go/Rust/JS manifests.
if command -v osv-scanner >/dev/null 2>&1; then
  run "osv-scanner" osv-scanner --recursive .
else
  missing "osv-scanner" "brew install osv-scanner"
fi

# ── shellcheck ───────────────────────────────────────────────────────
# Pre-commit's shellcheck only sees staged files. This sweep covers the
# whole tree so an unstaged .sh edit doesn't slip through.
if command -v shellcheck >/dev/null 2>&1; then
  printf '─── shellcheck ───\n'
  rc=0
  while IFS= read -r f; do
    shellcheck "$f" || rc=1
  done < <(find . -type f -name '*.sh' -not -path '*/.git/*')
  if [ "$rc" = 0 ]; then
    printf '✓ shellcheck\n'
  else
    printf '✗ shellcheck\n'
    fail=1
  fi
else
  missing "shellcheck" "brew install shellcheck"
fi

if [ "$fail" -ne 0 ]; then
  printf '\nsecurity-scan: one or more checks failed\n'
  exit 1
fi
printf '\nsecurity-scan: ok\n'
