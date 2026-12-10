"""Each package's image tag has one default, set twice: env.j2 renders
it into .env, and compose falls back to it when .env lacks it. The two
must agree, or a host without the setting runs a different version than
a deployed one."""
from __future__ import annotations

import pathlib
import re

ENV_TAG = re.compile(r"^([A-Z]+_IMAGE_TAG)=\{\{ scheff_[a-z]+_image_tag \| default\('([0-9.]+)'\) \}\}$", re.M)


def test_env_template_and_compose_agree(repo_root: pathlib.Path) -> None:
    env = (repo_root / "ansible/roles/scheff_layout/templates/env.j2").read_text()
    compose = (repo_root / "compose/docker-compose.yml").read_text()
    tags = dict(ENV_TAG.findall(env))
    assert {"WRITER_IMAGE_TAG", "READER_IMAGE_TAG", "CODER_IMAGE_TAG"} <= set(tags), sorted(tags)
    for var, version in tags.items():
        uses = re.findall(r"\$\{" + var + r":-([0-9.]+)\}", compose)
        assert uses, f"compose doesn't use {var}"
        assert set(uses) == {version}, f"{var}: env.j2 says {version}, compose falls back to {sorted(set(uses))}"
