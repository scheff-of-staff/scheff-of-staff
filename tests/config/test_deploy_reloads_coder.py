"""The deploy restarts the coding service when it changed its settings.

The service reads data/coder-config/coder.json (the allowlist, the
limits) once, when it starts. Until 2026-12-11 a deploy rendered a new
coder.json and left the running service on the old one: a repository
just added showed in the dashboard's form (which reads the list from
.env) and the service refused it as not in the allowlist. `make
coding-up` didn't help either: compose leaves a running container alone
when only a mounted file changed.

Now the deploy runs `make coding-reload` when it changed coder.json:
the service alone is restarted, and only if it is running (a stopped
one reads the file at the next coding-up). The sandbox and the proxy
are left alone.
"""
from __future__ import annotations

import pathlib
import re

import yaml

RENDER = "Render the coding agent's settings"


def _tasks(repo_root: pathlib.Path) -> list[dict]:
    return yaml.safe_load((repo_root / "ansible/roles/scheff_layout/tasks/main.yml").read_text())


def _cmd(task: dict) -> str:
    c = task.get("ansible.builtin.command") or {}
    return c.get("cmd", "") if isinstance(c, dict) else str(c)


def test_the_render_is_registered(repo_root: pathlib.Path) -> None:
    render = next(t for t in _tasks(repo_root) if t.get("name") == RENDER)
    assert render.get("register") == "scheff_layout_coder_config"


def test_the_deploy_reloads_the_service_when_the_settings_changed(repo_root: pathlib.Path) -> None:
    tasks = _tasks(repo_root)
    names = [t.get("name", "") for t in tasks]
    reload = [i for i, t in enumerate(tasks) if _cmd(t) == "make coding-reload"]
    assert len(reload) == 1, "one task runs make coding-reload"
    i = reload[0]
    task = tasks[i]
    assert task["ansible.builtin.command"]["chdir"] == "{{ scheff_root }}"
    when = str(task.get("when"))
    assert "scheff_layout_start_stack" in when, "skipped when the deploy doesn't start the stack"
    assert "scheff_layout_coder_config is changed" in when, "only when this deploy changed coder.json"
    assert i > names.index(RENDER) and i > names.index("Sync repo subdirectories to host"), "after the file and the Makefile"
    assert i > names.index("Start scheff-stack systemd unit"), "after the stack is up"
    assert "restarted" in str(task.get("changed_when")), "a change only when the service was restarted"
    assert not task.get("no_log") and not task.get("ignore_errors"), "a failed restart must stop the deploy, visibly"


def test_coding_reload_restarts_only_a_running_service(repo_root: pathlib.Path) -> None:
    make = (repo_root / "Makefile").read_text()
    m = re.search(r"\ncoding-reload:\n((?:\t[^\n]*\n)+)", make)
    assert m, "a coding-reload target"
    recipe = m.group(1)
    assert "--profile coding restart scheff-coder" in recipe, "the service by name: not the sandbox, not the proxy"
    assert "scheff-coder-sandbox" not in recipe and "scheff-coder-egress" not in recipe
    assert "status=running" in recipe, "a stopped service stays stopped"
    assert "restarted" in recipe, "says so when it restarted (the deploy's changed_when)"
    server_only = re.search(r"^SERVER_ONLY\s*:=\s*((?:.*\\\n)*.*)$", make, re.M).group(1).replace("\\\n", " ").split()
    phony = re.search(r"^\.PHONY:\s*((?:.*\\\n)*.*)$", make, re.M).group(1).replace("\\\n", " ").split()
    assert "coding-reload" in server_only, "it acts on the stack: server only"
    assert "coding-reload" in phony
    assert re.search(r'@echo "  make coding-reload\s', make), "make help lists it"
    readme = (repo_root / "README.md").read_text()
    assert "| `make coding-reload` |" in readme, "README's make table lists it"
