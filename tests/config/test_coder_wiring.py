"""The coding agent's wiring (docs/coding-agent.md, C1).

Three containers under the `coding` profile: the service (vault,
LiteLLM keys, GitHub), the sandbox (the only place model-written code
runs) and the egress proxy (the sandbox's only way out). These tests pin
the containment the design promises: the sandbox on an internal network
alone, without the vault, read-only, without capabilities; the proxy on
the internal network plus a bridge of its own; no Docker socket anywhere
in the profile; the GitHub key in the service only.
"""
from __future__ import annotations

import pathlib
from typing import Any

import pytest

CODING = ("scheff-coder", "scheff-coder-sandbox", "scheff-coder-egress")


@pytest.fixture(scope="module")
def coding(compose_doc: dict[str, Any]) -> dict[str, dict[str, Any]]:
    services = compose_doc["services"]
    for name in CODING:
        assert name in services, f"compose has no {name} service"
    return {name: services[name] for name in CODING}


def _env(svc: dict[str, Any]) -> dict[str, str]:
    env = svc.get("environment") or {}
    if isinstance(env, list):
        return dict(e.split("=", 1) for e in env)
    return {k: str(v) for k, v in env.items()}


def _mounts(svc: dict[str, Any]) -> list[str]:
    return [m if isinstance(m, str) else m.get("source", "") for m in svc.get("volumes") or []]


def test_the_profile_and_the_images(coding: dict[str, dict[str, Any]]) -> None:
    for name, svc in coding.items():
        assert svc.get("profiles") == ["coding"], name
        assert svc["image"].startswith(f"ghcr.io/scheff-of-staff/{name}:${{CODER_IMAGE_TAG:-"), name
        assert not svc.get("ports"), f"{name} must not publish a port"
        assert str(svc.get("user")) == "1000:1000", name
        assert svc.get("mem_limit"), name


def test_the_networks(compose_doc: dict[str, Any], coding: dict[str, dict[str, Any]]) -> None:
    nets = compose_doc["networks"]
    assert nets["coder-net"].get("internal") is True, "coder-net must have no route out"
    assert nets["coder-out"].get("internal") is not True, "the proxy's bridge is its way to the internet"
    assert coding["scheff-coder-sandbox"]["networks"] == ["coder-net"], "the sandbox is on the internal network alone"
    assert sorted(coding["scheff-coder-egress"]["networks"]) == ["coder-net", "coder-out"]
    assert sorted(coding["scheff-coder"]["networks"]) == ["coder-net", "scheff-net"]
    assert "coder-net" in compose_doc["services"]["litellm"]["networks"], "the sandbox calls models on LiteLLM"
    for name, svc in compose_doc["services"].items():
        if name not in CODING and name != "litellm":
            assert "coder-net" not in (svc.get("networks") or []), f"{name} joins the coding network"
        if name != "scheff-coder-egress":
            assert "coder-out" not in (svc.get("networks") or []), f"{name} joins the proxy's bridge"


def test_containment(coding: dict[str, dict[str, Any]]) -> None:
    for name, svc in coding.items():
        assert svc.get("read_only") is True, f"{name} is not read-only"
        assert svc.get("cap_drop") == ["ALL"], f"{name} keeps capabilities"
        assert "no-new-privileges:true" in (svc.get("security_opt") or []), name
        for m in _mounts(svc):
            assert "docker.sock" not in m, f"{name} mounts the Docker socket"
    sandbox = coding["scheff-coder-sandbox"]
    assert sandbox.get("pids_limit") and sandbox.get("cpus"), "the sandbox needs process and CPU limits"
    for m in _mounts(sandbox):
        assert "vault" not in m, f"the sandbox mounts the vault: {m}"
    assert not any("vault" in m for m in _mounts(coding["scheff-coder-egress"]))


