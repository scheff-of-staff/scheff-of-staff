"""S2d step 2a: LiteLLM's admin UI on the tailnet (:8448), its own
password from the store, and STORE_MODEL_IN_DB so it can keep provider
credentials (docs/secrets.md, "Provider keys stay with the gateway")."""
from __future__ import annotations

import pathlib
import re

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]


def litellm():
    return yaml.safe_load((ROOT / "compose/docker-compose.yml").read_text())["services"]["litellm"]


def test_ui_is_published_on_loopback_8448_only():
    assert litellm()["ports"] == ["127.0.0.1:8448:4000"]


def test_ui_login_and_storage_settings():
    env = litellm()["environment"]
    assert env["STORE_MODEL_IN_DB"] == "True"
    assert env["UI_USERNAME"] == "${LITELLM_UI_USERNAME:-admin}"
    assert env["UI_PASSWORD"] == "${LITELLM_UI_PASSWORD}"
    assert env["PROXY_BASE_URL"] == "${LITELLM_PROXY_BASE_URL}", "login redirects go to the tailnet URL"
    tpl = (ROOT / "ansible/roles/scheff_layout/templates/env.j2").read_text()
    assert "LITELLM_PROXY_BASE_URL=https://{{ scheff_hostname }}.{{ tailnet_name }}:8448" in tpl


def test_ui_password_is_a_generated_store_secret():
    toml = (ROOT / "config/secrets.toml").read_text()
    block = toml[toml.index("[secrets.LITELLM_UI_PASSWORD]"):]
    block = block[:block.index("\n\n")]
    for line in ['kind = "generated"', 'used_by = ["litellm"]', 'required = "always"']:
        assert line in block, line


def test_tailscale_serve_maps_8448():
    assert "tailscale serve --bg --https=8448 http://localhost:8448" in (ROOT / "scripts/tailscale-serve-setup.sh").read_text()


def test_credentials_target_is_server_only():
    mk = (ROOT / "Makefile").read_text()
    assert re.search(r"^litellm-credentials:\n\t@python3 scripts/litellm_credentials\.py", mk, re.M)
    so = re.search(r"^SERVER_ONLY\s*:=\s*((?:.*\\\n)*.*)$", mk, re.M).group(1)
    assert "litellm-credentials" in so.replace("\\\n", " ").split()
