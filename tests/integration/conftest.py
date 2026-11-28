"""Fixtures for integration tests against a live Scheff of Staff stack.

These tests need a running stack. They read connection info from the
environment so they can run from your laptop (against the server over
Tailscale) or directly on the host. Each fixture skips the test when
the required env var is absent — running `pytest tests/integration`
from a laptop without the stack up will report `skipped`, not fail.
"""
from __future__ import annotations

import os

import pytest


@pytest.fixture(scope="session")
def litellm_url() -> str:
    """LiteLLM base URL, e.g. http://<host>.<tailnet>.ts.net:4000.

    Skips the test if LITELLM_URL is unset. Trailing slash trimmed.
    """
    url = os.environ.get("LITELLM_URL")
    if not url:
        pytest.skip("LITELLM_URL not set; skipping live integration test")
    return url.rstrip("/")


@pytest.fixture(scope="session")
def litellm_master_key() -> str:
    """LiteLLM master key for Authorization headers.

    Skips the test if LITELLM_MASTER_KEY is unset or still a placeholder.
    """
    key = os.environ.get("LITELLM_MASTER_KEY", "")
    if not key or key in {"change-me", "your-key-here"}:
        pytest.skip("LITELLM_MASTER_KEY not set; skipping live integration test")
    return key
