# Scheff of Staff — Open WebUI with Tracked Therapy branding baked in.
#
# Extends the upstream Open WebUI image and overlays a small set of
# static assets so branding is part of the image (IaC) instead of
# admin-UI database state. After `docker compose build open-webui &&
# up -d open-webui`, every container has the correct logo, favicon,
# and custom CSS regardless of whether the database was wiped or
# someone fat-fingered the admin panel.
#
# Source paths (host, relative to build context = repo root):
#   design/logo.png             — Scheff radar logo, 512x512
#   design/favicon.png          — Same logo, 64x64
#   config/open-webui/brand.css — Tracked Therapy palette overrides
#
# Destination paths (inside Open WebUI image):
#   /app/build/static/logo.png
#   /app/build/static/favicon.png
#   /app/build/static/custom.css
#
# IMPORTANT: there are TWO `static/` dirs in the image. The
# served-at-runtime path is `/app/build/static/` (where SvelteKit
# emits its public assets at build time). `/app/backend/open_webui/
# static/` also exists and looks tempting — it's the source-code
# copy — but Open WebUI's FastAPI mount serves /static/* from
# `/app/build/static/` only. Writing to backend/open_webui/static/
# is a silent no-op (cost me a debug cycle on 2026-05-25).
#
# /static/custom.css is referenced unconditionally by app.html in
# every Open WebUI version from 0.6.x forward (verified against
# v0.9.5/src/app.html). Empty by default; populated by us.

ARG OPEN_WEBUI_VERSION=v0.9.5
FROM ghcr.io/open-webui/open-webui:${OPEN_WEBUI_VERSION}

# Open WebUI runs as a non-root user; copy with explicit ownership
# so the upstream entrypoint can read these files. The exact UID/GID
# come from the upstream Dockerfile's UID/GID build args (defaults
# to 0/0 if not set; either way the assigned chown is harmless).
COPY --chown=0:0 design/logo.png /app/build/static/logo.png
COPY --chown=0:0 design/favicon.png /app/build/static/favicon.png
COPY --chown=0:0 config/open-webui/brand.css /app/build/static/custom.css

# Remove the "(Open WebUI)" suffix that upstream env.py appends to
# any non-default WEBUI_NAME. Without this patch, setting
# WEBUI_NAME=Scheff of Staff renders as "Scheff of Staff (Open WebUI)".
#
# Legality: Open WebUI's LICENSE clause 4 prohibits altering branding,
# with exception (i) for deployments where end users ≤ 50 in any 30-day
# rolling period. This deployment is single-operator, well under the
# threshold. Attribution is preserved in:
#   - the UI footer (Powered by Open WebUI + LiteLLM + n8n, via brand.css)
#   - ATTRIBUTIONS.md at the repo root
#   - this Dockerfile comment
#
# The python one-liner is used over sed because sed against a multi-
# line indent-sensitive Python block is fragile. The `assert new != s`
# fails the build loudly if upstream env.py shape ever changes — better
# than a silent no-op.
RUN python3 -c "import pathlib; p = pathlib.Path('/app/backend/open_webui/env.py'); s = p.read_text(); old = \"if WEBUI_NAME != 'Open WebUI':\n    WEBUI_NAME += ' (Open WebUI)'\"; new_block = '# Scheff of Staff fork: suffix appending disabled (LICENSE clause 4 exception (i): <50 users; attribution preserved in UI footer + ATTRIBUTIONS.md)\npass'; out = s.replace(old, new_block); assert out != s, 'env.py patch target not found; upstream may have changed shape'; p.write_text(out)"

# Iteration hint: to test a CSS edit without rebuilding the image
# from scratch, bind-mount config/open-webui/brand.css into the
# container at /app/backend/open_webui/static/custom.css. The
# committed-image path stays the source of truth for prod.
