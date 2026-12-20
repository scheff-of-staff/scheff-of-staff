package main

// The Projects page is a view, not a store: one status at a time, what
// waits on the operator first, then what moved last, and a filter that
// narrows by name. Tabs and the filter change the list in place.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scheff-of-staff/scheff-of-staff/spa/vault"
)

const day = 24 * time.Hour

func writeAged(t *testing.T, root, rel, content string, age time.Duration) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
}

// projectsVault: four active projects (two wait on the operator), one
// paused, two done. Alphabetical order is alpha, bravo, charlie, delta;
// the wanted order is charlie, delta (your turn), alpha (a capture
// changed an hour ago), bravo (changed two days ago).
func projectsVault(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	project := func(extra, title string) string {
		return "---\ntype: project\n" + extra + "---\n\n# " + title + "\n"
	}
	capture := func(extra, title string) string {
		return "---\ntype: capture\ncategory: task\n" + extra + "---\n\n# " + title + "\n"
	}
	writeAged(t, root, "04_Projects/alpha.md", project("status: active\n", "Alpha plan"), 10*day)
	writeAged(t, root, "04_Projects/bravo.md", project("status: active\n", "Bravo build"), 2*day)
	writeAged(t, root, "04_Projects/charlie.md", project("kind: research\nstatus: active\nresearch_status: awaiting-input\n", "Charlie study"), 20*day)
	writeAged(t, root, "04_Projects/delta.md", project("kind: coding\nstatus: active\ncoding_status: review\n", "Delta tests"), 30*day)
	writeAged(t, root, "04_Projects/echo.md", project("status: paused\n", "Echo idea"), 5*day)
	writeAged(t, root, "04_Projects/foxtrot.md", project("kind: research\nstatus: done\nresearch_status: done\n", "Foxtrot report"), 40*day)
	writeAged(t, root, "04_Projects/golf-trip.md", project("status: done\n", "Summer outing"), 3*day)
	writeAged(t, root, "00_Inbox/2026-12-01-a.md", capture("status: open\nproject_resolved: alpha\n", "Call the venue"), time.Hour)
	writeAged(t, root, "00_Inbox/2026-12-01-b.md", capture("status: done\nproject_resolved: alpha\n", "Book the room"), 3*time.Hour)
	writeAged(t, root, "00_Inbox/2026-12-01-c.md", capture("status: open\nproject_resolved: bravo\n", "Order parts"), 6*day)
	writeAged(t, root, "00_Inbox/2026-12-01-d.md", capture("status: open\nproject_resolved: bravo\n", "Cut list"), 7*day)
	writeAged(t, root, "00_Inbox/2026-12-01-e.md", capture("status: open\n", "Unfiled thought"), time.Minute)
	return root
}

