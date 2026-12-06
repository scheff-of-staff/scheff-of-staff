"""The hub's side of scheff-secrets (S2b): the catalog as the JSON the
binary reads, and the one-time move of the vault's values into the
store, keyed by environment name."""
from __future__ import annotations

import importlib.util
import json
import pathlib
import subprocess
import sys

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]

CATALOG = '''
retired = ["vault_old_token"]

[settings.vault_scheff_user]
prompt = "Admin user"

[secrets.LITELLM_MASTER_KEY]
vault = "vault_litellm_master_key"
about = "Gateway key."
kind = "generated"
used_by = ["litellm", "n8n"]
required = "always"

[secrets.N8N_ENCRYPTION_KEY]
vault = "vault_n8n_encryption_key"
about = "n8n's credential key."
kind = "generated"
used_by = ["n8n"]
required = "always"
rotate = "never"

[secrets.OPENAI_API_KEY]
vault = "vault_openai_api_key"
about = "OpenAI."
kind = "entered"
prompt = "OpenAI key"
used_by = ["litellm"]
required = "optional"

[secrets."INTAKE_*_REFRESH_TOKEN"]
vault = "vault_intake_source_tokens"
about = "Extra mailboxes."
kind = "consent"
used_by = ["scheff-intake"]
required = "optional"
'''


@pytest.fixture(scope="module")
def sc():
    spec = importlib.util.spec_from_file_location("secrets_catalog_s2b", ROOT / "scripts" / "secrets_catalog.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["secrets_catalog_s2b"] = mod
    spec.loader.exec_module(mod)
    return mod


@pytest.fixture(scope="module")
def cat(sc):
    return sc.parse(CATALOG)


def test_json_has_what_the_binary_reads(sc, cat):
    doc = sc.to_json(cat)
    by = {s["name"]: s for s in doc["secrets"]}
    assert set(by) == {"LITELLM_MASTER_KEY", "N8N_ENCRYPTION_KEY", "OPENAI_API_KEY", "INTAKE_*_REFRESH_TOKEN"}
    m = by["LITELLM_MASTER_KEY"]
    assert m == {"name": "LITELLM_MASTER_KEY", "vault": "vault_litellm_master_key", "kind": "generated",
                 "used_by": ["litellm", "n8n"], "required": "always", "rotate": "simple",
                 "min_length": 16, "unused": ""}
    assert by["N8N_ENCRYPTION_KEY"]["rotate"] == "never"
    assert by["OPENAI_API_KEY"]["min_length"] == 1
    assert doc["retired"] == ["vault_old_token"]
    json.dumps(doc)  # serialisable


def test_import_values_keys_by_environment_name(sc, cat):
    vault = {
        "vault_scheff_user": "ops",                 # a setting, not a secret
        "vault_litellm_master_key": "m" * 48,
        "vault_n8n_encryption_key": "change-me",     # placeholder: skipped
        "vault_openai_api_key": "",                 # empty: skipped
        "vault_intake_source_tokens": ["INTAKE_SIDE_REFRESH_TOKEN=1//side", "INTAKE_WORK_REFRESH_TOKEN=1//work"],
        "vault_stray": "x" * 20,                    # not in the catalog: not imported
    }
    out = sc.import_values(cat, vault)
    assert out == {
        "LITELLM_MASTER_KEY": "m" * 48,
        "INTAKE_SIDE_REFRESH_TOKEN": "1//side",
        "INTAKE_WORK_REFRESH_TOKEN": "1//work",
    }


def test_import_values_refuses_a_bad_item_line(sc, cat):
    with pytest.raises(sc.CatalogError) as e:
        sc.import_values(cat, {"vault_intake_source_tokens": ["NOT_A_TOKEN_LINE"]})
    assert "INTAKE_*_REFRESH_TOKEN" in str(e.value) and "1//" not in str(e.value)


def test_import_values_refuses_an_item_named_like_its_own_secret(sc):
    cat = sc.parse(CATALOG + '''
[secrets.INTAKE_GMAIL_REFRESH_TOKEN]
vault = "vault_intake_gmail_refresh_token"
about = "The main mailbox."
kind = "consent"
used_by = ["scheff-intake"]
required = "optional"
''')
    vault = {"vault_intake_gmail_refresh_token": "1//main",
             "vault_intake_source_tokens": ["INTAKE_GMAIL_REFRESH_TOKEN=1//s3cr3t"]}
    with pytest.raises(sc.CatalogError) as e:
        sc.import_values(cat, vault)
    assert "INTAKE_GMAIL_REFRESH_TOKEN" in str(e.value) and "s3cr3t" not in str(e.value)


def test_cli_prints_the_catalog_json():
    out = subprocess.run([sys.executable, str(ROOT / "scripts" / "secrets_catalog.py"), "--json"],
                         capture_output=True, text=True, check=True).stdout
    doc = json.loads(out)
    names = {s["name"] for s in doc["secrets"]}
    assert "LITELLM_MASTER_KEY" in names and "OPENWEBUI_LITELLM_KEY" in names
