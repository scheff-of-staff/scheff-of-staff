# Brand

Scheff of Staff uses a palette adapted from Tracked Therapy — same colors, calmer typography. The TT site is intentionally rugged (uppercase headings, bold weights, sled imagery); Scheff dials that down for a quiet personal-tool feel.

## Source of truth

[`design/tokens.css`](tokens.css) is the canonical color/spacing/radius source. Every consumer (SPA, future re-skinned Open WebUI, email templates) imports from there so when colors evolve they evolve once.

## Palette

| Token | Hex | Name | Use |
|---|---|---|---|
| `--color-primary` | `#122C42` | Midnight Trail Blue | Headings, structural elements, primary UI text on light backgrounds |
| `--color-accent` | `#F05A28` | Adrenaline Orange | Call-to-action buttons, active states, highlighted accents (use sparingly) |
| `--color-accent-hover` | `#d94d1f` | Darker orange | Hover state for accent elements |
| `--color-bg-base` | `#FFFFFF` | Fresh Powder White | Page background, card surfaces |
| `--color-bg-sec` | `#E2E8F0` | Frostbite Grey | Section backgrounds, subtle dividers, low-emphasis surfaces |
| `--color-text-main` | `#1A202C` | Carbon Black | Body text on light backgrounds |
| `--color-text-light` | `#F8FAFC` | Off-white | Text on dark backgrounds (primary navy) |

## Typography

| Use | Stack | Weight | Case |
|---|---|---|---|
| Headings | system sans-serif | 600 | Sentence case |
| Body | system sans-serif | 400 | Sentence case |
| Code / mono | system mono | 400 | as-is |

System sans stack (no web fonts):

```css
font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto,
             Oxygen, Ubuntu, Cantarell, "Open Sans", "Helvetica Neue",
             sans-serif;
```

System mono stack:

```css
font-family: ui-monospace, SFMono-Regular, "SF Mono", Menlo, Consolas,
             "Liberation Mono", monospace;
```

## "Airy modern" — how Scheff diverges from TT

Tracked Therapy is bold, rugged, sportswear. Scheff inherits its palette but reads as calm and personal. Concrete differences:

| | Tracked Therapy | Scheff of Staff |
|---|---|---|
| Heading case | UPPERCASE | Sentence case |
| Heading weight | 800–900 | 600 |
| Hero pattern | Big imagery, action verbs | Whitespace, dateline, plain prose |
| Buttons | Loud orange CTAs everywhere | Orange reserved for primary actions |
| Surfaces | Frequent navy section backgrounds | Mostly white; navy only on the top nav |
| Imagery | Snowmobiles, action photos | None for v0.1 (text + logo only) |

## Logo

- **Wordmark only:** *Scheff of Staff* in `--color-primary`. Sentence case, weight 600. Used wherever the icon doesn't fit (one-line headers, plain-text contexts).
- **Mark only:** the staggered concentric arcs with the orange center dot. Used at favicon size, app icon, social previews.
- **Lockup:** mark on the left, wordmark on the right, vertically centered. Used on the main SPA header.

Logo files live in [`design/`](.) (source) and are mirrored into [`spa/static/`](../spa/static/) at build time. Don't edit the SPA copies directly; edit the source and re-sync.

| File | Format | Purpose | Committed? |
|---|---|---|---|
| `logo-source.png` | PNG, original NBP export (2816×1536, ~4 MB) | Untouched source — regenerate from this if anything goes wrong | No (gitignored — too big for git) |
| `logo.svg` | SVG (vector) | Production use — scales to any size | Yes (once generated; see "Vector regeneration" below) |
| `logo.png` (512×512) | PNG, square, transparent bg | Raster fallback for tools that don't accept SVG | Yes |
| `favicon.png` (64×64) | PNG, square, transparent bg | Browser tab icon, mobile home-screen icon | Yes |

**Vector regeneration:** if you need to regenerate `logo.svg` from the raster source, install `vtracer` (`brew install vtracer`) and run:

```bash
vtracer --input design/logo-source.png --output design/logo.svg \
    --color_precision 6 --filter_speckle 8 --mode polygon
```

The SVG produces cleaner edges at all sizes than the rasterized PNG.

## Don't

- Don't recolor the wordmark in orange. The wordmark is always navy.
- Don't add gradients, drop shadows, glow effects, or 3D treatment to the mark.
- Don't combine the Scheff logo with the Tracked Therapy logo on the same surface. Sister brands; share palette, not identity.
- Don't put the mark inside a dark navy circle — the arcs already imply enclosure and the orange dot needs the white space.
- Don't uppercase the wordmark. Sentence case keeps the airy feel.