func projectsServer(t *testing.T, root string) *httptest.Server {
	t.Helper()
	a := newApp(root, "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	a.forwarder.ResearchCreateToken = "tok"
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return srv
}

func projectsPage(t *testing.T, query string) string {
	t.Helper()
	srv := projectsServer(t, projectsVault(t))
	return pageBody(t, srv.URL+"/projects"+query)
}

// listPart is the swapped region: rows and the empty notes (the tabs
// are swapped beside it, out of band).
func listPart(t *testing.T, page string) string {
	t.Helper()
	i := strings.Index(page, `id="project-buckets"`)
	end := strings.Index(page, "</main>")
	if i < 0 || end < i {
		t.Fatalf("no #project-buckets in the page")
	}
	return page[i:end]
}

// between is the text from the first `from` up to the next `to`.
func between(t *testing.T, s, from, to string) string {
	t.Helper()
	i := strings.Index(s, from)
	if i < 0 {
		t.Fatalf("no %s in the page", from)
	}
	j := strings.Index(s[i:], to)
	if j < 0 {
		t.Fatalf("no %s after %s", to, from)
	}
	return s[i : i+j]
}

// rowFor is the list row that links to the project.
func rowFor(t *testing.T, page, slug string) string {
	t.Helper()
	link := strings.Index(page, `href="/project?slug=`+slug+`"`)
	if link < 0 {
		t.Fatalf("no row for %s", slug)
	}
	start := strings.LastIndex(page[:link], "<li")
	end := strings.Index(page[link:], "</li>")
	if start < 0 || end < 0 {
		t.Fatalf("row for %s isn't a list item", slug)
	}
	return page[start : link+end]
}

func hasRow(page, slug string) bool {
	return strings.Contains(page, `href="/project?slug=`+slug+`"`)
}

func wantRows(t *testing.T, page string, want []string, not []string) {
	t.Helper()
	for _, slug := range want {
		if !hasRow(page, slug) {
			t.Errorf("%s is missing", slug)
		}
	}
	for _, slug := range not {
		if hasRow(page, slug) {
			t.Errorf("%s is shown but shouldn't be", slug)
		}
	}
}

func TestProjects_OpensOnActiveOnly(t *testing.T) {
	page := projectsPage(t, "")
	wantRows(t, page, []string{"alpha", "bravo", "charlie", "delta"}, []string{"echo", "foxtrot", "golf-trip"})
}

func TestProjects_AStatusShowsOnlyItsProjects(t *testing.T) {
	wantRows(t, projectsPage(t, "?status=done"), []string{"foxtrot", "golf-trip"}, []string{"alpha", "charlie", "echo"})
	wantRows(t, projectsPage(t, "?status=paused"), []string{"echo"}, []string{"alpha", "golf-trip"})
}

func TestProjects_AllShowsEveryStatusUnderItsHeading(t *testing.T) {
	page := listPart(t, projectsPage(t, "?status=all"))
	wantRows(t, page, []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf-trip"}, nil)
	active, paused, done := strings.Index(page, "<h2>Active"), strings.Index(page, "<h2>Paused"), strings.Index(page, "<h2>Done")
	if active < 0 || paused < active || done < paused {
		t.Errorf("want headings Active, Paused, Done in that order (%d, %d, %d)", active, paused, done)
	}
	if strings.Contains(page, "<h2>Archived") {
		t.Error("an empty status has a heading")
	}
	if echo := strings.Index(page, `slug=echo"`); echo < paused || echo > done {
		t.Error("echo isn't under Paused")
	}
}

func TestProjects_AnUnknownStatusFallsBackToActive(t *testing.T) {
	page := projectsPage(t, "?status=%3Cscript%3E")
	wantRows(t, page, []string{"alpha"}, []string{"golf-trip"})
	if strings.Contains(listPart(t, page), "script") {
		t.Error("the unknown status reached the page")
	}
}

func TestProjects_TabsCarryCountsAndMarkTheCurrentOne(t *testing.T) {
	page := projectsPage(t, "?status=done")
	nav := between(t, page, `<nav class="view-tabs"`, "</nav>")
	for _, want := range []string{
		`aria-label="Project status"`,
		`href="/projects" hx-get="/projects">Active <span class="count">4</span>`,
		`href="/projects?status=paused" hx-get="/projects?status=paused">Paused <span class="count">1</span>`,
		`href="/projects?status=done" hx-get="/projects?status=done" aria-current="page">Done <span class="count">2</span>`,
		`href="/projects?status=all" hx-get="/projects?status=all">All <span class="count">7</span>`,
	} {
		if !strings.Contains(nav, want) {
			t.Errorf("tabs lack %s\n%s", want, nav)
		}
	}
	if strings.Contains(nav, "Archived") {
		t.Error("a tab for a status no project has")
	}
	if strings.Count(nav, `aria-current="page"`) != 1 {
		t.Error("exactly one tab is the current one")
	}
	// Keyboard focus stays on the tab that was used: htmx puts focus
	// back on the element with the same id after the swap.
	for _, id := range []string{`<a id="projects-tab-active" `, `<a id="projects-tab-done" `, `<a id="projects-tab-all" `} {
		if !strings.Contains(nav, id) {
			t.Errorf("tabs lack %s", id)
		}
	}
}

func TestProjects_TabsSwapTheListInPlaceAndKeepTheAddress(t *testing.T) {
	page := projectsPage(t, "")
	region := between(t, page, `<div id="project-buckets"`, ">")
	for _, want := range []string{`hx-target="#project-buckets"`, `hx-select="#project-buckets"`, `hx-swap="outerHTML"`, `hx-push-url="true"`} {
		if !strings.Contains(region, want) {
			t.Errorf("the list region lacks %s: %s", want, region)
		}
	}
	// The page isn't kept in the browser's storage for Back; it is
	// fetched again, like every other page here (Cache-Control: no-store).
	if !strings.Contains(page, `hx-history="false"`) {
		t.Error("the page may be saved in the browser's history store")
	}
}

func TestProjects_WhatWaitsOnYouComesFirstThenWhatMovedLast(t *testing.T) {
	page := listPart(t, projectsPage(t, ""))
	var at []int
	for _, slug := range []string{"charlie", "delta", "alpha", "bravo"} {
		at = append(at, strings.Index(page, `slug=`+slug+`"`))
	}
	for i := 1; i < len(at); i++ {
		if at[i-1] < 0 || at[i] < at[i-1] {
			t.Fatalf("want charlie, delta, alpha, bravo; positions %v", at)
		}
	}
}

func TestProjects_ARowSaysWhoseTurnWhatIsOpenAndWhenItMoved(t *testing.T) {
	page := listPart(t, projectsPage(t, ""))
	for slug, wants := range map[string][]string{
		"alpha":   {"Alpha plan", "1 open", "moved 1h ago"},
		"bravo":   {"Bravo build", "2 open", "moved 2d ago"},
		"charlie": {"Charlie study", `class="turn"`, "your turn: a question", "research"},
		"delta":   {"Delta tests", `class="turn"`, "your turn: to review", "coding"},
	} {
		row := rowFor(t, page, slug)
		for _, want := range wants {
			if !strings.Contains(row, want) {
				t.Errorf("%s's row lacks %q:\n%s", slug, want, row)
			}
		}
	}
	if row := rowFor(t, page, "alpha"); strings.Contains(row, "your turn") || strings.Contains(row, "research") {
		t.Errorf("an ordinary project's row claims a turn or a kind:\n%s", row)
	}
	if row := rowFor(t, page, "charlie"); strings.Contains(row, " open") {
		t.Errorf("a project with no open captures shows a count:\n%s", row)
	}
	// The tab names the status and the title names the project: no
	// status pill and no slug in the row.
	for _, gone := range []string{"badge-status", `class="slug"`, "badge-kind"} {
		if strings.Contains(page, gone) {
			t.Errorf("the list still has %s", gone)
		}
	}
}

func TestProjects_FilterNarrowsByTitleOrSlugAnyCase(t *testing.T) {
	wantRows(t, projectsPage(t, "?q=ALPHA"), []string{"alpha"}, []string{"bravo", "charlie", "delta"})
	// "golf" is only in the slug; the title is "Summer outing".
	wantRows(t, projectsPage(t, "?status=done&q=golf"), []string{"golf-trip"}, []string{"foxtrot"})
	// Spaces around the text don't count.
	wantRows(t, projectsPage(t, "?q=%20%20bravo%20"), []string{"bravo"}, []string{"alpha"})
}

func TestProjects_TabCountsFollowTheFilter(t *testing.T) {
	page := between(t, projectsPage(t, "?q=study"), `<nav class="view-tabs"`, "</nav>")
	for _, want := range []string{
		`href="/projects?q=study" hx-get="/projects?q=study" aria-current="page">Active <span class="count">1</span>`,
		`href="/projects?q=study&amp;status=done" hx-get="/projects?q=study&amp;status=done">Done <span class="count">0</span>`,
		`href="/projects?q=study&amp;status=all" hx-get="/projects?q=study&amp;status=all">All <span class="count">1</span>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("tabs lack %s", want)
		}
	}
}

func TestProjects_AnEmptyTabPointsToTheTabsThatMatch(t *testing.T) {
	page := listPart(t, projectsPage(t, "?q=golf"))
	wantRows(t, page, nil, []string{"alpha", "golf-trip"})
	for _, want := range []string{"No active projects match", "golf", `<a href="/projects?q=golf&amp;status=done" hx-get="/projects?q=golf&amp;status=done">1 in Done</a>`} {
		if !strings.Contains(page, want) {
			t.Errorf("the empty note lacks %q", want)
		}
	}
}

func TestProjects_NothingMatchingOffersToClearTheFilter(t *testing.T) {
	page := listPart(t, projectsPage(t, "?status=done&q=zzz"))
	for _, want := range []string{"Nothing matches", "zzz", `href="/projects?status=done"`, "Clear the filter"} {
		if !strings.Contains(page, want) {
			t.Errorf("the empty note lacks %q", want)
		}
	}
}

func TestProjects_AnEmptyStatusWithoutAFilterSaysSo(t *testing.T) {
	root := t.TempDir()
	writeAged(t, root, "04_Projects/only-done.md", "---\ntype: project\nstatus: done\n---\n\n# Only done\n", day)
	page := listPart(t, pageBody(t, projectsServer(t, root).URL+"/projects"))
	for _, want := range []string{"No active projects.", `href="/projects?status=done"`, "1 in Done"} {
		if !strings.Contains(page, want) {
			t.Errorf("the empty note lacks %q", want)
		}
	}
}

func TestProjects_NoProjectsAtAllKeepsTheFirstRunNote(t *testing.T) {
	page := pageBody(t, projectsServer(t, t.TempDir()).URL+"/projects")
	if !strings.Contains(page, "No projects yet.") {
		t.Error("the first-run note is gone")
	}
	for _, unwanted := range []string{`class="view-tabs"`, `id="project-filter"`} {
		if strings.Contains(page, unwanted) {
			t.Errorf("an empty vault still shows %s", unwanted)
		}
	}
}

func TestProjects_TheFilterTextIsEscapedAndCapped(t *testing.T) {
	page := projectsPage(t, "?q="+url.QueryEscape(`"><script>alert(1)</script>`))
	if strings.Contains(page, "<script>alert(1)") || strings.Contains(page, `value=""><`) {
		t.Error("the filter text reached the page unescaped")
	}
	long := strings.Repeat("é", 300)
	page = projectsPage(t, "?q="+url.QueryEscape(long))
	if strings.Contains(page, strings.Repeat("é", maxProjectFilter+1)) {
		t.Errorf("the filter text isn't capped at %d characters", maxProjectFilter)
	}
	if !strings.Contains(page, `value="`+strings.Repeat("é", maxProjectFilter)+`"`) {
		t.Error("the capped filter text isn't in the box")
	}
}

func TestProjects_TheFilterBoxStaysPutWhileTheListChanges(t *testing.T) {
	page := projectsPage(t, "?status=done&q=fox")
	box, region := strings.Index(page, `id="project-filter"`), strings.Index(page, `id="project-buckets"`)
	if box < 0 || region < 0 || box > region {
		t.Fatalf("the filter box must sit before the swapped list (box %d, list %d)", box, region)
	}
	tag := between(t, page, `<input type="search" id="project-filter"`, ">")
	for _, want := range []string{
		`name="q"`, `value="fox"`, `aria-label="Filter projects by name"`,
		`hx-get="/projects"`, `hx-include="#project-status"`, `hx-target="#project-buckets"`,
		`hx-select="#project-buckets"`, `hx-swap="outerHTML"`,
	} {
		if !strings.Contains(tag, want) {
			t.Errorf("the filter box lacks %s:\n%s", want, tag)
		}
	}
	// The current status travels with the filter, from inside the list
	// so a tab change updates it. Without scripts the form sends it too.
	if !strings.Contains(listPart(t, page), `<input type="hidden" id="project-status" name="status" value="done" form="project-filter-form">`) {
		t.Error("the list doesn't carry its status for the filter")
	}
	// The box is in a form: Enter fetches in place too, and without
	// scripts it is an ordinary GET.
	form := between(t, page, `<form id="project-filter-form"`, ">")
	for _, want := range []string{
		`method="get"`, `action="/projects"`, `role="search"`,
		`hx-get="/projects"`, `hx-trigger="submit"`, `hx-include="#project-status"`,
		`hx-target="#project-buckets"`, `hx-select="#project-buckets"`, `hx-swap="outerHTML"`,
	} {
		if !strings.Contains(form, want) {
			t.Errorf("the filter form lacks %s:\n%s", want, form)
		}
	}
}

func TestProjects_TypingReplacesTheAddressWithATidyOne(t *testing.T) {
	srv := projectsServer(t, projectsVault(t))
	get := func(path, trigger string) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		req.Header.Set("HX-Request", "true")
		if trigger != "" {
			req.Header.Set("HX-Trigger", trigger)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	for path, want := range map[string]string{
		"/projects?q=alp&status=active": "/projects?q=alp",
		"/projects?q=&status=done":      "/projects?status=done",
		"/projects?q=&status=active":    "/projects",
		"/projects?q=a+b&status=all":    "/projects?q=a+b&status=all",
	} {
		if got := get(path, "project-filter").Header.Get("HX-Replace-Url"); got != want {
			t.Errorf("%s: HX-Replace-Url = %q, want %q", path, got, want)
		}
	}
	if got := get("/projects?q=alp&status=done", "project-filter-form").Header.Get("HX-Replace-Url"); got != "/projects?q=alp&status=done" {
		t.Errorf("Enter in the filter: HX-Replace-Url = %q", got)
	}
	if got := get("/projects?status=done", "").Header.Get("HX-Replace-Url"); got != "" {
		t.Errorf("a tab click must not replace the address (it pushes): %q", got)
	}
}

func TestProjects_ARefreshKeepsTheViewYouAreOn(t *testing.T) {
	page := projectsPage(t, "")
	tag := between(t, page, `<div hidden hx-get="/projects"`, ">")
	for _, want := range []string{`hx-trigger="projects-changed from:body"`, `hx-include="#project-status, #project-filter"`, `hx-push-url="false"`} {
		if !strings.Contains(tag, want) {
			t.Errorf("the refresh lacks %s:\n%s", want, tag)
		}
	}
}

func TestProjects_TheLongHintMovedToHelp(t *testing.T) {
	srv := projectsServer(t, projectsVault(t))
	page := pageBody(t, srv.URL+"/projects")
	for _, gone := range []string{"grouped by status", "<code>04_Projects/</code>"} {
		if strings.Contains(page, gone) {
			t.Errorf("the page still carries the hint: %q", gone)
		}
	}
	if !strings.Contains(page, `<a href="/help#projects">How projects work</a>`) {
		t.Error("no link to the explanation in Help")
	}
	help := pageBody(t, srv.URL+"/help")
	for _, want := range []string{`id="projects"`, "waiting on you come first", "Filter"} {
		if !strings.Contains(help, want) {
			t.Errorf("Help's Projects section lacks %q", want)
		}
	}
}

func TestProjectTurn(t *testing.T) {
	for _, c := range []struct {
		p    vault.ProjectMeta
		want string
	}{
		{vault.ProjectMeta{}, ""},
		{vault.ProjectMeta{Kind: "research", ResearchStatus: "researching"}, ""},
		{vault.ProjectMeta{Kind: "research", ResearchStatus: "awaiting-input"}, "your turn: a question"},
		{vault.ProjectMeta{Kind: "coding", CodingStatus: "proposed"}, "your turn: to approve"},
		{vault.ProjectMeta{Kind: "coding", CodingStatus: "review"}, "your turn: to review"},
		{vault.ProjectMeta{Kind: "coding", CodingStatus: "awaiting-input"}, "your turn: a question"},
		{vault.ProjectMeta{Kind: "coding", CodingStatus: "blocked"}, "your turn: stopped"},
		{vault.ProjectMeta{Kind: "coding", CodingStatus: "failed"}, "your turn: failed"},
		{vault.ProjectMeta{Kind: "coding", CodingStatus: "running"}, ""},
		// A coding state on a project that isn't a coding task is ignored.
		{vault.ProjectMeta{CodingStatus: "review"}, ""},
	} {
		if got := projectTurn(c.p); got != c.want {
			t.Errorf("projectTurn(%+v) = %q, want %q", c.p, got, c.want)
		}
	}
}

func TestProjectKindLabel(t *testing.T) {
	for _, c := range []struct {
		p    vault.ProjectMeta
		want string
	}{
		{vault.ProjectMeta{}, ""},
		{vault.ProjectMeta{Kind: "research", ResearchStatus: "researching"}, "research · researching"},
		{vault.ProjectMeta{Kind: "research", ResearchStatus: "parked-budget"}, "research · parked budget"},
		{vault.ProjectMeta{Kind: "research", ResearchStatus: "done"}, "research"},
		{vault.ProjectMeta{Kind: "research"}, "research"},
		// The turn note already says what an awaiting project waits for.
		{vault.ProjectMeta{Kind: "research", ResearchStatus: "awaiting-input"}, "research"},
		{vault.ProjectMeta{Kind: "coding", CodingStatus: "approved"}, "coding · queued"},
		{vault.ProjectMeta{Kind: "coding", CodingStatus: "running"}, "coding · running"},
		{vault.ProjectMeta{Kind: "coding", CodingStatus: "review"}, "coding"},
		{vault.ProjectMeta{Kind: "coding", CodingStatus: "done"}, "coding"},
	} {
		if got := projectKindLabel(c.p); got != c.want {
			t.Errorf("projectKindLabel(%+v) = %q, want %q", c.p, got, c.want)
		}
	}
}

func TestMovedLabel(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		ago  time.Duration
		want string
	}{
		{10 * time.Second, "just now"},
		{5 * time.Minute, "5m ago"},
		{3 * time.Hour, "3h ago"},
		{30 * time.Hour, "yesterday"},
		{3 * day, "3d ago"},
		{20 * day, "Nov 20"},
		{400 * day, "Nov 5, 2025"},
	} {
		if got := movedLabel(now, now.Add(-c.ago)); got != c.want {
			t.Errorf("movedLabel(%v ago) = %q, want %q", c.ago, got, c.want)
		}
	}
	// A clock that runs behind the file server must not print "-3m ago".
	if got := movedLabel(now, now.Add(3*time.Minute)); got != "just now" {
		t.Errorf("a time in the future = %q", got)
	}
}

func TestProjectStatusParam(t *testing.T) {
	for in, want := range map[string]string{
		"": "active", "active": "active", "paused": "paused", "done": "done", "archived": "archived",
		"all": "all", "ALL": "active", "bogus": "active", "<script>": "active",
	} {
		if got := projectStatusParam(in); got != want {
			t.Errorf("projectStatusParam(%q) = %q, want %q", in, got, want)
		}
	}
}
