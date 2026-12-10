"""Stopping a profile's containers names them.

2026-12-10: the runbook's way to stop the coding agent was
`docker compose ... --profile coding stop`. With no service names,
`stop` acts on every service compose can see: the profile's and every
service without a profile. Run on the server, it stopped Postgres,
LiteLLM, n8n, Open WebUI, qdrant and the dashboard along with the three
coding containers. `--profile` adds services; it doesn't narrow
`stop`/`down`/`restart` to them.

So `make coding-down` names the three containers, and no doc or Make
target tells you to stop, take down, kill, remove or restart a profile
without naming at least one service.
"""
from __future__ import annotations

import pathlib
import re
from typing import Any

CODING = ("scheff-coder", "scheff-coder-sandbox", "scheff-coder-egress")

# `--profile <name> <verb>` and what follows it on the line.
PROFILE_VERB = re.compile(r"--profile\s+\S+\s+(stop|down|restart|kill|rm)\b(?P<rest>[^`\n]*)")


def _targets(makefile: str) -> dict[str, str]:
    """target name -> its recipe text."""
    out: dict[str, str] = {}
    current = None
    for line in makefile.splitlines():
        m = re.match(r"^([A-Za-z0-9_-]+):", line)
        if m and not line.startswith("\t"):
            current = m.group(1)
            out.setdefault(current, "")
        elif current and line.startswith("\t"):
            out[current] += line + "\n"
        elif not line.strip():
            current = None
    return out


def _sources(repo_root: pathlib.Path) -> list[pathlib.Path]:
    files = [repo_root / "Makefile", repo_root / "README.md"]
    files += sorted((repo_root / "docs").rglob("*.md"))
    files += sorted((repo_root / "spa" / "templates").glob("*.html"))
    files += sorted((repo_root / "scripts").glob("*.sh"))
    files += sorted((repo_root / "scripts").glob("*.py"))
    files += sorted((repo_root / "ansible").rglob("*.yml"))
    return [f for f in files if f.is_file()]


def _named_services(rest: str, services: set[str]) -> list[str]:
    """The service names in what follows the verb, up to the end of the
    command (a shell separator ends it)."""
    command = re.split(r"&&|\|\||;|\||\)", rest, maxsplit=1)[0]
    return [w for w in command.split() if not w.startswith("-") and w in services]


def test_coding_down_stops_only_the_coding_containers(repo_root: pathlib.Path) -> None:
    mk = (repo_root / "Makefile").read_text()
    recipe = _targets(mk).get("coding-down")
    assert recipe, "make coding-down stops the coding agent"
    lines = [line.strip() for line in recipe.splitlines() if line.strip()]
    assert len(lines) == 1, "one compose command"
    words = lines[0].split()
    assert words[:4] == ["$(COMPOSE)", "--profile", "coding", "stop"], "stop, not down: the containers stay for coding-up"
    assert sorted(words[4:]) == sorted(CODING), "the three coding containers, named, and nothing else"


def test_coding_down_is_listed(repo_root: pathlib.Path) -> None:
    mk = (repo_root / "Makefile").read_text()
    server_only = re.search(r"^SERVER_ONLY\s*:=\s*((?:.*\\\n)*.*)$", mk, re.M).group(1).replace("\\\n", " ").split()
    phony = re.search(r"^\.PHONY:\s*((?:.*\\\n)*.*)$", mk, re.M).group(1).replace("\\\n", " ").split()
    assert "coding-down" in server_only, "it acts on the stack: server only"
    assert "coding-down" in phony
    assert re.search(r'@echo "  make coding-down\s', mk), "make help lists it"
    readme = (repo_root / "README.md").read_text()
    assert "| `make coding-down` |" in readme, "README's make table lists it"


def test_the_docs_stop_the_coder_with_the_target(repo_root: pathlib.Path) -> None:
    runbook = (repo_root / "docs" / "runbook.md").read_text()
    coder = next(line for line in runbook.splitlines() if "make coding-up" in line and "How to start/stop" in line)
    assert "make coding-down" in coder
    ops = (repo_root / "docs" / "operations.md").read_text()
    assert "make coding-down" in ops, "taking every repository off ends with make coding-down"


def test_no_profile_stop_without_services(repo_root: pathlib.Path, compose_doc: dict[str, Any]) -> None:
    services = set(compose_doc["services"])
    bare = []
    for path in _sources(repo_root):
        for n, line in enumerate(path.read_text().splitlines(), 1):
            for m in PROFILE_VERB.finditer(line):
                if not _named_services(m.group("rest"), services):
                    bare.append(f"{path.relative_to(repo_root)}:{n}: {m.group(0).strip()}")
    assert not bare, "stops the whole stack, not the profile; name the services:\n" + "\n".join(bare)


def test_the_check_catches_the_bare_form() -> None:
    services = {"scheff-writer", *CODING}
    bad = "docker compose -f compose/docker-compose.yml --env-file .env --profile coding stop`. Upgrade"
    good = "stop with `docker compose ... --profile writer stop scheff-writer`."
    chained = "--profile coding stop && make up"
    m = PROFILE_VERB.search(bad)
    assert m and not _named_services(m.group("rest"), services)
    m = PROFILE_VERB.search(good)
    assert m and _named_services(m.group("rest"), services) == ["scheff-writer"]
    m = PROFILE_VERB.search(chained)
    assert m and not _named_services(m.group("rest"), services), "a name after && belongs to another command"
