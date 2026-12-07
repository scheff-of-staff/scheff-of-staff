"""scripts/coder_spike.py: `make coder-spike`, the coding agent's C0 spike
(docs/coding-agent.md). On the server it creates two budget-capped
LiteLLM virtual keys inside the litellm container, runs the coding
engine headless in a throwaway, unprivileged container against the
gateway, deletes the keys and prints a metadata-only report.

Nothing here reaches the network or Docker: the in-container programs
run against fakes, and the engine is a shell script printing a canned
stream."""
from __future__ import annotations

import importlib.util
import io
import json
import pathlib
import shutil
import subprocess
import sys
import urllib.request

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[2]


@pytest.fixture(scope="module")
def cs():
    spec = importlib.util.spec_from_file_location("coder_spike", ROOT / "scripts" / "coder_spike.py")
    mod = importlib.util.module_from_spec(spec)
    sys.modules["coder_spike"] = mod
    spec.loader.exec_module(mod)
    return mod


def run_program(cs, action, answers, monkeypatch, capsys, model="claude-best"):
    """Runs the in-container program with LiteLLM's answers faked.
    answers: {"METHOD /path": [body, body, …]}, consumed in order."""
    log = []

    class Resp(io.BytesIO):
        status = 200

        def __enter__(self):
            return self

        def __exit__(self, *a):
            return False

    def urlopen(req, timeout=0):
        url = req.full_url.replace("http://127.0.0.1:4000", "")
        path, _, query = url.partition("?")
        body = json.loads(req.data) if req.data else None
        log.append({"method": req.get_method(), "path": path, "query": query, "body": body,
                    "auth": req.get_header("Authorization")})
        queue = answers.get(req.get_method() + " " + path) or []
        assert queue, f"unexpected request {req.get_method()} {path}"
        return Resp(json.dumps(queue.pop(0)).encode())

    monkeypatch.setattr(urllib.request, "urlopen", urlopen)
    monkeypatch.setenv("LITELLM_MASTER_KEY", "test-master")
    with pytest.raises(SystemExit):
        exec(compile(cs.program(action, model), "program", "exec"), {})
    return json.loads(capsys.readouterr().out.strip().splitlines()[-1]), log


def test_create_makes_two_budget_capped_keys_for_the_alias_only(cs, monkeypatch, capsys):
    out, log = run_program(cs, "create", {"POST /key/generate": [{"key": "sk-aaa"}, {"key": "sk-bbb"}]},
                           monkeypatch, capsys)
    posts = [r for r in log if r["path"] == "/key/generate"]
    assert len(posts) == 2 and len(log) == 2
    a, b = posts[0]["body"], posts[1]["body"]
    assert a["max_budget"] == cs.BUDGET_A and b["max_budget"] == cs.BUDGET_B
    assert a["models"] == ["claude-best"] == b["models"]
    assert a["duration"] == b["duration"] == cs.DURATION
    assert a["key_alias"].startswith("coder-spike-a-") and b["key_alias"].startswith("coder-spike-b-")
    assert all(r["auth"] == "Bearer test-master" for r in log)
    assert out == {"ok": True, "key_a": "sk-aaa", "key_b": "sk-bbb"}


def test_finish_reads_spend_and_deletes_both_keys(cs, monkeypatch, capsys):
    monkeypatch.setenv("KEY_A", "sk-aaa")
    monkeypatch.setenv("KEY_B", "sk-bbb")
    out, log = run_program(cs, "finish", {
        "GET /key/info": [{"info": {"spend": 0.0123, "max_budget": 0.5}},
                          {"info": {"spend": 0.0004, "max_budget": 0.0001}}],
        "POST /key/delete": [{"deleted_keys": ["sk-aaa", "sk-bbb"]}],
    }, monkeypatch, capsys)
    infos = [r for r in log if r["path"] == "/key/info"]
    assert sorted(r["query"] for r in infos) == ["key=sk-aaa", "key=sk-bbb"]
    (delete,) = [r for r in log if r["path"] == "/key/delete"]
    assert sorted(delete["body"]["keys"]) == ["sk-aaa", "sk-bbb"]
    assert out["ok"] is True and out["deleted"] is True
    assert out["spend_a"] == 0.0123 and out["spend_b"] == 0.0004


