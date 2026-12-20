package main

// The Inbox is a view, not a store: one of four at a time (To file,
// This week, Notices, Everything), one-line rows that open the capture's
// window, a filter by title with counts that follow it, and the morning
// brief as a one-line strip. Tabs and the filter change the rows in place.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const (
	capNotice   = "00_Inbox/2026-12-15-research-scim.md"
	capReady    = "00_Inbox/2026-12-10-research-ready.md"
	capParked   = "00_Inbox/2026-11-01-parked.md"
	capDone     = "00_Inbox/2026-12-01-done.md"
	capOld      = "00_Inbox/2026-10-01-old.md"
	gmailSum    = "05_Briefs/2026-12-18-gmail-summary.md"
	inboxWeekMs = 7 * day
)

// inboxServer is newInPlaceServer plus the other kinds of row: two
// research notices (one with questions), a parked and a done capture, an
// old open one, and a Gmail summary.
func inboxServer(t *testing.T) (*httptest.Server, *fakeWorkflows) {
	t.Helper()
	srv, wf := newInPlaceServer(t)
	writeAged(t, wf.root, capNotice, "---\ntype: capture\ntitle: \"Research has questions: SCIM\"\ncategory: task\nsource: research-runner\nproject_resolved: scim\npriority: med\nstatus: open\n---\n\n# Research has questions: SCIM\n", 2*day)
	writeAged(t, wf.root, capReady, "---\ntype: capture\ntitle: \"Research ready: Cedar\"\ncategory: task\nsource: research-runner\nproject_resolved: cedar\nstatus: open\n---\n\n# Research ready: Cedar\n", 9*day)
	writeAged(t, wf.root, capParked, "---\ntype: capture\ncategory: idea\nstatus: deferred\n---\n\n# Mesh radar\n", 20*day)
	writeAged(t, wf.root, capDone, "---\ntype: capture\ncategory: task\nstatus: done\ndone_at: \"2026-12-01T12:00:00Z\"\n---\n\n# Finished thing\n", 3*day)
	writeAged(t, wf.root, capOld, "---\ntype: capture\ncategory: note\nstatus: open\n---\n\n# Old open note\n", 40*day)
	writeAged(t, wf.root, gmailSum, "---\ntype: summary\nsource: gmail-summary-webhook\nmessage_count: 25\n---\n\n# Gmail summary 2026-12-18\n", day)
	return srv, wf
}

func inboxPage(t *testing.T, srv *httptest.Server, query string) string {
	t.Helper()
	return pageBody(t, srv.URL+"/inbox"+query)
}

// rowsPart is the swapped region: the rows and the empty notes.
func rowsPart(t *testing.T, page string) string {
	t.Helper()
	return between(t, page, `<div id="inbox-rows"`, `<p class="list-foot">`)
}

func wantInboxRows(t *testing.T, page string, want, unwanted []string) {
	t.Helper()
	rows := rowsPart(t, page)
	for _, title := range want {
		if !strings.Contains(rows, `<span class="title">`+title+`</span>`) {
			t.Errorf("rows lack %q:\n%s", title, rows)
		}
	}
	for _, title := range unwanted {
		if strings.Contains(rows, `<span class="title">`+title+`</span>`) {
			t.Errorf("rows have %q, which doesn't belong in this view", title)
		}
	}
}

func TestInbox_ToFileIsOpenCapturesWithASuggestionWaiting(t *testing.T) {
	srv, _ := inboxServer(t)
	page := inboxPage(t, srv, "")
	wantInboxRows(t, page, []string{"Rack idea"}, []string{"Buy cable", "Patch panel", "Research has questions: SCIM", "Mesh radar", "Finished thing", "Gmail summary 2026-12-18"})
	if !strings.Contains(rowsPart(t, page), `<span class="turn">to file</span>`) {
		t.Error("a row waiting to be filed doesn't say so")
	}
}

func TestInbox_ThisWeekIsOpenCapturesTouchedInSevenDays(t *testing.T) {
	srv, _ := inboxServer(t)
	page := inboxPage(t, srv, "?view=week")
	wantInboxRows(t, page, []string{"Buy cable", "Rack idea", "Patch panel", "Research has questions: SCIM"}, []string{"Research ready: Cedar", "Old open note", "Mesh radar", "Finished thing", "Gmail summary 2026-12-18"})
}

