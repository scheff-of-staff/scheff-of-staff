# Try Scheff of Staff: the one-command demo

Run Scheff of Staff on your own machine with fictional data. You need
Docker with the compose plugin and Python 3. You don't need an API key,
a server or Tailscale.

```
make demo
```

The first run takes a few minutes: it pulls n8n and Qdrant, builds two
small images, and sends the seed data through the real endpoints. When
it finishes it prints four addresses:

| Open | What you'll see |
|---|---|
| http://127.0.0.1:8444 | **Dashboard**: a morning brief with a focus list, the inbox with five fresh captures, projects (one with a finished research report), search |
| http://127.0.0.1:8445 | **Writer**: a draft about a bike corral, two sources, and a chat thread |
| http://127.0.0.1:8446 | **Reader**: a reading queue from a newsletter issue, and saved links |
| http://127.0.0.1:5678 | **n8n**: the workflows behind capture, the brief and search. The first visit asks you to create a local owner account. |

Try a capture from the dashboard, resolve its project suggestion, ask
for a fresh brief, or polish the draft in the writer.

## What's real and what isn't

- **The model is a stub** ([stub-model/](stub-model/)). It speaks the
  same API as the real model gateway, but it answers from the request
  itself and never calls out:
  - It sorts captures by simple rules.
  - It files a capture under a project when they share a word.
  - It lays the brief out from its inputs without weighing them.
  - It returns a draft unchanged when asked to polish it.
  - Its search vectors are word counts, so search finds shared words,
    not meaning.
  - It keeps no spend log, so *Projects → Usage and cost* and a
    project's Usage section show no calls.

  Every answer that could pass for a real one says it came from the demo
  model.
- **Everything else is the real code.** That covers the dashboard, the
  n8n workflows, scheff-writer and scheff-reader, Qdrant, and the vault
  files they read and write.
- **The data is fictional.** The persona is Robin Vale, and every link
  and email address is on the reserved `example.org` domain, so links go
  nowhere.
- **Left out of the demo:**
  - Mail (Gmail, scheff-intake) and chat (Open WebUI), which need
    accounts.
  - The research network (forager, scheff-runner) and the reader's
    nightly gather, which fetch the live web.

  The Projects page says research isn't set up. The finished research
  project shows what a report looks like.

## Commands

| Command | What it does |
|---|---|
| `make demo` | Start the demo. The first run sets it up and seeds it. Later runs just start it. |
| `make demo-check` | Smoke-test a running demo: every page answers, and the seeded data is in place. |
| `make demo-down` | Stop the demo and keep its data. |
| `make demo-reset` | Stop the demo and delete its data (`demo/run/` and the search index). The next `make demo` starts fresh. |

## Where things live

- **`demo/.env`** holds random tokens made on the first run, with file
  mode 0600. They're demo-only and never printed. It's gitignored. The
  demo doesn't use the secrets store, `settings.yml` or `secrets.env`
  that a real install has ([docs/secrets.md](../docs/secrets.md)): it
  runs anywhere with Docker and needs no setup.
- **`demo/run/vault/ScheffVault`** is the demo's vault: Markdown files
  you can open in any editor or in Obsidian. It's gitignored. It is
  built from [`vault-template/`](../vault-template) plus
  [`demo/vault/`](vault/).
- **`demo/run/n8n`** holds n8n's state (SQLite).
- **[`demo/seed.json`](seed.json)** is what the first run sends through
  the endpoints: captures, a newsletter issue, saved links and a writer
  question.

## Security

- **Only your machine can reach the demo.** Every port is bound to
  `127.0.0.1`.
- **No logins.** The writer and reader skip their login page, and the
  dashboard runs with sign-in off, since no Tailscale Serve is there to
  say who you are. In the real setup, all three check who you are. The
  writer's and reader's APIs still require their tokens.
- **Containers that write the vault run as your user,** not as root.
- **No real credentials.** The model key is a random demo token, and the
  stub makes no outbound calls.

Don't publish the demo's ports beyond `127.0.0.1`.

## Troubleshooting

- **"couldn't pull ghcr.io/scheff-of-staff/…":** the package images
  aren't in a registry you can reach. Build them from the package repos
  (`make build` in scheff-writer and scheff-reader), then run
  `make demo` again.
- **A port is already in use:** something else is on
  5678, 8444, 8445 or 8446. Stop it, or stop your real Scheff stack if
  it runs on this machine, then run `make demo` again.
- **Seeding failed part-way:** run `make demo-reset`, then `make demo`.
  Logs:
  ```
  docker compose -f demo/compose.yml --env-file demo/.env logs --tail 50
  ```
