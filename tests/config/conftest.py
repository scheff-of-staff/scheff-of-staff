"""Pytest fixtures shared across compose/config tests."""
from __future__ import annotations

import pathlib
from typing import Any

import pytest
import yaml


@pytest.fixture(scope="session")
def compose_path(repo_root: pathlib.Path) -> pathlib.Path:
    return repo_root / "compose" / "docker-compose.yml"


@pytest.fixture(scope="session")
def compose_doc(compose_path: pathlib.Path) -> dict[str, Any]:
    """Parsed docker-compose.yml as a dict."""
    with compose_path.open() as f:
        return yaml.safe_load(f)
