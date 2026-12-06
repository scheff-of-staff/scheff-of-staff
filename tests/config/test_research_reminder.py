"""R4: research waiting on the operator's answers gets an Inbox capture,
at once when it pauses and then once a day until it's answered.

Runs the research_publish workflow's Code node under node against a
temporary vault, with a fixed clock. Without OPENWEBUI_API_KEY the node
stops after the notify step, so nothing here touches the network.
"""
import json
import pathlib
import shutil
import subprocess

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]
WORKFLOW = ROOT / "workflows" / "research_publish.json"

pytestmark = pytest.mark.skipif(shutil.which("node") is None, reason="node not installed")

HARNESS = r"""
const RealDate = Date;
const NOW = new RealDate(process.env.FAKE_NOW).getTime();
class FakeDate extends RealDate {
  constructor(...a) { if (a.length === 0) { super(NOW); } else { super(...a); } }
  static now() { return NOW; }
}
globalThis.Date = FakeDate;
const $env = {};
(async () => {
  const out = await (async () => { %s })();
  process.stdout.write(JSON.stringify(out));
})().catch(e => { console.error(e); process.exit(1); });
"""


def run_node(vault: pathlib.Path, now: str):
    code = next(n for n in json.loads(WORKFLOW.read_text())["nodes"]
                if n["type"] == "n8n-nodes-base.code")["parameters"]["jsCode"]
    assert "'/vault/ScheffVault'" in code
    code = code.replace("'/vault/ScheffVault'", json.dumps(str(vault)))
    script = vault.parent / "run.js"
    script.write_text(HARNESS % code)
    res = subprocess.run(["node", str(script)], capture_output=True, text=True,
                         env={"PATH": "/usr/bin:/bin:" + str(pathlib.Path(shutil.which("node")).parent),
                              "FAKE_NOW": now, "TZ": "UTC"}, timeout=30)
    assert res.returncode == 0, res.stderr
    return json.loads(res.stdout)[0]["json"]


def project(vault, slug, fm, title="Deep dive"):
    p = vault / "04_Projects" / f"{slug}.md"
    p.parent.mkdir(parents=True, exist_ok=True)
    p.write_text("---\n" + fm + "\n---\n\n# " + title + "\n\nBody.\n\n## Log\n")
    return p


def captures(vault):
    d = vault / "00_Inbox"
    return sorted(d.glob("*.md")) if d.exists() else []


@pytest.fixture
def vault(tmp_path):
    v = tmp_path / "ScheffVault"
    v.mkdir()
    return v


AWAITING = ("type: project\nkind: research\nstatus: active\nresearch_status: awaiting-input\n"
            "questions_open: 2\nawaiting_since: 2026-12-06T10:00:00Z")


def test_a_pause_is_captured_at_once_and_links_the_questions(vault):
    p = project(vault, "deep-dive", AWAITING)
    run_node(vault, "2026-12-06T10:05:00Z")
    caps = captures(vault)
    assert len(caps) == 1
    text = caps[0].read_text()
    assert 'title: "Research has questions: Deep dive"' in text
    assert "/questions#q-deep-dive" in text
    assert 'project_resolved: "deep-dive"' in text
    assert "2 question" in text
    fm = p.read_text().split("---")[1]
    assert "awaiting_reminded_at: 2026-12-06T10:05:00" in fm
    assert "notified_status" not in fm


def test_then_once_a_day(vault):
    project(vault, "deep-dive", AWAITING)
    run_node(vault, "2026-12-06T10:05:00Z")
    run_node(vault, "2026-12-06T10:15:00Z")
    run_node(vault, "2026-12-07T09:00:00Z")
    assert len(captures(vault)) == 1
    run_node(vault, "2026-12-07T10:06:00Z")
    caps = captures(vault)
    assert len(caps) == 2
    assert "waiting since" in caps[-1].read_text()


def test_a_second_pause_is_captured_without_waiting_a_day(vault):
    p = project(vault, "deep-dive", AWAITING)
    run_node(vault, "2026-12-06T10:05:00Z")
    # Answered, resumed, then paused again an hour later.
    p.write_text(p.read_text().replace("awaiting_since: 2026-12-06T10:00:00Z", "awaiting_since: 2026-12-06T11:00:00Z"))
    run_node(vault, "2026-12-06T11:05:00Z")
    assert len(captures(vault)) == 2


def test_nothing_for_projects_not_waiting(vault):
    for st in ["requested", "researching", "validating"]:
        project(vault, "p-" + st, AWAITING.replace("awaiting-input", st))
    project(vault, "plain", "type: project\nstatus: active")
    out = run_node(vault, "2026-12-06T10:05:00Z")
    assert captures(vault) == []
    assert out["notified"] == []


def test_outcome_notices_still_work(vault):
    project(vault, "deep-dive", "type: project\nkind: research\nstatus: done\nresearch_status: done\n"
            "findings_count: 4\nsources_count: 3")
    out = run_node(vault, "2026-12-06T10:05:00Z")
    assert out["notified"] == [{"slug": "deep-dive", "status": "done"}]
    assert 'title: "Research ready: Deep dive"' in captures(vault)[0].read_text()
