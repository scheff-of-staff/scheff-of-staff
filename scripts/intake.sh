#!/usr/bin/env bash
# Talks to scheff-intake's API. Intake has no host port, so this runs
# inside the n8n container, which reaches it on the compose network and
# already holds INTAKE_API_TOKEN (the Intake Schedule uses it).
#
#   bash scripts/intake.sh status            # last poll: counts per label, errors
#   bash scripts/intake.sh json              # the raw status JSON
#   bash scripts/intake.sh seen              # size of the processed record
#   bash scripts/intake.sh poll              # poll now and wait for it
#   bash scripts/intake.sh adopt capture,research
#       # record those routes' mail as handled without delivering it
#       # (once, at the takeover; repeats while a pass hits the cap)
#
# Output is metadata only: counts, message keys, HTTP statuses.

set -euo pipefail

cd "$(dirname "$0")/.."   # repo / scheff-of-staff root

COMPOSE=(docker compose -f compose/docker-compose.yml --env-file .env --env-file secrets.env)

cmd=${1:-status}
arg=${2:-}
case "$cmd" in
    status|json|seen|poll) ;;
    adopt) [[ -n "$arg" ]] || { echo "usage: intake.sh adopt <handler>[,<handler>…]"; exit 2; } ;;
    *) echo "usage: intake.sh status|json|seen|poll|adopt <handlers>"; exit 2 ;;
esac

container=$("${COMPOSE[@]}" ps -q n8n)
if [[ -z "$container" ]]; then
    echo "✗ n8n is not running. Bring the stack up first: make up"
    exit 1
fi

docker exec -i -e CMD="$cmd" -e ARG="$arg" "$container" node -e '
const base = "http://scheff-intake:8447/api/v1";
const token = process.env.INTAKE_API_TOKEN || "";
if (!token) { console.error("✗ INTAKE_API_TOKEN is not set in n8n (make secrets-generate NAME=INTAKE_API_TOKEN, then recreate n8n)"); process.exit(1); }
const headers = { Authorization: "Bearer " + token };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function status() {
  const r = await fetch(base + "/status", { headers });
  if (!r.ok) throw new Error("status: HTTP " + r.status);
  return r.json();
}
async function run(query) {
  const r = await fetch(base + "/poll" + query, { method: "POST", headers });
  const body = await r.json().catch(() => ({}));
  if (r.status === 409) throw new Error("a poll is already running; try again in a minute");
  if (r.status !== 202) throw new Error("poll: HTTP " + r.status + " " + (body.error || ""));
  const deadline = Date.now() + 20 * 60 * 1000;
  for (;;) {
    await sleep(2000);
    const s = await status();
    if (!s.running) return s;
    if (Date.now() > deadline) throw new Error("poll still running after 20 minutes");
  }
}
function counts(c) {
  return "listed " + (c.listed || 0) + ", new " + (c.new || 0) + ", delivered " + (c.delivered || 0) +
    ", adopted " + (c.adopted || 0) + ", failed " + (c.failed || 0) + ", rejected " + (c.rejected || 0) +
    (c.capped ? ", capped (more next poll)" : "");
}
function report(s) {
  const l = s.last || {};
  if (!s.last) { console.log("  no poll has finished since intake started" + (s.running ? " (one is running)" : "")); return true; }
  console.log("  last poll " + s.last_finished + (s.last_adopt ? " (adopting " + s.last_adopt.join(",") + ")" : "") +
    (s.running ? "; another is running now" : ""));
  for (const r of l.by_route || []) {
    const pad = ((r.label || r.route) + " → " + r.handler).padEnd(34);
    console.log("  " + pad + counts(r));
  }
  console.log("  " + "total".padEnd(34) + counts(l) + "; record holds " + s.seen);
  for (const e of l.errors || []) console.log("  · " + e);
  if (s.last_error) console.log("  ✗ " + s.last_error);
  return !s.last_error && !(l.failed > 0);
}

(async () => {
  const cmd = process.env.CMD;
  if (cmd === "json") { console.log(JSON.stringify(await status(), null, 2)); return; }
  if (cmd === "status") { report(await status()); return; }
  if (cmd === "seen") { console.log((await status()).seen); return; }
  if (cmd === "poll") { if (!report(await run(""))) process.exit(1); return; }
  // adopt: repeat while a pass stops at the per-poll cap.
  for (let pass = 1; pass <= 20; pass++) {
    console.log("adopt pass " + pass + " (" + process.env.ARG + "):");
    const s = await run("?adopt=" + encodeURIComponent(process.env.ARG));
    const ok = report(s);
    if (!ok) process.exit(1);
    if (!(s.last && s.last.capped)) return;
  }
  console.error("✗ still capped after 20 passes"); process.exit(1);
})().catch((e) => { console.error("✗ " + e.message); process.exit(1); });
'
