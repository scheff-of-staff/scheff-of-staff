"""scripts/secrets_catalog.py: the secrets catalog (config/secrets.toml)
and the check that the deploy and check_secrets.py share.

The check works on names: what it reports names a key and says what's
wrong with it, and never carries a value.
"""
from __future__ import annotations

import importlib.util
import pathlib
import secrets
import sys

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]


def _load(name: str, path: pathlib.Path):
    spec = importlib.util.spec_from_file_location(name, path)
    mod = importlib.util.module_from_spec(spec)
    sys.modules[name] = mod
    spec.loader.exec_module(mod)
    return mod


@pytest.fixture(scope="module")
def sc():
    return _load("secrets_catalog", ROOT / "scripts" / "secrets_catalog.py")


# A small catalog with one entry of each shape.
ENTRIES = {
    "CORE_TOKEN": {"vault": "vault_core_token", "about": "A core token.", "kind": "generated",
                   "used_by": ["n8n", "spa"], "required": "always"},
    "SIDE_TOKEN": {"vault": "vault_side_token", "about": "Only the side profile needs it.", "kind": "generated",
                   "used_by": ["side"], "required": "profile side"},
    "EXTRA_API_TOKEN": {"vault": "vault_extra_api_token", "about": "Turns an API on.", "kind": "generated",
                        "used_by": ["side"], "required": "optional"},
    "PROVIDER_KEY": {"vault": "vault_provider_key", "about": "A model provider.", "kind": "entered",
                     "prompt": "Provider key", "used_by": ["gateway"], "required": "optional"},
    "JOIN_KEY": {"vault": "vault_join_key", "about": "Used while provisioning.", "kind": "entered",
                 "where": "the admin console", "used_by": ["deploy"], "required": "optional"},
    "BOX_*_REFRESH_TOKEN": {"vault": "vault_box_tokens", "about": "One per extra mailbox.", "kind": "consent",
                            "used_by": ["side"], "required": "optional"},
}


def _value(v) -> str:
    if isinstance(v, list):
        return "[" + ", ".join(_value(x) for x in v) + "]"
    return '"' + str(v).replace("\\", "\\\\").replace('"', '\\"') + '"'


def render(entries=None, retired=("vault_old_token",), settings=("vault_scheff_user",), top="") -> str:
    lines = [f"retired = {_value(list(retired))}", top]
    for s in settings:
        lines += [f"[settings.{s}]", 'prompt = "A setup value"', ""]
    for name, fields in (ENTRIES if entries is None else entries).items():
        lines.append(f'[secrets."{name}"]')
        lines += [f"{k} = {_value(v)}" for k, v in fields.items()]
        lines.append("")
    return "\n".join(lines)


def with_entry(name: str, **changes) -> dict:
    entries = {k: dict(v) for k, v in ENTRIES.items()}
    for k, v in changes.items():
        if v is None:
            entries[name].pop(k, None)
        else:
            entries[name][k] = v
    return entries


@pytest.fixture
def cat(sc):
    return sc.parse(render())


def full_vault() -> dict:
    return {
        "vault_core_token": secrets.token_hex(24),
        "vault_side_token": secrets.token_hex(24),
        "vault_extra_api_token": "",
        "vault_provider_key": "",
        "vault_join_key": "",
        "vault_box_tokens": None,
        "vault_scheff_user": "ops",
    }


def levels(findings, level: str) -> set[str]:
    return {f.key for f in findings if f.level == level}


# ── the catalog itself ────────────────────────────────────────────────

def test_the_repo_catalog_loads(sc):
    cat = sc.load()
    assert "LITELLM_MASTER_KEY" in cat.secrets
    assert cat.secrets["N8N_ENCRYPTION_KEY"].rotate == "never"


def test_parse_reads_every_field(cat):
    core = cat.secrets["CORE_TOKEN"]
    assert (core.vault, core.kind, core.used_by, core.required) == ("vault_core_token", "generated", ("n8n", "spa"), "always")
    assert core.rotate == "simple", "simple is the default for generated values"
    assert cat.secrets["SIDE_TOKEN"].profile == "side"
    assert cat.secrets["BOX_*_REFRESH_TOKEN"].many
    assert cat.settings == {"vault_scheff_user": "A setup value"}
    assert cat.retired == ("vault_old_token",)


