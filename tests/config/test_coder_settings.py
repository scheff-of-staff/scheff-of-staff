"""The deploy renders the coding agent's settings (coder.json) from
settings.yml. The service refuses unknown keys (an empty allowlist
starts and refuses every proposal), so the template must produce exactly the keys it accepts, with the
service's own defaults, and carry the repositories through unchanged.
Rendered with Ansible itself, as the deploy does (docs/coding-agent.md)."""
import json
import pathlib
import shutil
import subprocess

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
TEMPLATE = ROOT / "ansible" / "roles" / "scheff_layout" / "templates" / "coder.json.j2"

# The keys the service's loader knows (scheff-coder internal/config); an
# unknown key is refused, so this list and the template move together.
KEYS = {"repos", "model", "default_budget_usd", "budget_ceiling_usd", "default_time_limit_min",
        "max_time_limit_min", "max_runs", "max_turns", "max_files_changed", "deny_paths"}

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
def test_defaults_match_the_service(tmp_path):
    s = render(tmp_path)
    assert set(s) == KEYS
    assert s["repos"] == [], "no repositories until settings name them; the service then refuses every proposal"
    assert s["model"] == "coding-best"
    assert (s["default_budget_usd"], s["budget_ceiling_usd"]) == (5, 10)
    assert (s["default_time_limit_min"], s["max_time_limit_min"]) == (60, 120)
    assert (s["max_runs"], s["max_turns"], s["max_files_changed"]) == (1, 200, 200)
    assert s["deny_paths"] == [".github/**", "*.pem", "*.key", ".env*"]


@needs_ansible
def test_settings_carry_through(tmp_path):
    repos = [{"name": "scheff-of-staff/scheff-reader", "base": "main", "check": ["make check"]},
             {"name": "scheff-of-staff/scheff-of-staff", "base": "main", "check": ["make test", "make pii-scan"]}]
    s = render(tmp_path, scheff_coder_repos=repos, scheff_coder_max_runs=2, scheff_coder_budget_ceiling_usd=20,
               scheff_coder_deny_paths=[".github/**", "*.pem"], scheff_coder_model="claude-best")
    assert s["repos"] == repos
    assert s["max_runs"] == 2 and s["budget_ceiling_usd"] == 20
    assert s["deny_paths"] == [".github/**", "*.pem"] and s["model"] == "claude-best"


# The thread's settings (scheff-coder 0.2.0). Rendered only when set, so
# an older image pinned in settings still starts (it refuses keys it
# doesn't know); the service's own defaults apply otherwise.
THREAD_KEYS = {"default_thread_budget_usd", "thread_budget_ceiling_usd", "max_auto_runs"}


@needs_ansible
def test_thread_settings_render_only_when_set(tmp_path):
    assert not set(render(tmp_path)) & THREAD_KEYS
    s = render(tmp_path, scheff_coder_default_thread_budget_usd=15, scheff_coder_thread_budget_ceiling_usd=40,
               scheff_coder_max_auto_runs=2)
    assert set(s) == KEYS | THREAD_KEYS
    assert (s["default_thread_budget_usd"], s["thread_budget_ceiling_usd"], s["max_auto_runs"]) == (15, 40, 2)


# New projects (scheff-coder 0.5.0): the organisation every new
# repository is created in. Rendered only when set, for the same reason;
# `make coder-maker-app` writes the setting.
PROJECT_KEYS = {"new_repo_owner"}


@needs_ansible
def test_new_repo_owner_renders_only_when_set(tmp_path):
    assert not set(render(tmp_path)) & PROJECT_KEYS
    s = render(tmp_path, scheff_coder_new_repo_owner="my-org")
    assert set(s) == KEYS | PROJECT_KEYS
    assert s["new_repo_owner"] == "my-org"
    text = TEMPLATE.read_text()
    assert '"new_repo_owner"' in text and "coder-maker-app" in text, "the header shows the operator the setting"
    sh = (ROOT / "scripts" / "backup.sh").read_text()
    assert "coder-service" in sh, "repos.json, the allowlist's second source, is in the backup"


def test_the_example_settings_name_the_keys():
    """The template's header shows the operator how to set the allowlist."""
    text = TEMPLATE.read_text()
    assert "scheff_coder_repos:" in text and "check:" in text
    for key in KEYS | THREAD_KEYS:
        assert f'"{key}"' in text, key


@needs_ansible
def test_an_allow_list_carries_through(tmp_path):
    """scheff-coder 0.1.2 takes repos[].allow: more commands the engine may
    run while it works. The template passes the repositories through, so
    the list reaches the service exactly as settings wrote it."""
    repos = [{"name": "scheff-of-staff/scheff-reader", "base": "main", "check": ["make check"],
              "allow": ["go test", "go build", "go vet"]}]
    s = render(tmp_path, scheff_coder_repos=repos)
    assert s["repos"] == repos
