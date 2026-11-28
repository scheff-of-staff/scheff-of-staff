"""07_Reading/ belongs to scheff-reader (P5a).

Since P5a no workflow writes the reading folder: capture's link branch
and the morning brief's links are saved through the reader's API
(POST /api/v1/saved with READER_API_TOKEN), which writes the files.
Workflows may still read it (the brief's reading picks, the reindex).
"""
from __future__ import annotations

import json
import pathlib
import re

import pytest

FS_WRITE = re.compile(r"\bfs\.(writeFileSync|appendFileSync|renameSync|unlinkSync|rmSync|mkdirSync|copyFileSync|writeFile|appendFile|rename|unlink)\b")


def _code_nodes(repo_root: pathlib.Path):
    for p in sorted((repo_root / "workflows").glob("*.json")):
        wf = json.loads(p.read_text())
        for n in wf.get("nodes", []):
            code = (n.get("parameters") or {}).get("jsCode")
            if code:
                yield p.name, n["name"], code


# Nodes that may refer to the reading folder at all; they only read it.
# Capture used to build a 07_Reading/saved path in one node and write it
# in the next, so a "writes in the same node" check alone would miss it.
READ_ONLY = {
    ("morning_brief.json", "Read Reading Saves"),  # the brief's reading picks
    ("vault_reindex.json", "Walk + Embed + Upsert"),  # search index
}


def test_only_read_only_nodes_refer_to_the_reading_folder(repo_root: pathlib.Path) -> None:
    offenders = [f"{wf}: {node}" for wf, node, code in _code_nodes(repo_root)
                 if "07_Reading" in code and (wf, node) not in READ_ONLY]
    assert not offenders, (
        f"workflow code refers to 07_Reading/ (scheff-reader owns it; save links through "
        f"POST /api/v1/saved): {offenders}. A node that only reads it can join READ_ONLY."
    )


def test_read_only_nodes_do_not_write(repo_root: pathlib.Path) -> None:
    for wf, node, code in _code_nodes(repo_root):
        if (wf, node) in READ_ONLY:
            assert not FS_WRITE.search(code), f"{wf}: {node} is listed read-only but writes files"


def test_no_workflow_writes_the_reading_folder(repo_root: pathlib.Path) -> None:
    offenders = [
        f"{wf}: {node}"
        for wf, node, code in _code_nodes(repo_root)
        if "07_Reading" in code and FS_WRITE.search(code)
    ]
    assert not offenders, f"workflow code writes near 07_Reading/ (the reader owns it): {offenders}"


def _node(repo_root: pathlib.Path, wf: str, name: str) -> str:
    data = json.loads((repo_root / "workflows" / wf).read_text())
    return next(n for n in data["nodes"] if n["name"] == name)["parameters"]["jsCode"]


@pytest.mark.parametrize("wf,node", [("capture.json", "Write Markdown"), ("morning_brief.json", "Persist Brief Links")])
def test_links_are_saved_through_the_reader(repo_root: pathlib.Path, wf: str, node: str) -> None:
    code = _node(repo_root, wf, node)
    assert "hostname: 'scheff-reader', port: 8446, path: '/api/v1/saved'" in code
    assert "$env.READER_API_TOKEN" in code
    assert "Authorization: 'Bearer ' + token" in code


def test_capture_falls_back_to_the_inbox(repo_root: pathlib.Path) -> None:
    """A captured link must never be lost: if the reader can't take it,
    the capture is written to 00_Inbox as a normal note."""
    code = _node(repo_root, "capture.json", "Write Markdown")
    assert "fs.writeFileSync(item.path, item.content)" in code
    assert "saved to the inbox instead" in code
    fmt = _node(repo_root, "capture.json", "Format Note")
    assert "routed_to: 'reading-saved', reading" in fmt
    assert "/vault/ScheffVault/00_Inbox/" in fmt
