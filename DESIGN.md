---
name: Scheff of Staff
description: Personal control plane — quiet editorial voice, Trail Blue + Adrenaline Orange palette.
colors:
  primary: "#122C42"
  accent: "#F05A28"
  accent-hover: "#d94d1f"
  accent-ink: "#B5370D"
  bg-base: "#FFFFFF"
  bg-sec: "#E2E8F0"
  text-main: "#1A202C"
  text-muted: "#5C6776"
  border: "#CBD5E0"
  state-saved: "#16a34a"
  state-saving: "#2563eb"
  state-dirty: "#f97316"
  state-warn: "#d97706"
  state-danger: "#991b1b"
typography:
  display:
    fontFamily: "Vollkorn, Iowan Old Style, Palatino Linotype, Palatino, Georgia, Times New Roman, serif"
    fontSize: "clamp(1.6rem, 3vw, 2.4rem)"
    fontWeight: 500
    lineHeight: 1.15
    letterSpacing: "-0.015em"
  body:
    fontFamily: "-apple-system, BlinkMacSystemFont, Segoe UI, Roboto, Oxygen, Ubuntu, Cantarell, Open Sans, Helvetica Neue, sans-serif"
    fontSize: "1rem"
    fontWeight: 400
    lineHeight: 1.55
    letterSpacing: "normal"
  label:
    fontFamily: "ui-monospace, SFMono-Regular, SF Mono, Menlo, Consolas, Liberation Mono, monospace"
    fontSize: "0.78rem"
    fontWeight: 400
    lineHeight: 1.4
    letterSpacing: "normal"
rounded:
  sm: "4px"
  md: "8px"
  lg: "16px"
  full: "9999px"
spacing:
  "1": "4px"
  "2": "8px"
  "3": "12px"
  "4": "16px"
  "6": "24px"
  "8": "32px"
  "12": "48px"
  "16": "64px"
components:
  button-primary:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.bg-base}"
    rounded: "{rounded.sm}"
    padding: "4px 12px"
  button-primary-hover:
    backgroundColor: "{colors.accent-hover}"
    textColor: "{colors.bg-base}"
    rounded: "{rounded.sm}"
    padding: "4px 12px"
  button-secondary:
    backgroundColor: "{colors.bg-base}"
    textColor: "{colors.text-main}"
    rounded: "{rounded.sm}"
    padding: "4px 12px"
  button-secondary-hover:
    backgroundColor: "{colors.bg-sec}"
    textColor: "{colors.text-main}"
    rounded: "{rounded.sm}"
    padding: "4px 12px"
  card:
    backgroundColor: "{colors.bg-base}"
    textColor: "{colors.text-main}"
    rounded: "{rounded.md}"
    padding: "16px"
  input-field:
    backgroundColor: "{colors.bg-base}"
    textColor: "{colors.text-main}"
    rounded: "{rounded.sm}"
    padding: "8px 12px"
  chip-slug:
    backgroundColor: "{colors.bg-sec}"
    textColor: "{colors.text-muted}"
    typography: "{typography.label}"
    rounded: "{rounded.sm}"
    padding: "1px 6px"
  nav-header:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.bg-base}"
    padding: "16px 24px"
---

# Design System: Scheff of Staff

## 1. Overview

**Creative North Star: "The Editorial Cockpit"**

Scheff of Staff is an operator's cockpit that treats the vault the way an editorial
tool treats a manuscript — quietly, spaciously, and with the writing surface as the
undisputed hero. The palette is inherited from Tracked Therapy (a rugged parent
brand), but every mannerism is dialed down. Sentence case replaces uppercase.
Weight 600 replaces weight 800. Whitespace replaces action-verb copy. The
navigation is a single dark navy strip; every other surface is white, and content
does the talking.

The system rejects Notion/Obsidian genericism (default sans + hover-reveal +
card-grids-for-everything), SaaS-admin cliché (dashboard tiles + gradient
accents + hero-metric templates), and AI-slop cream (parchment neutrals +
uppercase eyebrows + gradient text). It does not reject familiarity — this is
a product register, and familiar affordances are a feature. What it rejects is
strangeness without purpose.

Density is earned, not defaulted-to. The article surface breathes with 1600px
max-width and generous line-height (1.55); toolbars sit at 0.85rem and defer to
prose. Dashboard lists lean compact when they carry many rows. Where a screen
has a single job (the article editor), the design gives it room. Where a screen
carries many small facts (the today view), the design tightens.

