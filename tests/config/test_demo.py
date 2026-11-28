"""The one-command demo (demo/): loopback-only, no real credentials, no
outbound model calls, fictional data on reserved example domains."""
from __future__ import annotations

import json
import pathlib
import re
import shutil
import subprocess

import pytest
import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]
DEMO = ROOT / "demo"
VAULT = DEMO / "vault" / "ScheffVault"


@pytest.fixture(scope="module")
def compose() -> dict:
    return yaml.safe_load((DEMO / "compose.yml").read_text())


def test_project_name_is_separate_from_the_real_stack(compose):
    assert compose.get("name") == "scheff-demo"
    for name, svc in compose["services"].items():
        assert "container_name" not in svc, f"{name}: a fixed container name would clash with a real stack"


def test_every_published_port_is_loopback(compose):
    for name, svc in compose["services"].items():
        for port in svc.get("ports", []) or []:
            assert isinstance(port, str) and port.startswith("127.0.0.1:"), f"{name}: {port}"


def test_only_the_browser_facing_services_publish(compose):
    publishers = {n for n, s in compose["services"].items() if s.get("ports")}
    assert publishers == {"spa", "n8n", "scheff-writer", "scheff-reader"}


def test_no_privileged_containers_or_docker_socket(compose):
    for name, svc in compose["services"].items():
        assert not svc.get("privileged"), name
        assert svc.get("network_mode") != "host", name
        for vol in svc.get("volumes", []) or []:
            assert "docker.sock" not in str(vol), name


def test_model_gateway_is_the_stub(compose):
    gw = compose["services"]["litellm"]
    assert gw["build"]["context"] == "./stub-model"
    assert "image" not in gw or "litellm" not in gw["image"], "the demo must not run the real gateway"
    assert gw["environment"]["STUB_KEY"] == "${DEMO_MODEL_KEY}"
    for name, svc in compose["services"].items():
        env = svc.get("environment") or {}
        for key, value in env.items():
            if "api.openai.com" in str(value) or "anthropic.com" in str(value):
                pytest.fail(f"{name}.{key} points at a real provider")


def test_images_are_pinned(compose):
    for name, svc in compose["services"].items():
        image = svc.get("image")
        if image:
            assert ":" in image.split("/")[-1] and not image.endswith(":latest"), f"{name}: {image}"


def test_writer_and_reader_skip_login_but_keep_api_tokens(compose):
    w = compose["services"]["scheff-writer"]["environment"]
    r = compose["services"]["scheff-reader"]["environment"]
    assert w["WRITER_ALLOW_NO_AUTH"] == "1" and "WRITER_TOKEN" not in w
    assert w["WRITER_API_TOKEN"] == "${WRITER_API_TOKEN}"
    assert r["READER_ALLOW_NO_AUTH"] == "1" and "READER_TOKEN" not in r
    assert r["READER_API_TOKEN"] == "${READER_API_TOKEN}"
    assert r["READER_INTAKE_TOKEN"] == "${READER_INTAKE_TOKEN}"


def test_no_live_web_fetching(compose):
    for name, svc in compose["services"].items():
        env = svc.get("environment") or {}
        assert "forager" not in name
        for key, value in env.items():
            assert "FORAGER" not in key, f"{name}.{key}: the demo has no forager"
            assert key not in ("READER_ALLOW_PRIVATE_FETCH",), f"{name}.{key}"