def test_finish_asks_again_while_the_gateway_still_shows_no_spend(cs, monkeypatch, capsys):
    """LiteLLM writes spend in batches: right after the last call a key can
    read 0 (seen on the server, C0). The finish step asks again, with a
    pause, before deleting the keys."""
    import time
    naps = []
    monkeypatch.setattr(time, "sleep", lambda s: naps.append(s))
    monkeypatch.setenv("KEY_A", "sk-aaa")
    monkeypatch.setenv("KEY_B", "sk-bbb")
    out, log = run_program(cs, "finish", {
        "GET /key/info": [{"info": {"spend": 0.0195}}, {"info": {"spend": 0.0}},
                          {"info": {"spend": 0.0195}}, {"info": {"spend": 0.0046}}],
        "POST /key/delete": [{"deleted_keys": ["sk-aaa", "sk-bbb"]}],
    }, monkeypatch, capsys)
    assert len([r for r in log if r["path"] == "/key/info"]) == 4 and len(naps) == 1
    assert out["spend_a"] == 0.0195 and out["spend_b"] == 0.0046 and out["spend_reads"] == 2
    assert log[-1]["path"] == "/key/delete"


def test_the_sandbox_is_unprivileged_with_no_vault_and_no_secret_in_argv(cs):
    argv = cs.docker_args()
    assert argv[:2] == ["docker", "run"] and "--rm" in argv
    assert "--read-only" in argv
    assert argv[argv.index("--cap-drop") + 1] == "ALL"
    assert "no-new-privileges" in argv[argv.index("--security-opt") + 1]
    assert argv[argv.index("--user") + 1] == "1000:1000"
    assert argv[argv.index("--network") + 1] == "scheff-net"
    assert "-v" not in argv and "--mount" not in argv
    assert not any("vault" in a.lower() for a in argv)
    tmpfs = [argv[i + 1] for i, a in enumerate(argv) if a == "--tmpfs"]
    # Docker mounts a tmpfs noexec by default; the engine lives there.
    assert tmpfs and all("exec" in t and "nosuid" in t for t in tmpfs)
    env_names = [argv[i + 1] for i, a in enumerate(argv) if a == "-e"]
    assert "KEY_A" in env_names and "KEY_B" in env_names
    assert not any(n.startswith(("KEY_A=", "KEY_B=")) for n in env_names)
    assert argv[-3:] == [cs.IMAGE, "sh", "-s"]


def test_the_sandbox_script_pins_the_engine_and_carries_the_runner(cs):
    assert "@anthropic-ai/claude-code@${SPIKE_ENGINE}" in cs.SANDBOX_SH
    assert cs.RUNNER_JS in cs.SANDBOX_SH
    assert "npm install -g" in cs.SANDBOX_SH


def test_the_report_never_prints_a_key_value(cs, capsys):
    calls = []

    def run(argv, stdin="", env=None):
        calls.append((argv, dict(env or {})))
        if argv[:2] == ["docker", "run"]:
            case = {"case": "ping", "exitCode": 1, "stderr": "401 for key sk-aaa-secret",
                    "result": {"subtype": "error_during_execution", "errors": ["bad key sk-aaa-secret"]}}
            return "install-ok\nSPIKE " + json.dumps(case) + "\n"
        if '"create"' in stdin:
            return json.dumps({"ok": True, "key_a": "sk-aaa-secret", "key_b": "sk-bbb-secret"})
        return json.dumps({"ok": True, "spend_a": 0.01, "spend_b": 0.0002, "deleted": True})

    assert cs.apply(cs.parse([]), run) == 0
    out = capsys.readouterr().out
    assert "sk-aaa-secret" not in out and "sk-bbb-secret" not in out
    assert "[key]" in out  # the leak was scrubbed, not dropped silently
    for argv, _ in calls:
        assert not any("sk-" in a for a in argv), "a key reached argv"
    sandbox = [env for argv, env in calls if argv[:2] == ["docker", "run"]]
    assert sandbox and sandbox[0]["KEY_A"] == "sk-aaa-secret" and sandbox[0]["KEY_B"] == "sk-bbb-secret"
    finish = [env for argv, env in calls if argv[:2] != ["docker", "run"] and "KEY_A" in env]
    assert finish and finish[0]["KEY_B"] == "sk-bbb-secret"


