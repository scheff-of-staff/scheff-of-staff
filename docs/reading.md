# Daily reading — design (overhaul, 2026-11-15)

Status: **RD1 shipped**, **RD3 newsletters shipped** (2026-11-15). RSS feed management on hold (the operator: not a driver right now). Replaces the per-day digest model from July.

**Since P3d (2026-11-22) the reading list is
[scheff-reader](https://github.com/scheff-of-staff/scheff-reader)**, at
`https://<host>.<tailnet>.ts.net:8446/`: the queue, the saved library,
the interests manager and the gather. The dashboard's `/reading`
redirects there. n8n keeps only the 06:30 schedule (*Reading Schedule*).
Since P4d, newsletters reach the reader through
[scheff-intake](https://github.com/scheff-of-staff/scheff-intake).

## Why

The operator's verdict on the July version was "meh": rarely more than 3–5
items, items disappear quickly, and adding more is hard. Causes:

1. **Narrow inputs.** RSS only, from a vault file you had to edit by hand.
2. **Narrow, strict filter.** Only the last 24 hours, scored ≥6 by a
   cheap model told to "be strict".
3. **One-day lifespan.** Each morning wrote a new digest file and
   `/reading` showed only the latest, so anything unsaved vanished.

## Decisions (shape session 2026-11-15)

| Question | Decision |
|---|---|
| Core job | **Rolling queue + daily fresh.** One persistent queue; each morning adds new picks; nothing disappears until acted on; untouched items age into an archive. |
| Sources | **All four:** web search per interest (forager + Tavily), RSS managed in the SPA, newsletters + captured links, research spin-offs. |
| Volume | **8–12 new items a day, high bar** (score ≥ 7, at most 3 per interest). |
| Save means | **Library + promote.** Saved items form a permanent library; any item can be promoted into a writing project's Sources or seed a research project. Nothing is ever deleted. |

## Model

Each item is its own file. Its folder is its state.

| Folder | State | How it gets there |
|---|---|---|
| `07_Reading/queue/` | to read | nightly gather; (RD3) newsletters, captures, brief links, research spin-offs |
| `07_Reading/saved/` | library | **Save**; links the orchestrator saves through the reader's API (a captured link, every link in a morning brief) |
| `07_Reading/archive/` | done / discarded / expired | **Done**, **Discard**, or 14 days untouched in the queue |

Queue item front matter: `kind: reading-item`, `url`, `title`,
`source` (web / rss / newsletter / capture / brief / research),
`interest`, `score` (0–10), `validity` (0–1), `added_at`,
`published_at`, `people`, `via`. Archive items add `archived_at`
and `archive_reason` (done / discarded / expired). Discard also
appends the URL to `07_Reading/discarded_urls.txt` so it never comes
back.

Dedupe is by URL across all three folders plus the discard list, with
no time window: once seen, never re-added.

## Nightly gather (scheff-reader, started at 06:30 by n8n's *Reading Schedule*)

1. Age out: queue items older than 14 days move to `archive/` (`expired`).
2. **Web:** for each interest (up to 20 a night, rotating if there are more), one forager `/gather` with
   the interest as the query, a 7-day window and 4 docs, so forager's
   relevance `weight` is scored against that interest.
3. **RSS:** fetch feeds, keep items from the last 3 days, have a cheap
   model classify them against the interests (score ≥ 7), then fetch
   and summarize the survivors through forager (seeds).
4. Merge, drop anything already seen or discarded, rank by score then
   validity, cap at 3 per interest, take the top 12.
5. Write one queue file per item.

The reader never schedules itself: `workflows/reading_schedule.json`
calls its `POST /api/v1/gather` at 06:30 (202 started, 409 already
running), and **Gather now** on the queue page does the same on demand.
The run is a port of the old `reading_gather` workflow, checked against
a full run of its JavaScript; RSS feeds are now fetched behind a
non-public-address guard, and a ` # comment` after a feed URL in
`reading_sources.md` is a comment.

Cost: about one Tavily credit per interest per day (the free tier
covers ~30 interests) plus fractions of a cent of model time per
document.

## Operating it

- **Services:** `make reader-up` (the reader, `:8446`) and
  `make research-up` (forager: web search and fetching). If forager is
  down, RSS still classifies but web search and summaries are skipped;
  the queue page shows the warning count with reasons on hover.
- **Schedule:** n8n's *Reading Schedule* (`reading_schedule.json`) must
  be **Active**; it needs `READER_API_TOKEN` (in the secrets store)
  in n8n's environment. A failed call shows as an error execution.
- **Run now:** **Gather now** on the queue page, or
  `curl -X POST -H "Authorization: Bearer $READER_API_TOKEN" http://127.0.0.1:8446/api/v1/gather`
  on the host, with the token loaded from `secrets.env` first (operations,
  "A value you have to paste"). Status: `GET /api/v1/gather/status`.
- **What you opened** is recorded (reader 0.6.0): every source link on
  the reader's pages and the dashboard goes through the reader
  (`/go/<id>`), which writes `opened_at`, `last_opened_at` and `opens`
  into the item's file before forwarding. The link needs no sign-in.
- **The dashboard's strip** shows the queue's three picks: never
  opened, today's first, best score, one per interest before a second.
  The reader chooses (`GET /api/v1/picks`, with `READER_PICKS_TOKEN`,
  which the deploy generates); opening a pick takes it off the strip.
  A pick opens in a new tab, so the strip asks again by itself shortly
  after the click and when you come back to the dashboard; the reader's
  queue page does the same for the row you opened (reader 0.6.1). No
  reload is needed on either.
  If the strip shows saved items instead, the reader isn't answering:
  `make reader-up`; the dashboard's log says why (`make logs`, the
  lines starting `reading picks:`).
- **One menu.** The reader's header shows the dashboard's name and
  menu with *Reading* marked as the current page, so going from the
  dashboard to the reading list and back looks like one site; the
  reader's own pages (Queue, Saved) and Sign out sit on a second row
  (reader 0.7.0). The deploy hands the reader the menu
  (`READER_HOST_MENU` in `.env`). A page added to the dashboard's menu
  has to be added there too, in `env.j2`; a test fails until it is.
- **Item actions and interests** are the reader's own (no n8n). It
  writes `06_Reference/interests.md` only when you add or remove a
  topic there.
- **Tune** in scheff-reader's `internal/gather` constants: `MaxNew`
  (12), `PerInterest` (3), `MinScore` (7), `AgeDays` (14),
  `MaxInterests` (20 web searches a run, the Tavily credit guard;
  longer lists rotate across days), `RSSWindowDays` (3).
- **History:** the old n8n workflows (*Reading Gather*, *Triage*,
  *Untriage*, *Interest Update*, both *Reading Digest* copies, *Reading
  Backfill*) are retired (`workflows/_loader/retire.sh`); their JSON is
  in git history. (2026-11-21: Gather had been left inactive while two
  digest copies still ran, so the queue went five days without new
  items; the switch-over removes that failure mode.)

## Newsletters (RD3)

scheff-intake reads mail labelled `Scheff/Reading` (every 5 minutes,
last 14 days) and hands each message to scheff-reader
(`POST /api/v1/newsletter`), which does the rest. Until P4d this was
the n8n workflow *Reading Email*; the reader's port writes the same
files and keeps the same `07_Reading/newsletter_seen.json`.

1. **Original sender.** The forwarded header in the body if the message
   was forwarded (Gmail, Apple Mail, Outlook formats), otherwise `From`.
2. **Allowlist.** It must match `06_Reference/newsletter_senders.md`:
   an exact address (`hello@thespacerace.news`) or a domain
   (`@substack.com`, which also matches subdomains). Anything else is
   **skipped before any model call** and recorded in
   `07_Reading/newsletter_seen.json` so it isn't re-fetched. A
   too-broad filter or forward rule can't let spam through.
3. **Stories, not links.** A cheap model pulls out up to 6 substantive
   stories per issue: a title, a 2–3 sentence highlight (what happened,
   why it matters), the story's own link, a score, and the matching
   interest. Ads, sponsors and subscribe/social links are skipped.
4. **Queue.** Each story with a score of 5 or more becomes a queue item
   (`source: newsletter`, `newsletter:`, `newsletter_subject:`). A story
   without its own link falls back to the issue's web-version link.

**Adding a newsletter:** add its sender to `newsletter_senders.md`, and
make sure its mail gets the `Scheff/Reading` label. If it's delivered to
the personal Gmail, use a Gmail filter `from:<sender>` → label. If it's
delivered to another mailbox, add a forward rule for that one sender to
`yourname+reading@gmail.com`; a Gmail filter on that address applies
the label.

## Phases

- **RD1** — queue model, nightly gather with web search, `/reading`
  rebuilt around **New today** + **Your queue** with Save / Done /
  Discard, aging, one-time import of the last digests' untriaged items.
- **RD2** — ~~manage RSS feeds from `/reading`~~ (on hold); **Library** page with
  search, archive view, *promote to article source* and *start research
  from this*.
- **RD3** — ✓ newsletters (allowlisted, story extraction, into the
  queue). Still to do: captured links and brief links into the queue
  instead of straight into saved, and research spin-offs (validated
  `complementary` findings' sources) offered to the queue.
