"""scheff-intake wiring (P4d).

Mail intake moved out of n8n into scheff-intake (sibling repo): its own
read-only Gmail credential, routing each labelled message to the
capture webhook, the research-create webhook or scheff-reader. These
tests pin the security-relevant parts of that wiring, and carry the
read-only-Gmail guarantees the retired capture_email tests enforced
over to every workflow that still talks to Gmail.
"""
from __future__ import annotations

import json
import re
import pathlib
from typing import Any

import pytest

# Retired by Gmail label in retire.sh (their n8n names had been edited).
RETIRED = ("capture_email.json", "research_intake.json", "reading_email.json")


@pytest.fixture(scope="module")
def intake(compose_doc: dict[str, Any]) -> dict[str, Any]:
    svc = compose_doc["services"].get("scheff-intake")
    assert svc, "compose has no scheff-intake service"
    return svc


def _env(svc: dict[str, Any]) -> dict[str, str]:
    env = svc.get("environment") or {}
    if isinstance(env, list):
        return dict(e.split("=", 1) for e in env)
    return {k: str(v) for k, v in env.items()}


def test_intake_is_internal_only(intake: dict[str, Any]) -> None:
    """Only n8n's schedule calls intake, over the compose network: no
    host port, so not even Tailscale Serve can reach it."""
    assert not intake.get("ports"), "scheff-intake must not publish a port"
    assert intake.get("profiles") == ["intake"]
    assert str(intake.get("user")) == "1000:1000"
    assert intake.get("mem_limit")


def test_intake_destinations_are_internal(intake: dict[str, Any]) -> None:
    env = _env(intake)
    assert env["INTAKE_CAPTURE_URL"] == "http://n8n:5678/webhook/capture"
    assert env["INTAKE_RESEARCH_URL"] == "http://n8n:5678/webhook/research-create"
    assert env["INTAKE_NEWSLETTER_URL"] == "http://scheff-reader:8446/api/v1/newsletter"
    assert env["INTAKE_CAPTURE_TOKEN"] == "${N8N_CAPTURE_WEBHOOK_TOKEN}"
    assert env["INTAKE_RESEARCH_TOKEN"] == "${N8N_RESEARCH_CREATE_WEBHOOK_TOKEN}"
    assert env["INTAKE_NEWSLETTER_TOKEN"] == "${READER_INTAKE_TOKEN}"


def test_gmail_credential_only_in_intake(compose_doc: dict[str, Any]) -> None:
    """Intake's Gmail credential is its own: no other container sees it."""
    for name, svc in compose_doc["services"].items():
        keys = [k for k in _env(svc) if k.startswith("INTAKE_GMAIL_")]
        if name == "scheff-intake":
            assert sorted(keys) == ["INTAKE_GMAIL_CLIENT_ID", "INTAKE_GMAIL_CLIENT_SECRET", "INTAKE_GMAIL_REFRESH_TOKEN"]
        else:
            assert not keys, f"{name} gets intake's Gmail credential: {keys}"


def test_reader_and_n8n_tokens(compose_doc: dict[str, Any]) -> None:
    services = compose_doc["services"]
    assert "READER_INTAKE_TOKEN" in _env(services["scheff-reader"])
    assert "INTAKE_API_TOKEN" in _env(services["n8n"])


