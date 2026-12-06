"""Ansible vault template / env.j2 / .env.example consistency contract.

Sub-project A ships three coupled files:
  - `.env.example` — the documented shape of the host `.env`.
  - `ansible/group_vars/control_plane/vault.yml.example` — the vault
    shape an operator copies to `vault.yml`, fills in, and
    ansible-vault encrypts. Ansible auto-loads everything under
    `group_vars/<group>/` for hosts in that group.
  - `ansible/roles/scheff_layout/templates/env.j2` — renders the live
    `/opt/scheff-of-staff/.env` from vault vars at deploy time.

These drift apart silently. A new secret added to compose (e.g., a new
webhook token) needs three places updated. Miss one and the symptom
is either:
  - env.j2 references {{ vault_FOO }} that the .example doesn't
    declare → fresh deploy hits "undefined variable" mid-play.
  - env.j2 doesn't emit a key that compose expects → container starts
    with an unset env var, fails at runtime, often silently.

These tests fail the build any time the three files disagree.
"""
from __future__ import annotations

import pathlib
import re

import pytest


VAULT_REF_RE = re.compile(r"{{\s*(vault_[a-z0-9_]+)\b")
VAULT_DEFINE_RE = re.compile(r"^(vault_[a-z0-9_]+)\s*:", re.MULTILINE)
ENV_KEY_RE = re.compile(r"^([A-Z][A-Z0-9_]*)=", re.MULTILINE)


@pytest.fixture(scope="module")
def env_template_text(repo_root: pathlib.Path) -> str:
    return (
        repo_root
        / "ansible"
        / "roles"
        / "scheff_layout"
        / "templates"
        / "env.j2"
    ).read_text()


@pytest.fixture(scope="module")
def vault_example_text(repo_root: pathlib.Path) -> str:
    return (
        repo_root
        / "ansible"
        / "group_vars"
        / "control_plane"
        / "vault.yml.example"
    ).read_text()


@pytest.fixture(scope="module")
def env_example_text(repo_root: pathlib.Path) -> str:
    return (repo_root / ".env.example").read_text()


@pytest.fixture(scope="module")
def group_vars_main_text(repo_root: pathlib.Path) -> str:
    """The committed non-secret group_vars file. We scan it for
    `{{ vault_* }}` lookups since main.yml and vault.yml load together
    for the same group, and main.yml frequently references vault values.
    """
    return (
        repo_root
        / "ansible"
        / "group_vars"
        / "control_plane"
        / "main.yml"
    ).read_text()


def test_env_template_vault_refs_are_declared(
    env_template_text: str, vault_example_text: str
) -> None:
    """Every {{ vault_* }} in env.j2 must be declared in the .example.

    Otherwise a fresh `cp .example .vault.yml; ansible-vault encrypt`
    produces a vault file missing the var, and the play fails partway
    with 'undefined variable' after several roles already changed
    host state.
    """
    referenced = set(VAULT_REF_RE.findall(env_template_text))
    declared = set(VAULT_DEFINE_RE.findall(vault_example_text))
    missing = referenced - declared
    assert not missing, (
        "env.j2 references vault var(s) not in "
        f"control_plane/vault.yml.example: {sorted(missing)}. "
        "Add a placeholder line for each."
    )


def test_group_vars_main_vault_refs_are_declared(
    group_vars_main_text: str, vault_example_text: str
) -> None:
    """Every {{ vault_* }} in main.yml must be declared in the .example.

    main.yml uses vault vars for operator-specific identifiers
    (sudo user, timezone, tailnet name). A new lookup added here
    without a matching .example entry leaves new operators with an
    undefined-variable failure at play start.
    """
    referenced = set(VAULT_REF_RE.findall(group_vars_main_text))
    declared = set(VAULT_DEFINE_RE.findall(vault_example_text))
    missing = referenced - declared
    assert not missing, (
        "group_vars/control_plane/main.yml references vault var(s) "
        f"not in vault.yml.example: {sorted(missing)}. "
        "Add a placeholder line for each."
    )


def test_env_example_keys_are_emitted_by_template(
    repo_root: pathlib.Path, env_template_text: str, env_example_text: str
) -> None:
    """Every key in .env.example must reach the live stack: settings
    through env.j2 (.env), secrets through secrets.env, which
    scheff-secrets renders from the store for every catalog secret.

    Compose reads both files for variable substitution. A key
    `.env.example` documents but neither file supplies starts the
    container with that env var unset — usually a runtime failure,
    sometimes silent. This is exactly how the gmail and morning-brief
    webhook tokens went missing.
    """
    import importlib.util
    import sys
    spec = importlib.util.spec_from_file_location("secrets_catalog_vt", repo_root / "scripts" / "secrets_catalog.py")
    sc = importlib.util.module_from_spec(spec)
    sys.modules["secrets_catalog_vt"] = sc
    spec.loader.exec_module(sc)
    catalog = sc.load()
    from_store = {s.name for s in catalog.secrets.values() if not s.many and "deploy" not in s.used_by}
    documented = set(ENV_KEY_RE.findall(env_example_text))
    emitted = set(ENV_KEY_RE.findall(env_template_text))
    missing = documented - emitted - from_store
    assert not missing, (
        ".env.example documents env var(s) that neither env.j2 nor the "
        f"secrets catalog supplies: {sorted(missing)}. A setting gets a "
        "line in env.j2; a secret goes in config/secrets.toml."
    )
