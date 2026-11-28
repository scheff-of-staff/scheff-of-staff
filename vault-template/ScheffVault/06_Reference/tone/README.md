---
type: reference
purpose: tone-corpus convention for the article Transform pass
edit: this README is documentation; the .md files alongside it are operator-supplied voice samples
---

# Tone Corpus

Drop past pieces in this directory, one `.md` per piece. The article
writing surface (`/article?slug=X`) → **Transform** action reads
every `.md` in here (excluding this README) and includes them in the
LLM prompt as voice samples.

## What to put here

- Past blog posts, LinkedIn pieces, internal memos with sensitive bits
  scrubbed, even good email drafts you sent.
- Raw Markdown. No need to curate. The LLM imitates **cadence,
  register, vocabulary, sentence rhythm** — it doesn't quote.
- **3-5 samples is plenty.** More isn't necessarily better; the
  Transform pass caps total tone content at ~32 KB.

## Filename convention

Free-form. `<short-slug>.md` is fine: e.g.

```
identity-vendor-bingo.md
pqc-readiness-2025.md
why-we-stopped-using-jwt.md
deck-repair-postmortem.md     # non-technical voice sample is fine too
```

The LLM doesn't read the filename; only the contents. Keep them
descriptive enough that *you* can find them later.

## What NOT to put here

- Drafts in someone else's voice. The model imitates whatever is here,
  so if you keep a piece that isn't yours, your "polished" output drifts.
- Sensitive content. The tone-corpus contents go to the cloud LLM on
  every Transform call. Strip names, internal URLs, customer details
  before saving.
- Unrelated reference material. Sources for a specific article go in
  `04_Projects/<slug>/sources/`, not here.

## How the Transform pass uses it

When you click **Transform ✨** on an article page, the SPA:

1. Reads every `.md` in this directory (this README is filtered out by
   filename match).
2. Passes them to the LLM prompt as `=== TONE SAMPLES ===`, capped at
   ~8 KB per sample and ~32 KB total.
3. Instructs the model: "match the cadence, register, vocabulary, and
   sense of humor of these samples while polishing the raw draft."

The samples are sent **whole**. Don't put anything in here you wouldn't
send to Claude.
