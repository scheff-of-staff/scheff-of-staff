---
type: reference
purpose: voice-and-background reference fed to the article Transform pass
edit: this is meant to be hand-edited; the LLM never writes here
name: ""
pronouns: ""
---

# Profile

This file is the voice + background reference the article writing
surface (`/article?slug=X`) stuffs into the Transform prompt. The
LLM uses it to ground the polish pass: who you are, what you know,
what register you write in, what you'd never say.

**Name and pronouns (front matter above).** Optional. `name` is how
Scheff refers to you (the morning brief says "You are <name>'s chief of
staff"); `pronouns` such as `he/him`, `she/her` or `they/them` pick the
possessive ("his", "her", "their"). Left blank, Scheff says "the
operator" and "their". A name is at most 40 characters and five words.

**Replace the sections below with your own content.** Half a page
is enough. More is fine. The file is read on every Transform call.

---

## Who I am

(Two-three sentences. Job title, what you do day-to-day, what you've
been doing for the last 10-20 years. Example (fictional): "Platform
engineer at a mid-size logistics company, 12 years across ops and SRE.
Came up through on-call; now spends most days on reliability reviews
and the internal developer platform.")

## What I write about

(One paragraph. Topics you actually have opinions on. Example
(fictional): "Observability, incident response, the gap between a
vendor demo and what survives in production. Opinions about on-call
culture. Occasional non-technical pieces about cycling and cooking.")

## Voice — sentence-level

(Bullets are fine. Specific. Example:
- Short declarative sentences. Em-dash for the aside, not parentheses.
- Concrete over abstract — "the SRE has to deploy this on Tuesday" not
  "operationalization considerations."
- Dry, not snarky. If a vendor claim is silly, the silliness should be
  visible from the facts, not from my adjectives.
- "I" sparingly. The piece is about the topic, not me.)

## Voice — what I'd never write

(Two-three lines. Things that would feel wrong in your voice. Example:
- "Synergies." "Empowering." "Journey."
- Listicles with seven bullets and one of them is "be human."
- Hedge sentences with five qualifiers — pick a position and own it.)

## Audience

(One line. Who reads this stuff. Example: "Senior engineers and
security architects who have the deploy on their calendar, not VPs
looking for a TL;DR.")

## Sources I trust / cite

(Optional. Names, publications, primary documents. Example: "NIST
publications, IETF drafts, original vendor docs over secondhand
analyst summaries. RFC 6749 over the OAuth article that paraphrases
it.")

## Working title for the current piece

(Optional. Helpful when you have multiple articles in flight.)

---

## Notes

- Edit this file in Obsidian, your editor of choice, or directly via
  the SPA's project page for `06_Reference`. (The SPA currently
  doesn't render `/profile`, but you can edit via Obsidian or
  via a Markdown editor over SSH.)
- The Transform pass caps this file at ~4 KB of content. Keep it
  pithy.
- See also `06_Reference/tone/` — drop 3-5 past pieces in there as
  voice samples, one `.md` per piece. The LLM imitates *cadence* from
  those, not just facts.
