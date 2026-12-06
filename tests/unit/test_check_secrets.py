"""scripts/check_secrets.py: every key in the secrets catalog
(config/secrets.toml), checked against the vault (--vault, on the
controller) or the rendered .env (--env, on the server). A name the
catalog doesn't know fails, as it stops the deploy. Names only, never
values."""
from __future__ import annotations

import importlib.util
import io
import pathlib
import sys

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]


@pytest.fixture(scope="module")
def cs():
    spec = importlib.util.spec_from_file_location("check_secrets", ROOT / "scripts" / "check_secrets.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


@pytest.fixture
def ansible_dir(tmp_path: pathlib.Path) -> pathlib.Path:
    a = tmp_path / "ansible"
    (a / "roles/x/templates").mkdir(parents=True)
    (a / "group_vars/control_plane").mkdir(parents=True)
    (a / "roles/x/templates/env.j2").write_text(
        "A={{ vault_used_one }}\nB={{ vault_used_two | default('') }}\nC={{ vault_typo_target | default('') }}\n"
    )
    (a / "roles/x/tasks.yml").write_text("when: vault_used_in_task is defined\n")
    # Declarations, not uses: the vault itself and its example.
    (a / "group_vars/control_plane/vault.yml").write_text("$ANSIBLE_VAULT;1.1;AES256\n6162\n")
    (a / "group_vars/control_plane/vault.yml.example").write_text("vault_old_key: change-me\n")
    return a


def test_example_and_vault_files_are_not_uses(cs, ansible_dir):
    refs = cs.ansible_refs(ansible_dir)
    assert "vault_old_key" not in refs


CATALOG = """
retired = ["vault_old_key"]

[secrets.USED_ONE]
vault = "vault_used_one"
about = "A required token."
kind = "generated"
used_by = ["n8n"]
required = "always"

[secrets.USED_TWO]
vault = "vault_used_two"
about = "An optional key."
kind = "entered"
prompt = "Used two"
used_by = ["n8n"]
required = "optional"
"""


@pytest.fixture
def catalog_file(tmp_path: pathlib.Path) -> pathlib.Path:
    p = tmp_path / "secrets.toml"
    p.write_text(CATALOG)
    return p


def run(cs, monkeypatch, capsys, args, stdin=""):
    monkeypatch.setattr(sys, "argv", ["check_secrets.py", *args])
    monkeypatch.setattr(sys, "stdin", io.StringIO(stdin))
    code = cs.main()
    return code, capsys.readouterr().out


def test_main_reports_names_never_values(cs, catalog_file, monkeypatch, capsys):
    text = ('vault_used_one: s3cr3t-value-one-0123456789\nvault_old_key: "s3cr3t-old"\n'
            "vault_typo_targt: s3cr3t-typo\n")
    _, out = run(cs, monkeypatch, capsys, ["--vault", "--catalog", str(catalog_file)], text)
    assert "vault_typo_targt" in out and "not in the catalog" in out
    assert "vault_old_key" in out and "retired" in out
    assert "vault_used_two" in out, "every catalog key is listed, set or not"
    assert "s3cr3t" not in out


def test_unknown_keys_fail_the_check(cs, catalog_file, monkeypatch, capsys):
    # The deploy stops on a name the catalog doesn't know, so the check does too.
    full = "vault_used_one: " + "a" * 48 + "\nvault_used_two: \"\"\n"
    code_clean, _ = run(cs, monkeypatch, capsys, ["--vault", "--catalog", str(catalog_file)], full)
    code_extra, out = run(cs, monkeypatch, capsys, ["--vault", "--catalog", str(catalog_file)], full + "vault_used_onee: x\n")
    assert code_clean == 0 and code_extra == 1
    assert "vault_used_onee" in out


def test_env_mode_reads_the_rendered_env(cs, catalog_file, monkeypatch, capsys, tmp_path):
    env = tmp_path / ".env"
    env.write_text("TZ=UTC\nUSED_ONE=change-me\nUSED_TWO=\n")
    code, out = run(cs, monkeypatch, capsys, ["--env", str(env), "--catalog", str(catalog_file)])
    assert code == 1 and "USED_ONE" in out and "change-me" not in out
    assert "TZ" not in out, ".env holds settings too"


def test_a_broken_catalog_is_reported_not_a_traceback(cs, monkeypatch, capsys, tmp_path):
    broken = tmp_path / "secrets.toml"
    broken.write_text('[secrets.X_TOKEN]\nkind = "typed"\n')
    code, out = run(cs, monkeypatch, capsys, ["--vault", "--catalog", str(broken)], "vault_x: y\n")
    assert code == 1 and out.startswith("✗ the catalog: ") and "X_TOKEN" in out


def test_every_secret_the_stack_reads_is_used(cs):
    """No dead entries in the catalog. Since S2c the deploy names no
    secret: secrets.env carries every one the stack reads, so each must
    be used by a compose service or by a script on the server (scripts/,
    workflows/_loader/), unless the catalog says why it's kept unused.
    (Before S2c: every key had to be named under ansible/, which
    rendered them into .env.) Deploy-only entries are asked for at
    deploy time and aren't in secrets.env."""
    compose = (ROOT / "compose" / "docker-compose.yml").read_text()
    server = "".join(p.read_text() for p in sorted((ROOT / "scripts").glob("*.[ps][yh]"))
                     + sorted((ROOT / "workflows" / "_loader").glob("*.sh")))
    for s in cs.catalog_mod.load().secrets.values():
        if not s.in_env or s.unused:
            continue
        assert "${" + s.name in compose or s.name in server, f"{s.name}: nothing on the server uses it"