@pytest.mark.parametrize("entries, top, expect", [
    (with_entry("CORE_TOKEN", colour="red"), "", "CORE_TOKEN: unknown field colour"),
    (with_entry("CORE_TOKEN", kind="typed"), "", "CORE_TOKEN: kind"),
    (with_entry("CORE_TOKEN", required="sometimes"), "", "CORE_TOKEN: required"),
    (with_entry("CORE_TOKEN", rotate="weekly"), "", "CORE_TOKEN: rotate"),
    (with_entry("PROVIDER_KEY", rotate="never"), "", "PROVIDER_KEY: rotate"),
    (with_entry("PROVIDER_KEY", where="somewhere"), "", "PROVIDER_KEY: prompt"),
    (with_entry("CORE_TOKEN", prompt="Type it"), "", "CORE_TOKEN: prompt"),
    (with_entry("CORE_TOKEN", used_by=[]), "", "CORE_TOKEN: used_by"),
    (with_entry("CORE_TOKEN", unused="later"), "", "CORE_TOKEN: unused"),
    (with_entry("CORE_TOKEN", about=None), "", "CORE_TOKEN: about"),
    (with_entry("CORE_TOKEN", vault="core_token"), "", "CORE_TOKEN: vault"),
    (with_entry("SIDE_TOKEN", vault="vault_core_token"), "", "vault_core_token"),
    (with_entry("CORE_TOKEN", vault="vault_old_token"), "", "vault_old_token"),
    ({**ENTRIES, "lower_token": ENTRIES["CORE_TOKEN"]}, "", "lower_token"),
    (None, 'colour = "red"', "colour"),
])
def test_parse_rejects_a_bad_catalog_naming_the_entry(sc, entries, top, expect):
    with pytest.raises(sc.CatalogError) as e:
        sc.parse(render(entries, top=top))
    assert expect in str(e.value)


def test_unused_needs_an_empty_used_by_and_a_reason(sc):
    cat = sc.parse(render(with_entry("PROVIDER_KEY", used_by=[], unused="a later provider")))
    assert cat.secrets["PROVIDER_KEY"].used_by == ()


# ── the check, against the vault (the deploy, make vault-check) ───────

def test_a_full_vault_passes(sc, cat):
    findings = sc.check(cat, full_vault())
    assert not levels(findings, "fail") and not levels(findings, "warn")
    assert levels(findings, "ok") == {"vault_core_token", "vault_side_token"}


def test_a_name_the_catalog_does_not_know_fails(sc, cat):
    vault = full_vault() | {"vault_core_tokn": secrets.token_hex(24)}
    findings = sc.check(cat, vault)
    assert levels(findings, "fail") == {"vault_core_tokn"}
    assert "not in the catalog" in next(f.text for f in findings if f.key == "vault_core_tokn")


def test_settings_are_known_names(sc, cat):
    assert "vault_scheff_user" not in {f.key for f in sc.check(cat, full_vault())}


@pytest.mark.parametrize("value", [None, "", [], "change-me", "REPLACE-WITH-IT", "short-token"])
def test_a_required_key_that_is_not_set_fails(sc, cat, value):
    vault = full_vault()
    if value is None:
        del vault["vault_core_token"]
    else:
        vault["vault_core_token"] = value
    assert levels(sc.check(cat, vault), "fail") == {"vault_core_token"}


def test_a_profile_key_that_is_not_set_warns_and_names_the_profile(sc, cat):
    findings = sc.check(cat, full_vault() | {"vault_side_token": ""})
    assert levels(findings, "warn") == {"vault_side_token"} and not levels(findings, "fail")
    assert "side" in next(f.text for f in findings if f.key == "vault_side_token")


def test_an_optional_key_that_is_not_set_is_only_information(sc, cat):
    vault = full_vault()
    del vault["vault_provider_key"]
    findings = sc.check(cat, vault)
    assert {"vault_provider_key", "vault_extra_api_token"} <= levels(findings, "info")
    assert not levels(findings, "fail") and not levels(findings, "warn")


def test_a_retired_key_still_in_the_vault_warns(sc, cat):
    findings = sc.check(cat, full_vault() | {"vault_old_token": "x" * 48})
    assert levels(findings, "warn") == {"vault_old_token"}
    assert "retired" in next(f.text for f in findings if f.key == "vault_old_token")


