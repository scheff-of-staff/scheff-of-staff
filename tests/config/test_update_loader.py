"""update.sh finds the live copy of a workflow without a webhook.

By exact name first. Older installs carry the names from before the
"Scheff " prefix (live "Research Publish" for the file's "Scheff Research
Publish"), so when no name matches, a single live workflow with the same
node structure is taken instead and renamed to the file's name on apply.
When nothing matches, the error lists the live workflows without a
webhook, so the operator can see whether it was never imported.

Runs update.sh's node script against a fake n8n API (fetch replaced in a
preload), so nothing here touches the network or docker.
"""
import copy
import json
import pathlib
import re
import shutil
import subprocess

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
UPDATE = ROOT / "workflows" / "_loader" / "update.sh"
WORKFLOW = ROOT / "workflows" / "research_publish.json"

pytestmark = pytest.mark.skipif(shutil.which("node") is None, reason="node not installed")

FAKE_FETCH = r"""
const fs = require("fs");
const store = JSON.parse(fs.readFileSync(process.env.FAKE_STORE, "utf8"));
const log = [];
process.on("exit", () => fs.writeFileSync(process.env.FAKE_LOG, JSON.stringify(log)));
const reply = (status, body) => ({ ok: status < 300, status, json: async () => body, text: async () => JSON.stringify(body) });
globalThis.fetch = async (url, opts = {}) => {
  const method = opts.method || "GET";
  const path = url.replace("http://127.0.0.1:5678/api/v1", "");
  const body = opts.body ? JSON.parse(opts.body) : undefined;
  log.push({ method, path, body });
  if (method === "GET" && path.startsWith("/workflows?")) return reply(200, { data: store, nextCursor: null });
  const m = path.match(/^\/workflows\/([^/]+)(\/(activate|deactivate))?$/);
  const w = m && store.find((x) => x.id === m[1]);
  if (!w) return reply(404, { message: "not found" });
  if (m[3]) { w.active = m[3] === "activate"; return reply(200, w); }
  if (method === "PUT") { Object.assign(w, body); return reply(200, w); }
  return reply(200, w);
};
"""


def node_script() -> str:
    text = UPDATE.read_text()
    m = re.search(r"node -e '\n(.*?)\n' < \"\$f\"", text, re.S)
    assert m, "update.sh's node script not found"
    return m.group(1)


def live_copy(wid: str, name: str, active: bool = True) -> dict:
    w = copy.deepcopy(json.loads(WORKFLOW.read_text()))
    w.update(id=wid, name=name, active=active)
    for n in w["nodes"]:
        n["id"] = wid + "-" + n["name"]
    return w


def run(tmp_path, store, check=False):
    (tmp_path / "store.json").write_text(json.dumps(store))
    (tmp_path / "fake.js").write_text(FAKE_FETCH)
    res = subprocess.run(
        ["node", "-r", str(tmp_path / "fake.js"), "-e", node_script()],
        input=WORKFLOW.read_text(), capture_output=True, text=True, timeout=30,
        env={"PATH": "/usr/bin:/bin:" + str(pathlib.Path(shutil.which("node")).parent),
             "N8N_KEY": "test", "CHECK": "1" if check else "0",
             "FAKE_STORE": str(tmp_path / "store.json"), "FAKE_LOG": str(tmp_path / "log.json")})
    log = json.loads((tmp_path / "log.json").read_text())
    return res.returncode, res.stdout + res.stderr, log


def puts(log):
    return [r for r in log if r["method"] == "PUT"]


def other_schedule(wid: str, name: str) -> dict:
    """A live workflow without a webhook and with a different node structure."""
    w = live_copy(wid, name)
    w["nodes"] = [n for n in w["nodes"] if n["type"] != "n8n-nodes-base.code"]
    w["connections"] = {}
    return w


def edited(w: dict) -> dict:
    """The live copy with one node's parameters changed, so there is something to update."""
    code = next(n for n in w["nodes"] if n["type"] == "n8n-nodes-base.code")
    code["parameters"] = dict(code["parameters"], jsCode="// old")
    return w


def test_exact_name_is_used_and_kept(tmp_path):
    rc, out, log = run(tmp_path, [edited(live_copy("A1", "Scheff Research Publish"))])
    assert rc == 0, out
    assert "found by node structure" not in out
    assert [p["body"]["name"] for p in puts(log)] == ["Scheff Research Publish"]


def test_old_name_is_found_by_structure_and_renamed(tmp_path):
    rc, out, log = run(tmp_path, [edited(live_copy("B1", "Research Publish")),
                                  other_schedule("C1", "Reading Schedule")])
    assert rc == 0, out
    assert "found by node structure" in out and "Research Publish (B1)" in out
    [put] = puts(log)
    assert put["path"] == "/workflows/B1"
    assert put["body"]["name"] == "Scheff Research Publish"
    assert "✓ updated: Scheff Research Publish (active)" in out


def test_old_name_found_by_structure_up_to_date_is_still_renamed(tmp_path):
    rc, out, log = run(tmp_path, [live_copy("B1", "Research Publish")])
    assert rc == 0, out
    assert [p["body"]["name"] for p in puts(log)] == ["Scheff Research Publish"]


def test_check_reports_the_rename_and_changes_nothing(tmp_path):
    rc, out, log = run(tmp_path, [edited(live_copy("B1", "Research Publish"))], check=True)
    assert rc == 0, out
    assert "would rename to Scheff Research Publish" in out
    assert puts(log) == []
    assert not any(r["path"].endswith("activate") for r in log)


def test_two_structure_matches_are_refused(tmp_path):
    rc, out, log = run(tmp_path, [live_copy("B1", "Research Publish"),
                                  live_copy("B2", "Research Publish copy", active=False)])
    assert rc == 1
    assert "B1" in out and "B2" in out and "retire the extra copy" in out
    assert puts(log) == []


def test_no_match_lists_live_workflows_without_a_webhook(tmp_path):
    other = other_schedule("C1", "Reading Schedule")
    hook = {"id": "D1", "name": "Capture", "active": True, "connections": {},
            "nodes": [{"name": "Webhook", "type": "n8n-nodes-base.webhook", "parameters": {"path": "capture"}}]}
    rc, out, log = run(tmp_path, [other, hook])
    assert rc == 1
    assert "no live workflow with name Scheff Research Publish or its node structure" in out
    assert "Reading Schedule (C1, active)" in out
    assert "Capture (D1" not in out
    assert "import.sh" in out
    assert puts(log) == []
