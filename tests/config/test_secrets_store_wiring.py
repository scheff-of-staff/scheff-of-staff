"""The deploy installs a pinned scheff-secrets release after checking
its checksum, and the make targets and backups use the store (S2b)."""
from __future__ import annotations

import pathlib
import re
import shutil
import subprocess

import pytest
import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]


def defaults():
    return yaml.safe_load((ROOT / "ansible/roles/scheff_layout/defaults/main.yml").read_text())


def test_release_is_pinned_with_a_checksum_per_platform():
    d = defaults()
    assert re.fullmatch(r"\d+\.\d+\.\d+", d["scheff_secrets_version"])
    sums = d["scheff_secrets_sha256"]
    assert set(sums) == {"amd64", "arm64"}
    for arch, s in sums.items():
        assert re.fullmatch(r"[0-9a-f]{64}", s), arch


def test_install_task_checks_the_checksum():
    tasks = (ROOT / "ansible/roles/scheff_layout/tasks/secrets_store.yml").read_text()
    assert "checksum: \"sha256:{{ scheff_secrets_sha256[" in tasks
    assert "releases/download/v{{ scheff_secrets_version }}" in tasks
    assert "/usr/local/bin/scheff-secrets" in tasks


def test_make_targets_exist_and_are_server_only():
    mk = (ROOT / "Makefile").read_text()
    server_only = mk.split("SERVER_ONLY :=", 1)[1].split("\n\n", 1)[0]
    for t in ["secrets", "secrets-set", "secrets-generate", "secrets-render", "secrets-init", "secrets-recover"]:
        assert re.search(rf"^{t}:", mk, re.M), t
        assert re.search(rf"(?<![\w-]){t}(?![\w-])", server_only), f"{t} isn't server-only"
    assert re.search(r"^secrets-import:", mk, re.M)
    assert "secrets-import" not in server_only, "secrets-import runs on the controller"


def test_backup_copies_the_encrypted_store():
    sh = (ROOT / "scripts/backup.sh").read_text()
    assert "secrets/store.age" in sh and "recovery.pub" in sh
    assert "server-key.cred" not in sh, "the server key must never be backed up"


def test_import_playbook_never_logs_values():
    pb = (ROOT / "ansible/secrets-import.yml").read_text()
    assert "scheff_secrets_import" in pb and "no_log: true" in pb


def test_controller_copy_is_gitignored():
    assert "/secrets-backup/" in (ROOT / ".gitignore").read_text()


@pytest.mark.skipif(shutil.which("ansible-playbook") is None, reason="ansible-playbook not installed")
def test_import_playbook_parses():
    r = subprocess.run(["ansible-playbook", "-i", "localhost,", "--syntax-check", str(ROOT / "ansible/secrets-import.yml")],
                       capture_output=True, text=True, cwd=ROOT,
                       env={"ANSIBLE_FILTER_PLUGINS": str(ROOT / "ansible/filter_plugins"), "PATH": "/usr/bin:/bin:"
                            + str(pathlib.Path(shutil.which("ansible-playbook")).parent), "ANSIBLE_NOCOLOR": "1"})
    assert r.returncode == 0, r.stdout + r.stderr
