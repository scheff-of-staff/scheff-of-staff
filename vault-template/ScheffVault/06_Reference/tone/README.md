---
type: reference
purpose: tone-corpus convention for scheff-writer (Transform and chat)
edit: this README is documentation; the .md files alongside it are operator-supplied voice samples
---

# Tone Corpus

Drop past pieces in this directory, one `.md` per piece. scheff-writer
sends them with every **Transform** and chat turn as voice samples
(this README is skipped). Setup guide: the "Your voice" section of the
scheff-writer README.

## What to put here

- Past blog posts, LinkedIn pieces, internal memos with sensitive bits
  scrubbed, even good email drafts you sent.
- Raw Markdown. No need to curate. The LLM imitates **cadence,
  register, vocabulary, sentence rhythm** — it doesn't quote.
- **3-5 samples is plenty.** More isn't necessarily better: the
  writer reads the 8 most recently modified files, 8 KB of each and
  32 KB in total.

## Or let the writer build it

scheff-writer's **Your voice** page gathers your writing, checks it for
private details, and picks the passages that sound most like you.
Saving a reviewed set replaces the samples here and moves the previous
ones to `archive/<stamp>/`, so nothing is deleted. The writer skips
subfolders, so archived samples are no longer sent.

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

## How the writer uses it

On every Transform or chat turn, scheff-writer:

1. Reads the 8 most recently modified `.md` files here (this README is
   skipped by name), so a newly added piece always counts.
2. Sends them as `=== TONE SAMPLES ===`, at most 8 KB of each and
   32 KB in total.
3. Tells the model to match their register, technical depth,
   vocabulary and sense of humour, and not to quote them unless asked.

The project page shows how many samples it found. The samples are sent
**whole** to your model provider: don't put anything in here you
wouldn't send there.