def test_retired_workflows_are_gone_and_retired(repo_root: pathlib.Path) -> None:
    retire = (repo_root / "workflows" / "_loader" / "retire.sh").read_text()
    for filename in RETIRED:
        assert not (repo_root / "workflows" / filename).exists(), f"{filename} should be retired"
    # Names can be edited in the n8n UI (two of these had been), so the
    # retired Gmail labels are matched by what a workflow searches.
    for label in ("Scheff/Capture", "Scheff/Research", "Scheff/Reading"):
        assert label in retire.split("RETIRED_GMAIL_LABELS=", 1)[1].splitlines()[0], f"retire.sh does not retire Gmail label {label}"
    # Searching a label is the token `label:X`; excluding it (`-label:X`,
    # gmail_summary skipping intake's mail) is not polling it. retire.sh
    # compares whole tokens the same way, so an exclusion doesn't retire.
    for wf in (repo_root / "workflows").glob("*.json"):
        tokens = set(re.split(r'[\s&+"]+', wf.read_text()))
        for label in ("Scheff/Capture", "Scheff/Research", "Scheff/Reading"):
            assert "label:" + label not in tokens and "q=label:" + label not in tokens, f"{wf.name} polls {label}, which only scheff-intake may"
    assert "-label:Scheff/Capture" in (repo_root / "workflows" / "gmail_summary.json").read_text()
    assert "t === \"label:\" + l" in retire, "retire.sh must match whole tokens, or a -label: exclusion retires gmail_summary"


def test_intake_schedule(repo_root: pathlib.Path) -> None:
    wf = json.loads((repo_root / "workflows" / "intake_schedule.json").read_text())
    assert wf["name"] == "Intake Schedule"
    assert wf.get("active") is False, "imported inactive; intake-switch activates it after the adopt pass"
    blob = json.dumps(wf)
    assert "scheff-intake" in blob and "/api/v1/poll" in blob and "INTAKE_API_TOKEN" in blob
    trigger = next(n for n in wf["nodes"] if n["type"] == "n8n-nodes-base.scheduleTrigger")
    assert trigger["parameters"]["rule"]["interval"] == [{"field": "minutes", "minutesInterval": 5}]
    # Every 5 minutes: keep successful runs out of n8n's execution store.
    assert wf["settings"]["saveDataSuccessExecution"] == "none"


def _workflows(repo_root: pathlib.Path):
    for p in sorted((repo_root / "workflows").glob("*.json")):
        yield p.name, json.loads(p.read_text())


def test_no_workflow_uses_the_gmail_node(repo_root: pathlib.Path) -> None:
    """The Gmail node's gmailOAuth2 credential carries broad scopes
    (modify, send, labels); Gmail is reached only through HTTP Request
    + googleOAuth2Api pinned to gmail.readonly (gmail_summary)."""
    for name, wf in _workflows(repo_root):
        for n in wf.get("nodes", []):
            assert n.get("type") != "n8n-nodes-base.gmail", f"{name}: Gmail node {n.get('name')}"
            assert "gmailOAuth2" not in (n.get("credentials") or {}), f"{name}: gmailOAuth2 credential"


def test_gmail_requests_are_get_only(repo_root: pathlib.Path) -> None:
    """No workflow writes to Gmail (no send, label, archive, mark-read)."""
    for name, wf in _workflows(repo_root):
        for n in wf.get("nodes", []):
            params = n.get("parameters") or {}
            if n.get("type") == "n8n-nodes-base.httpRequest" and "gmail.googleapis.com" in str(params.get("url", "")):
                assert str(params.get("method", "GET")).upper() == "GET", f"{name}: {n.get('name')} is not a GET"


def _code(repo_root: pathlib.Path, wf: str, node: str) -> str:
    data = json.loads((repo_root / "workflows" / wf).read_text())
    return next(n for n in data["nodes"] if n["name"] == node)["parameters"]


def test_research_create_records_email_provenance(repo_root: pathlib.Path) -> None:
    """P5b: a request from intake keeps where it came from, validated."""
    code = _code(repo_root, "research_create.json", "Validate + Create Project")["jsCode"]
    assert "['spa', 'openwebui', 'email']" in code
    assert "/^[A-Za-z0-9_-]{1,128}$/.test(emailId)" in code
    assert "'source: research-intake', 'source_email_id: ' + yamlEscape(emailId), 'source_email_from: ' + yamlEscape(emailFrom)" in code
    assert "replace(/[\\r\\n]+/g, ' ')" in code, "the sender must be folded to one line"