@pytest.mark.skipif(shutil.which("docker") is None, reason="docker CLI not on PATH")
def test_demo_compose_config_parses(tmp_path):
    import importlib.util

    spec = importlib.util.spec_from_file_location("demo", ROOT / "scripts" / "demo.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    env = tmp_path / ".env"
    env.write_text(mod.make_env(uid=1000, gid=1000, tz="UTC"))
    result = subprocess.run(
        ["docker", "compose", "-f", str(DEMO / "compose.yml"), "--env-file", str(env), "config", "-q"],
        capture_output=True, text=True, timeout=60,
    )
    assert result.returncode == 0, result.stderr


URL_RE = re.compile(r"https?://[^\s)\"'<>\]]+")
ALLOWED_HOSTS = re.compile(r"^https?://(?:[a-z0-9-]+\.)*example\.(?:org|com)(?:[/:?#]|$)")


def demo_text_files():
    for path in sorted(VAULT.rglob("*")):
        if path.is_file():
            yield path
    yield DEMO / "seed.json"


def test_fake_data_links_only_to_reserved_example_domains():
    for path in demo_text_files():
        for url in URL_RE.findall(path.read_text()):
            assert ALLOWED_HOSTS.match(url), f"{path.relative_to(ROOT)}: {url}"


def test_fake_data_uses_only_reserved_email_domains():
    email = re.compile(r"[A-Za-z0-9._%+-]+@([A-Za-z0-9.-]+\.[a-z]{2,})")
    for path in demo_text_files():
        for domain in email.findall(path.read_text()):
            assert domain in ("example.org", "example.com"), f"{path.relative_to(ROOT)}: @{domain}"


def front_matter(path: pathlib.Path) -> dict:
    text = path.read_text()
    assert text.startswith("---\n"), f"{path}: no front matter"
    end = text.index("\n---\n", 4)
    return yaml.safe_load(text[4:end]) or {}


def test_vault_markdown_front_matter_parses():
    for path in VAULT.rglob("*.md"):
        if path.parent.name == "tone":
            continue  # tone samples are plain prose
        assert isinstance(front_matter(path), dict), path


def test_projects_follow_the_contract():
    slug = re.compile(r"^[a-z0-9][a-z0-9-]{0,39}$")
    for path in (VAULT / "04_Projects").glob("*.md"):
        fm = front_matter(path)
        assert slug.match(path.stem), path.name
        assert fm["type"] == "project" and fm["status"] in ("active", "paused", "done", "archived"), path.name
        assert "\n## Log\n" in path.read_text(), f"{path.name}: no ## Log section"
        if fm.get("kind") == "research":
            report = fm["report"]
            assert (VAULT / report).is_file(), f"{path.name}: report {report} missing"
            assert fm["status"] == "done" and fm["research_status"] == "done"


def test_profile_names_a_person_with_explicit_pronouns():
    fm = front_matter(VAULT / "06_Reference" / "profile.md")
    assert re.fullmatch(r"[A-Za-z .'-]{1,40}", fm["name"])
    assert fm["pronouns"] == "they/them"


def test_seed_file_shape():
    seed = json.loads((DEMO / "seed.json").read_text())
    assert 3 <= len(seed["captures"]) <= 10 and all(isinstance(t, str) and t for t in seed["captures"])
    nl = seed["newsletter"]
    assert set(nl) == {"id", "from", "subject", "text_plain", "text_html"}
    sender = re.search(r"<([^>]+)>", nl["from"]).group(1)
    allow = (VAULT / "06_Reference" / "newsletter_senders.md").read_text()
    assert f"- {sender}" in allow, "the seeded newsletter's sender must be on the allowlist"
    for item in seed["saved"]:
        assert set(item) <= {"url", "title", "source", "capture_source", "original_text"}
        assert item["source"] == "capture"
    assert seed["writer_chat"]["project"] in {p.stem for p in (VAULT / "04_Projects").glob("*.md")}


def test_demo_package_tags_match_production(compose):
    prod = (ROOT / "compose" / "docker-compose.yml").read_text()
    for svc, var in (("scheff-writer", "WRITER_IMAGE_TAG"), ("scheff-reader", "READER_IMAGE_TAG")):
        tag = compose["services"][svc]["image"].rsplit(":", 1)[1]
        assert f"${{{var}:-{tag}}}" in prod, f"{svc}: demo tag {tag} differs from production's default"
