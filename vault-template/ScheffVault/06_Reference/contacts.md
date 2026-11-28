---
created: 2026-05-19T00:00:00Z
type: contacts
tags:
  - reference
---

# Contacts

Sender hierarchy used by the morning-brief workflow.

The `morning_brief` workflow reads this file every run, parses email addresses out of the bullets below, and tells the LLM what role each sender holds. The LLM then routes emails into brief sections accordingly:

| Role | Brief section |
|---|---|
| `boss`, `client` | `## Needs Attention` |
| `partner`, `coworker` | `## Today` if urgent, otherwise `## Notes for Later` |
| `newsletter`, `vendor` | `## Links Worth Coffee` if useful link present, otherwise `## Notes for Later` |
| `family`, `friend` | `## Notes for Later` |
| Unknown sender | LLM's judgement |

## Format

- One `## Role` heading per role group. Singular or plural both work — the parser normalises `Clients` → `client`.
- One bullet per contact, with the email address visible somewhere on the line. Extra prose after a `—` or `-` is fine, ignored by the parser.
- **A contact can appear under multiple role headings.** Relationships are multidimensional — Jane might be your boss AND a family friend; Bob might be a client AND a former coworker. List them under every role that applies. The LLM uses the work-relevant role for routing but mentions secondary roles when surfacing the email so you have context ("Jane (boss + family friend) — …").
- Case doesn't matter; emails are matched case-insensitively.
- Senders not listed here get default bucketing from the LLM.

Edit this file in Obsidian. Changes take effect on the next morning-brief run.

## Boss

- replace-me@yourcompany.com  — your boss, optional descriptor here

## Clients

- replace-me@bigclient.com    — VP at BigClient
- replace-me@anotherco.com    — Director at AnotherCo

## Partners

- replace-me@partner.io       — CTO at Partner

## Co-workers

- teammate@yourcompany.com

## Family

- family-member@somewhere.com

## Friends

- friend@somewhere.com
- replace-me@yourcompany.com    — listing the same person here as under Boss → multi-role example: "boss + friend"

## Newsletters

- daily@morningbrew.com
- daily@stratechery.com

## Vendors

- billing@example-saas.com