def test_the_sandbox_reaches_the_world_only_through_the_proxy(coding: dict[str, dict[str, Any]]) -> None:
    env = _env(coding["scheff-coder-sandbox"])
    assert env["SANDBOX_PROXY"] == "http://scheff-coder-egress:3128"
    assert env["SANDBOX_BASE_URL"] == "http://litellm:4000"
    assert env["SANDBOX_NO_PROXY"] == "litellm,scheff-coder,localhost,127.0.0.1"
    assert env["SANDBOX_SMALL_MODEL"] == "coding-fast"
    assert env["SANDBOX_ENGINE_DIR"] == "/engine"
    proxy = _env(coding["scheff-coder-egress"])
    assert proxy["EGRESS_ALLOW"] == "${CODER_EGRESS_ALLOW}", "the allowlist comes from settings"
    assert proxy["EGRESS_PORTS"] == "443"
    assert "EGRESS_ALLOW_PRIVATE" not in proxy, "non-public addresses are refused in the stack"


def test_credentials_stay_where_they_belong(compose_doc: dict[str, Any], coding: dict[str, dict[str, Any]]) -> None:
    service = _env(coding["scheff-coder"])
    assert service["CODER_GITHUB_APP_KEY"] == "${CODER_GITHUB_APP_KEY}"
    assert service["CODER_LITELLM_KEY"] == "${LITELLM_MASTER_KEY}"
    assert service["CODER_SANDBOX_TOKEN"] == "${CODER_SANDBOX_TOKEN}"
    assert service["CODER_TOKEN"] == "${CODER_TOKEN}" and service["CODER_DASHBOARD_TOKEN"] == "${CODER_DASHBOARD_TOKEN}"
    sandbox = _env(coding["scheff-coder-sandbox"])
    assert sandbox["SANDBOX_TOKEN"] == "${CODER_SANDBOX_TOKEN}"
    for name, svc in compose_doc["services"].items():
        env = _env(svc)
        if name != "scheff-coder":
            assert "CODER_GITHUB_APP_KEY" not in str(env.values()), f"{name} gets the GitHub App key"
            assert "CODER_TOKEN" not in str(env.values()), f"{name} gets the service's own token"
        if name not in ("scheff-coder", "spa"):
            # The dashboard holds its own token since the coding page (C3a).
            assert "CODER_DASHBOARD_TOKEN" not in str(env.values()), f"{name} gets the dashboard's token"
        if name not in ("scheff-coder", "scheff-coder-sandbox"):
            assert "CODER_SANDBOX_TOKEN" not in str(env.values()), f"{name} gets the sandbox token"
    assert not any(k.startswith("GITHUB") or "LITELLM" in k for k in sandbox), "the sandbox holds no credential of its own"
    assert not any("KEY" in k or "TOKEN" in k for k in _env(coding["scheff-coder-egress"]))


def test_the_service_writes_the_vault_and_reads_its_settings(coding: dict[str, dict[str, Any]]) -> None:
    mounts = _mounts(coding["scheff-coder"])
    assert "../vault/ScheffVault:/vault/ScheffVault" in mounts
    assert "../data/coder-config/coder.json:/config/coder.json:ro" in mounts, "the allowlist is mounted read-only"
    env = _env(coding["scheff-coder"])
    assert env["CODER_CONFIG"] == "/config/coder.json" and env["CODER_VAULT_PATH"] == "/vault/ScheffVault"
    assert env["CODER_SANDBOX_URL"] == "http://scheff-coder-sandbox:8081"


def test_the_deploy_renders_the_settings_and_the_data_dir(repo_root: pathlib.Path) -> None:
    tasks = (repo_root / "ansible/roles/scheff_layout/tasks/main.yml").read_text()
    assert "src: coder.json.j2" in tasks and "data/coder-config/coder.json" in tasks
    defaults = (repo_root / "ansible/roles/scheff_layout/defaults/main.yml").read_text()
    assert "\n  - coder\n" in defaults, "data/coder must be pre-created as uid 1000 for the sandbox's transcripts"
    env = (repo_root / "ansible/roles/scheff_layout/templates/env.j2").read_text()
    for key in ("CODER_IMAGE_TAG", "CODER_ENGINE_VERSION", "CODER_MAX_RUNS", "CODER_EGRESS_ALLOW", "CODER_GITHUB_APP_ID",
                "CODER_GITHUB_INSTALLATION_ID", "CODER_GITHUB_INSTALLATIONS", "CODER_REPOS"):
        assert f"\n{key}=" in env, f"env.j2 does not render {key}"