def test_two_secrets_with_the_same_value_fail_naming_both(sc, cat):
    same = secrets.token_hex(24)
    findings = sc.check(cat, full_vault() | {"vault_core_token": same, "vault_side_token": same})
    dup = [f for f in findings if f.level == "fail"]
    line = sc.describe(dup[0]) if len(dup) == 1 else ""
    assert "vault_core_token" in line and "vault_side_token" in line


def test_placeholders_and_empties_are_not_duplicates(sc, cat):
    findings = sc.check(cat, full_vault() | {"vault_provider_key": "", "vault_join_key": ""})
    assert not levels(findings, "fail")


def test_list_entries_are_named_values(sc, cat):
    good = full_vault() | {"vault_box_tokens": ["BOX_SIDE_REFRESH_TOKEN=1//abc", "BOX_TWO_REFRESH_TOKEN=1//def"]}
    findings = sc.check(cat, good)
    assert "vault_box_tokens" in levels(findings, "ok")
    bad = full_vault() | {"vault_box_tokens": ["BOX_SIDE_REFRESH_TOKEN=1//abc", "OTHER_NAME=1//def", "no equals"]}
    findings = sc.check(cat, bad)
    assert levels(findings, "fail") == {"vault_box_tokens"}
    assert "2 of 3" in next(f.text for f in findings if f.key == "vault_box_tokens")


def test_a_list_entry_cant_take_a_secrets_own_name(sc):
    """The main mailbox's BOX_MAIN_REFRESH_TOKEN fits the extra
    mailboxes' pattern; a list entry with that name would replace it."""
    entries = {**ENTRIES, "BOX_MAIN_REFRESH_TOKEN": {"vault": "vault_box_main_token", "about": "The main mailbox.",
                                                     "kind": "consent", "used_by": ["side"], "required": "optional"}}
    cat = sc.parse(render(entries))
    vault = full_vault() | {"vault_box_main_token": "1//main-" + secrets.token_hex(8),
                            "vault_box_tokens": ["BOX_SIDE_REFRESH_TOKEN=1//abc", "BOX_MAIN_REFRESH_TOKEN=1//s3cr3t"]}
    fails = [f for f in sc.check(cat, vault) if f.level == "fail"]
    assert [f.key for f in fails] == ["vault_box_tokens"]
    assert "BOX_MAIN_REFRESH_TOKEN" in fails[0].text and "s3cr3t" not in fails[0].text


def test_findings_never_hold_a_value(sc, cat):
    planted = {k: f"s3cr3t-{k}-{secrets.token_hex(8)}" for k in full_vault()}
    planted["vault_side_token"] = planted["vault_core_token"]            # a duplicate
    planted["vault_core_tokn"] = "s3cr3t-typo-value"                     # an unknown name
    planted["vault_old_token"] = "s3cr3t-retired-value"                  # a retired name
    planted["vault_box_tokens"] = ["BOX_A_REFRESH_TOKEN=s3cr3t-a", "s3cr3t-no-name"]
    planted["vault_extra_api_token"] = "s3cr3t"                          # too short to pass
    for f in sc.check(cat, planted):
        assert "s3cr3t" not in f.key and "s3cr3t" not in f.text, f


def test_describe_gives_one_line_per_finding(sc, cat):
    findings = sc.check(cat, full_vault() | {"vault_core_tokn": "x" * 48})
    line = sc.describe(next(f for f in findings if f.level == "fail"))
    assert line.startswith("vault_core_tokn: ") and "\n" not in line


# ── the check, against a rendered .env (on the server) ────────────────

def test_env_mode_uses_the_names_services_see(sc, cat):
    env = {"CORE_TOKEN": secrets.token_hex(24), "SIDE_TOKEN": "", "TZ": "UTC", "POSTGRES_HOST": "postgres"}
    findings = sc.check(cat, env, by="env")
    keys = {f.key for f in findings}
    assert "CORE_TOKEN" in levels(findings, "ok") and "SIDE_TOKEN" in levels(findings, "warn")
    assert "JOIN_KEY" not in keys, "a deploy-only key isn't in .env"
    assert "BOX_*_REFRESH_TOKEN" not in keys, "per-mailbox tokens live in intake-sources.env"
    assert "TZ" not in keys and "POSTGRES_HOST" not in keys, ".env holds settings too; they aren't unknown secrets"
