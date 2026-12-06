"""H0: the deploy renders the research runner's housekeeper scope from
settings. The runner rejects the whole file on an unknown key or allow
value, so the template must produce exactly what it accepts: a dry run
unless settings turn it off. Rendered with Ansible itself, as the deploy
does."""
import json
import pathlib
import shutil
import subprocess

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
TEMPLATE = ROOT / "ansible" / "roles" / "scheff_layout" / "templates" / "housekeeper.json.j2"
COMPOSE = ROOT / "compose" / "docker-compose.yml"

needs_ansible = pytest.mark.skipif(shutil.which("ansible-playbook") is None, reason="ansible-playbook not installed")


def render(tmp_path, **settings):
    out = tmp_path / "housekeeper.json"
    play = tmp_path / "render.yml"
    play.write_text(
        "- hosts: localhost\n  gather_facts: false\n  tasks:\n"
        f"    - ansible.builtin.template:\n        src: {TEMPLATE}\n        dest: {out}\n")
    cmd = ["ansible-playbook", "-i", "localhost,", "-c", "local", str(play)]
    if settings:
        cmd += ["-e", json.dumps(settings)]
    r = subprocess.run(cmd, capture_output=True, text=True, cwd=tmp_path,
                       env={"PATH": "/usr/bin:/bin:" + str(pathlib.Path(shutil.which("ansible-playbook")).parent),
                            "ANSIBLE_NOCOLOR": "1", "HOME": str(tmp_path)})
    assert r.returncode == 0, r.stdout + r.stderr
    return json.loads(out.read_text())


@needs_ansible
def test_dry_run_by_default_with_the_runner_schema(tmp_path):
    s = render(tmp_path)
    assert s["dry_run"] is True
    assert set(s) == {"dry_run", "every_hours", "allow", "state", "findings"}
    assert set(s["allow"]) == {"state", "04_Projects/*/research"}
    assert s["state"] == {"max_age_days": 14}
    assert set(s["findings"]) == {"after_days", "delete_irrelevant", "fold_noted"}
    assert s["every_hours"] == 24


@needs_ansible
def test_settings_turn_the_dry_run_off(tmp_path):
    assert render(tmp_path, scheff_runner_housekeeper_dry_run=False)["dry_run"] is False
    assert render(tmp_path, scheff_runner_housekeeper_state_days=30)["state"]["max_age_days"] == 30


def test_the_runner_gets_it_read_only():
    assert "../data/runner-config/housekeeper.json:/config/housekeeper.json:ro" in COMPOSE.read_text()
