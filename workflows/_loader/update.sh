#!/usr/bin/env bash
# Updates workflows n8n already has, in place, from their JSON in this
# repo: the supported way to ship a change to an existing workflow
# (import.sh would create a second copy, since the exports carry no id).
#
#   bash workflows/_loader/update.sh workflows/capture.json [more…]
#   bash workflows/_loader/update.sh --check workflows/capture.json   # show the differences, change nothing
#
# Each file's live workflow is found by its webhook path (by exact name
# for one without a webhook; failing that, by identical node structure,
# and applying then renames it to the file's name: older installs carry
# names from before the "Scheff " prefix). It must be the only match, and its node
# structure (node names, types, connections) must equal the file's;
# otherwise nothing is changed and you re-import instead. Then every
# node's parameters come from the file (credentials, ids and positions
# stay as they are live), the file's log settings are applied, and an
# active workflow is deactivated and re-activated around the update so
# webhooks and schedules re-register. Needs SCHEFF_N8N_API_KEY in
# secrets.env, as retire.sh does.

set -euo pipefail

cd "$(dirname "$0")/../.."   # repo / scheff-of-staff root

COMPOSE=(docker compose -f compose/docker-compose.yml --env-file .env --env-file secrets.env)

check=0
if [[ "${1:-}" == "--check" ]]; then check=1; shift; fi
[[ $# -gt 0 ]] || { echo "usage: update.sh [--check] workflows/<file>.json…"; exit 2; }
for f in "$@"; do
    [[ -f "$f" ]] || { echo "✗ no such file: $f"; exit 2; }
done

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

fail=0
for f in "$@"; do
    echo "─── $(basename "$f") ───"
    # The file goes in on stdin; the key by variable name only.
    if ! N8N_KEY="$key" CHECK="$check" docker exec -i -e N8N_KEY -e CHECK "$container" node -e '
const base = "http://127.0.0.1:5678/api/v1";
const headers = { "X-N8N-API-KEY": process.env.N8N_KEY, "Accept": "application/json", "Content-Type": "application/json" };
// n8n refuses unknown keys in settings; these are the ones its API takes.
const SETTINGS = ["saveExecutionProgress", "saveManualExecutions", "saveDataErrorExecution", "saveDataSuccessExecution",
  "executionTimeout", "errorWorkflow", "timezone", "executionOrder", "callerPolicy", "callerIds"];

async function api(method, path, body) {
  const r = await fetch(base + path, { method, headers, body: body ? JSON.stringify(body) : undefined });
  if (r.status === 401) throw new Error("n8n refused SCHEFF_N8N_API_KEY (HTTP 401): it has expired or was deleted in n8n. Create a new one in n8n (Settings → n8n API), then on the server: make secrets-set NAME=SCHEFF_N8N_API_KEY");
  if (!r.ok) throw new Error(method + " " + path + ": HTTP " + r.status + " " + (await r.text()).slice(0, 200));
  return r.json();
}
// The lines that differ between two node parameter sets (code and JSON
// bodies split on newlines), so --check shows what would change, including
// edits made in the n8n UI that the file does not have.
function lineDiff(liveParams, fileParams) {
  const lines = (p) => JSON.stringify(p, null, 1).split("\\n").join("\n").split("\n").map((l) => l.trim()).filter(Boolean);
  const a = lines(liveParams), b = lines(fileParams);
  const inA = new Set(a), inB = new Set(b);
  const gone = a.filter((l) => !inB.has(l)), added = b.filter((l) => !inA.has(l));
  const cut = (l) => (l.length > 140 ? l.slice(0, 140) + "…" : l);
  const out = [];
  for (const l of gone.slice(0, 6)) out.push("      - " + cut(l));
  if (gone.length > 6) out.push("      - … " + (gone.length - 6) + " more");
  for (const l of added.slice(0, 6)) out.push("      + " + cut(l));
  if (added.length > 6) out.push("      + … " + (added.length - 6) + " more");
  return out;
}
const paths = (w) => (w.nodes || []).filter((n) => n.type === "n8n-nodes-base.webhook").map((n) => String((n.parameters || {}).path || "")).sort();
const shape = (w) => JSON.stringify({
  nodes: (w.nodes || []).map((n) => n.name + "|" + n.type).sort(),
  connections: Object.keys(w.connections || {}).sort().map((k) => [k, w.connections[k]]),
});

(async () => {
  let raw = "";
  for await (const c of process.stdin) raw += c;
  const file = JSON.parse(raw);
  const all = [];
  let cursor = "";
  do {
    const page = await api("GET", "/workflows?limit=100" + (cursor ? "&cursor=" + encodeURIComponent(cursor) : ""));
    all.push(...page.data);
    cursor = page.nextCursor || "";
  } while (cursor);

  const want = paths(file);
  let hits, by, rename = false;
  if (want.length) {
    hits = all.filter((w) => want.some((p) => paths(w).includes(p)));
    by = "webhook path " + want.join(",");
  } else {
    hits = all.filter((w) => w.name === file.name);
    by = "name " + file.name;
    if (hits.length === 0) {
      // Older installs carry the names from before the "Scheff " prefix
      // (live "Research Publish" for "Scheff Research Publish"). The node
      // structure still identifies the workflow; applying renames it.
      hits = all.filter((w) => paths(w).length === 0 && shape(w) === shape(file));
      by = "name " + file.name + " or its node structure";
      if (hits.length === 1) {
        rename = true;
        console.log("· found by node structure: " + hits[0].name + " (" + hits[0].id + "), named differently from the file");
      }
    }
  }
  if (hits.length === 0) {
    console.log("✗ no live workflow with " + by + " (import it with import.sh)");
    const unhooked = want.length ? [] : all.filter((w) => paths(w).length === 0);
    if (unhooked.length) {
      console.log("  live workflows without a webhook: " +
        unhooked.map((w) => w.name + " (" + w.id + ", " + (w.active ? "active" : "inactive") + ")").join("; "));
    }
    process.exit(1);
  }
  if (hits.length > 1) { console.log("✗ " + hits.length + " live workflows with " + by + " (" + hits.map((w) => w.id).join(", ") + "); retire the extra copy first"); process.exit(1); }
  const live = await api("GET", "/workflows/" + hits[0].id);
  if (shape(live) !== shape(file)) {
    console.log("✗ " + live.name + " (" + live.id + "): node structure differs from the file (nodes or connections changed); re-import instead");
    process.exit(1);
  }

  const fileNodes = new Map(file.nodes.map((n) => [n.name, n]));
  const changed = [];
  const nodes = live.nodes.map((n) => {
    const src = fileNodes.get(n.name);
    if (JSON.stringify(n.parameters) !== JSON.stringify(src.parameters)) changed.push(n.name);
    return Object.assign({}, n, { parameters: src.parameters });
  });
  const settings = {};
  for (const k of SETTINGS) {
    const v = (file.settings || {})[k] !== undefined ? file.settings[k] : (live.settings || {})[k];
    if (v !== undefined) settings[k] = v;
  }
  const settingsChanged = SETTINGS.some((k) => (file.settings || {})[k] !== undefined && (live.settings || {})[k] !== file.settings[k]);
  if (changed.length === 0 && !settingsChanged && !rename) { console.log("· up to date: " + live.name + " (" + live.id + ")"); return; }
  const what = [];
  if (changed.length) what.push(changed.join(", "));
  if (settingsChanged) what.push("settings");
  if (rename) what.push("name");
  console.log((process.env.CHECK === "1" ? "would update " : "updating ") + live.name + " (" + live.id + "): " + what.join("; "));
  if (process.env.CHECK === "1") {
    if (rename) console.log("  would rename to " + file.name);
    for (const name of changed) {
      console.log("  " + name + ":  (- live, + file)");
      for (const l of lineDiff(live.nodes.find((n) => n.name === name).parameters, fileNodes.get(name).parameters)) console.log(l);
    }
    for (const k of SETTINGS) {
      if ((file.settings || {})[k] !== undefined && (live.settings || {})[k] !== file.settings[k]) {
        console.log("  settings." + k + ": " + JSON.stringify((live.settings || {})[k]) + " → " + JSON.stringify(file.settings[k]));
      }
    }
    console.log("  Lines only on the live side may be edits made in the n8n UI; applying replaces them.");
    return;
  }

  const wasActive = live.active;
  if (wasActive) await api("POST", "/workflows/" + live.id + "/deactivate");
  try {
    await api("PUT", "/workflows/" + live.id, { name: rename ? file.name : live.name, nodes, connections: live.connections, settings, staticData: live.staticData || null });
  } finally {
    if (wasActive) await api("POST", "/workflows/" + live.id + "/activate");
  }
  const now = await api("GET", "/workflows/" + live.id);
  const stale = now.nodes.filter((n) => JSON.stringify(n.parameters) !== JSON.stringify(fileNodes.get(n.name).parameters)).map((n) => n.name);
  if (stale.length) { console.log("✗ still differs after update: " + stale.join(", ")); process.exit(1); }
  if (wasActive && !now.active) { console.log("✗ " + live.name + " did not re-activate"); process.exit(1); }
  console.log("✓ updated: " + now.name + (wasActive ? " (active)" : " (inactive)"));
})().catch((e) => { console.error("✗ " + e.message); process.exit(1); });
' < "$f"; then
        fail=1
    fi
done
exit $fail
