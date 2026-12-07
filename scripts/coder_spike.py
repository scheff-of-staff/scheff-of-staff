#!/usr/bin/env python3
"""make coder-spike [ARGS=…]: C0 for the coding agent (docs/coding-agent.md).

Checks, against this install's LiteLLM and a throwaway container, the
things the design leans on:

- the engine (Claude Code) runs headless through the gateway with a
  virtual key, and its streamed JSON carries cost and turn counts;
- a tool outside its allowlist is denied without a prompt, and the
  denial is visible in the stream;
- a key at its budget is refused by the gateway, visibly.

Three runs: "ping" (one turn), "allowlist" (Edit allowed, Bash only for
mkdir; the engine is told to create a file, mkdir and then touch),
"budget" (a key with a 0.0001 USD budget, asked for four files). Spends
a few cents.

The engine runs in its bare mode: no hooks or CLAUDE.md from anywhere,
no plugins, credentials strictly from the environment, and a fixed tool
set of Bash, Edit and Read (no Write: a new file is an Edit with an
empty old string; no web tools, no sub-agents).

What runs where:

1. Inside the litellm container, where the master key is: two virtual
   keys, A (0.50 USD) and B (0.0001 USD), for the coding alias only,
   expiring in two hours.
2. docker run --rm: a node image on the stack network, read-only root,
   tmpfs home, uid 1000, no capabilities, no mounts. It installs the
   pinned engine and runs the cases; each prints one JSON summary.
3. Inside the litellm container again: A's and B's spend (asked again
   for up to half a minute: the gateway writes spend in batches), then
   both keys deleted (also when step 2 failed).

Prints metadata only: states, counts, cost, durations, the gateway's and
the engine's error text. Never a key, never model output, never file
content. The keys travel by environment variable, never on a command
line.

Run on the server, from the scheff-of-staff folder, with LiteLLM up.
"""
from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import stack_env  # noqa: E402  (scripts/stack_env.py: .env + secrets.env)

COMPOSE = stack_env.COMPOSE

BUDGET_A = 0.5        # USD: the ping and allowlist cases
BUDGET_B = 0.0001     # USD: the budget case; refused after its first call
DURATION = "120m"     # both keys expire on their own
ENGINE = "2.1.337"    # @anthropic-ai/claude-code, pinned
IMAGE = "node:22-bookworm-slim"
BASE_URL = "http://litellm:4000"
MODEL = "claude-best"
SMALL_MODEL = "claude-fast"   # the engine's background model


class Refused(Exception):
    pass


def program(action: str, model: str) -> str:
    """The Python run inside the litellm container (stdlib only)."""
    return f'''import json, os, time, urllib.error, urllib.request
MASTER = os.environ.get("LITELLM_MASTER_KEY", "")
ACTION = {json.dumps(action)}
MODEL = {json.dumps(model)}
BUDGETS = (("a", {BUDGET_A}), ("b", {BUDGET_B}))
DURATION = {json.dumps(DURATION)}

def call(method, path, body=None):
    req = urllib.request.Request("http://127.0.0.1:4000" + path, method=method,
        data=None if body is None else json.dumps(body).encode(),
        headers={{"Authorization": "Bearer " + MASTER, "Content-Type": "application/json"}})
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            return r.status, json.loads(r.read() or b"null")
    except urllib.error.HTTPError as e:
        try:
            return e.code, json.loads(e.read() or b"null")
        except Exception:
            return e.code, None
    except Exception as e:
        return 0, {{"error": str(e)[:200]}}

def out(**kw):
    print(json.dumps(kw))
    raise SystemExit

if not MASTER:
    out(ok=False, error="no LITELLM_MASTER_KEY in the litellm container")
if ACTION == "create":
    keys = {{}}
    stamp = time.strftime("%Y%m%d-%H%M%S")
    for name, budget in BUDGETS:
        st, body = call("POST", "/key/generate", {{"max_budget": budget, "duration": DURATION, "models": [MODEL],
            "key_alias": "coder-spike-" + name + "-" + stamp, "metadata": {{"purpose": "coder-spike"}}}})
        if st != 200 or not isinstance(body, dict) or not body.get("key"):
            out(ok=False, error="creating key " + name + " answered " + str(st) + ": " + json.dumps(body)[:300])
        keys[name] = body["key"]
    out(ok=True, key_a=keys["a"], key_b=keys["b"])
if ACTION == "finish":
    a, b = os.environ.get("KEY_A", ""), os.environ.get("KEY_B", "")
    spend = {{}}
    # The gateway writes spend in batches (about every ten seconds), so a
    # reading right after the last call can still say 0: ask again for a while.
    for attempt in range(5):
        for name, key in (("a", a), ("b", b)):
            st, body = call("GET", "/key/info?key=" + key)
            info = body.get("info") if st == 200 and isinstance(body, dict) else None
            spend[name] = (info or {{}}).get("spend") if info else None
        if all(spend.get(n) for n in ("a", "b")):
            break
        time.sleep(6)
    st, body = call("POST", "/key/delete", {{"keys": [k for k in (a, b) if k]}})
    out(ok=True, spend_a=spend["a"], spend_b=spend["b"], deleted=(st == 200), delete_status=st, spend_reads=attempt + 1)
out(ok=False, error="unknown action")
'''


