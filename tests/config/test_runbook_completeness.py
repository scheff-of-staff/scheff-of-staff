"""Runbook completeness contract (Sub-project H).

CONTRIBUTING.md ('Documenting a service') mandates every service document a fixed 9-field block.
The runbook lives in `docs/runbook.md`. These tests pin the contract:

  - No placeholder strings ("_Filled in during ..._") remain anywhere
    in the document.
  - Every service section listed below contains every required field
    name as a literal substring (so a future edit can't drop one).

The tests scan substrings rather than parsing Markdown structure on
purpose — the file is human-edited and the goal is "did this fact
appear at all?" rather than "is the layout exactly this shape?"
"""
from __future__ import annotations

import pathlib
import re

import pytest


REQUIRED_FIELDS = (
    "Purpose:",
    "Ports:",
    "Volumes:",
    "Environment variables:",
    "Secrets required:",
    "How to start/stop:",
    "How to back up:",
    "How to restore:",
    "Security considerations:",
)

SERVICE_SECTIONS = (
    "Postgres",
    "LiteLLM",
    "Open WebUI",
    "n8n",
    "Scheff SPA",
    "scheff-coder",
    "scheff-secrets (secrets store)",
    "Tailscale Serve",
)


@pytest.fixture(scope="module")
def runbook_text(repo_root: pathlib.Path) -> str:
    return (repo_root / "docs" / "runbook.md").read_text()


def test_runbook_has_no_placeholders(runbook_text: str) -> None:
    """No "_Filled in during ..._" stubs may remain.

    The template block at the top of the file is allowed (it's the
    documentation of the contract, not a placeholder for content).
    Anything else with that shape is a leftover stub.
    """
    placeholder_pattern = re.compile(r"_Filled in during [^_]+_")
    hits = placeholder_pattern.findall(runbook_text)
    assert not hits, (
        f"runbook.md still contains placeholder stub(s): {hits}. "
        "Every section must be filled in or the contract is incomplete."
    )


def _section_body(text: str, heading: str) -> str:
    """Return the body of a "## <heading>" section, up to the next "## "."""
    pattern = re.compile(
        rf"^## {re.escape(heading)}\s*$(.*?)(?=^## |\Z)",
        re.MULTILINE | re.DOTALL,
    )
    match = pattern.search(text)
    assert match is not None, f"runbook has no '## {heading}' section"
    return match.group(1)


@pytest.mark.parametrize("service", SERVICE_SECTIONS)
def test_service_section_has_all_required_fields(
    runbook_text: str, service: str
) -> None:
    """Each service block must mention every CONTRIBUTING.md ('Documenting a service') field.

    We check field-label substrings ('Purpose:', 'Ports:', ...) inside
    the service's section. A missing label is the most common drift
    when a future edit re-flows a section.
    """
    body = _section_body(runbook_text, service)
    missing = [f for f in REQUIRED_FIELDS if f not in body]
    assert not missing, (
        f"runbook ## {service} is missing required CONTRIBUTING.md ('Documenting a service') "
        f"field(s): {missing}"
    )


def test_template_block_is_intact(runbook_text: str) -> None:
    """The template block at the top must still list all 9 fields.

    This is the in-document docs of the contract. If a future edit
    rewrites it, future maintainers lose the reference for what each
    service section must contain.
    """
    template_section = _section_body(runbook_text, "Service documentation template")
    missing = [f for f in REQUIRED_FIELDS if f not in template_section]
    assert not missing, (
        f"runbook template block is missing field(s): {missing}"
    )
