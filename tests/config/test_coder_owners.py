"""scheff-coder 0.3.0: one GitHub App installed on several owners, and
private repositories, which the service fetches and hands the sandbox as
a bundle. The deploy carries each owner's installation from settings
(make coder-install writes it) to the service; the sandbox has no clone
host any more, because it never reaches GitHub."""
from __future__ import annotations

import pathlib
from typing import Any

import pytest

ENV_J2 = "ansible/roles/scheff_layout/templates/env.j2"
LINE = "CODER_GITHUB_INSTALLATIONS={{ (scheff_coder_github_installations | default({})) | dictsort | map('join', '=') | join(',') }}"


def test_the_deploy_renders_each_owners_installation(repo_root: pathlib.Path) -> None:
    env = (repo_root / ENV_J2).read_text()
    assert "\n" + LINE + "\n" in env
    jinja2 = pytest.importorskip("jinja2")
    expr = LINE.split("=", 1)[1]
    t = jinja2.Environment().from_string(expr)
    assert t.render(scheff_coder_github_installations={"private-org": "88", "public-org": 77}) == "private-org=88,public-org=77"
    assert t.render() == "", "no installations set: empty, and the service uses CODER_GITHUB_INSTALLATION_ID"


def test_the_service_gets_them_and_the_sandbox_no_clone_host(compose_doc: dict[str, Any]) -> None:
    svc = compose_doc["services"]
    assert svc["scheff-coder"]["environment"]["CODER_GITHUB_INSTALLATIONS"] == "${CODER_GITHUB_INSTALLATIONS:-}"
    assert "SANDBOX_GIT_HOST" not in svc["scheff-coder-sandbox"]["environment"], "the sandbox clones only what the service uploads"
    for name in ("scheff-coder-sandbox", "scheff-coder-egress"):
        env = svc[name].get("environment") or {}
        assert not any(k.startswith("CODER_GITHUB") for k in env), f"{name} holds nothing of the GitHub App"


def test_the_example_env_lists_them(repo_root: pathlib.Path) -> None:
    example = (repo_root / ".env.example").read_text()
    assert "\nCODER_GITHUB_INSTALLATIONS=\n" in example
