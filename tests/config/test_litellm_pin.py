"""LiteLLM 1.108 LTS (S2d, step 1). Found by a local upgrade test: the
new image has no wget, needs more than 512 MiB, can't migrate a 1.59
database in place (make litellm-upgrade starts a fresh one), and the
salt key has to exist before any credential is stored."""
from __future__ import annotations

import pathlib
import re

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]


def litellm():
    return yaml.safe_load((ROOT / "compose/docker-compose.yml").read_text())["services"]["litellm"]


def test_pinned_to_the_lts_line():
    assert re.fullmatch(r"ghcr\.io/berriai/litellm-database:v1\.108\.\d+-lts", litellm()["image"])


def test_healthcheck_uses_the_images_own_python():
    test = " ".join(litellm()["healthcheck"]["test"])
    assert "wget" not in test, "the 1.108 image has no wget"
    assert "/app/.venv/bin/python3" in test and "/health/liveliness" in test


def test_memory_limit_fits_a_current_release():
    limit = str(litellm()["mem_limit"]).lower()
    n = float(limit[:-1]) * (1024 if limit.endswith("g") else 1)
    assert n >= 1536, "1.108 settles around 800 MiB; 1.83 was OOM-killed at 512m while starting"


def test_salt_key_reaches_litellm_and_is_never_rotated():
    assert litellm()["environment"]["LITELLM_SALT_KEY"] == "${LITELLM_SALT_KEY}"
    toml = (ROOT / "config/secrets.toml").read_text()
    block = toml[toml.index("[secrets.LITELLM_SALT_KEY]"):]
    block = block[:block.index("\n\n")]
    for line in ['kind = "generated"', 'used_by = ["litellm"]', 'required = "always"', 'rotate = "never"']:
        assert line in block, line


def test_upgrade_target_is_server_only():
    mk = (ROOT / "Makefile").read_text()
    assert re.search(r"^litellm-upgrade:\n\t@python3 scripts/litellm_upgrade\.py", mk, re.M)
    so = re.search(r"^SERVER_ONLY\s*:=\s*((?:.*\\\n)*.*)$", mk, re.M).group(1)
    assert "litellm-upgrade" in so.replace("\\\n", " ").split()


def test_deploy_generates_new_required_tokens_before_the_render():
    tasks = (ROOT / "ansible/roles/scheff_layout/tasks/secrets_store.yml").read_text()
    assert "secrets_setup.py generate-missing" in tasks
    assert tasks.index("secrets_setup.py generate-missing") < tasks.index("render -catalog")
