package main

import (
	"context"
	"log"
	"net/url"

	"github.com/scheff-of-staff/scheff-of-staff/spa/reader"
)

// The dashboard's "to pick up next" (contract 0.9). The reader chooses
// from its queue and signs each link; the dashboard shows what it is
// given and links through the reader, so opening a pick is recorded in
// the item's own file and the next one comes up.

// dashboardPicks is how many the strip shows.
const dashboardPicks = 3

// readingPick is one row of the strip.
type readingPick struct {
	Title string
	// Href is the reader's public address plus the pick's tracked path.
	Href string
	// Leads is the article's address, for the tooltip: the link itself
	// no longer says where it goes.
	Leads    string
	Interest string
	Summary  string
	New      bool
}

// readingPicks is the reader's answer, as the strip shows it. An
// answer with no picks is still an answer (everything was opened, or
// the queue is empty); nil means there was none and the older strip
// shows instead.
type readingPicks struct {
	Picks []readingPick
	More  int // unopened items beyond the ones shown
	Queue int // items in the queue
}

// readerLinkBase is the reader's public address when a link can be
// built on it: http(s) with a host. Empty otherwise.
func readerLinkBase() string {
	base := readerBase()
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return base
}

// readingPicks asks the reader what to read next. It returns nil when
// the dashboard has no picks token, no public reader address to link
// to, or the reader didn't answer usefully; the log line carries the
// reason and never an item's text.
func (a *app) readingPicks(ctx context.Context) *readingPicks {
	base := readerLinkBase()
	if a.reader == nil || base == "" {
		return nil
	}
	got, err := a.reader.Picks(ctx, dashboardPicks)
	if err != nil {
		log.Printf("reading picks: %v", err)
		return nil
	}
	if len(got.Picks) == 0 && got.Unopened > 0 {
		log.Printf("reading picks: the reader listed none of %d unopened items as a tracked link", got.Unopened)
		return nil
	}
	return picksView(base, got)
}

func picksView(base string, got *reader.Picks) *readingPicks {
	out := &readingPicks{Queue: got.Queue}
	for _, p := range got.Picks {
		out.Picks = append(out.Picks, readingPick{
			Title: p.Title, Href: base + p.Path, Leads: p.URL, Interest: p.Interest, Summary: p.Summary, New: p.New,
		})
	}
	if more := got.Unopened - len(out.Picks); more > 0 {
		out.More = more
	}
	return out
}