**Key Characteristics:**
- Sentence-case throughout. No uppercase eyebrows, no ALL-CAPS labels.
- Three families total: Vollkorn (self-hosted editorial serif) for display
  headings; system-sans for body prose, UI, and chrome; system-mono for
  structural labels (slugs, timestamps, counts). Each has a scope; scopes
  do not overlap.
- Fonts ship with the binary — WOFF2 files under `spa/static/fonts/`,
  embedded via `//go:embed`. Zero CDN, zero third-party calls. `font-display:
  swap` so system serif fallback renders instantly.
- Palette is 9 tokens plus 5 semantic state colors. That is the whole vocabulary.
- Shadows are tinted with the primary hue at low alpha, not neutral black.
- Orange is the primary-action color and is used sparingly. Navy is the
  structural color and appears only on the top nav. Everything else is white.

## 2. Colors

The palette carries a clear atmosphere: cold trail navy for structure, hot
adrenaline orange for the one action that matters right now, and a full
neutral ramp for everything in between. Its restraint is the point — the
palette is committed at the roles it fills and absent everywhere else.

### Primary
- **Midnight Trail Blue** (`#122C42`): The structural color. Only three
  surfaces earn it: the top nav bar, headings on the article/project surfaces
  (page titles, section headers), and the primary UI text on light
  backgrounds where prose is not the content. Adapted from the parent brand's
  outdoor-trail palette. Cold, quiet, load-bearing.

### Secondary (accent)
- **Adrenaline Orange** (`#F05A28`): The action color. Reserved for primary
  buttons (Save, Send, Refresh), the current-nav underline, and the autosave
  "dirty" state indicator. Never used as a background tint, never as
  decorative accent. When the operator sees orange, something is asking to
  be committed.
- **Deeper Orange** (`#d94d1f`): Only appears on `:hover` for orange
  buttons.
- **Ink Orange** (`#B5370D`, `--color-accent-ink`): orange as text. The
  accent is 3.39:1 on white, which is fine for a fill, a border or a mark
  and too faint for words; the ink is 5.97:1 on white and 4.85:1 on
  Frostbite Grey. Links, notes and labels that speak in orange use the ink;
  nothing else does. The one orange text left in the accent is the
  dashboard's rank numeral, which is large enough for 3:1.

### Neutral
- **Fresh Powder White** (`#FFFFFF`): The page and card background. The
  default surface. Scheff is a white app, not a cream one.
- **Frostbite Grey** (`#E2E8F0`): Low-emphasis surfaces — chip
  backgrounds, section dividers, hover states on secondary buttons.
- **Frostbite Border** (`#CBD5E0`): The one border color. Card outlines,
  toolbar separators, form-field strokes.
- **Carbon Black** (`#1A202C`): Body text on light backgrounds. Almost-black,
  never pure black.
- **Ghost Grey** (`#5C6776`): Text muted for secondary metadata (datelines,
  slugs, autosave text). Held above 4.5:1 against white.
- **Off-white** (`#F8FAFC`): Text on the navy nav bar and any other dark
  surface. Only appears against navy.

### State Vocabulary
Five semantic state colors, only used inline as small dots, badge fills, or
one-line text — never as backgrounds:
- **Saved Green** (`#16a34a`): autosave success dot; done-status accent.
- **Saving Blue** (`#2563eb`): autosave in-flight dot; reopen-status accent.
- **Dirty Orange** (`#f97316`): unsaved-changes dot. Distinct from the
  adrenaline accent so they never fight for attention.
- **Warn Amber** (`#d97706`): deferred-status accent; capture defer button.
- **Danger Red** (`#991b1b`): destructive hover states only (chat reset,
  attachment remove).

### Categorical Palettes

Categorical colors sit outside the primary/neutral/state tokens
above. They convey *which kind of thing* something is — capture category,
project status, priority level, LLM model. Each family is a fixed,
closed set the operator learns once and reads at a glance. These colors
are intentionally hardcoded in template CSS rather than promoted to
`tokens.css` — they're a bounded vocabulary tied to their specific
domain, not a general-purpose palette.

