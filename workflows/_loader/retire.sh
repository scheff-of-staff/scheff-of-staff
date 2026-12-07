#!/usr/bin/env bash
# Retires n8n workflows whose JSON has been removed from this repo, so
# their webhooks stop answering. Uses n8n's public API (the supported
# path: deactivating there also unregisters webhooks, which the n8n CLI
# does not). Workflows are matched by webhook path, not name, because
# names can be edited in the n8n UI.
#
# Needs SCHEFF_N8N_API_KEY in secrets.env (create the key in n8n under
# Settings → n8n API, then make secrets-set NAME=SCHEFF_N8N_API_KEY). The key is passed to this one command
# only, never into a container's environment.
#
# Run from the project root (or /opt/scheff-of-staff on the host):
#   bash workflows/_loader/retire.sh
#
# Idempotent. Exits non-zero if a retired webhook still answers.
# The JSON for each lives in git history if it ever needs re-importing
# (git show <commit>^:workflows/<name>.json > workflows/<name>.json,
# then import.sh).

set -euo pipefail

cd "$(dirname "$0")/../.."   # repo / scheff-of-staff root

COMPOSE=(docker compose -f compose/docker-compose.yml --env-file .env --env-file secrets.env)

# Webhook paths of retired workflows.
# P2d (2026-11-21): the writing surface moved to scheff-writer.
# P3d (2026-11-22): the reading list moved to scheff-reader.
# (P4d's retirements are schedules, listed by name below.)
RETIRED_PATHS="article-chat-update,article-source-ingest,article-source-remove,article-attachment-upload,reading-triage,reading-untriage,reading-interests-update"

# Retired workflows with no webhook (schedules, manual one-offs), by
# exact name. Weaker than a path (names can be edited in the UI), so the
# check at the end fails if any of these is still active.
# P3d: the old in-n8n gather, the per-day digest (two copies existed),
# and the one-off backfill.
RETIRED_NAMES="Reading Gather|Reading Digest|Reading Backfill"

# Gmail labels only scheff-intake may poll (P4d, 2026-11-22: mail intake
# moved to scheff-intake, replacing Capture Email, Research Import from
# GMail and Reading Email). Any workflow with a
# Gmail API request searching one of these is retired, whatever it is
# called: two of the P4d workflows had been renamed in the n8n UI, so
# matching by name missed them. Matching by what a workflow does can't
# be dodged by a rename.
RETIRED_GMAIL_LABELS="Scheff/Capture|Scheff/Research|Scheff/Reading"

key=$(grep '^SCHEFF_N8N_API_KEY=' secrets.env | cut -d= -f2- || true)
if [[ -z "$key" ]]; then
    echo "✗ SCHEFF_N8N_API_KEY is not set in secrets.env (make secrets-set NAME=SCHEFF_N8N_API_KEY on the server)"
    exit 1
fi
if ! "${COMPOSE[@]}" ps --status running --services | grep -qx n8n; then
    echo "✗ n8n is not running. Bring the stack up first: make up"
    exit 1
fi

# Runs inside the n8n container with its own node (fetch built in).
# n8n listens on IPv4 only, so 127.0.0.1, never localhost. The key is
# passed through the environment by name (-e N8N_KEY with no value), so
# it never appears in a process argument list.
container=$("${COMPOSE[@]}" ps -q n8n)
export N8N_KEY="$key" RETIRED_PATHS RETIRED_NAMES RETIRED_GMAIL_LABELS
docker exec -i -e N8N_KEY -e RETIRED_PATHS -e RETIRED_NAMES -e RETIRED_GMAIL_LABELS "$container" node -e '
const base = "http://127.0.0.1:5678";
const headers = { "X-N8N-API-KEY": process.env.N8N_KEY, "Accept": "application/json" };
const retired = new Set(process.env.RETIRED_PATHS.split(","));
const retiredNames = new Set(process.env.RETIRED_NAMES.split("|"));
const retiredLabels = process.env.RETIRED_GMAIL_LABELS.split("|").filter(Boolean);

function safeDecode(t) { try { return decodeURIComponent(t); } catch (e) { return t; } }

