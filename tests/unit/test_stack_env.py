"""scripts/stack_env.py: the stack's environment on the server, .env
(settings) plus secrets.env (secrets, rendered from the store), and the
compose command that reads both (S2c)."""
from __future__ import annotations

import importlib.util
import pathlib
import sys

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]


@pytest.fixture(scope="module")
def se():
    spec = importlib.util.spec_from_file_location("stack_env", ROOT / "scripts" / "stack_env.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["stack_env"] = mod
    spec.loader.exec_module(mod)
    return mod


def test_compose_reads_both_files(se):
    cmd = se.COMPOSE
    assert cmd[:4] == ["docker", "compose", "-f", "compose/docker-compose.yml"]
    assert cmd[4:] == ["--env-file", ".env", "--env-file", "secrets.env"]


def test_load_merges_settings_and_secrets(se, tmp_path):
    (tmp_path / ".env").write_text("# settings\nTZ=UTC\nPOSTGRES_LITELLM_USER=litellm\n")
    (tmp_path / "secrets.env").write_text("# rendered\nLITELLM_MASTER_KEY=abc123\nWRITER_API_TOKEN=\n")
    env = se.load(tmp_path)
    assert env == {"TZ": "UTC", "POSTGRES_LITELLM_USER": "litellm", "LITELLM_MASTER_KEY": "abc123", "WRITER_API_TOKEN": ""}


def test_a_missing_file_is_named(se, tmp_path):
    (tmp_path / ".env").write_text("TZ=UTC\n")
    with pytest.raises(se.Missing) as e:
        se.load(tmp_path)
    assert "secrets.env" in str(e.value) and "make deploy" in str(e.value)