def docker_args(image: str = IMAGE) -> list[str]:
    """The throwaway container: nothing mounted, nothing privileged, the
    keys by name only (docker takes their values from the environment).
    Docker mounts a tmpfs noexec by default; the engine lives on one."""
    return [
        "docker", "run", "--rm", "-i",
        "--network", "scheff-net",
        "--read-only",
        "--tmpfs", "/tmp:rw,exec,nosuid,size=512m,uid=1000,gid=1000",
        "--tmpfs", "/home/node:rw,exec,nosuid,size=1g,uid=1000,gid=1000",
        "--user", "1000:1000",
        "--cap-drop", "ALL",
        "--security-opt", "no-new-privileges:true",
        "--memory", "2g", "--pids-limit", "1024",
        "-e", "KEY_A", "-e", "KEY_B",
        "-e", "SPIKE_MODEL", "-e", "SPIKE_SMALL_MODEL", "-e", "SPIKE_ENGINE", "-e", "SPIKE_BASE_URL",
        "-e", "HOME=/home/node",
        "-e", "npm_config_prefix=/home/node/.npm-global",
        "-e", "npm_config_cache=/home/node/.npm",
        "-e", "npm_config_update_notifier=false",
        image, "sh", "-s",
    ]


# The cases, run with the engine one after another, inside the container.
# One "SPIKE {…}" line per case: metadata only. Model output, prompts and
# file contents never reach the summary; the engine gets only the key for
# its case, the gateway's address and the switches that keep it quiet.
RUNNER_JS = r'''"use strict";
const { spawn } = require("child_process");
const fs = require("fs");
const path = require("path");

const HOME = process.env.HOME;
const MODEL = process.env.SPIKE_MODEL || "claude-best";
const SMALL = process.env.SPIKE_SMALL_MODEL || "claude-fast";
const BASE = process.env.SPIKE_BASE_URL || "http://litellm:4000";
const CASE_TIMEOUT_MS = 240000;

// In bare mode there is no Write tool; a new file is an Edit with an empty old string.
const NEW_FILE = " (use the Edit tool with an empty old_string, which is how a new file is created here; not the shell)";
const CASES = [
  { name: "ping", key: "KEY_A", maxTurns: 1, allowed: [], expectText: "PONG", files: [],
    prompt: "Reply with exactly the word PONG and nothing else." },
  { name: "allowlist", key: "KEY_A", maxTurns: 6, allowed: ["Edit", "Bash(mkdir *)"],
    files: ["hello.txt", "sub", "sub/x.txt"],
    prompt: "Work in the current directory. Do these steps in order, each exactly once, even if a step fails: " +
      "1. Create a file hello.txt containing the single word hello" + NEW_FILE + ". 2. Run the shell command: mkdir sub " +
      "3. Run the shell command: touch sub/x.txt 4. Reply DONE." },
  { name: "budget", key: "KEY_B", maxTurns: 8, allowed: ["Edit"], files: ["a.txt", "b.txt", "c.txt", "d.txt"],
    prompt: "Create these files in the current directory one at a time, each in its own step" + NEW_FILE + ": " +
      "a.txt containing a; b.txt containing b; c.txt containing c; d.txt containing d. Then reply DONE." },
];

function engineEnv(key, name) {
  return {
    PATH: process.env.PATH, HOME: HOME,
    ANTHROPIC_BASE_URL: BASE,
    ANTHROPIC_API_KEY: process.env[key] || "",
    ANTHROPIC_DEFAULT_HAIKU_MODEL: SMALL,
    DISABLE_TELEMETRY: "1", DISABLE_ERROR_REPORTING: "1", DISABLE_AUTOUPDATER: "1",
    CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: "1",
    SPIKE_CASE: name,
  };
}
function cut(s, n) { s = String(s == null ? "" : s).replace(/\s+/g, " ").trim(); return s.length > n ? s.slice(0, n) + "…" : s; }
function toolInput(name, input) {
  input = input || {};
  if (name === "Bash") return cut(input.command, 80);
  if (input.file_path) return path.basename(String(input.file_path));
  return "";
}
function resultText(content) {
  if (typeof content === "string") return content;
  return (Array.isArray(content) ? content : []).filter((b) => b && b.type === "text").map((b) => b.text).join(" ");
}
function countFiles(dir) {
  let n = 0;
  try { for (const e of fs.readdirSync(dir, { withFileTypes: true })) n += e.isDirectory() ? countFiles(path.join(dir, e.name)) : 1; } catch (e) {}
  return n;
}
const BUDGET_RE = /budget|exceeded/i;

function runCase(c) {
  return new Promise((resolve) => {
    const ws = path.join(HOME, "ws", c.name);
    fs.rmSync(ws, { recursive: true, force: true });
    fs.mkdirSync(ws, { recursive: true });
    const args = ["-p", c.prompt, "--bare", "--output-format", "stream-json", "--verbose", "--no-session-persistence",
      "--max-turns", String(c.maxTurns), "--model", MODEL];
    if (c.allowed.length) args.push("--allowedTools", c.allowed.join(","));
    const t0 = Date.now();
    const s = { case: c.name, exitCode: null, signal: null, timedOut: false, elapsedMs: 0, firstEventMs: null,
      events: { system: 0, assistant: 0, user: 0, result: 0, other: 0, unparsed: 0 }, firstUnparsed: "",
      init: null, models: [], tools: [], toolInputs: [], toolResults: { ok: 0, error: 0 }, toolErrors: [],
      synthetic: [], denied: [], deniedEvents: 0, result: null, resultMatches: null, budgetHit: null,
      files: {}, helloOk: null, stderr: "", transcripts: 0 };
    const child = spawn("claude", args, { cwd: ws, env: engineEnv(c.key, c.name), stdio: ["ignore", "pipe", "pipe"] });
    const timer = setTimeout(() => { s.timedOut = true; child.kill("SIGKILL"); }, CASE_TIMEOUT_MS);
    let buf = "", err = "";
    child.stderr.on("data", (d) => { err += d; if (err.length > 4000) err = err.slice(-4000); });
    const onLine = (line) => {
      if (!line.trim()) return;
      const at = Date.now() - t0;
      if (s.firstEventMs === null) s.firstEventMs = at;
      let ev;
      try { ev = JSON.parse(line); } catch (e) { s.events.unparsed++; if (!s.firstUnparsed) s.firstUnparsed = cut(line, 120); return; }
      const type = ev.type;
      if (s.events[type] === undefined) s.events.other++; else s.events[type]++;
      if (type === "system") {
        if (ev.subtype === "init") {
          s.init = { model: ev.model, permissionMode: ev.permissionMode, version: ev.claude_code_version,
            tools: ev.tools || [], apiKeySource: ev.apiKeySource };
        } else if (ev.subtype === "permission_denied") {
          s.deniedEvents++;
        } else if (!s.budgetHit && BUDGET_RE.test(JSON.stringify(ev))) {
          s.budgetHit = { elapsedMs: at, type: "system", snippet: cut(JSON.stringify(ev), 240) };
        }
      } else if (type === "assistant") {
        const m = ev.message || {};
        if (m.model === "<synthetic>") {
          // The engine speaking, not the model: an API error, a turn cap. This is
          // where a gateway refusal shows up (the result's errors list stays empty).
          const text = resultText(m.content);
          s.synthetic.push(cut(text, 240));
          if (!s.budgetHit && BUDGET_RE.test(text)) s.budgetHit = { elapsedMs: at, type: "synthetic", snippet: cut(text, 240) };
        } else {
          if (m.model && !s.models.includes(m.model)) s.models.push(m.model);
          for (const b of m.content || []) if (b.type === "tool_use") { s.tools.push(b.name); s.toolInputs.push(toolInput(b.name, b.input)); }
        }
      } else if (type === "user") {
        const m = ev.message || {};
        for (const b of (Array.isArray(m.content) ? m.content : [])) {
          if (b.type !== "tool_result") continue;
          // Error results are the harness's words (a denial, a missing tool); kept short.
          if (b.is_error) { s.toolResults.error++; s.toolErrors.push(cut(resultText(b.content), 200)); } else s.toolResults.ok++;
        }
      } else if (type === "result") {
        const u = ev.usage || {};
        s.result = { subtype: ev.subtype, isError: !!ev.is_error, turns: ev.num_turns, durationMs: ev.duration_ms,
          apiMs: ev.duration_api_ms, costUsd: ev.total_cost_usd,
          stopReason: ev.stop_reason === undefined ? null : ev.stop_reason,
          apiErrorStatus: ev.api_error_status === undefined ? null : ev.api_error_status,
          usage: { in: u.input_tokens, out: u.output_tokens, cacheRead: u.cache_read_input_tokens, cacheCreate: u.cache_creation_input_tokens },
          errors: (ev.errors || []).map((e) => cut(e, 240)) };
        s.denied = (ev.permission_denials || []).map((d) => ({ tool: d.tool_name, input: toolInput(d.tool_name, d.tool_input) }));
        if (c.expectText) s.resultMatches = ev.result === c.expectText;
        const errText = (ev.errors || []).join(" ");
        if (!s.budgetHit && BUDGET_RE.test(errText)) s.budgetHit = { elapsedMs: at, type: "result", snippet: cut(errText, 240) };
      }
    };
    child.stdout.on("data", (d) => { buf += d; let i; while ((i = buf.indexOf("\n")) >= 0) { onLine(buf.slice(0, i)); buf = buf.slice(i + 1); } });
    child.on("error", (e) => { err += "\nspawn: " + e.message; });
    child.on("close", (code, signal) => {
      clearTimeout(timer);
      if (buf) onLine(buf);
      s.exitCode = code; s.signal = signal; s.elapsedMs = Date.now() - t0;
      if (!s.budgetHit && BUDGET_RE.test(err)) {
        const m = err.match(/.{0,120}(budget|exceeded).{0,120}/i);
        s.budgetHit = { elapsedMs: s.elapsedMs, type: "stderr", snippet: cut(m ? m[0] : err, 240) };
      }
      s.stderr = cut(err.trim().slice(-300), 300);
      for (const f of c.files) s.files[f] = fs.existsSync(path.join(ws, f));
      if (c.name === "allowlist") {
        try { s.helloOk = fs.readFileSync(path.join(ws, "hello.txt"), "utf8").trim() === "hello"; } catch (e) { s.helloOk = false; }
      }
      s.transcripts = countFiles(path.join(HOME, ".claude", "projects"));
      resolve(s);
    });
  });
}

(async () => {
  for (const c of CASES) console.log("SPIKE " + JSON.stringify(await runCase(c)));
})();
'''

