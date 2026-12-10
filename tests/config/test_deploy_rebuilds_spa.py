"""The deploy rebuilds and recreates the dashboard (SPA) itself.

The SPA is the one service built on the server from synced source
(spa/, no registry image), and its settings come from .env and
secrets.env, which the deploy renders. Until 2026-12-10 a deploy synced
the new source and left the old container running until someone ran
`make build-spa` by hand, so a dashboard change looked deployed and
wasn't. Now the deploy runs it: compose rebuilds from cache (a no-op
when spa/ didn't change) and recreates the container only when the
image or its settings changed.
"""
from __future__ import annotations

import pathlib

import yaml


def _tasks(repo_root: pathlib.Path) -> list[dict]:
    return yaml.safe_load((repo_root / "ansible/roles/scheff_layout/tasks/main.yml").read_text())


def _cmd(task: dict) -> str:
    c = task.get("ansible.builtin.command") or {}
    return c.get("cmd", "") if isinstance(c, dict) else str(c)


def test_the_deploy_rebuilds_the_spa_after_the_stack_starts(repo_root: pathlib.Path) -> None:
    tasks = _tasks(repo_root)
    names = [t.get("name", "") for t in tasks]
    spa = [i for i, t in enumerate(tasks) if _cmd(t) == "make build-spa"]
    assert len(spa) == 1, "one task runs make build-spa"
    i = spa[0]
    task = tasks[i]
    assert task["ansible.builtin.command"]["chdir"] == "{{ scheff_root }}"
    assert "scheff_layout_start_stack" in str(task.get("when")), "skipped when the deploy doesn't start the stack"
    assert i > names.index("Start scheff-stack systemd unit"), "after the stack is up"
    assert i > names.index("Sync repo subdirectories to host") and i > names.index("Render .env (settings)")
    assert i > names.index("Install scheff-secrets and keep a copy of the store"), "after secrets.env is rendered"
    assert not task.get("no_log") and not task.get("ignore_errors"), "a failed build must stop the deploy, visibly"


def test_it_reports_a_change_only_when_the_container_was_replaced(repo_root: pathlib.Path) -> None:
    task = next(t for t in _tasks(repo_root) if _cmd(t) == "make build-spa")
    changed_when = str(task["changed_when"])
    assert "scheff-spa" in changed_when and "Started" in changed_when
    assert "Running" not in changed_when, "compose says Running when it left the container alone"


def test_build_spa_is_a_server_target(repo_root: pathlib.Path) -> None:
    make = (repo_root / "Makefile").read_text()
    assert "\nbuild-spa:\n\t$(COMPOSE) build spa\n\t$(COMPOSE) up -d spa\n" in make
    server_only = next(line for line in make.splitlines() if line.startswith("SERVER_ONLY :="))
    assert " build-spa " in server_only
