"""scripts/demo.py: the pure parts of `make demo` (environment file,
vault preparation, workflow staging). The docker-driven parts are
exercised by `make demo-check`, which needs a running Docker."""
from __future__ import annotations

import importlib.util
import pathlib
import stat

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]


@pytest.fixture(scope="module")
def demo():
    spec = importlib.util.spec_from_file_location("demo", ROOT / "scripts" / "demo.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def parse_env(text: str) -> dict[str, str]:
    out = {}
    for line in text.splitlines():
        if line and not line.startswith("#"):
            k, _, v = line.partition("=")
            out[k] = v
    return out


def test_env_has_every_secret_random_and_distinct(demo):
    env = parse_env(demo.make_env(uid=501, gid=20, tz="UTC"))
    for key in demo.SECRET_KEYS:
        assert len(env.get(key, "")) >= 32, f"{key} missing or short"
    values = [env[k] for k in demo.SECRET_KEYS]
    assert len(set(values)) == len(values), "secrets must not be reused across keys"
    again = parse_env(demo.make_env(uid=501, gid=20, tz="UTC"))
    assert all(env[k] != again[k] for k in demo.SECRET_KEYS), "secrets must be random per run"
    assert env["DEMO_UID"] == "501" and env["DEMO_GID"] == "20" and env["TZ"] == "UTC"


def test_env_secrets_are_url_safe(demo):
    env = parse_env(demo.make_env(uid=1000, gid=1000, tz="UTC"))
    for key in demo.SECRET_KEYS:
        assert all(c.isalnum() or c in "-_" for c in env[key]), key


def test_write_env_keeps_an_existing_file_and_is_private(demo, tmp_path):
    path = tmp_path / ".env"
    assert demo.write_env(path, uid=1000, gid=1000, tz="UTC") is True
    assert stat.S_IMODE(path.stat().st_mode) == 0o600
    first = path.read_text()
    assert demo.write_env(path, uid=1000, gid=1000, tz="UTC") is False
    assert path.read_text() == first


def test_compose_uses_only_known_variables(demo):
    import re

    text = (ROOT / "demo" / "compose.yml").read_text()
    used = set(re.findall(r"\$\{([A-Z0-9_]+)", text))
    known = set(demo.SECRET_KEYS) | {"DEMO_UID", "DEMO_GID", "TZ"}
    assert used <= known, f"compose uses variables demo.py never writes: {sorted(used - known)}"
    assert set(demo.SECRET_KEYS) <= used, f"generated but unused: {sorted(set(demo.SECRET_KEYS) - used)}"


def test_prepare_vault_overlays_demo_on_template(demo, tmp_path):
    template = tmp_path / "template" / "ScheffVault"
    overlay = tmp_path / "overlay" / "ScheffVault"
    (template / "00_Inbox").mkdir(parents=True)
    (template / "06_Reference").mkdir(parents=True)
    (template / "06_Reference" / "profile.md").write_text("template profile")
    (template / "06_Reference" / "contacts.md").write_text("template contacts")
    (overlay / "06_Reference").mkdir(parents=True)
    (overlay / "06_Reference" / "profile.md").write_text("demo profile")
    dest = tmp_path / "run" / "vault" / "ScheffVault"

    assert demo.prepare_vault(template, overlay, dest) is True
    assert (dest / "00_Inbox").is_dir()
    assert (dest / "06_Reference" / "profile.md").read_text() == "demo profile"
    assert (dest / "06_Reference" / "contacts.md").read_text() == "template contacts"

    (dest / "00_Inbox" / "mine.md").write_text("kept")
    assert demo.prepare_vault(template, overlay, dest) is False, "an existing demo vault is never overwritten"
    assert (dest / "00_Inbox" / "mine.md").read_text() == "kept"


def test_stage_workflows_copies_exactly_the_named_files(demo, tmp_path):
    src = tmp_path / "workflows"
    src.mkdir()
    for name in ("a", "b", "c"):
        (src / f"{name}.json").write_text("{}")
    dest = tmp_path / "import"
    (dest).mkdir()
    (dest / "stale.json").write_text("{}")
    demo.stage_workflows(src, ["a", "c"], dest)
    assert sorted(p.name for p in dest.iterdir()) == ["a.json", "c.json"]


def test_demo_workflows_exist_and_need_no_n8n_credentials(demo):
    import json

    for name in demo.WORKFLOWS:
        wf = json.loads((ROOT / "workflows" / f"{name}.json").read_text())
        for node in wf["nodes"]:
            assert not node.get("credentials"), f"{name}: node {node['name']} needs an n8n credential"


def test_demo_workflows_leave_out_mail_and_research(demo):
    for name in ("gmail_summary", "intake_schedule", "research_create", "research_publish", "reading_schedule"):
        assert name not in demo.WORKFLOWS