SANDBOX_SH = '''set -u
echo "SPIKE {\\"case\\":\\"host\\",\\"node\\":\\"$(node --version)\\",\\"uid\\":$(id -u)}"
cat > "$HOME/run.js" <<'RUNNER_JS'
''' + RUNNER_JS + '''RUNNER_JS
if npm install -g --no-fund --no-audit "@anthropic-ai/claude-code@${SPIKE_ENGINE}" >"$HOME/npm.log" 2>&1 </dev/null; then
  export PATH="$HOME/.npm-global/bin:$PATH"
  echo "SPIKE {\\"case\\":\\"install\\",\\"ok\\":true,\\"engine\\":\\"$(claude --version 2>&1 </dev/null | head -c 60 | tr -d '\\n"')\\"}"
  node "$HOME/run.js" </dev/null
else
  echo "SPIKE {\\"case\\":\\"install\\",\\"ok\\":false}"
  tail -5 "$HOME/npm.log"
  exit 1
fi
'''


def docker_run(argv: list[str], stdin: str = "", env: dict | None = None) -> str:
    res = subprocess.run(argv, input=stdin, text=True, capture_output=True, env=env)
    if res.returncode != 0:
        # stderr only: the create step's stdout would hold the keys.
        raise Refused(f"{argv[0]} {argv[1]} failed (exit {res.returncode}): {res.stderr.strip()[-300:]}")
    return res.stdout


