#!/usr/bin/env bash
# Configure Tailscale Serve to expose the chat UI and workflow UI over
# Tailscale-issued HTTPS, with valid certs that the operator's tailnet devices
# already trust.
#
# Once configured, the serve rules persist across reboots — the state
# is held by tailscaled. This script is idempotent: re-running it just
# reaffirms the current config, with no side effects. Its last line says
# whether the run changed the config ("serve config changed" or
# "serve config unchanged").
#
# Run after the stack is up:
#   make up
#   sudo bash scripts/tailscale-serve-setup.sh
#
# Mapping:
#   https://<hostname>.<tailnet>.ts.net/         → 127.0.0.1:8080 (Open WebUI)
#   https://<hostname>.<tailnet>.ts.net:8443/    → 127.0.0.1:5678 (n8n)
#   https://<hostname>.<tailnet>.ts.net:8444/    → 127.0.0.1:8444 (Scheff SPA)
#   https://<hostname>.<tailnet>.ts.net:8445/    → 127.0.0.1:8445 (scheff-writer)
#   https://<hostname>.<tailnet>.ts.net:8446/    → 127.0.0.1:8446 (scheff-reader)
#
# Cockpit (https://<hostname>:9090) is handled separately — its systemd
# socket binds to tailscale0:9090 directly, no Serve config required.

set -euo pipefail

if [ "$EUID" -ne 0 ]; then
    echo "must run as root (use sudo)" >&2
    exit 1
fi

if ! command -v tailscale >/dev/null 2>&1; then
    echo "tailscale CLI not found — run the Ansible playbook first" >&2
    exit 1
fi

# Show the operator the current state so failures below have context.
# Don't try to gate on BackendState here — parsing the JSON portably
# under `set -o pipefail` is fragile and silently exits if the regex
# misses. If tailscaled isn't Running, `tailscale serve` will say so
# clearly with its own error message.
echo "─── tailscale status (preflight) ───"
tailscale status || true
echo

echo "─── configuring serve rules ───"
echo "Note: if Tailscale HTTPS isn't enabled for this tailnet, the next"
echo "command will fail with a clear message and a link to the admin"
echo "console. Enable HTTPS there, then re-run this script."
echo

# The config before, to say at the end whether this run changed it
# (`tailscale serve --bg` prints "Serve started" every time, so its
# output can't tell). Empty if it can't be read.
serve_config() { tailscale serve status --json 2>/dev/null || true; }
before="$(serve_config)"

# Open WebUI on the bare hostname (port 443 is the implicit https default).
tailscale serve --bg --https=443 http://localhost:8080

# n8n on port 8443.
tailscale serve --bg --https=8443 http://localhost:5678

# Scheff SPA on port 8444.
tailscale serve --bg --https=8444 http://localhost:8444

# scheff-writer on port 8445 (only answers once `make writer-up` ran).
tailscale serve --bg --https=8445 http://localhost:8445

# scheff-reader on port 8446 (only answers once `make reader-up` ran).
tailscale serve --bg --https=8446 http://localhost:8446

# LiteLLM's admin UI on port 8448 (its own login; provider credentials).
tailscale serve --bg --https=8448 http://localhost:8448

echo
echo "─── current serve status ───"
tailscale serve status

# The deploy reads this line (changed_when). A config that can't be read
# counts as changed, so a change is never hidden.
after="$(serve_config)"
echo
if [ -n "$after" ] && [ "$before" = "$after" ]; then
    echo "serve config unchanged"
else
    echo "serve config changed"
fi

echo
echo "Done. From a tailnet device, the URLs are:"
echo "  https://<this-host>.<tailnet>.ts.net/        → Open WebUI"
echo "  https://<this-host>.<tailnet>.ts.net:8443/   → n8n"
echo
echo "Run \`tailscale status\` for the exact host/tailnet names."
