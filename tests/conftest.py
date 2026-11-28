"""Shared pytest fixtures across the test tree."""
from __future__ import annotations

import pathlib

import pytest


@pytest.fixture(scope="session")
def repo_root() -> pathlib.Path:
    """Absolute path to the repository root."""
    return pathlib.Path(__file__).resolve().parent.parent
