# Architecture

## Diagram

```mermaid
flowchart TD
    P[the operator] --> TS[Tailscale Serve - TLS]
    TS --> OW[Open WebUI]
    TS --> N8N[n8n]
    TS --> SPA[Scheff SPA]
    TS --> CK[Cockpit]
    TS --> SSH[SSH]

    SPA --> N8N
    N8N --> RUN[scheff-runner]
    RUN --> FOR[forager]
    RUN --> VAULT
    RUN --> LL
    FOR --> LL
    FOR --> WEB[(Public web + Tavily)]
    N8N --> OW

    OW --> LL[LiteLLM]
    N8N --> LL
    LL --> OAI[OpenAI]
    LL --> ANT[Anthropic]

    N8N --> VAULT[(ScheffVault — Markdown)]
    N8N --> EMAIL[(Gmail read-only — phase 2)]
    N8N --> INT[scheff-intake]
    INT --> GMAIL[(Gmail read-only — intake's own client)]
    INT --> N8N
    INT --> RDR[scheff-reader]

    COD[scheff-coder] --> VAULT
    COD --> LL
    COD --> GH[(GitHub: coder/slug, draft PR)]
    COD --> SBX[scheff-coder-sandbox]
    SBX --> LL
    SBX --> EGR[scheff-coder-egress]
    EGR --> REG[(github.com clone, module registries)]

    OW --> PG[(Postgres)]
    N8N --> PG
    LL --> PG
```

## Service responsibilities

| Service | Responsibility | Network | Persistence |
|---|---|---|---|
| Tailscale Serve | TLS termination (Tailscale-issued certs) and proxy to loopback-bound services (replaced Caddy) | host | none |
| Scheff SPA | Dashboard, inbox, projects (status, rename; bodies link to the writer), research reports; `/reading` redirects to the reader, and the reading strip shows the queue's picks, which the reader hands out; usage and cost per project and run, read from LiteLLM's spend log; vault read-only, writes via n8n webhooks; opens only for the operator's tailnet login | `scheff-net` + `scheff-spa-front` (Serve's path) + `127.0.0.1:8444` | none (reads vault) |
| scheff-runner | Research orchestration; writes only `04_Projects/<slug>.md` + its `research/` subtree | `scheff-net`, `research` profile | vault |
| scheff-reader | Reading list (queue, saved library, interests manager, the gather, started by n8n's 06:30 schedule, newsletters from intake); writes only `07_Reading/` and, on an operator action, `06_Reference/interests.md` | `scheff-net` + `scheff-reader-front` (Serve's path) + `127.0.0.1:8446`, `reader` profile | vault |
| scheff-writer | Writing surface (editor, Transform, chat, revisions, sources by URL via forager / pasted text / PDF upload); writes only a project's body, `revisions/`, `sources/`, `attachments/` and `chat.md` | `scheff-net` + `scheff-writer-front` (Serve's path) + `127.0.0.1:8445`, `writer` profile | vault |
| forager | Fetches and scores sources for research; refuses non-public addresses | `scheff-net`, `research` profile | none |
| Open WebUI | Chat UI; admin manages providers | `scheff-net` internal | Postgres `openwebui` + `data/open-webui` |
| LiteLLM | Provider gateway; spend tracking | `scheff-net` internal | Postgres `litellm` |
| n8n | Workflow engine; reads Gmail for the summary (phase 2), writes vault; schedules intake's poll | `scheff-net` internal | Postgres `n8n` + `data/n8n` |
| scheff-intake | Mail intake: reads Gmail (own client, `gmail.readonly`) and routes labelled mail to the capture webhook, research-create, or the reader | `scheff-net` only, `intake` profile | `data/intake` (processed record) |
| scheff-coder | Coding agent service: approved coding projects from the vault, a LiteLLM key per run, the sandbox, the bundle check, the push of `coder/<slug>` and the draft PR; writes only `04_Projects/<slug>.md` + its `coding/` subtree | `scheff-net` + `coder-net`, `coding` profile | vault |
| scheff-coder-sandbox | The only place model-written code runs: clone, engine with a tool allowlist, the repository's checks, a git bundle back | `coder-net` only (internal), `coding` profile | volumes `coder-work`, `coder-engine`; `data/coder` (transcripts) |
| scheff-coder-egress | The sandbox's only way out: `CONNECT` on 443 to an allowlist of hosts, public addresses only | `coder-net` + its own `coder-out` bridge, `coding` profile | none |
| Postgres | Durable app data; separate dbs/users per service | `scheff-net` internal | `data/postgres` |
| Cockpit | Host management (runs on host, not in Docker) | bound to `tailscale0` | host config |

## Trust boundaries

- **Public Internet → host**: blocked at firewall and at the Ubiquiti edge. No port forwards.
- **Tailnet → Caddy**: only ingress to the application stack.
- **Caddy → app services**: cleartext on `scheff-net` — the encryption boundary is Tailscale + Caddy.
- **App service → Postgres**: per-service credentials; no service can read another's data.
- **n8n → external (Gmail, LLM providers)**: outbound only; credentials in n8n's encrypted store, never in vault files or logs.
- **forager → public web**: outbound fetches of untrusted URLs (from email seeds and search results). Connections to loopback, private, link-local and tailnet addresses are refused at dial time, so untrusted input can't reach internal services.
- **scheff-runner → vault**: read-write mount, but code-enforced write scope (one project's master file + its `research/` folder). Holds no OpenWebUI credentials; n8n publishes reports.
- **SPA → scheff-reader**: read-only. The dashboard's token reads one list (the queue's picks) and opens nothing else; it can't start a gather or write to the library.
- **SPA → LiteLLM**: two keys of the dashboard's own, never the master key. The search key may only embed queries; the usage key may only read the spend log and the tag totals, as a view-only user that can't call a model or change anything.
- **Browser → scheff-reader's tracked links**: `/go/<id>` is the reader's one path that answers without a session. Its signed link counts one open of one item and forwards to that item's stored web address, nothing else.
- **scheff-coder → vault, GitHub**: read-write vault mount with a code-enforced scope (one coding project's front matter, Log and `coding/`); pushes only `coder/<slug>` with a per-push installation token, never `main`, never force. Holds the GitHub App key and the gateway's admin key; never runs model-written code.
- **scheff-coder-sandbox → the world**: none. An internal network; the egress proxy tunnels only to allowlisted public hosts on 443. The sandbox holds one budget-capped model key per run and no vault.

## Out of scope for MVP

Local inference (Ollama), observability stack (Grafana/Prom/Loki), multi-user, a separate work profile. See [roadmap.md](roadmap.md).
