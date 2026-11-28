---
title: Reading sources
notes: |
  RSS/Atom feed URLs the daily-reading workflow polls each night.
  One URL per line. Blank lines and lines starting with `#` are ignored.
  Group under any headings you like — the workflow reads every line
  that starts with `http`.

  Keep the list moderate (5-15 feeds is a good target). Every feed
  poll is one HTTP request; every item in the feed is then classified
  by an LLM. More feeds = more processing time + tokens per night.

  Phase B will add newsletter forwards to your +reading@ alias.
  Phase C will add LLM web search on your interests.
---

# RSS feeds

## Security
# https://www.darkreading.com/rss.xml
# https://arstechnica.com/security/feed/

## Tech news
# https://feeds.arstechnica.com/arstechnica/index/
# https://hnrss.org/frontpage?points=250   # HN front page, 250+ points only

## Long-form
# https://every.to/chain-of-thought/feed   # one Every column; each has /<column>/feed
# https://stratechery.com/feed/

## Personal picks
# Add your own feeds here — Substack authors you follow, blogs, etc.
# Format: one URL per line, no quotes, no bullet.

<!-- The examples above are commented out with `#` because the workflow
     reads every non-# non-blank line that starts with http. Uncomment
     the feeds you actually want polled, or replace with your own. -->