func TestInbox_NoticesAreTheWorkflowsMessages(t *testing.T) {
	srv, _ := inboxServer(t)
	page := inboxPage(t, srv, "?view=notices")
	wantInboxRows(t, page, []string{"Research has questions: SCIM", "Research ready: Cedar", "Gmail summary 2026-12-18"}, []string{"Buy cable", "Rack idea", "Patch panel", "Old open note"})
	rows := rowsPart(t, page)
	if !strings.Contains(rows, `<span class="turn">your turn: questions</span>`) {
		t.Error("the notice with questions doesn't say so")
	}
	if !strings.Contains(rows, "25 msgs") {
		t.Error("the Gmail summary doesn't say how many messages")
	}
	// A summary opens in the window like a capture; it has no capture controls.
	if !strings.Contains(rows, `href="/item?path=`+strings.ReplaceAll(gmailSum, "/", "%2f")+`" hx-get=`) {
		t.Error("the summary isn't a link to its page")
	}
}

func TestInbox_EverythingIsOpenThenParkedThenDone(t *testing.T) {
	srv, _ := inboxServer(t)
	page := inboxPage(t, srv, "?view=all")
	rows := rowsPart(t, page)
	wantInboxRows(t, page, []string{"Buy cable", "Old open note", "Mesh radar", "Finished thing"}, []string{"Gmail summary 2026-12-18"})
	open, parked, done := strings.Index(rows, "Old open note"), strings.Index(rows, "Mesh radar"), strings.Index(rows, "Finished thing")
	if !(open < parked && parked < done) {
		t.Errorf("order must be open, parked, done (got %d, %d, %d)", open, parked, done)
	}
	for _, want := range []string{`<h2>Parked <span class="count">1</span></h2>`, `<h2>Done <span class="count">1</span></h2>`} {
		if !strings.Contains(rows, want) {
			t.Errorf("rows lack the heading %s", want)
		}
	}
	// Parked and done rows are dimmed and say their state.
	if !strings.Contains(rows, ` dim parked"`) || !strings.Contains(rows, `<span class="state">parked</span>`) || !strings.Contains(rows, `<span class="state">done</span>`) {
		t.Error("parked and done rows aren't marked")
	}
}

func TestInbox_TabsCarryCountsAndTheCurrentOne(t *testing.T) {
	srv, _ := inboxServer(t)
	page := inboxPage(t, srv, "?view=notices")
	nav := between(t, page, `<nav class="view-tabs" id="inbox-tabs"`, "</nav>")
	for _, want := range []string{
		`aria-label="Inbox view"`,
		`<a id="inbox-tab-tofile" href="/inbox" hx-get="/inbox">To file <span class="count">1</span>`,
		`<a id="inbox-tab-week" href="/inbox?view=week" hx-get="/inbox?view=week">This week <span class="count">4</span>`,
		`<a id="inbox-tab-notices" href="/inbox?view=notices" hx-get="/inbox?view=notices" aria-current="page">Notices <span class="count">3</span>`,
		`<a id="inbox-tab-all" href="/inbox?view=all" hx-get="/inbox?view=all">Everything <span class="count">8</span>`,
	} {
		if !strings.Contains(nav, want) {
			t.Errorf("tabs lack %s\n%s", want, nav)
		}
	}
	if strings.Count(nav, `aria-current="page"`) != 1 {
		t.Error("exactly one tab is current")
	}
}

func TestInbox_UnknownViewFallsBackToToFile(t *testing.T) {
	srv, _ := inboxServer(t)
	page := inboxPage(t, srv, "?view=%3Cscript%3E")
	wantInboxRows(t, page, []string{"Rack idea"}, []string{"Buy cable"})
	if strings.Contains(page, "<script>") && strings.Contains(rowsPart(t, page), "script") {
		t.Error("the unknown view reached the rows")
	}
}

func TestInbox_FilterNarrowsByTitleAndTheCountsFollow(t *testing.T) {
	srv, _ := inboxServer(t)
	page := inboxPage(t, srv, "?view=all&q=CABLE")
	wantInboxRows(t, page, []string{"Buy cable"}, []string{"Rack idea", "Old open note"})
	nav := between(t, page, `<nav class="view-tabs" id="inbox-tabs"`, "</nav>")
	for _, want := range []string{
		`href="/inbox?q=CABLE" hx-get="/inbox?q=CABLE">To file <span class="count">0</span>`,
		`href="/inbox?q=CABLE&amp;view=all" hx-get="/inbox?q=CABLE&amp;view=all" aria-current="page">Everything <span class="count">1</span>`,
	} {
		if !strings.Contains(nav, want) {
			t.Errorf("tabs lack %s\n%s", want, nav)
		}
	}
	if !strings.Contains(page, `id="inbox-filter" name="q" value="CABLE"`) {
		t.Error("the box doesn't keep the text")
	}
}

