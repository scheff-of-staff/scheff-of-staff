"""Contracts 0.13: every model call carries usage labels. The n8n
workflows send them as a header on each gateway call, the dashboard's
search on its query embedding, and every value one of them, the writer
or the reader sends is one the contract's vocabulary lists."""
from __future__ import annotations

import json
import pathlib
import re

ROOT = pathlib.Path(__file__).resolve().parents[2]
TAG = re.compile(r"^[a-z][a-z0-9_-]{0,31}:[A-Za-z0-9._/-]{1,64}$")

# (workflow file, node name) -> the labels its gateway call sends.
HTTP_NODES = {
    ("capture.json", "Classify"): "service:orchestrator,kind:capture,stage:classify",
    ("capture.json", "Infer Project"): "service:orchestrator,kind:capture,stage:infer-project",
    ("gmail_summary.json", "Summarize"): "service:orchestrator,kind:mail,stage:summarize",
    ("morning_brief.json", "Generate Brief"): "service:orchestrator,kind:brief,stage:generate",
}
CODE_NODES = {
    ("vault_reindex.json", "Walk + Embed + Upsert"): "service:orchestrator,kind:search,stage:index",
}
DASHBOARD = "service:dashboard,kind:search,stage:query"
# What scheff-writer 0.8.0 and scheff-reader 0.9.0 send (their READMEs,
# "Usage labels").
WRITER = "service:writer,kind:writing,kind:voice,stage:transform,stage:chat,stage:extract,stage:voice-draft,stage:voice-select"
READER = "service:reader,kind:reading,stage:classify,stage:newsletter"


def _gateway_nodes():
    for path in sorted((ROOT / "workflows").glob("*.json")):
        wf = json.loads(path.read_text())
        for node in wf.get("nodes", []):
            if "litellm:4000" in json.dumps(node.get("parameters", {})):
                yield path.name, node


def test_every_workflow_gateway_call_is_labelled():
    seen = set()
    for name, node in _gateway_nodes():
        key = (name, node["name"])
        seen.add(key)
        params = node["parameters"]
        if node["type"] == "n8n-nodes-base.httpRequest":
            assert key in HTTP_NODES, f"{key} calls the gateway without usage labels"
            assert params.get("sendHeaders") is True, key
            headers = {h["name"]: h["value"] for h in params["headerParameters"]["parameters"]}
            assert headers.get("x-litellm-tags") == HTTP_NODES[key], key
            assert headers.get("Authorization", "").startswith("=Bearer "), f"{key} lost its key"
        else:
            assert key in CODE_NODES, f"{key} calls the gateway without usage labels"
            code = params["jsCode"]
            auth = re.search(r"const litellmAuth = \{(.*?)\};", code, re.S)
            assert auth, f"{key}: no litellmAuth headers"
            assert f"'x-litellm-tags': '{CODE_NODES[key]}'" in auth.group(1), key
            assert "Authorization: 'Bearer ' + $env.LITELLM_MASTER_KEY" in auth.group(1), f"{key} lost its key"
            assert "httpJSON('POST', LITELLM + '/embeddings', litellmAuth," in code, key
    want = set(HTTP_NODES) | set(CODE_NODES)
    assert seen == want, f"gateway calls not found: {sorted(want - seen)}"


def test_dashboard_search_labels_its_embedding():
    embed = (ROOT / "spa/llm/embed.go").read_text()
    assert f'"{DASHBOARD}"' in embed


def test_every_label_fits_the_shape_and_the_contract():
    contract = (ROOT / "docs/contracts.md").read_text()
    rows = {}
    for key in ("service", "kind", "stage"):
        m = re.search(r"^\| `" + key + r":` \| (.*) \|$", contract, re.M)
        assert m, f"contracts.md has no {key}: row"
        rows[key] = m.group(1)
    for header in [*HTTP_NODES.values(), *CODE_NODES.values(), DASHBOARD, WRITER, READER]:
        tags = header.split(",")
        assert len(tags) <= 16, header
        for tag in tags:
            assert TAG.match(tag), tag
            key, value = tag.split(":", 1)
            assert f"`{value}`" in rows[key], f"{tag} isn't in the contract's {key}: row"


def _default(compose: str, var: str) -> tuple[int, ...]:
    m = re.search(r"\$\{" + var + r":-(\d+)\.(\d+)\.(\d+)\}", compose)
    assert m, f"compose has no default for {var}"
    return tuple(int(x) for x in m.groups())


def test_the_writer_and_reader_images_label_their_calls():
    compose = (ROOT / "compose/docker-compose.yml").read_text()
    assert _default(compose, "WRITER_IMAGE_TAG") >= (0, 8, 0), "the writer labels its calls from 0.8.0"
    assert _default(compose, "READER_IMAGE_TAG") >= (0, 9, 0), "the reader labels its calls from 0.9.0"
    # Both pass their labels to forager, which takes them from 0.6.0 and
    # refuses a request with fields it doesn't know before that.
    assert _default(compose, "FORAGER_IMAGE_TAG") >= (0, 6, 0)
