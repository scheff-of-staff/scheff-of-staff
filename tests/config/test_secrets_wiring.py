"""config/secrets.toml against the files that use secrets.

The catalog is only useful if it's complete and exact: every secret a
service gets is in it, `used_by` names exactly the services that get it
(rotation will recreate those), every vault key the Ansible files use
is in it, and vault.yml.example declares exactly its keys.
"""
from __future__ import annotations

import importlib.util
import json
import pathlib
import re
import sys

import pytest

SPECIAL_USERS = {"host", "deploy"}  # not compose services
COMPOSE_REF = re.compile(r"\$\{([A-Z][A-Z0-9_]*)")
SECRET_LOOKING = re.compile(r"(TOKEN|KEY|PASSWORD|SECRET)$")
ENV_LINE = re.compile(r"^([A-Z][A-Z0-9_]*)=\{\{\s*(vault_[a-z0-9_]+)\s*(\|[^}]*)?\}\}\s*$", re.M)
EXAMPLE_KEY = re.compile(r"^(vault_[a-z0-9_]+):", re.M)


def _load(name: str, path: pathlib.Path):
    spec = importlib.util.spec_from_file_location(name, path)
    mod = importlib.util.module_from_spec(spec)
    sys.modules[name] = mod
    spec.loader.exec_module(mod)
    return mod


@pytest.fixture(scope="module")
def catalog(repo_root):
    return _load("secrets_catalog", repo_root / "scripts" / "secrets_catalog.py").load()


@pytest.fixture(scope="module")
def compose_refs(compose_doc) -> dict[str, set[str]]:
    """service -> every ${VAR} it uses."""
    return {name: set(COMPOSE_REF.findall(json.dumps(svc))) for name, svc in compose_doc["services"].items()}


@pytest.fixture(scope="module")
def env_lines(repo_root) -> dict[str, tuple[str, str]]:
    text = (repo_root / "ansible/roles/scheff_layout/templates/env.j2").read_text()
    return {name: (vault, (rest or "")) for name, vault, rest in ENV_LINE.findall(text)}


def _in_env(s) -> bool:
    return not s.many and "deploy" not in s.used_by


def test_used_by_names_real_services(catalog, compose_doc):
    services = set(compose_doc["services"])
    for s in catalog.secrets.values():
        unknown = set(s.used_by) - services - SPECIAL_USERS
        assert not unknown, f"{s.name}: used_by names {sorted(unknown)}, which aren't compose services"


def test_used_by_matches_compose_exactly(catalog, compose_doc, compose_refs):
    for s in catalog.secrets.values():
        if s.many:
            # Per-mailbox tokens reach intake through its env_file.
            users = {n for n, svc in compose_doc["services"].items()
                     if any("intake-sources.env" in json.dumps(e) for e in svc.get("env_file", []))}
        else:
            users = {n for n, refs in compose_refs.items() if s.name in refs}
        declared = set(s.used_by) - SPECIAL_USERS
        assert declared == users, f"{s.name}: used_by says {sorted(declared)}, compose gives it to {sorted(users)}"


def test_every_secret_compose_passes_is_in_the_catalog(catalog, compose_refs):
    known = set(catalog.secrets)
    for service, refs in compose_refs.items():
        missing = {r for r in refs if SECRET_LOOKING.search(r)} - known
        assert not missing, f"{service} uses {sorted(missing)}; add them to config/secrets.toml"


def test_env_template_renders_no_secret(repo_root, catalog, env_lines):
    """Since S2c, .env holds settings only. Secrets reach the stack in
    secrets.env, which scheff-secrets renders on the server from the
    store (every catalog secret the services use: not per-item, not
    deploy-only, the same rule as _in_env)."""
    text = (repo_root / "ansible/roles/scheff_layout/templates/env.j2").read_text()
    assert not env_lines, f"env.j2 still renders {sorted(env_lines)} from the vault"
    assert "vault_" not in text, "env.j2 still reads the vault"
    assigned = set(re.findall(r"^([A-Z][A-Z0-9_]*)=", text, re.M))
    secrets_in_env = {s.name for s in catalog.secrets.values() if _in_env(s)}
    assert not assigned & secrets_in_env, f"env.j2 sets {sorted(assigned & secrets_in_env)}, which secrets.env holds"


def test_the_deploy_stops_on_a_missing_required_secret(repo_root):
    """A required secret the store lacks stops the deploy, naming it
    (render exits 1); every other unset secret renders empty, so the
    feature stays off (scheff-secrets 0.1.2+ writes NAME=)."""
    tasks = (repo_root / "ansible/roles/scheff_layout/tasks/secrets_store.yml").read_text()
    assert "render -catalog" in tasks and "-env-out" in tasks and "secrets.env" in tasks
    assert re.search(r"that:\s*scheff_secrets_render\.rc == 0", tasks), "the render's exit code must stop the deploy"
    version = (repo_root / "ansible/roles/scheff_layout/defaults/main.yml").read_text()
    pinned = tuple(int(x) for x in re.search(r'scheff_secrets_version: "(\d+)\.(\d+)\.(\d+)"', version).groups())
    assert pinned >= (0, 1, 2), "unset secrets render empty from scheff-secrets 0.1.2"


def test_profiles_are_real(catalog, compose_doc):
    for s in catalog.secrets.values():
        if s.profile:
            profiles = {p for n in s.used_by if n in compose_doc["services"]
                        for p in compose_doc["services"][n].get("profiles", [])}
            assert s.profile in profiles, f"{s.name}: profile {s.profile} isn't a profile of {list(s.used_by)}"


def test_every_vault_key_ansible_uses_is_in_the_catalog(repo_root, catalog):
    cs = _load("check_secrets", repo_root / "scripts" / "check_secrets.py")
    known = {s.vault for s in catalog.secrets.values()} | set(catalog.settings)
    unknown = cs.ansible_refs(repo_root / "ansible") - known
    assert not unknown, f"ansible/ uses {sorted(unknown)}, which config/secrets.toml doesn't list"


def test_vault_example_declares_exactly_the_catalog(repo_root, catalog):
    text = (repo_root / "ansible/group_vars/control_plane/vault.yml.example").read_text()
    declared = set(EXAMPLE_KEY.findall(text))
    expected = {s.vault for s in catalog.secrets.values()} | set(catalog.settings)
    assert declared == expected, (
        f"vault.yml.example lacks {sorted(expected - declared)}; the catalog lacks {sorted(declared - expected)}")
    assert not declared & set(catalog.retired), "a retired key is still in vault.yml.example"


def test_every_setting_has_a_validator(repo_root, catalog):
    vk = _load("vault_keys", repo_root / "scripts" / "vault_keys.py")
    for key in catalog.settings:
        assert vk.validate(key, "") is not None, f"{key}: vault_keys.py has no check for it"
