"""The dashboard's own gateway keys, wired end to end.

The dashboard used the gateway's master key for search and the usage
pages. It now gets SPA_LITELLM_KEY (embeddings only) and SPA_USAGE_KEY
(the spend log, view-only): generated like any secret, registered by
make litellm-keys, passed bare (the dashboard adds LiteLLM's "sk-"),
and the master key no longer reaches it.
"""
from __future__ import annotations

import importlib.util
import json
import pathlib
import sys

import pytest

DASHBOARD_KEYS = {"SPA_LITELLM_KEY": "scheff-dashboard-search", "SPA_USAGE_KEY": "scheff-dashboard-usage"}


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
def spa_env(compose_doc) -> dict:
    return compose_doc["services"]["spa"]["environment"]


def test_the_dashboard_gets_its_two_keys_bare(spa_env):
    for var in DASHBOARD_KEYS:
        assert spa_env.get(var) == "${" + var + "}", f"spa: {var} should be passed as is"


def test_the_master_key_no_longer_reaches_the_dashboard(compose_doc, catalog):
    assert "LITELLM_MASTER_KEY" not in json.dumps(compose_doc["services"]["spa"])
    assert "spa" not in catalog.secrets["LITELLM_MASTER_KEY"].used_by


def test_the_keys_are_generated_secrets_the_deploy_requires(catalog):
    for var in DASHBOARD_KEYS:
        s = catalog.secrets[var]
        assert s.kind == "generated" and s.required == "always"
        assert set(s.used_by) == {"spa", "host"}, f"{var}: the dashboard, and make litellm-keys on the host"


def test_make_litellm_keys_registers_them(repo_root):
    lk = _load("litellm_keys_wiring", repo_root / "scripts" / "litellm_keys.py")
    managed = dict((var, alias) for alias, var in lk.MANAGED)
    for var, alias in DASHBOARD_KEYS.items():
        assert managed.get(var) == alias, f"{var} isn't registered as {alias}"


def test_the_examples_carry_placeholders(repo_root):
    env_example = (repo_root / ".env.example").read_text()
    vault_example = (repo_root / "ansible/group_vars/control_plane/vault.yml.example").read_text()
    for var in DASHBOARD_KEYS:
        assert f"\n{var}=change-me\n" in env_example, f".env.example lacks {var}"
        assert f'\nvault_{var.lower()}: "change-me"\n' in vault_example, f"vault.yml.example lacks vault_{var.lower()}"