func TestInbox_AnEmptyViewPointsToTheOthers(t *testing.T) {
	srv, _ := inboxServer(t)
	page := inboxPage(t, srv, "?q=radar")
	rows := rowsPart(t, page)
	for _, want := range []string{"No captures to file match “radar”.", `href="/inbox?q=radar&amp;view=all" hx-get="/inbox?q=radar&amp;view=all">Everything</a>`} {
		if !strings.Contains(rows, want) {
			t.Errorf("the empty note lacks %s:\n%s", want, rows)
		}
	}
	page = inboxPage(t, srv, "?q=zzz")
	if !strings.Contains(rowsPart(t, page), "Nothing matches “zzz”.") || !strings.Contains(rowsPart(t, page), `href="/inbox" hx-get="/inbox">Clear the filter</a>`) {
		t.Errorf("no match anywhere should offer to clear the filter:\n%s", rowsPart(t, page))
	}
}

func TestInbox_RowsAreOneLineAndOpenTheWindow(t *testing.T) {
	srv, _ := inboxServer(t)
	rows := rowsPart(t, inboxPage(t, srv, "?view=all"))
	for _, unwanted := range []string{"<form", "<button", "<select", "resolve-banner", "capture-controls", "excerpt", `class="badge cat-`} {
		if strings.Contains(rows, unwanted) {
			t.Errorf("a row carries %s; the controls live in the window now", unwanted)
		}
	}
	row := between(t, rows, `<li id="`+captureRowID(capLinked)+`"`, "</li>")
	for _, want := range []string{
		`class="cat-task"`,
		`<a href="/item?path=` + strings.ReplaceAll(capLinked, "/", "%2f") + `" hx-get="/item?path=` + capLinked + `" hx-target="#detail-content"`,
		`<span class="dot" aria-hidden="true"></span>`, `<span class="title">Patch panel</span>`,
		`<span class="meta">`, `<span class="project">→ ` + projSlug + `</span>`, `<time class="moved"`,
	} {
		if !strings.Contains(row, want) {
			t.Errorf("the row lacks %s:\n%s", want, row)
		}
	}
	// Priority and the turn note where they apply.
	notice := between(t, rowsPart(t, inboxPage(t, srv, "?view=notices")), `<li id="`+captureRowID(capNotice)+`"`, "</li>")
	if !strings.Contains(notice, `<span class="prio med">med</span>`) {
		t.Errorf("the notice lacks its priority:\n%s", notice)
	}
}

func TestInbox_TabsAndFilterSwapTheRowsInPlace(t *testing.T) {
	srv, _ := inboxServer(t)
	page := inboxPage(t, srv, "?view=week&q=ca")
	empty := inboxPage(t, srv, "?view=notices&q=zzz")
	const oob = `hx-select-oob="#inbox-tabs"`
	tags := map[string]string{
		"tabs":      between(t, page, `<nav class="view-tabs" id="inbox-tabs"`, ">"),
		"note":      between(t, empty, `<p class="list-note"`, ">"),
		"box":       between(t, page, `<input type="search" id="inbox-filter"`, ">"),
		"form":      between(t, page, `<form id="inbox-filter-form"`, ">"),
		"refresher": between(t, page, `<div hidden hx-get="/inbox"`, ">"),
	}
	// The rows' links open the window; they must inherit none of the
	// panel's select or push from their box.
	if box := between(t, page, `<div id="inbox-rows"`, ">"); strings.Contains(box, "hx-") {
		t.Errorf("the rows' box carries htmx attributes its links would inherit:\n%s", box)
	}
	for name, tag := range tags {
		for _, want := range []string{oob, `hx-target="#inbox-rows"`, `hx-select="#inbox-rows"`, `hx-swap="outerHTML"`} {
			if !strings.Contains(tag, want) {
				t.Errorf("the %s lacks %s:\n%s", name, want, tag)
			}
		}
	}
	for _, want := range []string{`hx-push-url="true"`} {
		if !strings.Contains(tags["tabs"], want) {
			t.Errorf("the tabs lack %s", want)
		}
	}
	for _, want := range []string{`hx-trigger="captures-changed from:body"`, `hx-include="#inbox-view, #inbox-filter"`, `hx-push-url="false"`} {
		if !strings.Contains(tags["refresher"], want) {
			t.Errorf("the refresher lacks %s", want)
		}
	}
	for _, want := range []string{`hx-trigger="input changed delay:250ms, search"`, `hx-include="#inbox-view"`, `maxlength="80"`, `aria-label="Filter captures by title"`} {
		if !strings.Contains(tags["box"], want) {
			t.Errorf("the box lacks %s", want)
		}
	}
	for _, want := range []string{`method="get"`, `action="/inbox"`, `role="search"`, `hx-trigger="submit"`} {
		if !strings.Contains(tags["form"], want) {
			t.Errorf("the form lacks %s", want)
		}
	}
	// The current view travels with the filter, from inside the rows.
	if !strings.Contains(rowsPart(t, page), `<input type="hidden" id="inbox-view" name="view" value="week" form="inbox-filter-form">`) {
		t.Error("the rows don't carry their view for the filter")
	}
	if strings.Contains(page, "hx-history") && !strings.Contains(page, `hx-history="false"`) {
		t.Error("history caching is on")
	}
}