// The retired labels a workflow searches through the Gmail API, if any.
function gmailLabels(w) {
  const found = new Set();
  for (const n of w.nodes || []) {
    const p = n.parameters || {};
    if (n.type !== "n8n-nodes-base.httpRequest" || !String(p.url || "").includes("gmail.googleapis.com")) continue;
    const qs = [String(p.url)];
    for (const q of ((p.queryParameters || {}).parameters || [])) qs.push(String(q.value || ""));
    for (const q of qs) {
      for (const l of retiredLabels) {
        if (q.split(/[\s&+]+/).some((t) => t === "label:" + l || t === "q=label:" + l || safeDecode(t) === "label:" + l)) found.add(l);
      }
    }
  }
  return [...found];
}

async function api(method, path) {
  const r = await fetch(base + "/api/v1" + path, { method, headers });
  if (r.status === 401) throw new Error("n8n refused SCHEFF_N8N_API_KEY (HTTP 401): it has expired or was deleted in n8n. Create a new one in n8n (Settings → n8n API), then on the server: make secrets-set NAME=SCHEFF_N8N_API_KEY");
  if (!r.ok) throw new Error(method + " " + path + ": HTTP " + r.status);
  return r.json();
}
// A retired webhook is "live" if n8n still routes it (anything but 404).
async function live(path) {
  const r = await fetch(base + "/webhook/" + path, { method: "POST" });
  await r.text();
  return r.status !== 404;
}

(async () => {
  const workflows = [];
  let cursor = "";
  do {
    const page = await api("GET", "/workflows?limit=100" + (cursor ? "&cursor=" + encodeURIComponent(cursor) : ""));
    workflows.push(...page.data);
    cursor = page.nextCursor || "";
  } while (cursor);

  let failed = 0;
  const seenNames = new Set();
  for (const w of workflows) {
    const labels = gmailLabels(w);
    if (labels.length) {
      seenNames.add(w.name);
      if (w.active) await api("POST", "/workflows/" + w.id + "/deactivate");
      const now = await api("GET", "/workflows/" + w.id);
      const state = now.active ? "✗ STILL ACTIVE" : (w.active ? "✓ retired" : "· already retired");
      console.log(state + ": " + w.name + " (" + w.id + ") by Gmail label " + labels.join(","));
      if (now.active) failed++;
      continue;
    }
    if (retiredNames.has(w.name)) {
      seenNames.add(w.name);
      if (w.active) await api("POST", "/workflows/" + w.id + "/deactivate");
      const now = await api("GET", "/workflows/" + w.id);
      const state = now.active ? "✗ STILL ACTIVE" : (w.active ? "✓ retired" : "· already retired");
      console.log(state + ": " + w.name + " (" + w.id + ") by name");
      if (now.active) failed++;
      continue;
    }
    const paths = (w.nodes || [])
      .filter(n => n.type === "n8n-nodes-base.webhook" && retired.has(String((n.parameters || {}).path || "")))
      .map(n => n.parameters.path);
    if (paths.length === 0) continue;

    const wasLive = (await Promise.all(paths.map(live))).some(Boolean);
    if (w.active) {
      await api("POST", "/workflows/" + w.id + "/deactivate");
    } else if (wasLive) {
      // Inactive but still routed: a stale registration (e.g. left by a
      // CLI deactivation). Cycling through the API clears it.
      await api("POST", "/workflows/" + w.id + "/activate");
      await api("POST", "/workflows/" + w.id + "/deactivate");
    }
    const stillLive = (await Promise.all(paths.map(live))).some(Boolean);
    const state = stillLive ? "✗ STILL ANSWERING" : (w.active || wasLive ? "✓ retired" : "· already retired");
    console.log(state + ": " + w.name + " (" + w.id + ") " + paths.join(","));
    if (stillLive) failed++;
  }
  for (const name of retiredNames) {
    if (!seenNames.has(name)) console.log("· no workflow named " + name + " (renamed, or never imported)");
  }
  if (failed) { console.log("workflow retire: " + failed + " still answering"); process.exit(1); }
  console.log("workflow retire: ok");
})().catch(e => { console.error("✗ " + e.message); process.exit(1); });
'