def test_the_dashboard_reaches_the_service(compose_doc: dict[str, Any], coding: dict[str, dict[str, Any]]) -> None:
    """The coding page (C3a) talks to the service with the dashboard's
    token: list, propose, approve, reply, stop, close. The token is
    optional (the page is off without it) and the SPA stays outside the
    coding profile, so the dashboard works with the profile down."""
    spa = compose_doc["services"]["spa"]
    env = _env(spa)
    assert env["SCHEFF_CODER_URL"] == "http://scheff-coder:8080"
    assert env["CODER_DASHBOARD_TOKEN"] == "${CODER_DASHBOARD_TOKEN:-}", "unset means the coding page is off, not an error"
    assert env["SCHEFF_CODER_REPOS"] == "${CODER_REPOS:-}", "the new-task form offers the allowlisted repositories"
    assert not spa.get("profiles"), "the dashboard runs without the coding profile"
    assert "scheff-net" in spa["networks"] and "scheff-net" in coding["scheff-coder"]["networks"]


def test_the_images_are_the_loop(repo_root: pathlib.Path, coding: dict[str, dict[str, Any]]) -> None:
    """The coding page calls the thread API (reply, close, stop, one task
    with its thread), which scheff-coder has from 0.2.0; private
    repositories and an App on several owners need 0.3.0; a task's model
    and effort (POST /settings) need 0.4.0; 0.4.1's run key also allows
    the engine's small model; new projects (POST /projects, GET /repos,
    GET /stacks) need 0.5.0; a project brief on POST /projects needs
    0.6.0; 0.6.1 makes a new project only where the coding App covers
    every repository of the organisation (before it, one could be made
    that no run could reach); 0.7.0 labels every gateway call for usage
    tracking (service, kind, project, stage, effort; one session per
    run), which the dashboard's usage view will read; the maker key from
    the Coding setup page (POST and DELETE /maker/key, the key's
    fingerprint and history on GET /maker) needs 0.8.0; making the maker
    App itself there (POST /maker/app/manifest and /maker/app, where the
    App came from on GET /maker) needs 0.9.0."""
    for name, svc in coding.items():
        assert svc["image"].endswith(":${CODER_IMAGE_TAG:-0.9.0}"), name
    env = (repo_root / "ansible/roles/scheff_layout/templates/env.j2").read_text()
    assert "CODER_IMAGE_TAG={{ scheff_coder_image_tag | default('0.9.0') }}" in env


def test_the_model_aliases_exist(repo_root: pathlib.Path) -> None:
    import yaml
    cfg = yaml.safe_load((repo_root / "config/litellm/config.yaml").read_text())
    names = {m["model_name"] for m in cfg["model_list"]}
    assert {"coding-best", "coding-fast"} <= names, "the engine names only these aliases"


def test_coding_up_waits_until_everything_answers(repo_root: pathlib.Path, coding: dict[str, dict[str, Any]]) -> None:
    """make coding-up returns when the three containers are healthy, so a
    make coding-status right after it never finds the sandbox still
    installing its engine (it listens only once the engine is in)."""
    ports = {"scheff-coder": "8080", "scheff-coder-sandbox": "8081", "scheff-coder-egress": "3128"}
    for name, svc in coding.items():
        hc = svc.get("healthcheck") or {}
        test = " ".join(hc.get("test") or [])
        assert f"127.0.0.1:{ports[name]}/healthz" in test, f"{name} has no healthcheck on its /healthz"
        assert "$" not in test, "compose would interpolate it"
    sandbox_hc = coding["scheff-coder-sandbox"]["healthcheck"]
    assert sandbox_hc.get("start_period"), "the first start installs the engine: a few minutes"
    assert coding["scheff-coder-sandbox"]["depends_on"]["scheff-coder-egress"]["condition"] == "service_healthy"
    assert coding["scheff-coder"]["depends_on"]["scheff-coder-sandbox"]["condition"] == "service_healthy"
    mk = (repo_root / "Makefile").read_text()
    up = next(line for line in mk.splitlines() if "--profile coding up" in line)
    assert "--wait" in up and "--wait-timeout" in up, "coding-up returns only when the containers are healthy"