**Capture-category pastels** (the dot on an Inbox row, from the stripe column; the badge in the capture's window):
| Category | Border-stripe | Badge bg / text |
|---|---|---|
| task     | `#F05A28` | `#fee7dd` / `#B5370D` |
| idea     | `#7C3AED` | `#ede9fe` / `#5b21b6` |
| link     | `#0EA5E9` | `#e0f2fe` / `#075985` |
| note     | `#64748B` | `#f1f5f9` / `#475569` |
| reminder | `#DC2626` | `#fee2e2` / `#991b1b` |

**Project-status pastels** (`.badge-status` on the project detail page; the
Projects list names the status with its view tabs instead):
| Status   | Bg / text |
|---|---|
| active   | `#e0f1e6` / `#1f5e34` |
| done     | `#e4ecf3` / `#2f4a63` |
| paused   | `#fff1cc` / `#7a5800` |
| archived | `#efeae3` / `#6a5b3f` |

**Priority saturated badges** (`.badge-prio` — filled color, white text):
| Priority | Fill |
|---|---|
| high | `#DC2626` |
| med  | `#F59E0B` |
| low  | `#94a3b8` |

**Due-date urgency badges** (`.badge-due`):
| Urgency | Fill / text |
|---|---|
| overdue | `#DC2626` / white |
| today   | `#EA580C` / white |
| soon    | `#F59E0B` / white |
| later   | `#e4ecf3` / `#2f4a63` |

**Diff colors** (article revision-history preview, GitHub-style +/−):
`add: #dcfce7 / #14532d`, `remove: #fee2e2 / #7f1d1d`, `border-left #16a34a / #dc2626`.

**Chat-model pill colors** (article Chat pane meta line, indicates which
model produced the reply): `#7C3AED` (transform brand), `#0EA5E9` (sky),
`#64748B` (slate), `#DC2626` (red). Assignment is per-model in template
JS, not palette-driven.

**Autosave-state text colors** (deeper than the state-vocab dots above,
used for the status-bar "Saving 2:15pm" text): `dirty #9a3412`,
`saving #1d4ed8`, `saved #166534`.

### Named Rules

**The Orange-Is-Attention Rule.** Adrenaline Orange is reserved for the
one action the operator is being asked to take on the current screen. Never
use it as a background tint, decorative border, or brand chrome. If two
orange elements are visible on the same screen, one of them is wrong.

**The White-Is-Default Rule.** Every non-nav surface is white. No cream, no
tinted paper, no warm-neutral body. The one dark surface in the entire
application is the top nav. Reintroducing a second dark surface (a
sidebar, a footer, a dark modal) requires an explicit register shift.

**The Tinted-Shadow Rule.** Shadows use `rgba(18, 44, 66, alpha)` — the
primary hue at low alpha — never neutral black. Neutral black shadows on
white read as generic; primary-tinted shadows read as belonging to this
palette.

## 3. Typography

**Display Font:** Vollkorn (`"Vollkorn", "Iowan Old Style", Palatino, Georgia, serif`) — self-hosted variable font, Latin subset, ~90 KB total (upright + italic)
**Body Font:** System sans (`-apple-system, BlinkMacSystemFont, "Segoe UI", ...`)
**Label / Mono Font:** System mono (`ui-monospace, SFMono-Regular, ...`)

**Character:** Three families total. Vollkorn — a warm, workmanlike book
serif designed for German book publishing ("the pumpernickel of typefaces"
per its designer) — carries every editorial moment: the article title, page
titles, and rendered Markdown H1/H2/H3 in the preview panes. System sans
carries everything else: body prose, UI chrome, buttons, forms, chat bubbles.
System mono carries structural labels (slugs, timestamps, counts, keyboard
hints). The serif is the voice of the vault; the sans is the voice of the
tool; the mono is the voice of the machinery. Each has a scope, and the
scopes do not overlap.

### Hierarchy
- **Display** (Vollkorn, weight 500, `clamp(1.6rem, 3vw, 2.4rem)`,
  line-height 1.15, letter-spacing -0.015em): Article title. The one
  editorial-hero moment in the tool. Sentence case, primary color.
- **Headline** (Vollkorn, weight 500, 1.5rem, line-height 1.2, letter-spacing -0.01em):
  Page titles (Today / Projects / Help / Project detail). Sentence case, primary
  color. Also carries rendered Markdown H1 in article + project preview panes.
- **Site nav title** (sans, weight 600, 1.125rem, line-height 1.3):
  Top-nav app title. Chrome, not content — stays sans so it doesn't compete
  with editorial headings.
- **Title** (weight 600, 1rem, line-height 1.4): Section headers, sub-panel
  labels. Sentence case, primary color.
- **Body** (weight 400, 1rem, line-height 1.55): All prose. All chat bubbles.
  All form inputs. Article max-content column is 920px; article edit surface
  goes wider (up to 1600px) because it hosts a split editor + preview view.
- **Label** (mono, weight 400, 0.78rem, line-height 1.4): Slugs, project ids,
  word counts, timestamp strings, keyboard hints. Sentence case; never
  uppercase.

### Named Rules

**The Sentence-Case Rule.** Every string in the interface — headings,
buttons, labels, menu items, status messages — is sentence case. Zero
uppercase-tracking eyebrows. Zero ALL-CAPS labels. Zero small-caps
decoration. This is the single strongest wedge between Scheff and the
parent brand (which is uppercase-forward).

**The Three-Family Rule.** Three families total: Vollkorn (self-hosted
variable serif) for editorial display headings, system-sans for body / UI /
chrome, and system-mono for structural labels. Nothing else. No brand font
outside these three. If a role feels like it wants a fourth family, the
role is being oversold.

**The Editorial-Serif-Scope Rule.** Vollkorn appears on: the article
title, page titles (Projects / Help / Project detail), the morning brief
card title on Today (the one editorial moment on the Inbox), and rendered
Markdown H1/H2/H3 in article + project preview panes. Never in body prose,
button labels, form controls, chat bubbles, top-nav app title, status bar,
toolbar labels, capture cards, resolve banners, or any UI chrome. If
you're asking whether an element should get the serif, the answer is "no
by default" — only where the register demands editorial weight does the
serif appear. The sans is the voice of the tool; the serif is the voice
of the vault.

**The Self-Hosted-Font Rule.** All fonts ship with the binary — the two
Vollkorn WOFF2 files live under `spa/static/fonts/` and get embedded via
`//go:embed`. Zero CDN, zero third-party network calls, zero external font
loading. Consistent with Scheff's tailnet-only, offline-capable posture.
`font-display: swap` on the `@font-face` so the system serif fallback
(Iowan Old Style / Georgia) renders instantly and Vollkorn swaps in
without layout shift when ready.

**The Weight-Not-Case-For-Emphasis Rule.** Emphasize with weight 600, size,
or color — never with uppercase, letter-spacing, or small-caps.

## 4. Elevation

Scheff uses tonal layering as its primary depth vocabulary. Shadows exist,
but they are ambient, not structural — a card at rest has a faint tinted
shadow to lift it half a millimeter off the page, and a hover state doubles
that shadow. Nothing is elevated on the page in a way that suggests a
physical stack. There is no drawer/modal/sheet metaphor with layered
depth.

### Shadow Vocabulary
- **Ambient card** (`box-shadow: 0 1px 3px rgba(18,44,66,0.06), 0 1px 2px rgba(18,44,66,0.04)`):
  The default lift on capture cards, brief cards, source cards, chat bubbles.
  Barely perceptible; carries the primary-hue tint.
- **Ambient hover** (`box-shadow: 0 4px 12px rgba(18,44,66,0.08)`):
  Applied on `:hover` for interactive cards (project rows, capture list items).
  Signals hover-ability without a background shift.

### Named Rules

**The Ambient-Only Rule.** Shadows are ambient (they suggest paper lift on
a light surface). They are never structural (they never carry the visual
weight of a raised panel, drawer, or elevated toolbar). If a design needs
structural depth, it uses a background-color change or a border, not a
shadow.

**The Primary-Tinted Shadow Rule.** Every shadow uses the primary hue at
low alpha (`rgba(18, 44, 66, alpha)`), never neutral black. Neutral black
shadows on white read as generic; primary-tinted shadows are the palette
signature at low volume.

## 5. Components

### Buttons

- **Shape:** 4px radius (`--radius-sm`). Deliberately small — button chrome
  should not compete with content chrome. Buttons never get 8px, 12px, or
  pill radii.
- **Primary:** Adrenaline Orange background, white text, no border, 4px
  vertical / 12px horizontal padding, 0.85rem font. Used for Save, Send,
  Refresh, primary confirm. Hover: `#d94d1f` (deeper orange).
- **Secondary:** White background, dark text, 1px `#CBD5E0` border, same
  padding and font. Used for all non-primary toolbar actions (Export,
  History, Cancel). Hover: `#E2E8F0` background (Frostbite Grey), border
  unchanged.
- **Status-quick (today view):** Same shape as secondary but with
  pastel-tinted border matching the state color (done → green, defer →
  amber, reopen → blue). Hover fills with the pastel of the same state.
  Active state uses `transform: scale(0.92)` for tactile feedback.
- **Ghost / icon-only:** Transparent background, border-less, 0.85rem. Used
  for `⋯` menu triggers and toolbar `✨` Transform. Hover: `#E2E8F0`
  background.

### Cards / Containers

- **Corner Style:** 8px radius (`--radius-md`).
- **Background:** White (`#FFFFFF`).
- **Border:** 1px `#CBD5E0`. Not optional — cards always carry a border in
  addition to the ambient shadow. The border is what makes the shape crisp
  at hover-off.
- **Shadow Strategy:** Ambient card at rest; ambient hover on interactive
  variants (project rows, capture rows). Static content cards (brief pane,
  chat pane) do not change shadow on hover.
- **Internal Padding:** 16px (`--space-4`) default; 12px on compact list
  items; 24px on primary editor surfaces.

### Chips / Slugs

- **Style:** Frostbite Grey background, muted-grey text, monospace, 4px
  radius, 1px vertical / 6px horizontal padding.
- **Purpose:** Slugs (`project/writing-tools`), keyboard hints, revision
  timestamps. Never an interactive filter chip — Scheff has no "click-a-chip
  to filter" affordance.

### Inputs / Fields

- **Style:** White background, 1px `#CBD5E0` border, 4px radius, 8px / 12px
  padding, inherits body font.
- **Placeholder:** `#5C6776` (Ghost Grey). Same 4.5:1 contrast floor as
  body text — never a lighter default gray.
- **Focus:** Border shifts to primary Trail Blue (no glow, no double ring).
- **Error:** Border shifts to Danger Red; error message appears below in
  0.85rem body-weight red.
- **Special: capture input.** The dashboard's capture form removes borders
  from the input itself and treats the form container as the input frame —
  a single card-shaped input with an orange Send button on the right.

### Navigation

- **Top nav:** Single Midnight Trail Blue strip, full width. 32px logo, app
  title in weight 600 sentence case, right-aligned nav links in
  off-white at 0.9rem, 85% opacity. Hover raises opacity to 100% and adds
  underline. Current nav item has 2px Adrenaline Orange underline —
  the one orange element in the header, and the only structural role
  orange plays outside primary buttons.
- **Mobile:** Nav wraps to a second row; no hamburger menu. The operator's usage
  is desktop-first with occasional phone use on the same tailnet; the wrap
  is honest, a hamburger is showmanship.
- **View tabs** (Projects, Inbox): folder tabs on a list panel, each a view
  of the same page (Projects: Active, Paused, Done, All; Inbox: To file,
  This week, Notices, Everything) with its count in the mono label size. The panel is a white card with a hairline border; the
  current tab is part of it (white, no bottom border, a 3px Trail Blue
  rule along its top, Trail Blue weight 600), the others sit behind it in
  a pale grey with muted text. The filter heads the panel, full width,
  above the rows, so it reads as the list's own tool. Never orange
  (nothing in a tab asks for action) and never a chip. A tab is a real
  link: it swaps the list in place and updates the address, so Back and
  bookmarks work, and it opens in a new tab like any other link.
- **New button** (Projects): one secondary "+ New" beside the title, not
  one button per kind. Open, it takes the row under the title; with more
  than one kind on, a small two-way choice (Research, Coding task) shows
  one form at a time, without a script.
- **Brief strip** (Inbox): the morning brief is one line above the list,
  not a card: its name in the serif, its Today line, Read → to the whole
  brief, and the Refresh. An Adrenaline Orange rule at its left, as the
  card had on top. The dashboard keeps the brief's card.
- **List rows** (Projects, Inbox): title in sans 500, then one line of facts
  in the mono label size (Projects: kind and state, open captures, when it
  last moved; Inbox: the linked project, priority, due, parked or done,
  age). An Inbox row leads with the category's dot and has no controls:
  it opens the capture's window, which has them. At phone width the facts
  go under the title. A row that waits on the
  operator leads with a "your turn" note in Trail Blue, weight 600, behind
  a small Adrenaline Orange dot: the dot is the orange, the words are not,
  so the note stays readable and colour is never the only signal.

### Status Bar (bottom of article surface)

- **Shape:** Full-width strip at the bottom of the editor viewport, 1px top
  border in `#CBD5E0`, 32px tall, background white.
- **Sections:** Left = save state (colored dot + "Saved 2:15pm"); center-left
  = word count / character count / est-read-time; center-right = attached
  sources count + chat turns; right = current LLM model badge (mono, 0.78rem).
- **Purpose:** Absorbs every "quiet state change" that used to live in the
  toolbar (autosave text, word count, model change), so the toolbar can
  stay actions-only.

## 6. Do's and Don'ts

### Do:
- **Do** use Adrenaline Orange (`#F05A28`) only for the one primary action
  on a given screen. Save. Send. Refresh. Confirm.
- **Do** ship every button with default, hover, focus, active, and disabled
  states. Half-finished button vocabulary is a product-register cardinal sin.
- **Do** default new surfaces to white (`#FFFFFF`). If a surface wants a tint,
  reach for Frostbite Grey (`#E2E8F0`), not a warm neutral.
- **Do** use Vollkorn (the self-hosted editorial serif) for the display
  headings named in the Editorial-Serif-Scope Rule: article title, page
  titles, rendered Markdown H1/H2/H3 in preview panes. Body prose, UI
  chrome, buttons, forms, chat, top-nav app title all stay system sans.
- **Do** self-host any font that ships with Scheff. WOFF2 files live in
  `spa/static/fonts/` and get embedded into the Go binary via `//go:embed`.
  Zero CDN, zero third-party calls — matches the tailnet-only posture.
- **Do** put every string in sentence case. Headings, buttons, labels,
  menu items, status messages, empty states.
- **Do** tint shadows with the primary hue at low alpha
  (`rgba(18, 44, 66, α)`). Never neutral black.
- **Do** use monospace for structural labels only: slugs, timestamps,
  counts, keyboard hints, model names.
- **Do** honor `prefers-reduced-motion` on every animation, with a
  crossfade or instant fallback.
- **Do** hold body text ≥4.5:1 against its background. Placeholder text
  is body text; same floor applies.
- **Do** write orange words in Ink Orange (`--color-accent-ink`), never in
  the accent. A test computes the contrast from the token values and
  fails on any rule that sets a text colour to the accent.
- **Do** use a 4px colored left-stripe on `ul.item-list li` for
  category-at-a-glance scanability (task / idea / link / note /
  reminder). This is the one intentional exception to the side-stripe
  ban: the pattern is functional (scan a dense list for category
  without reading badges) and the base stripe is transparent —
  categorical color only appears via `.cat-*` classes. Category badges
  carry the same info in the pill; the stripe is the fast-scan channel.

### Don't:
- **Don't** use uppercase, small-caps, or wide letter-spacing eyebrows
  anywhere. Not above sections, not as labels, not as decorative accents.
  This is the number-one wedge between Scheff and the parent brand.
- **Don't** import Notion/Obsidian generic patterns: default-sans + hover-
  reveal-everything + tags-as-primary-nav + endless card grids. The operator built
  this precisely because those tools look like everyone else's tool.
- **Don't** default to Tracked Therapy loud energy — uppercase headings,
  weight 800-900 display, action-verb copy, snowmobile imagery, orange
  CTAs on every surface. Inherit the palette, not the shouting.
- **Don't** ship SaaS-admin cliché: dashboard tiles + hero-metric
  templates + gradient accents + left-rail + top-bar. Scheff is not a BI
  product and should never look like one.
- **Don't** ship AI-slop cream: parchment neutrals, tiny uppercase
  eyebrows, gradient text, numbered section markers, saturated warm-white
  body backgrounds. Currently trending; explicit guardrail.
- **Don't** use `border-left` greater than 1px as a colored stripe on
  cards, list items, or callouts. Full borders, background tints, or
  leading icons instead.
- **Don't** use `background-clip: text` gradient text. Solid color only.
  Emphasis via weight or size.
- **Don't** invent affordances for standard tasks. If Save looks
  different on the article surface than on the project surface, one of
  them is wrong.
- **Don't** modal-as-first-thought. Exhaust inline / progressive
  disclosure alternatives first. The revision-history modal is the one
  legitimate modal on the article surface; adding a second is a design
  smell.
- **Don't** add a second dark surface. The top nav is the only navy in
  the app. A dark sidebar, dark footer, or dark modal is a register shift
  that requires explicit approval, not a stylistic choice.
- **Don't** use lighter-than-`#5C6776` gray for placeholder text. The
  most common contrast failure in this project would be muted-gray input
  hints; hold the line.