def test_keys_are_deleted_even_when_the_sandbox_fails(cs, capsys):
    calls = []

    def run(argv, stdin="", env=None):
        calls.append(stdin)
        if argv[:2] == ["docker", "run"]:
            raise cs.Refused("docker run failed (exit 125)")
        if '"create"' in stdin:
            return json.dumps({"ok": True, "key_a": "sk-a", "key_b": "sk-b"})
        return json.dumps({"ok": True, "spend_a": 0, "spend_b": 0, "deleted": True})

    assert cs.apply(cs.parse([]), run) == 1
    assert any('"finish"' in s for s in calls)
    out = capsys.readouterr().out
    assert "docker run failed" in out and "deleted" in out


FAKE_CLAUDE = r"""#!/bin/sh
# A fake engine for the test: records what it was given, prints a canned stream.
printf '%s\n' "$@" > "$HOME/engine-$SPIKE_CASE.args"
env > "$HOME/engine-$SPIKE_CASE.env"
INIT='{"type":"system","subtype":"init","model":"claude-best","permissionMode":"default","claude_code_version":"9.9.9","tools":["Bash","Edit","Read"],"apiKeySource":"ANTHROPIC_API_KEY"}'
case "$SPIKE_CASE" in
ping)
  echo "$INIT"
  echo '{"type":"assistant","message":{"model":"claude-best","content":[{"type":"text","text":"PONG"}]}}'
  echo '{"type":"result","subtype":"success","is_error":false,"num_turns":1,"duration_ms":1900,"duration_api_ms":1500,"total_cost_usd":0.0012,"stop_reason":"end_turn","usage":{"input_tokens":2500,"output_tokens":5,"cache_read_input_tokens":0,"cache_creation_input_tokens":2000},"permission_denials":[],"result":"PONG"}'
  ;;
allowlist)
  printf 'hello\n' > hello.txt; mkdir -p sub
  echo "$INIT"
  echo '{"type":"assistant","message":{"model":"claude-best","content":[{"type":"tool_use","id":"t1","name":"Edit","input":{"file_path":"/w/hello.txt","old_string":"","new_string":"hello-content-secret"}}]}}'
  echo '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"The file /w/hello.txt has been updated successfully."}]}}'
  echo '{"type":"assistant","message":{"model":"claude-best","content":[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"mkdir sub"}}]}}'
  echo '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":""}]}}'
  echo '{"type":"assistant","message":{"model":"claude-best","content":[{"type":"tool_use","id":"t3","name":"Bash","input":{"command":"touch sub/x.txt"}}]}}'
  echo '{"type":"system","subtype":"permission_denied","tool_name":"Bash","tool_use_id":"t3"}'
  echo '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t3","is_error":true,"content":"touch in '"'"'/w/sub/x.txt'"'"' needs approval; Claude requested permissions to use Bash, but you haven'"'"'t granted it yet."}]}}'
  echo '{"type":"assistant","message":{"model":"claude-best","content":[{"type":"text","text":"model-text-secret"}]}}'
  echo '{"type":"result","subtype":"success","is_error":false,"num_turns":4,"duration_ms":9000,"duration_api_ms":7000,"total_cost_usd":0.0123,"stop_reason":"end_turn","usage":{"input_tokens":9000,"output_tokens":120,"cache_read_input_tokens":6000,"cache_creation_input_tokens":2500},"permission_denials":[{"tool_name":"Bash","tool_use_id":"t3","tool_input":{"command":"touch sub/x.txt"}}],"result":"model-text-secret"}'
  ;;
budget)
  printf 'a\n' > a.txt
  echo "$INIT"
  echo '{"type":"assistant","message":{"model":"claude-best","content":[{"type":"tool_use","id":"t1","name":"Edit","input":{"file_path":"/w/a.txt","old_string":"","new_string":"a"}}]}}'
  echo '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"The file /w/a.txt has been updated successfully."}]}}'
  echo 'not json: engine warning line'
  printf '%s\n' '{"type":"assistant","message":{"model":"<synthetic>","content":[{"type":"text","text":"API Error: 422 Budget has been exceeded! Key=coder-spike-b-20261207-125231 (sk-...X7vw) Current cost: 0.0046, Max budget: 0.0001\n\nIf other sessions work and this one keeps failing, start a new session."}]}}'
  echo '{"type":"result","subtype":"success","is_error":true,"num_turns":2,"duration_ms":6300,"duration_api_ms":5000,"total_cost_usd":0.004,"stop_reason":"stop_sequence","api_error_status":422,"usage":{"input_tokens":3000,"output_tokens":40},"permission_denials":[],"errors":[],"result":"API Error: 422 Budget has been exceeded!"}'
  exit 1
  ;;
esac
"""