func TestInbox_TypingReplacesTheAddress(t *testing.T) {
	srv, _ := inboxServer(t)
	get := func(path, trigger string) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		req.Header.Set("HX-Request", "true")
		req.Header.Set("HX-Trigger", trigger)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if got := get("/inbox?q=ca&view=week", "inbox-filter").Header.Get("HX-Replace-Url"); got != "/inbox?q=ca&view=week" {
		t.Errorf("HX-Replace-Url = %q", got)
	}
	if got := get("/inbox?view=all", "inbox-tab-all").Header.Get("HX-Replace-Url"); got != "" {
		t.Errorf("a tab click pushes its own address; got replace %q", got)
	}
}

func TestInbox_BriefIsAStrip(t *testing.T) {
	srv, _ := inboxServer(t)
	page := inboxPage(t, srv, "")
	strip := between(t, page, `<div class="brief-strip" id="brief-strip"`, "</div>\n")
	for _, want := range []string{
		`<a class="brief-link" href="/brief">`, "Morning brief", `<span class="brief-today">Do the thing.</span>`, "Read →",
		`hx-post="/api/refresh-brief"`, `hx-target="#refresh-result"`,
	} {
		if !strings.Contains(strip, want) {
			t.Errorf("the strip lacks %s:\n%s", want, strip)
		}
	}
	for _, gone := range []string{`id="brief-card"`, `id="brief-body"`, "Needs Attention"} {
		if strings.Contains(page, gone) {
			t.Errorf("the page still carries the brief card: %s", gone)
		}
	}
	refresher := between(t, page, `<div hidden hx-trigger="brief-refreshed from:body" hx-get="/inbox"`, ">")
	for _, want := range []string{`hx-select="#brief-strip"`, `hx-target="#brief-strip"`, `hx-swap="outerHTML"`} {
		if !strings.Contains(refresher, want) {
			t.Errorf("the brief refresher lacks %s", want)
		}
	}
}

func TestInbox_NoBriefYetSaysSoInTheStrip(t *testing.T) {
	a := newApp(t.TempDir(), "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	page := inboxPage(t, srv, "")
	if !strings.Contains(page, `id="brief-strip"`) || !strings.Contains(page, "No morning brief yet") || !strings.Contains(page, "Generate now") {
		t.Error("without a brief the strip should offer to generate one")
	}
}

func TestBriefToday(t *testing.T) {
	for _, c := range []struct{ md, want string }{
		{"# Brief\n\n## Today\n\nFocus on the thing.\n\n## Needs Attention\n", "Focus on the thing."},
		{"# Brief\n\n## Today\n\n*None.*\n", "None."},
		{"# Brief\n\nJust a line.\n", "Just a line."},
		{"", ""},
	} {
		if got := briefToday(c.md); got != c.want {
			t.Errorf("briefToday(%q) = %q, want %q", c.md, got, c.want)
		}
	}
}

func TestInbox_SearchRowAndDateFilterAreGone(t *testing.T) {
	srv, _ := inboxServer(t)
	page := inboxPage(t, srv, "")
	for _, gone := range []string{`id="capture-search"`, `id="date-filter"`, `class="search-row"`, "search-hidden", "date-hidden", `id="active-section"`, `class="bucket"`, "Recent Gmail summaries"} {
		if strings.Contains(page, gone) {
			t.Errorf("the page still carries %s", gone)
		}
	}
}

func TestInbox_NoCapturesAtAllKeepsAQuietNote(t *testing.T) {
	root := t.TempDir()
	a := newApp(root, "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	page := inboxPage(t, srv, "")
	if !strings.Contains(page, "No captures yet.") || strings.Contains(page, `class="view-tabs"`) {
		t.Error("an empty vault should show the first-run note and no tabs")
	}
}

func TestInbox_ActionFromTheWindowAnswersWithAOneLineRow(t *testing.T) {
	srv, _ := inboxServer(t)
	_, got := htmxPost(t, srv.URL+"/api/update-capture", url.Values{
		"capture_path": {capOpen}, "status": {"done"}, "row": {"window"},
	})
	tag := liTag(t, got)
	if !strings.Contains(tag, `id="`+captureRowID(capOpen)+`"`) || !strings.Contains(tag, `hx-swap-oob="outerHTML"`) {
		t.Errorf("the row isn't an out-of-band swap by id: %s", tag)
	}
	row := got[strings.Index(got, "<li"):]
	if strings.Contains(row, "<form") || !strings.Contains(row, `<span class="state">done</span>`) {
		t.Errorf("the row should be the one-line row in its new state:\n%s", row)
	}
	_ = time.Now
}
