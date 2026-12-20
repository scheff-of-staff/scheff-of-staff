"""The text check's model (scheff-coder 0.5.0): the settings may name
the gateway alias POST /validate asks to read a brief or a guide. Like
the other newer settings it renders only when set, so an older image
pinned in settings still starts; unset, the service follows the engine's
small model (coding-fast)."""
import json
import pathlib
import shutil
import subprocess

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
TEMPLATE = ROOT / "ansible" / "roles" / "scheff_layout" / "templates" / "coder.json.j2"
CHECK_KEYS = {"check_model"}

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
def test_check_model_renders_only_when_set(tmp_path):
    assert not set(render(tmp_path)) & CHECK_KEYS, "unset, the service's default applies"
    s = render(tmp_path, scheff_coder_check_model="coding-fast")
    assert s["check_model"] == "coding-fast"


def test_the_template_names_the_check_model():
    text = TEMPLATE.read_text()
    assert '"check_model"' in text and "scheff_coder_check_model" in text, "the header shows the operator the setting"
    assert "{%- if scheff_coder_check_model is defined %}" in text, "an older image pinned in settings must still start"


def test_the_documented_check_model_is_a_gateway_alias():
    import yaml
    cfg = yaml.safe_load((ROOT / "config/litellm/config.yaml").read_text())
    names = {m["model_name"] for m in cfg["model_list"]}
    assert "coding-fast" in names
