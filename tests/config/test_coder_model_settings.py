"""A coding task's model and effort (scheff-coder 0.4.0): the settings
name the models a task may be switched to and a new task's effort. Like
the thread's settings they render only when set, so an older image pinned
in settings still starts; the service's defaults apply otherwise (the one
model, the engine's own effort)."""
import json
import pathlib
import shutil
import subprocess

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
TEMPLATE = ROOT / "ansible" / "roles" / "scheff_layout" / "templates" / "coder.json.j2"
KEYS = {"repos", "model", "default_budget_usd", "budget_ceiling_usd", "default_time_limit_min",
        "max_time_limit_min", "max_runs", "max_turns", "max_files_changed", "deny_paths"}
MODEL_KEYS = {"models", "effort"}

needs_ansible = pytest.mark.skipif(shutil.which("ansible-playbook") is None, reason="ansible-playbook not installed")


def render(tmp_path, **settings):
    out = tmp_path / "coder.json"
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
def test_models_and_effort_render_only_when_set(tmp_path):
    assert not set(render(tmp_path)) & MODEL_KEYS
    s = render(tmp_path, scheff_coder_models=["coding-best", "coding-fast"], scheff_coder_effort="high")
    assert set(s) == KEYS | MODEL_KEYS
    assert s["models"] == ["coding-best", "coding-fast"] and s["effort"] == "high"


def test_the_template_names_the_model_keys():
    text = TEMPLATE.read_text()
    for key in MODEL_KEYS:
        assert f'"{key}"' in text, key
    assert "scheff_coder_models" in text and "scheff_coder_effort" in text


def test_the_documented_models_are_gateway_aliases():
    """The example in the template names aliases the gateway has."""
    import yaml
    cfg = yaml.safe_load((ROOT / "config/litellm/config.yaml").read_text())
    names = {m["model_name"] for m in cfg["model_list"]}
    assert {"coding-best", "coding-fast"} <= names
