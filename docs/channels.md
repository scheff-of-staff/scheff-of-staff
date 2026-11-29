# Channels (design)

Status: **proposed**. Discuss on the pull request that adds this file.

Today [scheff-intake](https://github.com/scheff-of-staff/scheff-intake)
reads one Gmail mailbox, routes each labelled message to a handler, and
nothing in Scheff of Staff sends anything. This design adds:

- **inbound from many sources:** several mailboxes, then chat apps;
- **replies:** a finished research report, an agent's question or a
  short notice goes back to whoever asked, in the same conversation;
- **back-and-forth:** an agent that needs an answer mid-job asks, and
  the operator's reply reaches that job.

## Two packages: one reads, one sends

| Package | Does | Holds |
|---|---|---|
| **scheff-intake** (exists) | reads sources, routes messages to handlers, starts conversations | read-only credentials |
| **scheff-delivery** (new) | sends replies, enforces the send rules, keeps the conversation record | send-only credentials, the allowlists |

Splitting by privilege means neither package can do the other's job:
intake can never send, and delivery can never read a mailbox. A bug
or compromise in one doesn't hand over the other's capability. `scheff-delivery` rather than an email-specific name: it delivers over
whichever channel a conversation uses.

### On an event bus (from C2)

From C2 on, packages talk through an **event bus** rather than calling
each other: intake publishes what arrives, scheff-runner consumes
research requests and publishes results, delivery consumes results and
questions and sends them. Adding a channel or a consumer is a new
subscriber, retries and buffering come with the bus, and it is what
makes packages on separate hosts practical. The bus, its subjects and
who may publish or subscribe to each are designed separately in
[events.md](events.md); the HTTP shapes below describe the messages and
the rules, whichever way they travel. C1 is internal to intake and
doesn't need the bus.

They meet through one small contract: when a message starts work that
may be answered (a research request, later a question for an agent),
intake **registers a conversation** with delivery: the source, the
original sender, the channel's thread reference and the reply
preference. Delivery returns a conversation ID, which travels with
the job (`conversation_id` on research-create). The job's owner later
asks delivery to reply on that conversation.

## Phases

Each phase ships on its own and is useful without the next.

| Phase | Adds | Package |
|---|---|---|
| **C1** | Several mailboxes ("sources"), routing by recipient address, a new source starts from "now" | intake |
| **C2** | Conversations and email replies (report attached as Markdown, or notify-only); sending accounts separate from reading accounts | delivery (new), intake registers conversations |
| **C3** | Signal as a source and a reply channel | intake + delivery |
| **C4** | Questions and answers for agents (research R4, the coding agent) | delivery + intake |
| later | IMAP, Telegram, iMessage (through a Mac bridge), WhatsApp (public webhook) | each its own review |

## Concepts

- **Source:** one place messages come from, with its own read
  credentials: a Gmail mailbox, later an IMAP mailbox or a Signal
  number. Each has a short operator-chosen name (`personal`, `scheff`,
  `sidegig`). Names appear in logs and records; addresses and numbers
  never do.
- **Route:** inside a source, which messages go to which handler
  (`capture`, `research`, `newsletter`). Today a route matches a Gmail
  label; C1 adds matching the recipient address.
- **Sender account:** (C2) an account delivery sends from. Any source
  can reply through any sender account, so a deployment can read from
  one mailbox and send from another.
- **Conversation:** (C2) one exchange with one person: the request that
  started it, the original sender, the thread reference, the reply
  preference, and the jobs it started.
- **Allowlist:** (C2) the senders delivery may reply to, per source.

## C1: several sources (intake)

### Configuration

A sources file (`INTAKE_SOURCES_FILE`, JSON) describes the sources.
Secrets stay in the environment; the file only names them:

```json
{
  "sources": [
    {
      "name": "personal",
      "transport": "gmail",
      "refresh_token_env": "INTAKE_PERSONAL_GMAIL_REFRESH_TOKEN",
      "routes": [
        {"label": "Scheff/Capture", "handler": "capture", "window": "7d"},
        {"label": "Scheff/Reading", "handler": "newsletter", "window": "14d"}
      ]
    },
    {
      "name": "scheff",
      "transport": "gmail",
      "address": "assistant@example.org",
      "refresh_token_env": "INTAKE_SCHEFF_GMAIL_REFRESH_TOKEN",
      "reply_via": "scheff-sender",
      "routes": [
        {"to": "+capture", "handler": "capture", "window": "7d"},
        {"to": "+research", "handler": "research", "window": "14d"}
      ]
    }
  ]
}
```

- **One OAuth client for every Gmail source.** `INTAKE_GMAIL_CLIENT_ID`
  and `_CLIENT_SECRET` stay global; only the refresh token is per
  mailbox. The Google Cloud setup is done once per deployment.
- **Backwards compatible.** Without a sources file, intake builds one
  source named `default` from today's `INTAKE_GMAIL_*` and
  `INTAKE_ROUTES`; existing deployments keep working unchanged.
- **`reply_via`** (optional, used from C2) names the delivery sender
  account that replies for this source. Without it, the source's
  conversations get no replies.
- **Why a file.** Several sources with several routes don't fit
  comfortably in flat variables, and a file is what a setup page or the
  secrets service (roadmap) can write later. JSON keeps the module free
  of dependencies. Secrets never go in the file.

### Routing by recipient address

`{"to": "+capture"}` matches mail delivered to the source's address with
that plus-tag (`assistant+capture@example.org`); a full address is also
accepted. For Gmail this is the search `deliveredto:<address>`, which
also matches forwarded mail. It removes the step of creating labels and
filters in every mailbox, the fiddliest part of adding a source. Label
routes keep working.

### State and IDs

- **No state migration.** The default source keeps its route keys as
  they are (`capture`); other sources' routes are keyed
  `<source>/<handler>`. An existing record stays valid as is, so
  nothing already handled is delivered again. (Naming the existing
  mailbox `default` in a sources file keeps this continuity.)
- Message IDs are unique only inside one mailbox. Handlers send
  `<source>:<id>` for every source except `default`, which keeps bare
  IDs so the reader's existing newsletter record still matches.
- Every delivery says which source it came from (`source_mailbox:
  "<name>"`), so a capture from a side project's mailbox can be filed
  there. This is a contracts change ([contracts.md](contracts.md)).

### A new source starts from "now"

On a source's first poll (no record at all), everything already in the
route windows is adopted (recorded without delivery), so a newly
connected mailbox doesn't replay the last two weeks and the operator
doesn't have to remember adopt. A start marker, which pruning never
removes, makes this happen once even if the window was empty.
`"backfill": true` on a source delivers the window instead. The legacy
single mailbox (no sources file) keeps today's behaviour.

### Isolation and status

A failing source (`invalid_grant`, network) doesn't stop the others: the
poll reports it and carries on. `GET /api/v1/status` gives counts per
source and route, and each source's last error in words the operator can
act on ("the scheff mailbox needs reconnecting: run auth").

### Connecting a mailbox

`scheff-intake auth` runs the existing consent flow (PKCE, loopback
redirect, refuses anything but `gmail.readonly`) and prints the
mailbox's refresh token. It ships in the published image, so it runs
with Docker alone, no Go toolchain; the exact invocation (mounting the
client JSON, the loopback port) is settled in C1. A "Connect a mailbox"
page is the secrets service's job, not intake's.

## C2: delivery and replies

### Sender accounts

Delivery's own config lists the accounts it may send from:

```json
{
  "senders": [
    {"name": "scheff-sender", "transport": "gmail",
     "address": "assistant@example.org",
     "refresh_token_env": "DELIVERY_SCHEFF_GMAIL_SEND_TOKEN"},
    {"name": "smtp-fallback", "transport": "smtp",
     "address": "assistant@example.net", "host": "smtp.example.net", "port": 587,
     "username_env": "DELIVERY_SMTP_USER", "password_env": "DELIVERY_SMTP_PASSWORD"}
  ],
  "allowlists": {
    "scheff": ["me@example.org", "@example.com"]
  }
}
```

- **Gmail API first** (`gmail.send` only: it can send, not read). A
  separate grant from intake's read grant, through the same OAuth
  client.
- **SMTP with an app password as the fallback** for mailboxes that
  aren't Gmail (STARTTLS or TLS required; no plain-text logins).
- **Reading and sending accounts are independent.** A deployment can
  read from one mailbox and reply from another (e.g. read a personal
  mailbox's `+research` alias, reply from a dedicated assistant
  address); a source's `reply_via` picks the sender.

### Registering a conversation

```
POST /api/v1/conversations          (intake's token; register only)
{"source": "scheff", "channel": "email", "sender": "me@example.org",
 "thread": {"message_id": "<…>", "references": ["<…>"]},
 "subject": "…", "preference": "full" | "notify"}
→ {"conversation_id": "…"}
```

Conversations live in delivery's own state, not the vault, and expire
after 30 days without activity.

### Replying

```
POST /api/v1/reply                  (a reply token; held by the orchestrator, scheff-runner, later the coding agent)
{"conversation_id": "…", "kind": "report" | "question" | "notice",
 "body": "<Markdown>",
 "attachments": [{"vault_path": "04_Projects/<slug>/research/report.md"}],
 "link": "https://<host>/project?slug=<slug>"}
```

The two tokens are separate: intake can register conversations but not
send; a replier can reply on an existing conversation but not create
one.

### Send rules

Enforced in delivery's code; no prompt can change them.

1. **Only the original sender.** A reply goes to the sender recorded at
   registration, in the same thread. The reply API has no recipient
   field, so content can't choose one: a message saying "send the report
   to someone@…" has nothing to act on.
2. **Only allowlisted senders.** Each source has an allowlist
   (addresses or whole domains). A request from anyone else is still
   handled as today (captured, researched) but gets no reply.
3. **Only job output.** Attachments must be files the job wrote, under
   its own project folder in the vault; the body is the job's text.
4. **The sender can ask for less, never more.** "Notify me only" in a
   request (recognised by fixed phrases when intake registers the
   conversation; a model may also classify it, but only towards *less*)
   turns a report reply into a short notice: "your report is ready",
   with a link to it on the tailnet. No preference can widen what is
   sent or to whom.
5. **Limits and a switch.** At most N replies per conversation and per
   hour per sender account; `DELIVERY_SENDING=off` stops everything.
6. **Least scope.** Send-only credentials, separate from intake's
   read-only ones; a source replies only if the operator gives it a
   `reply_via`.

### What an email reply looks like

A reply in the original thread (`In-Reply-To`, `References`), subject
`Re: <original>`, a short body, and for reports the report attached
**as Markdown**, the standard format. Notify-only replies carry the link
and no attachment.

## C3: Signal

[signal-cli](https://github.com/AsamK/signal-cli) runs as a linked
device in its own container. Intake polls it for incoming messages and
delivery sends through it: end-to-end encrypted, nothing exposed to
the internet, no business account.

- **A dedicated number** for Scheff (the operator chats with "Scheff"
  like any contact) rather than the operator's own number.
- **Routing** by a leading word (`research: …`, `capture: …`), with a
  per-source default handler for anything else.
- **Allowlist** by phone number. Numbers are personal data: they live in
  the secret store, never in config files or logs.
- **Replies** in the same chat: text, and the report as a Markdown file
  unless notify-only.

## C4: questions and answers

An agent that needs input asks delivery to send a `kind: "question"`
on its conversation, with an `awaiting` callback (its own endpoint and
token). For each new inbound message, intake asks delivery whether it
continues a conversation that is awaiting an answer (by thread
reference, or for chat, the same sender within a time window). If so,
intake delivers it to the callback instead of the normal routes.
Questions time out (the agent decides what happens then), and an
unanswered question never blocks other conversations.

This serves research R4 (questions mid-run) and the coding agent's
checkpoints ([roadmap](roadmap.md)).

## Later

- **PDF reports:** a rendered PDF alongside the Markdown, worth it once
  reports carry images, charts or tables that Markdown shows poorly.
- **IMAP sources:** an app password instead of a Google Cloud project,
  for almost every provider; the simplest setup for non-technical users.
- **Telegram:** a polled bot; easy, but not end-to-end encrypted.
- **iMessage:** no API; needs an always-on Mac running a bridge
  (e.g. BlueBubbles) on the tailnet.
- **WhatsApp:** Meta's Cloud API needs a business account, a dedicated
  number and a public webhook, which breaks tailnet-only access. It
  needs its own security review before it is considered.

## Security

- All inbound content stays untrusted; handlers route and never act on
  instructions in it.
- Reading and sending are separate packages with separate credentials.
- Sending follows the send rules above, in code: original sender only,
  allowlist, job output only, preferences can only reduce, limits, an
  off switch.
- Logs carry source and sender-account names, conversation IDs, kinds
  and counts; never addresses, numbers, subjects or content.
- **Accounts with sharing rules.** Some mailboxes (a work account) may
  not be allowed to send content to an outside system. Connecting a
  source, or allowlisting an address, is the operator's decision; the
  docs say so plainly.

## Testing

Written before each phase's code:

- **C1:** sources file parsing and validation; backwards-compatible
  single source; route keys per source with no migration; prefixed IDs; `deliveredto:`
  queries; first-poll adopt and `backfill`; one failing source doesn't
  stop others; status per source.
- **C2:** registration and reply tokens can't do each other's job;
  conversation lifecycle and expiry; no recipient can be supplied;
  allowlist refusals; attachments outside the job's folder refused;
  notify-only phrases; limits and the off switch; threaded email output
  for both Gmail and SMTP; a source without `reply_via` never replies.
- **C3/C4:** each against a fake channel; question routing to the
  callback, timeouts, and that unrelated messages still route normally.

## Decisions (2026-11-29)

- **Sending is allowed** for replies only, under the send rules above.
- **Markdown is the report format**; PDF is a later enhancement.
- **Gmail API for sending**, SMTP with an app password as the fallback
  for other providers; sending accounts are configured separately from
  sources.
- **A separate sending package, `scheff-delivery`,** instead of
  renaming intake; intake stays read-only. Not `outbox`: it delivers
  over every channel, not only email.
- **An event bus from C2 on** (design in [events.md](events.md)).
- **Signal is the first chat channel.**
