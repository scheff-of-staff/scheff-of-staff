"""scripts/vault_keys.py: `make vault-init` / `make vault-fill`. Generates
the random keys, asks for the setup values, leaves keys made in other
tools as placeholders, and never changes a value that is already set.
Values are never printed."""
from __future__ import annotations

import importlib.util
import pathlib
import re
import shutil

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
EXAMPLE = (ROOT / "ansible" / "group_vars" / "control_plane" / "vault.yml.example").read_text()


@pytest.fixture(scope="module")
def vk():
    spec = importlib.util.spec_from_file_location("vault_keys", ROOT / "scripts" / "vault_keys.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


SETUP_ANSWERS = {
    "vault_scheff_user": "ops",
    "vault_scheff_timezone": "Europe/London",
    "vault_tailnet_name": "tail1234.ts.net",
    "vault_scheff_hostname": "home-server",
    "vault_ssh_public_keys": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleOnly user@host",
}


def answers(extra=None):
    given = dict(SETUP_ANSWERS, **(extra or {}))
    asked = []

    def ask(key, secret):
        asked.append((key, secret))
        return given.get(key, "")

    return ask, asked


def test_classification(vk):
    assert vk.classify("vault_n8n_capture_webhook_token") == "generate"
    assert vk.classify("vault_postgres_n8n_password") == "generate"
    assert vk.classify("vault_litellm_master_key") == "generate"
    assert vk.classify("vault_n8n_encryption_key") == "generate"
    assert vk.classify("vault_openwebui_secret_key") == "generate"
    assert vk.classify("vault_writer_api_token") == "optional"
    for k in ("vault_n8n_api_key", "vault_openwebui_api_key", "vault_intake_gmail_refresh_token"):
        assert vk.classify(k) == "later", k
    for k in ("vault_intake_gmail_client_secret", "vault_tavily_api_key"):
        assert vk.classify(k) == "provider", k
    for k in SETUP_ANSWERS:
        assert vk.classify(k) == "setup", k
    assert vk.classify("vault_some_new_future_token") == "generate"


def test_generated_values_are_strong_and_safe_everywhere(vk):
    values = {vk.generate_value() for _ in range(50)}
    assert len(values) == 50
    for v in values:
        assert re.fullmatch(r"[0-9a-f]{48}", v), "hex only: safe in URLs, YAML and shells, and over 16 chars"


def test_placeholders(vk):
    for v in ("change-me", "REPLACE-WITH-YOUR-TIMEZONE", "your-openai-key-here", "tskey-auth-your-key-here",
              "ssh-ed25519 AAAA...replace-me you@laptop"):
        assert vk.is_placeholder(v), v
    for v in ("", "abc123", "Europe/London"):
        assert not vk.is_placeholder(v), v


def test_parse_values_handles_scalars_and_lists(vk):
    values = vk.parse_values(EXAMPLE)
    assert values["vault_postgres_n8n_password"] == "change-me"
    assert values["vault_writer_api_token"] == ""
    assert values["vault_ssh_public_keys"] == ["ssh-ed25519 AAAA...replace-me you@laptop"]


def test_init_fills_everything_it_can(vk):
    ask, asked = answers({"vault_intake_gmail_client_secret": "sk-test-not-real"})
    text, report = vk.build(EXAMPLE, current=None, requested=set(), ask=ask)
    values = vk.parse_values(text)
    for key, value in values.items():
        kind = vk.classify(key)
        if kind == "generate":
            assert re.fullmatch(r"[0-9a-f]{48}", value), key
        elif kind == "optional":
            assert value == "", f"{key}: optional APIs stay off unless asked for"
        elif kind == "later":
            assert key in report["later"], key
    assert values["vault_scheff_timezone"] == "Europe/London"
    assert values["vault_ssh_public_keys"] == [SETUP_ANSWERS["vault_ssh_public_keys"]]
    assert values["vault_intake_gmail_client_secret"] == "sk-test-not-real"
    assert values["vault_tavily_api_key"] == "", "a skipped provider key stays empty (feature off)"
    secret_prompts = {k for k, secret in asked if secret}
    assert "vault_intake_gmail_client_secret" in secret_prompts and "vault_scheff_timezone" not in secret_prompts
    gen = [k for k in values if vk.classify(k) == "generate"]
    assert sorted(report["generated"]) == sorted(gen)
    assert "# ───" in text, "comments from the template are kept"


def test_report_holds_names_never_values(vk):
    ask, _ = answers({"vault_intake_gmail_client_secret": "sk-test-not-real"})
    text, report = vk.build(EXAMPLE, current=None, requested=set(), ask=ask)
    rendered = vk.format_report(report)
    for value in vk.parse_values(text).values():
        for v in (value if isinstance(value, list) else [value]):
            if len(v) >= 8:
                assert v not in rendered


def test_fill_changes_only_missing_and_placeholder_keys(vk):
    ask, _ = answers()
    first, _ = vk.build(EXAMPLE, current=None, requested=set(), ask=ask)
    # The operator's own edits and comments, plus a key a new release adds.
    current = first.replace('vault_postgres_n8n_password: "', '# my note\nvault_postgres_n8n_password: "')
    current = re.sub(r'vault_runner_token: "[^"]*"', 'vault_runner_token: "change-me"', current)
    current = re.sub(r'vault_reader_intake_token: "[^"]*"\n', "", current)
    example = EXAMPLE + 'vault_brand_new_webhook_token: "change-me"\n'
    before = vk.parse_values(current)

    ask2, asked2 = answers()
    text, report = vk.build(example, current=current, requested=set(), ask=ask2)
    after = vk.parse_values(text)
    assert sorted(report["generated"]) == ["vault_brand_new_webhook_token", "vault_reader_intake_token", "vault_runner_token"]
    for key, value in before.items():
        if key != "vault_runner_token":
            assert after[key] == value, f"{key} must not change"
    assert "# my note" in text
    assert asked2 == [], "nothing to ask when the setup values are already set"


def test_fill_generates_an_optional_token_only_on_request(vk):
    ask, _ = answers()
    current, _ = vk.build(EXAMPLE, current=None, requested=set(), ask=ask)
    text, report = vk.build(EXAMPLE, current=current, requested={"vault_writer_api_token"}, ask=ask)
    assert re.fullmatch(r"[0-9a-f]{48}", vk.parse_values(text)["vault_writer_api_token"])
    assert report["generated"] == ["vault_writer_api_token"]


def test_requesting_a_key_never_overwrites_a_set_value(vk):
    ask, _ = answers()
    current, _ = vk.build(EXAMPLE, current=None, requested=set(), ask=ask)
    before = vk.parse_values(current)["vault_runner_token"]
    with pytest.raises(vk.UsageError):
        vk.build(EXAMPLE, current=current, requested={"vault_runner_token"}, ask=ask)
    with pytest.raises(vk.UsageError):
        vk.build(EXAMPLE, current=current, requested={"vault_intake_gmail_client_secret"}, ask=ask)
    assert vk.parse_values(current)["vault_runner_token"] == before


def test_fill_asks_for_setup_values_still_on_placeholders(vk):
    ask, _ = answers()
    first, _ = vk.build(EXAMPLE, current=None, requested=set(), ask=ask)
    current = re.sub(r'vault_scheff_hostname: "[^"]*"', 'vault_scheff_hostname: "REPLACE-WITH-YOUR-HOST-NAME"', first)
    ask2, asked2 = answers({"vault_scheff_hostname": "new-host"})
    text, _ = vk.build(EXAMPLE, current=current, requested=set(), ask=ask2)
    assert [k for k, _ in asked2] == ["vault_scheff_hostname"]
    assert vk.parse_values(text)["vault_scheff_hostname"] == "new-host"


@pytest.mark.parametrize("key,good,bad", [
    ("vault_scheff_user", "ops", "Root User"),
    ("vault_scheff_timezone", "America/Toronto", "Mars/Olympus"),
    ("vault_tailnet_name", "tail1234.ts.net", "example.com"),
    ("vault_scheff_hostname", "home-server", "-bad-"),
    ("vault_ssh_public_keys", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleOnly me@x", "not a key"),
])
def test_validators(vk, key, good, bad):
    assert vk.validate(key, good) is None
    assert vk.validate(key, bad)


def test_invalid_setup_answer_is_asked_again(vk):
    replies = iter(["Mars/Olympus", "UTC"])
    seen = []

    def ask(key, secret):
        seen.append(key)
        if key == "vault_scheff_timezone":
            return next(replies)
        return SETUP_ANSWERS.get(key, "")

    text, _ = vk.build(EXAMPLE, current=None, requested=set(), ask=ask)
    assert seen.count("vault_scheff_timezone") == 2
    assert vk.parse_values(text)["vault_scheff_timezone"] == "UTC"


def test_values_with_quotes_are_escaped(vk):
    ask, _ = answers({"vault_intake_gmail_client_secret": 'a"b\\c'})
    text, _ = vk.build(EXAMPLE, current=None, requested=set(), ask=ask)
    import yaml

    assert yaml.safe_load(text)["vault_intake_gmail_client_secret"] == 'a"b\\c'


def test_built_vault_is_valid_yaml_with_every_template_key(vk):
    import yaml

    ask, _ = answers()
    text, _ = vk.build(EXAMPLE, current=None, requested=set(), ask=ask)
    data = yaml.safe_load(text)
    assert set(vk.parse_values(EXAMPLE)) <= set(data)


@pytest.mark.skipif(shutil.which("ansible-vault") is None, reason="ansible-vault not installed")
def test_encrypt_round_trip(vk, tmp_path):
    path = tmp_path / "vault.yml"
    vk.write_encrypted(path, 'vault_x: "y"\n', "test-password-only")
    assert path.read_text().startswith("$ANSIBLE_VAULT;")
    assert vk.read_encrypted(path, "test-password-only") == 'vault_x: "y"\n'
    with pytest.raises(vk.VaultError):
        vk.read_encrypted(path, "wrong-password")
