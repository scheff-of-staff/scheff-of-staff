---
kind: reference
purpose: Allowlist for the newsletter reader (scheff-reader; mail via scheff-intake)
notes: |
  Only email from these senders is read. Everything else that arrives
  with the Scheff/Reading label is skipped without being sent to a
  model, so a too-broad Gmail filter or forward rule can't let spam in.

  One entry per bullet:
    - an exact address:  - hello@thespacerace.news
    - a whole domain:    - @substack.com   (also matches subdomains)

  For forwarded newsletters, the ORIGINAL sender (from the forwarded
  header in the body) is what's checked, not your own address.
---

# Newsletter senders

- hello@thespacerace.news
