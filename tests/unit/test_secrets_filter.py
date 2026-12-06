"""ansible/filter_plugins/scheff_secrets.py: the deploy's secrets check
(site.yml). It reads the vault's values in process, runs the catalog
check and hands Ansible messages that name keys, never values."""
from __future__ import annotations

import importlib.util
import pathlib
import secrets
import shutil
import subprocess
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
def check():
    mod = _load("scheff_secrets_filter", ROOT / "ansible" / "filter_plugins" / "scheff_secrets.py")
    return mod.FilterModule().filters()["scheff_secrets_check"]


@pytest.fixture(scope="module")
def catalog():
    return _load("secrets_catalog", ROOT / "scripts" / "secrets_catalog.py").load()


class HostVars(dict):
    """Like hostvars[host]: a name it doesn't hold raises KeyError."""


def a_good_vault(catalog) -> HostVars:
    hv = HostVars({s: "x" for s in catalog.settings})
    for s in catalog.secrets.values():
        hv[s.vault] = None if s.many else secrets.token_hex(24)
    return hv


def test_a_good_vault_passes(check, catalog):
    hv = a_good_vault(catalog)
    result = check(sorted(hv), hv)
    assert result["fail"] == [], result["fail"]


def test_a_misspelled_name_stops_the_deploy_without_its_value(check, catalog):
    hv = a_good_vault(catalog)
    hv["vault_intake_api_tokn"] = "s3cr3t-" + secrets.token_hex(12)
    hv["vault_runner_token"] = "change-me"
    result = check(sorted(hv), hv)
    text = " ".join(result["fail"] + result["warn"])
    assert any(m.startswith("vault_intake_api_tokn: ") for m in result["fail"])
    assert any(m.startswith("vault_runner_token: ") for m in result["fail"])
    assert "s3cr3t" not in text and "change-me" not in text


def test_names_listed_but_not_readable_count_as_missing(check, catalog):
    hv = a_good_vault(catalog)
    names = sorted(hv)
    del hv["vault_runner_token"]
    assert any(m.startswith("vault_runner_token: ") for m in check(names, hv)["fail"])


@pytest.mark.skipif(shutil.which("ansible-playbook") is None, reason="ansible-playbook not installed")
@pytest.mark.parametrize("extra, ok", [({}, True), ({"vault_intake_api_tokn": "s3cr3t-typo-value"}, False)])
def test_the_deploy_task_runs_the_check(catalog, tmp_path, extra, ok):
    """The tasks file site.yml imports, run by Ansible on this machine."""
    hv = a_good_vault(catalog) | extra
    (tmp_path / "group_vars" / "all").mkdir(parents=True)
    lines = []
    for k, v in hv.items():
        lines.append(f"{k}:" if v is None else f'{k}: "{v}"')
    (tmp_path / "group_vars" / "all" / "vault.yml").write_text("\n".join(lines) + "\n")
    (tmp_path / "hosts").write_text("localhost ansible_connection=local\n")
    (tmp_path / "play.yml").write_text(
        "- hosts: localhost\n  gather_facts: false\n  tasks:\n"
        f"    - ansible.builtin.import_tasks: {ROOT / 'ansible' / 'tasks' / 'secrets_check.yml'}\n"
    )
    env = {"ANSIBLE_FILTER_PLUGINS": str(ROOT / "ansible" / "filter_plugins"), "ANSIBLE_NOCOLOR": "1",
           "PATH": "/usr/bin:/bin:" + str(pathlib.Path(shutil.which("ansible-playbook")).parent)}
    r = subprocess.run(["ansible-playbook", "-i", str(tmp_path / "hosts"), str(tmp_path / "play.yml")],
                       capture_output=True, text=True, env=env, cwd=tmp_path)
    out = r.stdout + r.stderr
    assert (r.returncode == 0) is ok, out
    assert "s3cr3t" not in out
    if not ok:
        assert "vault_intake_api_tokn" in out


# --- scheff_secrets_import (S2b: make secrets-import) -------------------

@pytest.fixture(scope="module")
def import_filter():
    mod = _load("scheff_secrets_filter", ROOT / "ansible" / "filter_plugins" / "scheff_secrets.py")
    return mod.FilterModule().filters()["scheff_secrets_import"]


def test_import_hands_over_values_by_environment_name(import_filter, catalog):
    import json
    hv = a_good_vault(catalog)
    hv["vault_intake_source_tokens"] = ["INTAKE_WORK_REFRESH_TOKEN=" + "r" * 40]
    out = json.loads(import_filter(sorted(hv), hv))
    runner = next(s for s in catalog.secrets.values() if s.vault == "vault_runner_token")
    assert out[runner.name] == hv["vault_runner_token"]
    assert out["INTAKE_WORK_REFRESH_TOKEN"] == "r" * 40
    assert not any(k.startswith("vault_") for k in out), "keys are environment names"
    assert not set(out) & set(catalog.settings), "settings stay in the vault"


def test_import_error_names_the_key_not_the_value(import_filter, catalog):
    hv = a_good_vault(catalog)
    hv["vault_intake_source_tokens"] = ["not a line s3cr3t-" + secrets.token_hex(8)]
    with pytest.raises(ValueError) as e:
        import_filter(sorted(hv), hv)
    assert "vault_intake_source_tokens" in str(e.value)
    assert "s3cr3t" not in str(e.value)