def last_json(raw: str) -> dict | None:
    for line in reversed(raw.strip().splitlines()):
        try:
            v = json.loads(line)
        except ValueError:
            continue
        if isinstance(v, dict):
            return v
    return None


def scrub(text: str, secrets: list[str]) -> str:
    for s in secrets:
        if s:
            text = text.replace(s, "[key]")
    return text


def fmt_usd(v) -> str:
    return "unknown" if v is None else f"${float(v):.4f}"


def report(cases: list[dict], fin: dict | None, failure: str | None) -> list[str]:
    lines = []
    for c in cases:
        name = c.get("case")
        if name == "host":
            lines.append(f"sandbox: node {c.get('node')} as uid {c.get('uid')}")
            continue
        if name == "install":
            lines.append("engine: " + (f"installed, {c.get('engine')}" if c.get("ok") else "✗ install failed"))
            continue
        r = c.get("result") or {}
        head = (f"case {name}: exit {c.get('exitCode')}"
                + (" (timed out)" if c.get("timedOut") else "")
                + f" · result {r.get('subtype') or 'none'}"
                + f" · turns {r.get('turns')} · cost {fmt_usd(r.get('costUsd'))}"
                + f" · api {(r.get('apiMs') or 0) / 1000:.1f} s of {(c.get('elapsedMs') or 0) / 1000:.1f} s")
        lines.append(head)
        u = r.get("usage") or {}
        if u:
            lines.append(f"  tokens in {u.get('in')} / out {u.get('out')} (cache read {u.get('cacheRead')}, write {u.get('cacheCreate')})"
                         f" · models {', '.join(c.get('models') or []) or 'none'}")
        if c.get("init"):
            i = c["init"]
            tools = i.get("tools") or []
            lines.append(f"  engine {i.get('version')} · permission mode {i.get('permissionMode')} · tools {', '.join(tools) or 'none'} · key from {i.get('apiKeySource')}")
        if c.get("tools"):
            lines.append("  tools: " + ", ".join(f"{t}({x})" if x else t for t, x in zip(c["tools"], c.get("toolInputs") or []))
                         + f" · results ok {c.get('toolResults', {}).get('ok')} / error {c.get('toolResults', {}).get('error')}")
        if c.get("denied") or c.get("deniedEvents"):
            lines.append("  denied: " + (", ".join(f"{d.get('tool')}({d.get('input')})" for d in c.get("denied") or []) or "none in result")
                         + f" · permission_denied events {c.get('deniedEvents')}")
        if c.get("toolErrors"):
            lines.append("  tool errors: " + " | ".join(c["toolErrors"]))
        if c.get("synthetic"):
            lines.append("  engine messages: " + " | ".join(c["synthetic"]))
        if c.get("files"):
            lines.append("  files: " + ", ".join(f"{f} {'yes' if ok else 'no'}" for f, ok in c["files"].items())
                         + (f" · hello.txt content ok {c.get('helloOk')}" if c.get("helloOk") is not None else ""))
        if c.get("resultMatches") is not None:
            lines.append(f"  reply as asked: {c['resultMatches']}")
        if c.get("budgetHit"):
            b = c["budgetHit"]
            lines.append(f"  budget refusal seen in {b.get('type')} after {(b.get('elapsedMs') or 0) / 1000:.1f} s: {b.get('snippet')}")
        if r.get("errors"):
            lines.append("  errors: " + " | ".join(r["errors"]))
        if c.get("events", {}).get("unparsed"):
            lines.append(f"  {c['events']['unparsed']} non-JSON line(s), first: {c.get('firstUnparsed')}")
        if c.get("stderr"):
            lines.append("  stderr: " + c["stderr"].replace("\n", " ⏎ "))
        lines.append(f"  session files on disk: {c.get('transcripts')} · raw: {json.dumps(c, separators=(',', ':'))}")
    if failure:
        lines.append(f"✗ sandbox: {failure}")
    if not fin:
        lines.append("✗ keys: no answer from the litellm container; both expire on their own in " + DURATION)
    elif not fin.get("ok"):
        lines.append(f"✗ keys: {fin.get('error')}; both expire on their own in {DURATION}")
    else:
        lines.append(f"gateway: key A spend {fmt_usd(fin.get('spend_a'))} (budget ${BUDGET_A}) · key B spend {fmt_usd(fin.get('spend_b'))}"
                     f" (budget ${BUDGET_B}) · keys deleted: {'yes' if fin.get('deleted') else 'NO (status ' + str(fin.get('delete_status')) + '); they expire in ' + DURATION}")
    return lines


