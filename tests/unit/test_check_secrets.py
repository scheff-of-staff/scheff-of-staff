"""scripts/check_secrets.py --vault: keys the vault holds that nothing in
ansible/ uses (safe to delete), and keys ansible/ uses that the vault
lacks (a typo'd name renders empty). Names only, never values."""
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


def test_usage_finds_unused_and_missing(cs, ansible_dir):
    keys = {"vault_used_one", "vault_used_two", "vault_used_in_task", "vault_old_key", "vault_typo_targt", "not_a_vault_key"}
    unused, missing = cs.vault_usage(keys, cs.ansible_refs(ansible_dir))
    assert unused == ["vault_old_key", "vault_typo_targt"]
    assert missing == ["vault_typo_target"]


def test_example_and_vault_files_are_not_uses(cs, ansible_dir):
    refs = cs.ansible_refs(ansible_dir)
    assert "vault_old_key" not in refs


def run_vault(cs, monkeypatch, capsys, text, ansible_dir):
    monkeypatch.setattr(sys, "argv", ["check_secrets.py", "--vault", "--refs", str(ansible_dir)])
    monkeypatch.setattr(sys, "stdin", io.StringIO(text))
    code = cs.main()
    return code, capsys.readouterr().out


def test_main_reports_names_never_values(cs, ansible_dir, monkeypatch, capsys):
    text = "vault_used_one: s3cr3t-value-one\nvault_old_key: \"s3cr3t-old\"\nvault_typo_targt: s3cr3t-typo\n"
    _, out = run_vault(cs, monkeypatch, capsys, text, ansible_dir)
    assert "unused vault keys" in out and "vault_old_key" in out and "vault_typo_targt" in out
    assert "not in the vault" in out and "vault_typo_target" in out
    assert "s3cr3t" not in out


def test_unused_keys_do_not_fail_the_check(cs, ansible_dir, monkeypatch, capsys):
    # Informational: deleting a key is the operator's call.
    full = "".join(f"{v}: {'x' * 20}\n" for _, v, _ in cs.KEYS)
    code_clean, _ = run_vault(cs, monkeypatch, capsys, full, ansible_dir)
    code_extra, out = run_vault(cs, monkeypatch, capsys, full + "vault_old_key: x\n", ansible_dir)
    assert code_extra == code_clean
    assert "vault_old_key" in out


def test_real_repo_refs_cover_current_keys(cs):
    """Every key env.j2 renders counts as used in the real ansible/."""
    refs = cs.ansible_refs(ROOT / "ansible")
    for _, vault_key, _ in cs.KEYS:
        assert vault_key in refs, vault_key
