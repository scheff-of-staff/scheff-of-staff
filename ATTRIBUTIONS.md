# Third-party attributions

Scheff of Staff is built on a stack of open-source components. This file
catalogs each dependency, its license, and any obligations the license
places on this deployment. Update when adding or removing components.

If you're a contributor or fork operator: keep this file accurate.
Several of these licenses require attribution to be preserved in any
redistribution, and some (notably Open WebUI) place additional
constraints on branding alterations.

## Application stack (containers)

| Component | Version pin | License | Notes |
|---|---|---|---|
| [Open WebUI](https://github.com/open-webui/open-webui) | `v0.9.5` (extended) | [Open WebUI License](https://github.com/open-webui/open-webui/blob/main/LICENSE) (BSD-3-Clause + branding clause) | The chat UI. We extend the upstream image (`compose/open-webui/Dockerfile`) and overlay branding assets. License clause 4 prohibits altering Open WebUI branding **except** for deployments with 50 or fewer end users in any rolling 30-day window (exception (i)). A personal or small-team deployment qualifies. If yours grows past that, drop the branding overlay (build from the upstream image) or obtain a licence from Open WebUI. Attribution is preserved in the UI footer and in this file. |
| [LiteLLM](https://github.com/BerriAI/litellm) | `v1.108.26-lts` | [MIT](https://github.com/BerriAI/litellm/blob/main/LICENSE) | Model gateway in front of OpenAI / Anthropic. |
| [n8n](https://github.com/n8n-io/n8n) | `1.78.0` | [n8n Sustainable Use License](https://github.com/n8n-io/n8n/blob/master/LICENSE.md) | Workflow engine (not open source in the OSI sense). The licence permits self-hosting and modification for your own or internal business use; offering it to others as a paid or hosted service, or in a competing product, needs a commercial licence from n8n. Check the licence before running Scheff for anyone but yourself or your organisation. |
| [Qdrant](https://github.com/qdrant/qdrant) | `v1.11.0` | [Apache 2.0](https://github.com/qdrant/qdrant/blob/master/LICENSE) | Vector store for the dashboard's search. |
| [PostgreSQL](https://www.postgresql.org/) | `16-alpine` | [PostgreSQL License](https://www.postgresql.org/about/licence/) (BSD-style) | Storage for all services. |
| [Tailscale (client)](https://github.com/tailscale/tailscale) | host package | [BSD-3-Clause](https://github.com/tailscale/tailscale/blob/main/LICENSE) | Mesh networking client on the host. The Tailscale control plane is a hosted commercial service; this codebase only ships the open-source client. |
| [Cockpit](https://cockpit-project.org/) | host package | [LGPL-2.1+](https://github.com/cockpit-project/cockpit/blob/main/COPYING) | Host admin UI. |
| [Docker Engine](https://docs.docker.com/engine/) + [Compose](https://github.com/docker/compose) | host package | [Apache 2.0](https://github.com/docker/docker-ce/blob/master/LICENSE) | Container runtime + orchestration. |
| [Ubuntu Server](https://ubuntu.com/server) | 24.04 LTS or later | Various (per-package) | Host OS. |

## Scheff SPA dependencies (Go)

| Component | License | Notes |
|---|---|---|
| [yuin/goldmark](https://github.com/yuin/goldmark) | [MIT](https://github.com/yuin/goldmark/blob/master/LICENSE) | Markdown → HTML in the SPA's brief rendering. |
| [adrg/frontmatter](https://github.com/adrg/frontmatter) | [MIT](https://github.com/adrg/frontmatter/blob/master/LICENSE) | YAML front-matter parser. |
| [BurntSushi/toml](https://github.com/BurntSushi/toml) | [MIT](https://github.com/BurntSushi/toml/blob/master/COPYING) | Indirect, through adrg/frontmatter. |
| [go-yaml/yaml v2](https://github.com/go-yaml/yaml) | [Apache 2.0 and MIT](https://github.com/go-yaml/yaml/blob/v2/LICENSE) | Indirect, through adrg/frontmatter. |
| [htmx](https://htmx.org/) | [Zero-clause BSD (0BSD)](https://github.com/bigskysoftware/htmx/blob/master/LICENSE) | Frontend interactivity. Vendored at `spa/static/htmx.min.js`. |
| [Vollkorn](https://github.com/FAlthausen/Vollkorn-Typeface) typeface | [SIL Open Font License 1.1](spa/static/fonts/OFL.txt) | Vendored at `spa/static/fonts/`. The OFL requires its text and copyright notice to travel with the font files: keep `OFL.txt` beside them. |

## Packages

forager, scheff-runner, scheff-writer, scheff-reader and scheff-intake are part of this project (Apache 2.0, separate repositories) and use the Go standard library only. The demo's stub model (`demo/stub-model/`) does too.

## Container base images

| Image | License | Notes |
|---|---|---|
| `golang:1.26.11-alpine` | Go: [BSD-3-Clause](https://go.dev/LICENSE); Alpine packages under their own licences | Build stage only; not part of any shipped image. |
| `gcr.io/distroless/static-debian12:nonroot` | [Apache 2.0](https://github.com/GoogleContainerTools/distroless/blob/main/LICENSE); contains Debian packages (ca-certificates, tzdata, base-files) under their own licences | Runtime base of the package images and the stub model. |
| `alpine:3.23` | Alpine packages under their own licences, including BusyBox (GPL-2.0) | Runtime base of the dashboard image, which is built locally and not distributed. |

## Development and CI tools (not shipped)

pytest (MIT), PyYAML (MIT), Pygments (BSD-2-Clause), govulncheck (BSD-3-Clause) and gitleaks (MIT) run in tests and CI only; `tests/requirements.txt` and `.github/workflows/ci.yml` pin them.

## Cloud-side providers

| Provider | License / ToS | Notes |
|---|---|---|
| [OpenAI API](https://openai.com/policies/services-agreement) | Commercial ToS | Used via LiteLLM for chat + capture inference. |
| [Anthropic API](https://www.anthropic.com/legal/commercial-terms) | Commercial ToS | Used via LiteLLM for chat + capture inference. |
| [Google Cloud (OAuth, Gmail API)](https://cloud.google.com/terms) | Commercial ToS | Read-only Gmail access via the `googleOAuth2Api` n8n credential, scope pinned to `gmail.readonly`. |

## Brand assets

- **Tracked Therapy palette and "Scheff" identity** (`design/`, `config/open-webui/brand.css`): original work; reused across SPA, Open WebUI, and email templates.
- **Logo and favicon**: original work in `design/logo.png` and `design/favicon.png`.

## License modifications and patches

Where we've modified upstream code, the modification is noted in the file:

- `compose/open-webui/Dockerfile` — extends the upstream Open WebUI image with branding overlays and a one-line patch to `backend/open_webui/env.py` that suppresses the auto-appended `(Open WebUI)` suffix. Permitted by Open WebUI LICENSE clause 4 exception (i). Attribution preserved in the UI footer (via `brand.css`) and in this document.

## How to update this file

When you add a new dependency in a `Dockerfile`, a `compose/docker-compose.yml` image pin, a `go.mod` entry, or by vendoring a static asset:

1. Note its license (check the project's `LICENSE` or `package.json` / `go.mod` / image labels).
2. Add a row to the relevant table above with the version pin and license slug.
3. Read the license terms for any attribution, branding, source-distribution, or notice-file requirements. If anything is non-trivial, capture it in the "Notes" column.

Don't ship a new third-party dependency without updating this file in the same commit.
