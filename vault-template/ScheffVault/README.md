# ScheffVault

This is your working vault for Scheff of Staff. Folders are numbered so they sort the way they're used, not alphabetically.

The vault is the durable home for everything Scheff produces or remembers. The chat UI, n8n workflows, and morning brief all read from and write to this tree — never anywhere else on the host.

## Folder taxonomy

| Folder | What goes here |
|---|---|
| `00_Inbox/` | Quick captures. Anything that arrives via the `/webhook/capture` workflow lands here as a single Markdown file. Manually-typed thoughts go here too — process them later. |
| `01_Daily/` | One note per day. Use the `_templates/daily.md` template. The daily note is where you triage `00_Inbox/` and plan the day. |
| `02_Tasks/` | One file per task that needs more than a checkbox. Smaller items live as `- [ ]` lines inside daily notes. Status front matter drives Obsidian search. |
| `03_Writing/` | Drafts in progress. One file per piece. Move to `99_Archive/` when published or abandoned. |
| `04_Projects/` | One file per active project. Link to tasks in `02_Tasks/` and writing in `03_Writing/`. |
| `05_Briefs/` | **Workflow output lands here.** Gmail summaries (`*-gmail-summary.md`) and morning briefs (`*-morning-brief.md`) are written by n8n. Treat as append-only — don't edit machine-generated files in place. |
| `06_Reference/` | Long-lived notes you'll come back to: people, companies, tools, recipes, decisions. |
| `99_Archive/` | Finished, abandoned, or stale. Nothing in here should appear in active searches. |
| `_templates/` | Obsidian Templates plugin source. Point the plugin at this folder. |

## Naming conventions

- Daily notes: `YYYY-MM-DD.md` (matches the Obsidian Daily Notes default).
- Captures (from webhook): `YYYY-MM-DD-HHMMSS-<slug>.md` (UTC timestamp; the workflow handles this).
- Briefs (from webhook): `YYYY-MM-DD-HHMMSS-{gmail-summary,morning-brief}.md`.
- Tasks: `T-<short-slug>.md` so they sort separately from project pages.
- Projects: `P-<short-slug>.md`.
- Reference: free-form titles — link them, don't fight the filename.

## Front matter

Every Markdown file should open with a YAML front-matter block. Workflow-generated files include at least `created` and `source`. The templates under `_templates/` show the recommended shape for each kind of note. Add fields you find useful (tags, status, priority) — Obsidian's search and Dataview can both query them.

## Security notes

- Don't paste secrets, tokens, or API keys into vault notes. The vault is plaintext on disk and gets included in backups.
- Treat anything in `00_Inbox/` and `05_Briefs/` as potentially containing untrusted content (the capture webhook and gmail summary both ingest external text). Don't follow URLs blindly.
- The vault is mounted into n8n's container as a writable volume. Don't put files here that n8n shouldn't be able to read.
