"""scripts/secrets_setup.py: first-time setup and changes on the server
(make secrets-init, -fill, -set, -generate) around scheff-secrets (S2c).
The plan and the follow-ups are pure; the commands run scheff-secrets,
which asks for values itself, so this script never holds one."""
from __future__ import annotations

import importlib.util
import pathlib
import sys

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]

CATALOG = '''
[secrets.CORE_TOKEN]
vault = "vault_core_token"
about = "Core."
kind = "generated"
used_by = ["n8n", "spa"]
required = "always"

[secrets.SIDE_TOKEN]
vault = "vault_side_token"
about = "Side profile."
kind = "generated"
used_by = ["scheff-writer"]
required = "profile writer"
rotate = "confirm"

[secrets.API_TOKEN]
vault = "vault_api_token"
about = "Turns an API on."
kind = "generated"
used_by = ["scheff-writer"]
required = "optional"

[secrets.PROVIDER_KEY]
vault = "vault_provider_key"
about = "A model provider."
kind = "entered"
prompt = "Provider key"
used_by = ["litellm"]
required = "optional"

[secrets.TOOL_KEY]
vault = "vault_tool_key"
about = "Made in another tool."
kind = "entered"
where = "the tool's settings page"
used_by = ["host"]
required = "optional"

[secrets.DB_PASSWORD]
vault = "vault_db_password"
about = "A database role."
kind = "generated"
used_by = ["postgres", "litellm"]
required = "always"
rotate = "postgres-role"

[secrets.NEVER_KEY]
vault = "vault_never_key"
about = "Encrypts stored credentials."
kind = "generated"
used_by = ["n8n"]
required = "always"
rotate = "never"

[secrets.JOIN_KEY]
vault = "vault_join_key"
about = "Provisioning only."
kind = "entered"
where = "the admin console"
used_by = ["deploy"]
required = "optional"

[secrets.SPARE_KEY]
vault = "vault_spare_key"
about = "Kept for later."
kind = "entered"
prompt = "Spare key"
used_by = []
required = "optional"
unused = "no provider uses it yet"

[secrets."BOX_*_REFRESH_TOKEN"]
vault = "vault_box_tokens"
about = "Extra mailboxes."
kind = "consent"
used_by = ["scheff-intake"]
required = "optional"
'''


@pytest.fixture(scope="module")
def ss():
    spec = importlib.util.spec_from_file_location("secrets_setup", ROOT / "scripts" / "secrets_setup.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["secrets_setup"] = mod
    spec.loader.exec_module(mod)
    return mod


@pytest.fixture(scope="module")
def cat(ss):
    return ss.catalog_mod.parse(CATALOG)


def test_plan_for_an_empty_store(ss, cat):
    plan = dict((s.name, action) for action, s in ss.plan(cat, set()))
    assert plan == {
        "CORE_TOKEN": "generate",
        "SIDE_TOKEN": "generate",      # a profile needs it
        "API_TOKEN": "off",            # optional API: off until asked for
        "PROVIDER_KEY": "ask",
        "TOOL_KEY": "later",
        "DB_PASSWORD": "generate",
        "NEVER_KEY": "generate",
    }, "deploy-only, per-item and unused entries aren't part of setup"


def test_plan_leaves_set_values_alone(ss, cat):
    plan = dict((s.name, action) for action, s in ss.plan(cat, {"CORE_TOKEN", "PROVIDER_KEY", "TOOL_KEY"}))
    assert "CORE_TOKEN" not in plan and "PROVIDER_KEY" not in plan and "TOOL_KEY" not in plan
    assert plan["DB_PASSWORD"] == "generate"


def test_set_names_from_status_json(ss):
    doc = {"secrets": [{"name": "A", "entry": "A", "set": True, "length": 48},
                       {"name": "B", "entry": "B", "set": False},
                       {"name": "BOX_SIDE_REFRESH_TOKEN", "entry": "BOX_*_REFRESH_TOKEN", "set": True}]}
    assert ss.set_names(doc) == {"A", "BOX_SIDE_REFRESH_TOKEN"}


@pytest.mark.parametrize("name, follow_up", [
    ("CORE_TOKEN", "recreate"),
    ("SIDE_TOKEN", "recreate"),
    ("DB_PASSWORD", "postgres"),
    ("NEVER_KEY", "none"),
    ("TOOL_KEY", "none"),
])
def test_follow_up_after_a_change(ss, cat, name, follow_up):
    assert ss.follow_up(cat.secrets[name]) == follow_up


def test_recreate_only_running_services_that_use_it(ss, cat):
    running = {"n8n", "postgres", "litellm"}
    assert ss.to_recreate(cat.secrets["CORE_TOKEN"], running) == ["n8n"]
    # Postgres takes a new role password with ALTER ROLE (make pg-passwords)
    # and keeps running; only the services that log in with it restart.
    assert ss.to_recreate(cat.secrets["DB_PASSWORD"], running) == ["litellm"]
    assert ss.to_recreate(cat.secrets["TOOL_KEY"], running) == []


@pytest.mark.parametrize("name, ok", [
    ("OPENAI_API_KEY", True), ("INTAKE_WORK_REFRESH_TOKEN", True),
    ("", False), ("lower", False), ("A;id", False), ("-replace", False),
])
def test_names_are_checked(ss, name, ok):
    assert ss.valid_name(name) is ok


def test_confirm_secrets_ask_before_they_change(ss, cat):
    assert ss.needs_confirm(cat.secrets["SIDE_TOKEN"], already_set=True)
    assert not ss.needs_confirm(cat.secrets["SIDE_TOKEN"], already_set=False)
    assert not ss.needs_confirm(cat.secrets["CORE_TOKEN"], already_set=True)


def test_litellm_registers_a_changed_service_key(ss):
    """Open WebUI's own LiteLLM key only works once LiteLLM knows it
    (scripts/litellm_keys.py, which the deploy also runs)."""
    assert ss.registers_with_litellm("OPENWEBUI_LITELLM_KEY")
    assert not ss.registers_with_litellm("CORE_TOKEN")


def test_only_the_first_sentence_of_a_change_is_shown(ss):
    """scheff-secrets ends each change with "Render, then recreate …";
    the script does those itself, so it shows only what happened."""
    line = "✓ CORE_TOKEN: generated (48 characters). Render, then recreate n8n, spa.\n"
    assert ss.first_sentence(line) == "✓ CORE_TOKEN: generated (48 characters)."
    assert ss.first_sentence("✗ something else\n") == "✗ something else"


def test_generate_missing_only_generates(ss, cat):
    """The deploy runs it before the render: a token a new release requires
    is made; nothing is asked for, nothing set is replaced."""
    picked = [s.name for s in ss.missing_generated(cat, {"CORE_TOKEN"})]
    assert picked == ["SIDE_TOKEN", "DB_PASSWORD", "NEVER_KEY"]