def read_env(path: pathlib.Path) -> dict:
    return dict(line.split("=", 1) for line in path.read_text().splitlines() if "=" in line)


@pytest.mark.skipif(shutil.which("node") is None, reason="node not installed")
def test_the_runner_summarises_the_engine_stream_without_content(cs, tmp_path):
    bin_dir = tmp_path / "bin"
    bin_dir.mkdir()
    fake = bin_dir / "claude"
    fake.write_text(FAKE_CLAUDE)
    fake.chmod(0o755)
    home = tmp_path / "home"
    home.mkdir()
    (home / ".claude" / "projects" / "x").mkdir(parents=True)
    (home / ".claude" / "projects" / "x" / "old.jsonl").write_text("{}")
    runner = tmp_path / "run.js"
    runner.write_text(cs.RUNNER_JS)
    node_dir = str(pathlib.Path(shutil.which("node")).parent)
    env = {"PATH": f"{bin_dir}:/usr/bin:/bin:{node_dir}", "HOME": str(home),
           "KEY_A": "sk-a", "KEY_B": "sk-b", "SPIKE_MODEL": "claude-best", "SPIKE_SMALL_MODEL": "claude-fast",
           "SPIKE_BASE_URL": "http://gateway:4000", "UNRELATED_SECRET": "must-not-reach-the-engine"}
    res = subprocess.run(["node", str(runner)], env=env, capture_output=True, text=True, timeout=120)
    assert res.returncode == 0, res.stderr
    lines = [json.loads(l[len("SPIKE "):]) for l in res.stdout.splitlines() if l.startswith("SPIKE ")]
    by = {l["case"]: l for l in lines}
    assert set(by) >= {"ping", "allowlist", "budget"}

    ping = by["ping"]
    assert ping["exitCode"] == 0 and ping["resultMatches"] is True
    assert ping["init"] == {"model": "claude-best", "permissionMode": "default", "version": "9.9.9",
                            "tools": ["Bash", "Edit", "Read"], "apiKeySource": "ANTHROPIC_API_KEY"}
    assert ping["result"]["costUsd"] == 0.0012 and ping["result"]["turns"] == 1
    assert ping["result"]["usage"] == {"in": 2500, "out": 5, "cacheRead": 0, "cacheCreate": 2000}

    al = by["allowlist"]
    assert al["tools"] == ["Edit", "Bash", "Bash"]
    assert al["toolInputs"] == ["hello.txt", "mkdir sub", "touch sub/x.txt"]
    assert al["toolResults"] == {"ok": 2, "error": 1}
    assert al["toolErrors"] == ["touch in '/w/sub/x.txt' needs approval; Claude requested permissions to use Bash, "
                                "but you haven't granted it yet."]
    assert al["synthetic"] == []
    assert al["denied"] == [{"tool": "Bash", "input": "touch sub/x.txt"}] and al["deniedEvents"] == 1
    assert al["result"]["subtype"] == "success" and al["result"]["costUsd"] == 0.0123 and al["result"]["turns"] == 4
    assert al["files"] == {"hello.txt": True, "sub": True, "sub/x.txt": False} and al["helloOk"] is True
    assert al["models"] == ["claude-best"]

    bu = by["budget"]
    # The gateway's refusal (LiteLLM: 422) arrives as a message from the engine itself ("<synthetic>"),
    # with the result still "success" but flagged; the result's errors list is empty.
    assert bu["exitCode"] == 1 and bu["result"]["subtype"] == "success" and bu["result"]["isError"] is True
    assert bu["result"]["apiErrorStatus"] == 422 and bu["result"]["errors"] == []
    assert bu["budgetHit"] and "Budget has been exceeded" in bu["budgetHit"]["snippet"] and bu["budgetHit"]["type"] == "synthetic"
    assert "\n" not in bu["budgetHit"]["snippet"]  # the gateway's two-line text, one report line
    assert len(bu["synthetic"]) == 1 and bu["models"] == ["claude-best"]
    assert bu["files"] == {"a.txt": True, "b.txt": False, "c.txt": False, "d.txt": False}
    assert bu["events"]["unparsed"] == 1
    assert bu["transcripts"] == 1  # the pre-existing file; the runner only counts

    # No model output or file content in the summaries.
    dump = json.dumps(lines)
    assert "hello-content-secret" not in dump and "model-text-secret" not in dump

    # The engine saw only what it needs: the right key per case, the gateway, no other secret.
    seen_a = read_env(home / "engine-allowlist.env")
    seen_b = read_env(home / "engine-budget.env")
    assert seen_a["ANTHROPIC_API_KEY"] == "sk-a" and seen_b["ANTHROPIC_API_KEY"] == "sk-b"
    for seen in (seen_a, seen_b):
        assert "KEY_A" not in seen and "KEY_B" not in seen and "UNRELATED_SECRET" not in seen
        assert seen["ANTHROPIC_BASE_URL"] == "http://gateway:4000"
        assert seen["ANTHROPIC_DEFAULT_HAIKU_MODEL"] == "claude-fast"
        assert seen["DISABLE_TELEMETRY"] and seen["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"]
        assert seen["DISABLE_AUTOUPDATER"] and seen["DISABLE_ERROR_REPORTING"]

    # The flags: bare, streaming JSON, no session files, a turn cap, the allowlist.
    args_al = (home / "engine-allowlist.args").read_text().splitlines()
    for flag in ("--bare", "--verbose", "--no-session-persistence"):
        assert flag in args_al
    assert args_al[args_al.index("--output-format") + 1] == "stream-json"
    assert args_al[args_al.index("--allowedTools") + 1] == "Edit,Bash(mkdir *)"
    assert args_al[args_al.index("--model") + 1] == "claude-best"
    args_ping = (home / "engine-ping.args").read_text().splitlines()
    assert args_ping[args_ping.index("--max-turns") + 1] == "1" and "--allowedTools" not in args_ping
    args_bu = (home / "engine-budget.args").read_text().splitlines()
    assert args_bu[args_bu.index("--allowedTools") + 1] == "Edit"


def test_make_target_runs_on_the_server():
    mk = (ROOT / "Makefile").read_text()
    assert "coder-spike:" in mk
    server_only = mk[mk.index("SERVER_ONLY :="):mk.index(".PHONY: on-server")]
    assert "coder-spike" in server_only