def test_brief_addresses_the_profile_user(repo_root: pathlib.Path) -> None:
    """P5b: the brief reads name/pronouns from the user's profile, falls
    back to neutral wording, and never guesses pronouns."""
    rc = _code(repo_root, "morning_brief.json", "Read Contacts")["jsCode"]
    assert "06_Reference/profile.md" in rc
    assert "const POSSESSIVE = { he: 'his', she: 'her', they: 'their' };" in rc
    assert rc.count("operator } }];") == 2, "both returns carry the profile"
    body = _code(repo_root, "morning_brief.json", "Generate Brief")["jsonBody"]
    assert "$json.operator" in body and "\"the operator's\"" in body


def test_gmail_summary_skips_intake_mail(intake: dict[str, Any], repo_root: pathlib.Path) -> None:
    """Mail carrying an intake label (sent to +capture, +research,
    +reading) is handled by intake, not correspondence: the Gmail
    summary must leave it out, or the brief asks the operator to reply
    to their own captures. Every route's label is excluded, in the same
    unquoted form intake searches with."""
    labels = [r.split("=", 1)[0] for r in _env(intake)["INTAKE_ROUTES"].split(";") if r]
    assert labels, "no intake routes"
    wf = json.loads((repo_root / "workflows" / "gmail_summary.json").read_text())
    node = next(n for n in wf["nodes"] if n["name"] == "List Gmail Messages")
    q = next(p["value"] for p in node["parameters"]["queryParameters"]["parameters"] if p["name"] == "q")
    for label in labels:
        assert f"-label:{label.replace(' ', '-')}" in q, f"gmail_summary still reads {label} mail"


def test_intake_reads_per_mailbox_tokens_from_its_own_env_file(compose_doc: dict[str, Any]) -> None:
    """Extra mailboxes' refresh tokens arrive through an optional env
    file (rendered from the vault by the deploy) that only intake gets,
    so the public compose file never names an operator's mailboxes."""
    services = compose_doc["services"]
    files = services["scheff-intake"].get("env_file") or []
    paths = [(f["path"] if isinstance(f, dict) else f) for f in files]
    assert any(p.endswith("intake-sources.env") for p in paths), paths
    for f in files:
        if isinstance(f, dict) and str(f.get("path", "")).endswith("intake-sources.env"):
            assert f.get("required") is False, "the file must be optional (no extra mailboxes is normal)"
    for name, svc in services.items():
        if name == "scheff-intake":
            continue
        other = [(f["path"] if isinstance(f, dict) else f) for f in (svc.get("env_file") or [])]
        assert not any(p.endswith("intake-sources.env") for p in other), f"{name} gets intake's mailbox tokens"


def test_intake_sources_file_is_optional(intake: dict[str, Any]) -> None:
    """The sources file lives in intake's own data folder (/data, already
    mounted); the setting is empty unless the deploy copied one."""
    assert _env(intake)["INTAKE_SOURCES_FILE"] == "${INTAKE_SOURCES_FILE:-}"


def test_intake_source_tokens_come_from_the_store(repo_root: pathlib.Path) -> None:
    """Since S2c the extra mailboxes' tokens are values in the secrets
    store (INTAKE_<NAME>_REFRESH_TOKEN), and the deploy's render writes
    them into intake-sources.env, intake's own env file. The vault
    template that wrote it before is gone."""
    assert not (repo_root / "ansible/roles/scheff_layout/templates/intake-sources.env.j2").exists()
    tasks = (repo_root / "ansible/roles/scheff_layout/tasks/secrets_store.yml").read_text()
    assert "-many-out" in tasks and "intake-sources.env" in tasks
    assert "vault_intake_source_tokens" not in (repo_root / "ansible/roles/scheff_layout/tasks/main.yml").read_text()
    assert ".intake-sources.json" in (repo_root / ".gitignore").read_text()
