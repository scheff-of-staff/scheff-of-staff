"""Vault template (Sub-project E) shape contract.

Ansible's `scheff_layout` role copies `vault-template/ScheffVault/` to
the live host as the seed vault on first deploy. These tests pin the
shape of that seed so a future edit can't accidentally:

  - drop the README that explains the folder taxonomy,
  - leave a numbered folder empty without a .gitkeep (Ansible would
    silently skip the empty directory and the workflows would later
    write into a non-existent path),
  - ship a template with broken YAML front matter (Obsidian would
    render the malformed block as body text and fail to parse it).
"""
from __future__ import annotations

import pathlib

import pytest
import yaml


VAULT_NUMBERED_DIRS = (
    "00_Inbox",
    "01_Daily",
    "02_Tasks",
    "03_Writing",
    "04_Projects",
    "05_Briefs",
    "06_Reference",
    "99_Archive",
)

EXPECTED_TEMPLATES = (
    "daily.md",
    "capture.md",
    "task.md",
    "project.md",
    "writing.md",
    "reference.md",
    "meeting.md",
)


@pytest.fixture(scope="module")
def vault_root(repo_root: pathlib.Path) -> pathlib.Path:
    return repo_root / "vault-template" / "ScheffVault"


def test_vault_readme_exists_and_mentions_every_folder(
    vault_root: pathlib.Path,
) -> None:
    """The vault's root README must enumerate every numbered folder.

    This is the first thing the operator sees when he opens the vault in
    Obsidian, and it's the only place the taxonomy is documented in-
    vault. If a new folder is added without being mentioned here, future
    The operator will not know what goes in it.
    """
    readme = vault_root / "README.md"
    assert readme.is_file(), "vault-template/ScheffVault/README.md is missing"
    text = readme.read_text()
    missing = [d for d in VAULT_NUMBERED_DIRS if d not in text]
    assert not missing, (
        f"vault README does not mention numbered folder(s): {missing}. "
        "Every folder must appear so the operator knows its purpose."
    )


@pytest.mark.parametrize("folder", VAULT_NUMBERED_DIRS)
def test_numbered_folder_has_gitkeep(
    vault_root: pathlib.Path, folder: str
) -> None:
    """Every numbered folder needs a .gitkeep so it's actually committed.

    Ansible's copy module won't create directories that don't exist in
    the source tree. If .gitkeep is removed and the folder is otherwise
    empty, the runtime path the workflows write to never gets created
    and the first capture/summary/brief write fails.
    """
    keep = vault_root / folder / ".gitkeep"
    assert keep.is_file(), (
        f"vault-template/ScheffVault/{folder}/.gitkeep is missing. "
        "Without it, the empty folder isn't tracked by git and Ansible "
        "won't create it on the host, so workflow writes will fail."
    )


@pytest.mark.parametrize("template_filename", EXPECTED_TEMPLATES)
def test_template_has_valid_front_matter(
    vault_root: pathlib.Path, template_filename: str
) -> None:
    """Every _templates/*.md must open with a YAML front-matter block.

    Obsidian renders a malformed block as body text (silent failure).
    We require the file to start with `---\\n`, contain a closing
    `\\n---\\n`, and parse as a YAML mapping. The values are templates
    (placeholders like `{{date}}` and free-form strings) so we don't
    type-check them — we just confirm the block parses.
    """
    path = vault_root / "_templates" / template_filename
    assert path.is_file(), f"_templates/{template_filename} is missing"
    text = path.read_text()
    assert text.startswith("---\n"), (
        f"{template_filename} does not start with a YAML front-matter "
        "block ('---' line)"
    )
    # Split on the closing fence. We expect at least one closing fence.
    parts = text.split("\n---\n", 1)
    assert len(parts) == 2, (
        f"{template_filename} front-matter block is not closed by a "
        "'---' line on its own"
    )
    front_matter_text = parts[0][len("---\n"):]
    # Obsidian Templater placeholders ({{date}}, {{title}}, ...) are not
    # valid YAML values — replace each with a safe string before parsing
    # so we're testing the YAML structure, not the placeholder syntax.
    sanitized = front_matter_text
    for placeholder in ("{{date}}", "{{time}}", "{{title}}", "{{date:YYYY-MM-DD}}"):
        sanitized = sanitized.replace(placeholder, "placeholder")
    try:
        parsed = yaml.safe_load(sanitized)
    except yaml.YAMLError as e:
        pytest.fail(
            f"{template_filename} front matter is not valid YAML: {e}"
        )
    assert isinstance(parsed, dict), (
        f"{template_filename} front matter must parse as a mapping, "
        f"got {type(parsed).__name__}"
    )
