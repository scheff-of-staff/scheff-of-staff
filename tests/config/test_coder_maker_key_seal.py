"""The maker key's seal (scheff-coder 0.8.0; docs/coding-agent.md, "The
maker key").

A key pasted on the dashboard's Coding setup page is proven with
GitHub, then sealed on the coding service's own data folder with
CODER_MAKER_KEY_SEAL. The seal reaches that service and nothing else;
the deploy generates it (the coding profile needs it); it is never
rotated on its own, because a new seal sets the stored key aside.
Unset, key writes are off and the deploy's key is used, so compose
passes it with an empty default.
"""
from __future__ import annotations

import importlib.util
import pathlib
import sys
from typing import Any

NAME = "CODER_MAKER_KEY_SEAL"


def _catalog(repo_root: pathlib.Path):
    spec = importlib.util.spec_from_file_location("secrets_catalog", repo_root / "scripts" / "secrets_catalog.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["secrets_catalog"] = mod
    spec.loader.exec_module(mod)
    return mod.load()


def _env(svc: dict[str, Any]) -> dict[str, str]:
    env = svc.get("environment") or {}
    if isinstance(env, list):
        return dict(e.split("=", 1) for e in env)
    return {k: str(v) for k, v in env.items()}


def test_the_seal_reaches_the_coding_service_alone(compose_doc: dict[str, Any]) -> None:
    services = compose_doc["services"]
    assert _env(services["scheff-coder"]).get(NAME) == "${CODER_MAKER_KEY_SEAL:-}", "unset means key writes are off, not an error"
    for name, svc in services.items():
        if name != "scheff-coder":
            assert NAME not in str(_env(svc)), f"{name} gets the maker key's seal"


def test_the_deploy_generates_it_and_never_rotates_it(repo_root: pathlib.Path) -> None:
    s = _catalog(repo_root).secrets[NAME]
    assert s.kind == "generated" and s.used_by == ("scheff-coder",)
    assert s.required == "profile coding", "the deploy's generate-missing makes it for the coding profile"
    assert s.rotate == "never", "a new seal sets the stored key aside"
    assert s.vault == "vault_coder_maker_key_seal"


def test_the_examples_name_it_and_env_j2_does_not(repo_root: pathlib.Path) -> None:
    vault = (repo_root / "ansible/group_vars/control_plane/vault.yml.example").read_text()
    assert "\nvault_coder_maker_key_seal: " in vault
    example = (repo_root / ".env.example").read_text()
    assert f"\n{NAME}=" in example
    env = (repo_root / "ansible/roles/scheff_layout/templates/env.j2").read_text()
    assert NAME not in env, "env.j2 holds no secrets"