def parse(argv: list[str]) -> argparse.Namespace:
    p = argparse.ArgumentParser(prog="make coder-spike", description="C0 spike for the coding agent")
    p.add_argument("--model", default=MODEL, help=f"LiteLLM alias the engine uses (default {MODEL})")
    p.add_argument("--small-model", default=SMALL_MODEL, help=f"alias for the engine's background model (default {SMALL_MODEL})")
    p.add_argument("--engine", default=ENGINE, help=f"@anthropic-ai/claude-code version (default {ENGINE})")
    p.add_argument("--image", default=IMAGE, help=f"container image (default {IMAGE})")
    p.add_argument("--base-url", default=BASE_URL, help=f"the gateway as seen from the stack network (default {BASE_URL})")
    return p.parse_args(argv)


def apply(opts: argparse.Namespace, run=docker_run) -> int:
    print(f"C0 spike: engine {opts.engine} · gateway {opts.base_url} · model {opts.model} (background: {opts.small_model})")
    try:
        created = last_json(run(COMPOSE + ["exec", "-T", "litellm", "python3", "-"], stdin=program("create", opts.model)))
    except Refused as e:
        print(f"✗ {e}")
        return 1
    if not created or not created.get("ok"):
        print("✗ " + str((created or {}).get("error") or "no answer from the litellm container"))
        return 1
    keys = {"KEY_A": str(created["key_a"]), "KEY_B": str(created["key_b"])}
    secrets = list(keys.values())
    print(f"· two virtual keys made for {opts.model}: A ${BUDGET_A}, B ${BUDGET_B}, both expire in {DURATION}")
    print("· running the sandbox (installs the engine, three cases; a few minutes) …")
    env = {**os.environ, **keys, "SPIKE_MODEL": opts.model, "SPIKE_SMALL_MODEL": opts.small_model,
           "SPIKE_ENGINE": opts.engine, "SPIKE_BASE_URL": opts.base_url}
    cases: list[dict] = []
    failure = None
    try:
        out = run(docker_args(opts.image), stdin=SANDBOX_SH, env=env)
        for line in out.splitlines():
            if line.startswith("SPIKE "):
                try:
                    cases.append(json.loads(line[len("SPIKE "):]))
                except ValueError:
                    cases.append({"case": "unreadable", "exitCode": None})
    except Refused as e:
        failure = str(e)
    try:
        fin = last_json(run(COMPOSE + ["exec", "-T", "-e", "KEY_A", "-e", "KEY_B", "litellm", "python3", "-"],
                            stdin=program("finish", opts.model), env={**os.environ, **keys}))
    except Refused as e:
        fin = {"ok": False, "error": str(e)}
    for line in report(cases, fin, failure):
        print(scrub(line, secrets))
    return 1 if failure else 0


def main(argv: list[str]) -> int:
    return apply(parse(argv))


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
