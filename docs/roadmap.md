# Roadmap

Where Scheff of Staff is heading. Nothing here is promised or dated.
Open an issue to discuss an item before starting on it.

## Next

- **Secrets management.** Replace the hand-edited Ansible vault with a
  guided setup:
  - It catches a misspelled or missing key before deploy. Done: the
    secrets catalog (`config/secrets.toml`); the deploy stops, by name,
    on a secret the stack needs that the store lacks.
  - It keeps values out of chat, logs and the repository. Done: the
    secrets store on the server (`scheff-secrets`); the deploy needs no
    vault or password.
  - It makes a fork's first setup a step-by-step task, not a blank file.
    Done: `make settings-init`, then `make secrets-init` on the server.
  - Done: the model-provider keys live in LiteLLM's credentials, with
    its admin UI on the tailnet (S2d). Next: guided flows such as
    connecting a mailbox (S3).

  Design: [secrets.md](secrets.md) (accepted; S1–S2c built).
- **Coding agent.** A coding task is a conversation: send a message,
  approve it, and a sandboxed agent works it in the repository on a
  branch of its own, runs its tests and opens a draft pull request. It
  keeps going until it is done or needs you, then comes back with a
  result or a question; your reply sends it on. It never merges and
  never touches `main`. Built: the service and sandbox (C1). Next: the
  loop on the dashboard (C3), then email (C4). Design:
  [coding-agent.md](coding-agent.md).
- **Lists that update in place, pages that fit a phone.** Every list
  action changes its own row or section without reloading the page,
  and every page fits a phone screen. Done for the dashboard, the
  reader (0.5.0) and the writer (0.6.0).
- **Profile editor.** Edit `06_Reference/profile.md` (name, pronouns,
  background, voice, writing limits) through a validated form instead of
  by hand. Changes go through an API with an explicit save.
- **Writer content limits.** Let the user set limits in their profile:
  - topics they don't write about;
  - how to treat explicit content and profanity: refuse, remove, soften
    or allow;
  - defaults suggested from their writing samples, which they confirm.

  The writer enforces the limits in code, not only in the prompt.
- **Red-team review.** A full adversarial review of the released
  packages against a throwaway deployment with fake data (the demo).

## Mail beyond Gmail

Mail intake and the brief's email summary use Gmail today. The plan:
- **An IMAP transport in scheff-intake.** It covers most providers,
  reads without marking mail as read, and routes by folder instead of by
  Gmail label.
- **Move the email summary into scheff-intake**, so the brief works with
  whichever mail transport is configured.
- **Microsoft 365 through the Graph API**, if someone needs it.

## Fewer moving parts

- **Retire n8n.** Move the dashboard's write actions (capture, project
  edits, brief, reindex) into a small write service with the same
  checks, and move the timers into the packages or cron.
- **Auto-deploy.** Push to `main` updates the server, behind a health
  check with a rollback path.

## Research and reading

- **Interactive research.** Done: the researcher asks before gathering
  and after revisions, and waits; answers come from the dashboard's
  Questions page.
- **Per-project model budgets** enforced at the gateway.
- **A better daily reading digest:** fewer, better picks, and an easy
  way to keep or drop saved items.

## Inference

- **Local inference (Ollama) for private content.** Route content that
  must not leave the machine to a local model. On a CPU-only host this
  suits background jobs better than interactive ones, so benchmark
  before choosing a model.
- **Image captures**, behind an explicit privacy switch.

## Writing

- **A references section** at the end of a piece, built from its
  sources.
- **A reworked Transform flow** in the writer.