def test_new_projects_reach_the_service_alone(compose_doc: dict[str, Any], coding: dict[str, dict[str, Any]], repo_root: pathlib.Path) -> None:
    """New projects (C7, scheff-coder 0.5.0): the maker App's id,
    installation and key reach the service and nothing else, and the
    service's own data folder (repos.json, the allowlist's second
    source) is not the sandbox's data/coder, so model-written code
    never sees, let alone widens, the allowlist."""
    service = _env(coding["scheff-coder"])
    assert service["CODER_MAKER_APP_ID"] == "${CODER_MAKER_APP_ID:-}"
    assert service["CODER_MAKER_INSTALLATION_ID"] == "${CODER_MAKER_INSTALLATION_ID:-}"
    assert service["CODER_MAKER_APP_KEY"] == "${CODER_MAKER_APP_KEY:-}", "unset means new projects are off, not an error"
    assert service["CODER_DATA"] == "/data"
    for name, svc in compose_doc["services"].items():
        if name != "scheff-coder":
            assert "CODER_MAKER" not in str(_env(svc)), f"{name} gets the maker App"
    mounts = _mounts(coding["scheff-coder"])
    assert "../data/coder-service:/data" in mounts, "repos.json lives on the service's own volume"
    assert not any(m.startswith("../data/coder:") for m in mounts), "../data/coder is the sandbox's folder"
    for name in ("scheff-coder-sandbox", "scheff-coder-egress"):
        assert not any("coder-service" in m for m in _mounts(coding[name])), f"{name} sees the service's data"
    defaults = (repo_root / "ansible/roles/scheff_layout/defaults/main.yml").read_text()
    assert "\n  - coder-service\n" in defaults, "data/coder-service must be pre-created as uid 1000 for the service"
    env = (repo_root / "ansible/roles/scheff_layout/templates/env.j2").read_text()
    assert "\nCODER_MAKER_APP_ID={{ scheff_coder_maker_app_id | default('') }}\n" in env
    assert "\nCODER_MAKER_INSTALLATION_ID={{ scheff_coder_maker_installation_id | default('') }}\n" in env
    tpl = (repo_root / "ansible/roles/scheff_layout/templates/coder.json.j2").read_text()
    assert "{%- if scheff_coder_new_repo_owner is defined %}" in tpl, "an older image pinned in settings must still start"
    assert '"new_repo_owner": {{ scheff_coder_new_repo_owner | to_json }}' in tpl
    example = (repo_root / ".env.example").read_text()
    assert "\nCODER_MAKER_APP_ID=\n" in example and "\nCODER_MAKER_INSTALLATION_ID=\n" in example


def test_make_targets(repo_root: pathlib.Path) -> None:
    import re
    mk = (repo_root / "Makefile").read_text()
    for t in ("coding-up", "coding-logs", "coding-status"):
        assert re.search(rf"^{t}:", mk, re.M), t
    so = re.search(r"^SERVER_ONLY\s*:=\s*((?:.*\\\n)*.*)$", mk, re.M).group(1).replace("\\\n", " ").split()
    assert {"coding-up", "coding-logs", "coding-status"} <= set(so), "the coding targets act on the stack: server only"
    assert "--profile coding up -d --pull missing scheff-coder-egress scheff-coder-sandbox scheff-coder" in mk
