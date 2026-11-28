# Security policy

Scheff of Staff handles private mail, notes and writing, so security
reports are welcome and taken seriously.

## Reporting a vulnerability

Please **don't open a public issue**. Report it privately through
GitHub: open the repository's **Security** tab and choose **Report a
vulnerability**. Include what you found, how to reproduce it, and what
it affects.

You'll get an acknowledgement within a week. Once a fix is ready, it
ships with credit to you unless you'd rather stay anonymous.

## Scope

- **In scope:** this repository and the packages it runs: forager,
  scheff-runner, scheff-writer, scheff-reader and scheff-intake. Each
  package repository has its own Security tab.
- **Out of scope:** issues that need someone who already controls the
  server or its Tailscale network, and issues in third-party services
  (Open WebUI, n8n, LiteLLM, Qdrant, Postgres), which go to their
  maintainers.

The security model and its accepted risks are in
[docs/security.md](docs/security.md).

## Supported versions

Only the latest release of each package gets fixes.
