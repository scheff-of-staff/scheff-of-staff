#!/usr/bin/env bash
# Activates n8n workflows by exact name through n8n's public API (the
# supported path: it registers schedules and webhooks properly).
#
#   bash workflows/_loader/activate.sh "Intake Schedule" [more names…]
#
# Exit status: 0 all active; 3 a name matched no workflow (import it
# first); 1 anything else, including a name matching more than one
# workflow (import.sh is not idempotent; retire the extra copy). Needs
# SCHEFF_N8N_API_KEY in secrets.env, as retire.sh does.

set -euo pipefail

cd "$(dirname "$0")/../.."   # repo / scheff-of-staff root

COMPOSE=(docker compose -f compose/docker-compose.yml --env-file .env --env-file secrets.env)

[[ $# -gt 0 ]] || { echo "usage: activate.sh <workflow name>…"; exit 2; }
key=$(grep '^SCHEFF_N8N_API_KEY=' secrets.env | cut -d= -f2- || true)
if [[ -z "$key" ]]; then
    echo "✗ SCHEFF_N8N_API_KEY is not set in secrets.env (make secrets-set NAME=SCHEFF_N8N_API_KEY on the server)"
    exit 1
fi
container=$("${COMPOSE[@]}" ps -q n8n)
if [[ -z "$container" ]]; then
    echo "✗ n8n is not running. Bring the stack up first: make up"
    exit 1
fi

names=$(printf '%s\n' "$@")
export N8N_KEY="$key" NAMES="$names"
docker exec -i -e N8N_KEY -e NAMES "$container" node -e '
const base = "http://127.0.0.1:5678/api/v1";
const headers = { "X-N8N-API-KEY": process.env.N8N_KEY, "Accept": "application/json" };
async function api(method, path) {
  const r = await fetch(base + path, { method, headers });
  if (r.status === 401) throw new Error("n8n refused SCHEFF_N8N_API_KEY (HTTP 401): it has expired or was deleted in n8n. Create a new one in n8n (Settings → n8n API), then on the server: make secrets-set NAME=SCHEFF_N8N_API_KEY");
  if (!r.ok) throw new Error(method + " " + path + ": HTTP " + r.status);
  return r.json();
}
(async () => {
  const all = [];
  let cursor = "";
  do {
    const page = await api("GET", "/workflows?limit=100" + (cursor ? "&cursor=" + encodeURIComponent(cursor) : ""));
    all.push(...page.data);
    cursor = page.nextCursor || "";
  } while (cursor);
  let code = 0;
  for (const name of process.env.NAMES.split("\n").filter(Boolean)) {
    const hits = all.filter((w) => w.name === name);
    if (hits.length === 0) { console.log("· not found: " + name); code = code || 3; continue; }
    if (hits.length > 1) { console.log("✗ " + hits.length + " workflows named " + name + " (" + hits.map((w) => w.id).join(", ") + "); retire the extra copy"); code = 1; continue; }
    const w = hits[0];
    if (!w.active) await api("POST", "/workflows/" + w.id + "/activate");
    const now = await api("GET", "/workflows/" + w.id);
    console.log((now.active ? (w.active ? "· already active: " : "✓ activated: ") : "✗ NOT ACTIVE: ") + name + " (" + w.id + ")");
    if (!now.active) code = 1;
  }
  process.exit(code);
})().catch((e) => { console.error("✗ " + e.message); process.exit(1); });
'
