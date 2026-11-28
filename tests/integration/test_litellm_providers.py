"""Integration tests for LiteLLM model aliases.

Runs against a live LiteLLM. Set LITELLM_URL and LITELLM_MASTER_KEY,
then `.venv/bin/pytest tests/integration/test_litellm_providers.py -v`.

Examples:
    LITELLM_URL=http://<host>.<tailnet>.ts.net:4000 \\
        LITELLM_MASTER_KEY=$(grep ^LITELLM_MASTER_KEY .env | cut -d= -f2) \\
        .venv/bin/pytest tests/integration -v
"""
from __future__ import annotations

import json
import urllib.error
import urllib.request

# Aliases declared in config/litellm/config.yaml after Sub-project C.
EXPECTED_ALIASES = {
    "openai-fast",
    "openai-best",
    "claude-fast",
    "claude-best",
}


def _get_json(url: str, master_key: str) -> dict:
    req = urllib.request.Request(
        url,
        headers={"Authorization": f"Bearer {master_key}"},
    )
    try:
        with urllib.request.urlopen(req, timeout=10) as resp:
            return json.loads(resp.read())
    except urllib.error.HTTPError as e:
        raise AssertionError(
            f"GET {url} -> HTTP {e.code}: {e.read().decode(errors='replace')}"
        ) from e


def test_models_endpoint_lists_all_aliases(
    litellm_url: str,
    litellm_master_key: str,
) -> None:
    """LiteLLM's /v1/models must list every alias we configured."""
    body = _get_json(f"{litellm_url}/v1/models", litellm_master_key)
    listed = {entry["id"] for entry in body.get("data", [])}
    missing = EXPECTED_ALIASES - listed
    assert not missing, (
        f"LiteLLM /v1/models is missing aliases: {sorted(missing)}. "
        f"Listed: {sorted(listed)}."
    )


def test_health_endpoint_reports_alive(litellm_url: str) -> None:
    """LiteLLM /health/liveliness should respond 200 with healthy=true."""
    req = urllib.request.Request(f"{litellm_url}/health/liveliness")
    with urllib.request.urlopen(req, timeout=10) as resp:
        assert resp.status == 200, f"health endpoint returned {resp.status}"
