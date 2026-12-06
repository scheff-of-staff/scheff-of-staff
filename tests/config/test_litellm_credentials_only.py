"""S2d step 2b: the models name LiteLLM's stored credentials; the
provider keys are no longer secrets of the store, the compose file or
.env (docs/secrets.md, "Provider keys stay with the gateway")."""
from __future__ import annotations

import pathlib
import re

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]
RETIRED = {"vault_openai_api_key", "vault_anthropic_api_key", "vault_tailscale_authkey"}


def test_models_name_stored_credentials():
    cfg = yaml.safe_load((ROOT / "config/litellm/config.yaml").read_text())
    for m in cfg["model_list"]:
        p = m["litellm_params"]
        provider = p["model"].split("/")[0]
        assert "api_key" not in p, f"{m['model_name']} still reads a key from the environment"
        assert p.get("litellm_credential_name") == {"openai": "openai", "anthropic": "anthropic"}[provider], m["model_name"]


def test_litellm_gets_no_provider_key():
    env = yaml.safe_load((ROOT / "compose/docker-compose.yml").read_text())["services"]["litellm"]["environment"]
    assert "OPENAI_API_KEY" not in env and "ANTHROPIC_API_KEY" not in env


def test_the_keys_are_retired_from_the_catalog():
    import importlib.util
    import sys
    spec = importlib.util.spec_from_file_location("secrets_catalog_2b", ROOT / "scripts/secrets_catalog.py")
    sc = importlib.util.module_from_spec(spec)
    sys.modules["secrets_catalog_2b"] = sc
    spec.loader.exec_module(sc)
    cat = sc.load()
    for name in ("OPENAI_API_KEY", "ANTHROPIC_API_KEY", "TAILSCALE_AUTHKEY"):
        assert name not in cat.secrets, name
    assert RETIRED <= set(cat.retired)
    example = (ROOT / ".env.example").read_text()
    assert not re.search(r"^(OPENAI|ANTHROPIC)_API_KEY=", example, re.M)


def test_pins_scheff_secrets_with_delete():
    d = (ROOT / "ansible/roles/scheff_layout/defaults/main.yml").read_text()
    v = tuple(int(x) for x in re.search(r'scheff_secrets_version: "(\d+)\.(\d+)\.(\d+)"', d).groups())
    assert v >= (0, 1, 3), "delete arrived in scheff-secrets 0.1.3"


def test_secrets_delete_target():
    mk = (ROOT / "Makefile").read_text()
    assert re.search(r'^secrets-delete:\n\t@python3 scripts/secrets_setup\.py delete "\$\$NAME"', mk, re.M)
    so = re.search(r"^SERVER_ONLY\s*:=\s*((?:.*\\\n)*.*)$", mk, re.M).group(1)
    assert "secrets-delete" in so.replace("\\\n", " ").split()
