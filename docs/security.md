# Security Model

Security assumptions, posture, and known limits for the MVP. Update whenever the trust boundary or threat model changes.

## Threat model

| Adversary | In scope? | Mitigation |
|---|---|---|
| Untrusted Internet | Yes | No public exposure; Tailscale-only |
| Untrusted email / prompt injection | Yes | Read-only Gmail scope; sanitized prompts; no tool execution |
| Compromised LLM provider | Partial | No secrets in prompts; minimum data sent; spend caps |
| Hostile co-resident on the LAN | Yes | Services bound to `tailscale0` or `scheff-net`; UFW default-deny |
| Hostile package supply chain | Partial | Pinned versions + digests; Trivy/OSV scans; minimum deps |
| Physical access to the host | Out of scope (MVP) | Disk encryption deferred |
| Insider | Out of scope (single user) | — |

## Controls

### Network
- All app services bound to `scheff-net` (internal Docker network) or `tailscale0`.
- Caddy is the only ingress; binds `tailscale0` and terminates TLS using Tailscale-issued certs.
- UFW default-deny inbound; explicit allow on `tailscale0`.

### Authentication
- SSH: key-only, root disabled, password auth disabled.
- Open WebUI: signup disabled, admin = the operator.
- n8n: built-in auth; reachable only behind Caddy on Tailscale.
- Cockpit: PAM via the operator system user (`scheff_user` in the deploy's settings); bound to `tailscale0`.
- Dashboard: the operator's tailnet login through Tailscale Serve, and nothing else (*Dashboard sign-in* below).

### Secrets
- No plaintext secret is stored on the controller or in git (the controller keeps only encrypted copies: `secrets-backup/`, and the retired vault after `make secrets-switch`). The deploy's settings
  (`settings.yml`: sudo user, host name, timezone, tailnet, SSH public
  keys) are not secrets; the file is gitignored because it names the
  operator's machines.
- The secrets store (`scheff-secrets`, [secrets.md](secrets.md)) keeps
  the values on the server in one age-encrypted file,
  `/opt/scheff-of-staff/secrets/store.age` (root, 0700). It opens with a
  server key sealed by `systemd-creds` (TPM2-bound when there's a chip,
  otherwise a root-only host key) or with the recovery key, which is
  shown once and kept offline by the operator. No command takes a value
  as an argument or prints one; values come from a hidden prompt or
  stdin, and the activity log records names and actions only. Generated
  tokens are 192 random bits, hex; optional API tokens stay unset (API
  off) until asked for by name. A value marked `rotate = "never"`
  (n8n's credential key) can't be replaced. The deploy installs the
  command from a pinned release and refuses it if its SHA-256 differs.
- The stack reads the secrets from `secrets.env` (mode 0600, owned by
  the operator, never in git), which the deploy renders from the store;
  `.env` holds settings only. Root on the server can open the store and
  read `secrets.env`: that's the trust boundary, as it was for `.env`.
- The secrets catalog (`config/secrets.toml`) lists every secret by
  name: what it's for, the services that get it, how it's made and
  rotated, and whether it's required. It holds no values. A required
  secret missing from the store stops the deploy, naming it, before the
  stack starts; `make secrets` reports names, lengths and dates only.
- Copies of the store: the nightly backup and the copy each deploy
  fetches to the controller hold the ciphertext and the recovery key's
  public half, never the sealed server key, so a copy opens only with
  the recovery key.
- `make secrets-copy NAME=…` fetches a value for the few
  that have to be pasted (sign-in tokens, the Open WebUI tool's valve),
  it reads that one line of `secrets.env` over SSH into the controller's
  clipboard tool on stdin; never on screen, in a file or on a command
  line. The server's journal records each copy by name
  (`journalctl -t scheff-secrets`). Deploy-only and unused names are
  refused.
- The Tailscale auth key, needed once to join a new host, is asked for
  (hidden, `no_log`) only when the host isn't on the tailnet, and isn't
  kept.
- Before the store, the secrets lived in an Ansible vault on the
  controller. `make secrets-switch` moves them over SSH on stdin, from
  a `no_log` task, and leaves the vault encrypted at
  `ansible/retired-vault.yml` (gitignored) as an offline copy.
- The model-provider keys live only in LiteLLM's database, as credentials the models name (S2d): not in the store, `.env`, `secrets.env` or any container's environment, and Open WebUI never sees them. They're set with a hidden prompt (`make litellm-credentials`) or the admin UI. What LiteLLM stores is encrypted with `LITELLM_SALT_KEY`, a store secret marked `rotate = "never"`, so it can't be replaced by accident.
- Open WebUI talks to LiteLLM with its own ordinary key (`OPENWEBUI_LITELLM_KEY`, alias `scheff-open-webui`), not the master key, so the chat app can't create or delete keys or users. The deploy registers it (`scripts/litellm_keys.py`); a rotation replaces the old key under the same alias.
- The dashboard has two keys of its own, not the master key. Its search key (`SPA_LITELLM_KEY`, alias `scheff-dashboard-search`) may call only `/embeddings`. Its usage key (`SPA_USAGE_KEY`, alias `scheff-dashboard-usage`) may call only `/spend/logs/v2` and `/spend/tags`, and belongs to a view-only admin user (`proxy_admin_viewer`), whom LiteLLM refuses every model call and every write. The route limits are the key's own `allowed_routes`, which LiteLLM checks on every request, whatever the role. The deploy registers both the same way.
- LiteLLM's admin UI (S2d) is a new admin surface. It's published on
  `127.0.0.1:8448` only and on the tailnet by Tailscale Serve (never
  Funnel), with its own login: user `admin` (a setting) and
  `LITELLM_UI_PASSWORD`, a generated store secret fetched with `make
  secrets-copy`. With `UI_PASSWORD` set, the master key is refused as a
  UI password; LiteLLM locks an address out for five minutes after ten
  wrong passwords in a minute. The same port also serves LiteLLM's API,
  so a tailnet device holding a LiteLLM key (the master key, or a
  service's own) can call models there, as it could from inside the
  stack. Signed in, the UI can change model settings and credentials;
  its credentials list shows stored values masked. Once the operator
  has an admin account of their own, `make litellm-env-login ARGS=off`
  turns the shared `admin` sign-in off for the install (LiteLLM's
  `disable_env_credential_login`, kept in its database; refused while
  no other admin exists). The master key, held only by the services
  and the server, can turn it back on.
- n8n credential store encrypted with `N8N_ENCRYPTION_KEY`.

### Email handling (phase 2)
- OAuth scope `gmail.readonly` only.
- Workflow operates on metadata + snippets, not bodies; nothing archived raw.
- Prompt-injection-resistant preamble (see [CONTRIBUTING.md](../CONTRIBUTING.md), "Untrusted content").
- Two separate Gmail credentials, both read-only: n8n's (`gmail_summary`)
  and scheff-intake's (below). Neither container sees the other's.

### Intake (scheff-intake)

- **Read-only twice over.** Its only Gmail calls are `messages.list`
  and `messages.get`, and a token granted any scope beyond
  `gmail.readonly` is refused, at consent (`make auth`) and at every
  token refresh, so a wider grant can't creep in later.
- **Its own credential.** A Desktop OAuth client used by nothing else;
  consent runs once on the controller (loopback redirect, PKCE, random state)
  and the refresh token lives only in the secrets store and the intake
  container's environment.
- **Not reachable.** No host port and no Tailscale Serve: only n8n's
  schedule calls it, over the compose network, with
  `INTAKE_API_TOKEN`.
- **Routes, doesn't interpret.** Captures get sender, subject and
  Gmail's snippet (never the body), research requests get the parsed
  body, newsletters go whole to the reader, which allowlists senders
  before any model sees the text. All of it is untrusted input to those
  pipelines, as before.
- **Metadata-only logs**: counts, message keys, HTTP statuses. Response
  bodies from destinations are never read into errors.
- **Reader intake token** (`READER_INTAKE_TOKEN`) opens only the
  reader's newsletter endpoint, and the reader's other tokens don't
  open it.

### Logging
- No prompt or response content in logs.
- Metadata only: timestamp, provider, model alias, request count, token estimate, status. See [CONTRIBUTING.md](../CONTRIBUTING.md), "Logging".
- The gateway's spend log is the per-call usage record (model, tokens, cost, duration). Packages label each call with tags and a session id ([contracts.md](contracts.md), "Usage labels"): slugs and ids only, never a title, a prompt, a question or an answer; the values are limited to a character set a header carries cleanly. The gateway's own prompt storage stays off: `config/litellm/config.yaml` sets `store_prompts_in_spend_logs: false`, which also stops the admin UI turning it on (a setting the config file sets can't be changed there), and compose never passes the `STORE_PROMPTS_IN_SPEND_LOGS` variable. `tests/config/test_gateway_settings.py` keeps it that way; turning it on would put prompt and response content in the database.
- Spend rows are kept 400 days (`maximum_spend_logs_retention_period`), then deleted by the gateway's daily cleanup; the test keeps the window at a year or more.

### Writer (scheff-writer)

- **Signed in, not just on the tailnet.** A shared token (in the secrets store)
  gates every page and API call. Browsers get an HttpOnly,
  SameSite=Strict, Secure cookie holding an HMAC of the token. With
  `scheff_operator_tailnet_login` set, the operator's own tailnet login
  opens the pages too (see *Tailnet sign-in* below).
- **No cross-site writes.** Go's `CrossOriginProtection` rejects
  state-changing requests that don't come from the writer's own pages.
- **Write scope is the boundary.** Slugs and file names are validated
  and every path is re-checked after cleaning; the writer can touch only
  a project's body and its `revisions/`, `sources/`, `attachments/` and
  `chat.md`. Images are checked by content (magic bytes), not by name.
- **Drafts are untrusted model input.** Transform output is shown for
  review and saved only on Accept; chat never edits the draft.
- **Sources never fetched by the writer itself.** URL sources go
  through forager's address guard. Fetched pages, pasted text and
  PDFs are framed as untrusted in the extraction prompts (ported
  unchanged from the ingest workflow) and the model returns JSON only.
  PDF uploads are checked by content (`%PDF-`), capped at 30 MB,
  read in memory and never stored; only the extract is saved.
- **The JSON API is a separate credential.** `/api/v1/` is off unless
  `WRITER_API_TOKEN` is set, and it accepts only that token (as a
  bearer header). The sign-in token and cookie don't work there, and
  the API token works nowhere else, so a script's access can be revoked
  without signing the browser out. Calls are capped (1 MiB body,
  `WRITER_API_MAX_CONCURRENT` in flight, 429 beyond), the model is
  limited to `WRITER_API_MODELS`, unknown projects are 404 (never
  created), and logs carry metadata only. Callers can pass
  `"history": false, "persist": false` so automated runs (red-team
  probes, batch jobs) neither read nor write a project's `chat.md`.

### Reader (scheff-reader)

- **Signed in, not just on the tailnet**, as the writer: a store-held
  token gates every page and action; the browser cookie holds an HMAC
  of it, or the operator's tailnet login opens the pages (see
  *Tailnet sign-in* below). Cross-site writes are refused
  (`CrossOriginProtection`).
- **Write scope is the boundary.** Item paths are a known folder plus a
  validated file name, re-checked after cleaning; the reader writes only
  `07_Reading/` and `06_Reference/interests.md`.
- **`06_Reference/` only on an operator action.** The reader adds or
  removes an interest when you do it in its UI, never on its own
  judgment (contracts 0.2): it reads untrusted web and newsletter text,
  so it must not be able to steer its own inputs.
- **Item text is untrusted** and escaped on every page (`javascript:`
  links neutralised).
- **The gather can't reach the host's network.** RSS feeds are fetched
  with a non-public-address guard on every connection (as forager has);
  web pages go through forager. Model output (RSS classification) is
  parsed as JSON and used only for scores and labels.
- **API token** (`READER_API_TOKEN`): the only credential
  `/api/v1/` accepts (except the newsletter endpoint), and accepted
  nowhere else. n8n holds it to start the gather and to save links
  (`POST /api/v1/saved`): the reader is the only writer of
  `07_Reading/`, and it writes every saved value quoted with newlines
  folded, so a captured link's text (which can come from email) can't
  add front-matter lines.
- **Tracked links** (`/go/<id>?t=<signature>`, reader 0.6.0) answer
  without a session, because they are followed from places that hold
  none. The link is the credential and a small one: it counts one open
  of one item and forwards to that item's stored web address, nothing
  else. The signature is an HMAC keyed from the sign-in token (never
  the token), required even from a signed-in browser; the destination
  is never taken from the request; every refusal is the same 404; the
  redirect sends no referrer, so the article's site doesn't learn the
  reader's address. Rotating `READER_TOKEN` ends every old link.
- **Picks token** (`READER_PICKS_TOKEN`): the dashboard's reading
  strip asks the reader what to read next with it, over the stack's
  network. It reads that one list (`GET /api/v1/picks`) and opens
  nothing else, and no other token opens that endpoint. The dashboard
  holds no other reader token, so it can't start a gather or write to
  the library. It links only to a path shaped like a tracked link, on
  the reader's own address, and shows the reader's text escaped: item
  titles and summaries come from the web.

### Dashboard sign-in

The dashboard used to have no sign-in of its own: anyone who reached
its address on the tailnet could use every page and action, including
research and the brief (which spend) and coding replies.

- **The operator's login, or nothing.** Every page and action needs the
  operator's tailnet login, believed only on Serve's path, as for the
  reader and writer below: the dashboard has its own front network
  (`scheff-spa-front`, a fixed /29 only it joins, highest
  `gw_priority`). It has no token to fall back to. Anyone else gets a
  403 page that says why (no login set, not through Serve, no login
  sent, someone else) and never whose login it wanted; an htmx request
  is told to reload so that page shows.
- **Denied by default.** With `scheff_operator_tailnet_login` unset the
  dashboard turns everyone away. `scheff_dashboard_sign_in: false`
  (`SCHEFF_SIGN_IN=off`) lets anyone who reaches it in: a rollback
  switch, logged as a warning at every start. The demo uses it: it has
  no Serve in front, listens on loopback and holds made-up data. Only a
  plain false turns it off; a typo keeps the sign-in.
- **Open without sign-in:** the container's health check (`/healthz`)
  and the static files (`/static/`, the favicon), reads only, on clean
  paths only. They are in the public repo already.
- **No cross-site writes, anywhere.** The login is ambient: the browser
  sends it with requests another site starts, and Serve names the
  operator on those too. So every write passes Go's
  `CrossOriginProtection`, with sign-in on or off. The coding page's
  writes always did. The other ten (capture and its updates, project
  status and rename, new research, answers to the researcher, the brief
  refresh, search and the re-index) used to accept a post that another
  site made through the operator's browser.
- **Logs:** one line per turned-away request (`signin: turned away`),
  with the method, the path's first two segments, the reason, the
  browser's `Sec-Fetch-Site` and the kind of device. Never the login.
- **Accepted:** as for the reader and writer, a process on the host can
  reach the published port and set the header (the host is the admin
  boundary), and a device signed in to the operator's tailnet opens the
  dashboard with no further step.

### Dashboard usage pages

A research or coding project's *Usage* section and `/usage` show what
the model calls cost, from the gateway's spend log
([operations](operations.md#usage-and-cost)).

- **Reads only, with a key that can only read.** The dashboard calls
  LiteLLM's `GET /spend/logs/v2` and `GET /spend/tags` with its usage
  key (`SPA_USAGE_KEY`). LiteLLM refuses that key every other route
  (its `allowed_routes`), and its owner's view-only role
  (`proxy_admin_viewer`) refuses model calls and writes besides. The
  role is also what lets it read every call's spend, not only its own.
  Search embeds queries with a second key (`SPA_LITELLM_KEY`) that may
  call only `/embeddings`. The dashboard no longer holds the master key.
- **No content.** The spend log holds numbers, models and labels. It
  holds no prompts or replies: `store_prompts_in_spend_logs` is pinned
  off (see *Logging*), and the pages show only those fields.
- **Behind the sign-in**, like every dashboard page. The usage pages
  send the coding page's content policy (scripts from the dashboard
  only, no framing) and `Cache-Control: no-store`.
- **Checked input.** A slug must be a project's slug and a run id must
  have a run id's form (`20261226T100000Z`) before either goes into a
  query; a project that isn't research or coding has no usage to read.
  The period is one of three named ones. What the gateway returns
  (models, tags, sessions) is shown escaped, since any key holder can
  log a call with any tag.
- **Bounded.** Each page has 25 seconds for its reads; a project reads
  at most its newest 10,000 calls, a run 2,000, and a period's days are
  asked four at a time.
- **Logs:** a failed read logs the project's slug and the gateway's
  status or network error, never an answer's body or the key.

### Tailnet sign-in (reader and writer)

Off unless `scheff_operator_tailnet_login` is set. Then the reader
(0.8.0+) and writer (0.7.0+) let that one login in without the token,
on any of its devices.

- **Serve names the visitor.** Tailscale Serve adds the visitor's login
  (`Tailscale-User-Login`) to each request it proxies and removes any
  copy the visitor sent. It sends none for tagged devices or Funnel.
- **Only Serve's path counts.** A container on `scheff-net` can reach
  the packages directly and set any header, and most of the stack's
  containers keep `NET_RAW`, so one could answer for `scheff-net`'s
  gateway address. So each package has a front network of its own
  (`scheff-reader-front`, `scheff-writer-front`: a fixed /29 that only
  it joins, with the highest `gw_priority`, so its published loopback
  port lands there). A package believes the header only on a
  connection from that network's gateway (the host, where Serve runs)
  arriving on its address in that network. Anything else, and the
  header is ignored: the sign-in page asks for the token as before.
- **The login opens pages, not APIs.** `/api/v1/`, intake and picks
  keep their own tokens; cross-site writes are refused as before.
- **Nothing personal in the repo or the logs.** The login lives in the
  gitignored `settings.yml` and the host `.env`; the packages log only
  why a login didn't count (`tailnet=not-via-serve`, `no-login`,
  `other-login`), never the login.
- **Accepted:** a process on the host that connects to the published
  port can set the header; the host is the admin boundary already
  (`system-admin`). And a device signed in to the operator's tailnet
  login opens both packages with no further step, so the device's own
  lock and Tailscale's key expiry are the guard, as for the dashboard.

### Research network

See [research-network.md](research-network.md) and [research.md](research.md).

- **Untrusted input everywhere.** Research requests (email/form/chat)
  and every fetched page are framed as untrusted data in prompts. Model
  output is parsed as JSON and schema-validated before any write.
- **Write scope is the boundary.** scheff-runner can write only
  `04_Projects/<slug>.md` and `04_Projects/<slug>/research/**`, with a
  slug regex and a post-clean path-prefix check.
- **No internal fetches (SSRF).** forager's fetcher refuses loopback,
  RFC 1918, link-local (including cloud metadata), multicast, ULA and
  100.64.0.0/10 addresses on every connection, including redirects.
- **The validator is a quality gate, not a security control.** It
  reduces unsupported claims; it doesn't stop a malicious source from
  being quoted. The write scope above is the boundary.
- **Spend caps.** Each project has `budget_usd`; the runner checks
  LiteLLM-reported spend before every model call and parks the project
  when it's reached.
- **Least-privilege credentials.** The runner holds a LiteLLM key and its
  own forager token only. The OpenWebUI API key lives in n8n (for
  publishing). Separate shared secrets for the runner and the
  research-create webhook.
- **n8n API key (admin-level).** `SCHEFF_N8N_API_KEY` gives full n8n
  API access. It is rendered into `secrets.env` and used only by the
  scripts in `workflows/_loader/` (retire, update, activate), each of
  which hands it to a single
  `docker exec` by variable name; no container has it in its
  environment. Rotate it in n8n (Settings → n8n API) if exposed.
- **One forager token per caller, each held to its providers.** The
  runner, the writer and the reader each have their own
  token (`FORAGER_{RUNNER,WRITER,READING}_TOKEN`); forager logs
  which caller asked and signs callbacks with that caller's token. The
  writer may only fetch the URLs it is given (`seeds`); only the runner
  and the reading list may run paid Tavily searches. A request outside
  a caller's providers is refused (403). Rotate one token without
  touching the others.
- **Third-party query disclosure.** Search queries (derived from your
  request) are sent to Tavily. Don't put anything in a research request
  you wouldn't type into a search engine.
- **OpenWebUI tool.** "Start Research" is enabled per chat, not
  globally. It's admin-only and hard-capped ($3, brief/standard, 5 per
  day), and the webhook re-validates input. An enabled tool in a chat
  could still be triggered by injected text in that chat's context;
  the caps bound the damage.
- **Questions and answers (R4).** The runner can pause and ask; it
  has no way to send anything. The dashboard holds
  `RUNNER_ANSWER_TOKEN`, which the runner accepts only on the
  dashboard's routes: list questions, post answers, read the
  housekeeper's summary and, since scheff-runner 0.5.5, run a stopped
  project again (next point). `POST /jobs` and `GET /status` need
  `RUNNER_TOKEN` (n8n only). The runner ignores an answer token equal
  to the job token. Answers are capped (3 per round, 1000 characters each,
  checked by the dashboard and again by the runner), stripped of
  control characters and appended to the request as data, never as
  instructions. Questions the model writes are capped and cleaned the
  same way before they reach the page, which escapes them.
- **Run again.** The dashboard's token can put a stopped project
  (`failed` or `parked-budget`) back in the queue and set its budget,
  through the runner's `POST /retry`. This is more than that token
  could do before, so the limits are in the runner, not the page: only
  a stopped project (never a running, waiting or finished one), a
  budget above what was already spent and at most $100 (the limit for
  a new project, which the dashboard can already create through the
  research-create webhook), one line in the project's Log and one in
  the runner's log for every call. A compromised dashboard could
  therefore spend about $100, less what was already spent, on each
  project that is stopped at the time (the runner checks the budget
  between stages, so a run can end a little over it; a project made
  by hand without a cap stays without one). The dashboard's own route
  takes a POST only, refuses requests from another site by itself
  (Go's `http.CrossOriginProtection`) as well as behind the sign-in
  gate, checks the budget before it asks, and shows the runner's
  refusal as escaped text.
- **Housekeeper (H0).** The runner's scheduled cleanup deletes only
  files the runner made: saved state in `data/runner/state/`, and
  findings under a project's `research/` (through the same scoped vault
  code as every runner write; never symlinks or directories). Its
  scope file is rendered by the deploy and mounted read-only, the
  runner accepts only two `allow` values, and it's a dry run until
  settings say otherwise.
- **Saved state, no transcripts.** The runner persists no conversation
  transcripts. A paused project's saved state (queries, fetched source
  text, draft findings) is in `data/runner/state/`, mode 0600, outside
  the vault and never logged; it's deleted when the project finishes,
  and H0 prunes files older than 14 days (retention signed off
  2026-11-15). It isn't backed up.

### Coding agent (scheff-coder)

See [coding-agent.md](coding-agent.md), whose security section this
mirrors; the package is [scheff-coder](https://github.com/scheff-of-staff/scheff-coder).
Three containers under the `coding` profile: the service, the sandbox,
the egress proxy.

- **Write scope is the boundary.** The service writes
  `04_Projects/<slug>.md` (front matter and `## Log`) and
  `04_Projects/<slug>/coding/`; its code refuses any other path. The
  sandbox has no vault mount.
- **No lasting credential near model-written code.** The sandbox holds
  one LiteLLM virtual key per run, capped at the run's budget, bound to
  the coding aliases, expiring 15 minutes after the time limit and
  deleted when the run ends. The GitHub App key and the gateway's admin
  key are in the service only; the proxy holds nothing.
- **The engine cannot push.** The clone's remote is removed before the
  engine starts; results leave as a git bundle the service applies onto
  a fresh clone of the base and inspects.
- **No GitHub credential in the sandbox.** The service fetches the
  branch a run starts from with a read-only installation token (one
  repository, *Contents* and *Metadata* read, an hour) and uploads it
  to the sandbox as a git bundle, which the sandbox clones and deletes;
  the write token is minted only for the push. Tokens reach git through
  its environment, never a command line or a file. Public and private
  repositories take the same path.
- **One App, public, on several owners.** GitHub installs an App
  outside the organisation that owns it only once it is public. Anyone
  can then install it on their own repositories, which gives them
  nothing: tokens need the App's key, held by the service alone, and
  the service mints them only for repositories in the allowlist, on the
  installation settings name for each owner
  (`scheff_coder_github_installations`).
- **A second App for new projects (C7, scheff-coder 0.5.0).**
  Creating a repository needs GitHub's *Administration* permission,
  which also covers deleting one and changing its settings; there is no
  create-only permission. So it belongs to a second App, the maker,
  private to the one organisation new projects are created in
  (`scheff_coder_new_repo_owner`), and the coding App that runs the
  engine's output never holds it (the service refuses to start when
  both ids name one App). Its key (`CODER_MAKER_APP_KEY`) stays in the
  service, is used by `POST /projects` alone, never by a run, and
  mints a token per step with that step's permission only, scoped to
  the one repository once it exists. The code calls no GitHub route
  that deletes anything; a test pins the routes it may call. The
  repositories it created are the allowlist's second source
  (`repos.json`), written by that code path only, on a volume of the
  service's own (`data/coder-service`) that the sandbox never mounts:
  model-written code cannot widen the allowlist.
- **The text check (scheff-coder 0.5.0).** Before a brief, a guide, a
  project brief or a first task goes to the agent, *Check* asks the
  service to read it for intent toward the agent itself: rules in the service (hidden
  characters, encoded blocks, instructions to the agent, a secret
  beside a way out, guard rails switched off), then the small model,
  which reads the text as data between markers with an instruction to
  follow nothing in it, on a key minted for that one question (a
  25-cent cap, minutes long, one alias) and deleted after, so the text
  never travels on a key that could do more. Its answer is parsed as
  JSON and cut to size by the service; the dashboard escapes it as it
  does every fragment. The verdict is advice: nothing is refused over
  it, the operator still proposes, creates or approves, and neither
  side logs the text. Two model readings at once; a third is told to
  try again, so a flood of checks cannot run up the gateway's bill.
- **The maker key on the coding setup page (scheff-coder 0.5.0, and
  0.8.0 for a pasted key).** The page shows the maker App's ids, the
  owner new projects go to and the key in use by its fingerprint, and
  *Check on GitHub* has the service sign in as the App and ask GitHub
  who it is and where it is installed (read-only calls, bounded,
  cross-origin protected like every coding POST). The page draws only
  links that point at GitHub: the App's pages from the service's answer
  and, in the words of a note, an address on `https://github.com/` that
  is nothing but a path and stands as a word of its own (the page where
  an installation's repository access is set, say). The same holds for
  the words of a *New project* that stopped. Anything else in those
  words, another host, a query, markup, stays text and is escaped.
  A key holds *Administration* on the coding organisation, so taking
  one from the page is guarded end to end:
  - **Who.** Only the operator the dashboard's sign-in let in: the gate
    puts the login it checked on the request, and the key routes refuse
    without it, so with `SCHEFF_SIGN_IN=off` the page takes no key. The
    dashboard sends the login as `X-Coder-Operator`, never one the
    browser sent. The service takes key changes with the dashboard's
    token only, not its own.
  - **Proof before use.** The service signs a JWT with the pasted key
    and asks GitHub `GET /app`; a key GitHub refuses, or takes for
    another App, is refused. *Use this key* must come back with the
    fingerprint the check showed, and the key is proven again then.
  - **Where it lives.** Sealed (AES-256-GCM, a key derived from
    `CODER_MAKER_KEY_SEAL`, bound to the App id and the fingerprint) on
    the service's own `data/coder-service`, which the sandbox never
    mounts; file mode 0600. The seal is generated by the deploy and
    never rotated on its own: a new seal sets the pasted key aside and
    the deploy's is used, with the page saying why.
  - **Nothing echoes it.** Neither side logs the pasted text, the
    dashboard keeps none of it, and no answer carries it back to the
    page; the box masks it on screen, so a screenshot doesn't carry it
    either. The form posts, so a page without htmx can't put it in a URL.
  - **A trail and a limit.** One audit line per change and per refusal
    (`maker-audit.jsonl`: when, what, who, the fingerprints), the last
    ten on the page; ten key requests an hour, refused ones included.
  - **Revocation shows.** Keys are revoked on GitHub's App page; *Check
    on GitHub* then asks GitHub about each key the service still holds,
    deletes a replaced key GitHub refuses, and says whether the
    deploy's key still works before the page offers to go back to it.
- **Making the maker App on the coding setup page (scheff-coder
  0.9.0).** GitHub's App manifest flow, as `make coder-maker-app` runs
  it, with the dashboard in the controller's place; the key goes from
  GitHub to the service and never through the dashboard
  ([docs/coding-agent.md](coding-agent.md#making-the-maker-app-here)).
  - **Who.** The same as for a key: the signed-in operator only, sent as
    `X-Coder-Operator`, with the dashboard's token only; with
    `SCHEFF_SIGN_IN=off` the page makes no App.
  - **What GitHub is asked for.** The service builds the manifest; the
    dashboard reads it into the fields it knows, refusing anything else
    (a setup page, user sign-in, a live webhook, events, a public App,
    a fourth permission, another return address, text after it), and
    posts GitHub what it read, written out again, so a key the parser
    saw twice never reaches GitHub. It builds the form's address from
    the organisation's login, not from a URL in the answer.
  - **Where GitHub sends the code.** The return address is
    `SCHEFF_DASHBOARD_URL`, from the deploy's settings, never from a
    request's `Host`; the service checks it too. The return page sends
    no referrer and isn't cached, and the browser is sent on to the
    setup page at once, so the code leaves the address bar.
  - **Whose return it is.** Each start draws a state of 32 random bytes,
    in the form and in a `__Host-` cookie (`HttpOnly`, `Secure`,
    `SameSite=Lax`, so it comes back on GitHub's top-level redirect and
    on nothing another site embeds; 15 minutes). The code goes to the
    service only when the cookie and the state match (compared in
    constant time), the browser is signed in, and the code has a code's
    shape; the cookie is cleared on every return, so a code is tried
    once. A return that fails says so and links the organisation's
    Apps on GitHub, where an App made all the same is deleted.
  - **What may post where.** The setup page's policy adds
    `form-action https://github.com` for that one form; every other
    page keeps `form-action 'self'`. The page's own script (a file:
    inline scripts stay off) only clicks *Check on GitHub* again when
    the page is shown after GitHub's install page.
  - **What the service keeps.** The App's id, slug and owner and its
    key, sealed like a pasted one; the client and webhook secrets in
    GitHub's answer aren't read. An App on another account, or the
    coding App, is refused, audited and named for deletion. Making an
    App counts toward the ten requests an hour.
  - **What GitHub learns.** The dashboard's tailnet address, in the
    manifest's return address; tailnet names are in public certificate
    logs already.
- **Nothing starts without approval.** A proposal (the dashboard's
  form, `make coder-task` or a vault file) is `proposed`; only
  `approved` runs, and the approval is the operator's: Approve on the
  coding page (with a confirmation), or `make coder-task`, which asks
  before it approves (`YES=1` skips the question) and, without a
  terminal, leaves the task proposed. A reply queues the next run of a
  thread the operator already approved; runs the agent starts on its
  own stop after `max_auto_runs` in a row and within the thread's
  budget. The script runs on the server
  only, reads `CODER_DASHBOARD_TOKEN` from `secrets.env` (0600) and sends
  it in a header to the service's address on `scheff-net`, never on a
  command line; the service still publishes no port.
- **The coding page.** The dashboard holds `CODER_DASHBOARD_TOKEN`
  (never the service's own token or the App's key) and calls the
  service server-side; the browser never sees the token. Its POST
  routes refuse cross-site requests (Go's cross-origin protection), so
  a page elsewhere cannot approve, reply or close through the
  operator's browser. The thread shows model output rendered from
  Markdown with raw HTML escaped and unsafe links dropped, under a
  Content Security Policy for that page (`default-src 'self'`, no
  outside images, no scripts but the dashboard's own): a run's answer
  cannot load a URL that carries repository content out, or run
  anything. Errors name the step, never the service's answer body.
- **Deny paths.** The service refuses to push a diff touching
  `.github/**`, `*.pem`, `*.key` or `.env*` (a pull request's CI runs
  with the repository's secrets), or more than `max_files_changed`
  files: `blocked: unsafe`, nothing pushed.
- **Repository content is untrusted.** The engine's instruction says
  so; the tool allowlist (`Edit`, `Read`, the repository's own check
  commands and its `allow` list, `mkdir`,
  `git add|commit|status|diff|log|show|rm|mv`), the proxy's allowlist
  and the deny paths are enforced outside the model. An `allow` entry is
  the operator's setting, one line without `*`, never `git`; it adds no
  power the check command doesn't already give (both run code the
  engine wrote), and the sandbox is what contains that code.
- **`main` is out of reach twice:** the service pushes only
  `coder/<slug>`, never force, and every repository protects `main`
  with a required pull request and CI. Pull requests are drafts.
- **Egress.** `coder-net` is a Docker internal network (no route out);
  the sandbox is on it alone. The proxy tunnels `CONNECT` on port 443
  to exact hostnames from settings and refuses a name that resolves to
  a loopback, private, link-local or carrier-range address, so an
  allowlisted name cannot be rebound onto the stack or the tailnet. It
  never terminates TLS. Refusals are counted and named on its
  `/healthz` and in its log.
- **Containment.** All three: read-only root filesystem, no
  capabilities, `no-new-privileges`, uid 1000, memory limits, no host
  port, no Docker socket. The sandbox also has process and CPU limits
  and its own tmpfs.
- **Limits enforced outside the model.** Money at the gateway
  (`max_budget`; a run can overshoot by one call), time by the service
  with the sandbox's own hard stop as backstop, turns by the engine's
  cap, slots by the sandbox (`max_runs`, 1 to 4).
- **Restart.** A project a service restart left mid-run is marked
  `failed` at the next start; it never silently resumes.
- **Logging.** Metadata only on all three: slugs, states, counts,
  spend, durations, hostnames and byte counts. GitHub and gateway
  errors are scrubbed of anything token-shaped before they are logged.
  Transcripts (the engine's event stream, model output inside) stay in
  `data/coder/transcripts` on the server, mode 0600; retention is a
  C3 item.

### Demo (`make demo`)

A separate stack for trying Scheff on fictional data
([demo/README.md](../demo/README.md)):
- **Network:** every port is published on `127.0.0.1` only (a config
  test enforces this).
- **Model:** the gateway is the stub model, which makes no outbound
  calls.
- **Credentials:** none are real. `scripts/demo.py` generates random
  tokens into `demo/.env` (mode 0600, gitignored, never printed).
- **Logins:** the writer and reader skip their login page
  (`*_ALLOW_NO_AUTH=1`); their APIs still require tokens. The
  dashboard runs with sign-in off (`SCHEFF_SIGN_IN=off`): there is no
  Tailscale Serve in front of it to name anyone. Writes still refuse
  other sites.
- **Users:** containers that write the vault run as the invoking user.
- **Left out:** no Gmail, no Open WebUI and no web fetching (forager is
  absent), so the demo can't reach or leak anything beyond the
  machine.

The accepted risk is that anyone with a shell on the machine can use
the demo. That is the same as the real stack's loopback ports before
Tailscale Serve.

## Known gaps / accepted risk (MVP)

- No disk encryption on host.
- No SIEM or alerting.
- Single user; no RBAC beyond what individual services provide natively.
- Backups stored locally, unencrypted (except the secrets store, which
  is copied as ciphertext).
- Open WebUI's container runs as root, like the upstream image it builds
  on (trivy DS-0002). Accepted until the Open WebUI upgrade, which moves
  it to a non-root user; the entry in `.trivyignore.yaml` expires
  2027-03-31 so the scan fails again if that slips.

- **Coding agent (C1).** The sandbox's workspace volume is not capped
  yet (the design asks for a few GB); a runaway build fills the host's
  Docker volume space, bounded only by the run's time limit. The coding
  service holds the gateway's admin key to mint per-run keys, like the
  research runner; a key allowed only to mint keys is a follow-up in
  the LiteLLM keys plan. A proxy refusal is counted by the proxy but
  not yet attributed to a run in the service's status (C3). Transcript
  retention is not pruned yet (C3).

- **Usage pages read with the master key (closed).** The dashboard
  read the spend log with `LITELLM_MASTER_KEY`. It now has a usage key
  that can only read spend and a search key that can only embed (see
  *Dashboard usage pages*), and a config test keeps
  `store_prompts_in_spend_logs` off. n8n, the writer, the reader, the
  forager and the research runner still call models with the master
  key; keys of their own are the LiteLLM keys plan's next step.

- **Article source-ingest SSRF (closed, P2d).** URL sources are fetched
  only by forager, which refuses non-public addresses. The n8n
  `source_ingest` workflow that fetched without that guard was retired
  with the dashboard's editor (`workflows/_loader/retire.sh`).

## Review triggers

Re-read this doc before:
- Adding a new external integration.
- Granting any write/send/delete scope.
- Adding a non-the operator user.
- Enabling Open WebUI tools/functions.
- Exposing any service outside Tailscale.
