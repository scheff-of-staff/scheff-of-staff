package main

// The Projects list sits in one panel: folder tabs on top, then the
// filter, then the rows. The filter never leaves the page while the list
// changes (typing is never cut off), so the tabs are swapped beside the
// list, out of band. One "+ New" button holds both forms.

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/scheff-of-staff/scheff-of-staff/spa/coder"
)

func TestProjects_TabsFilterAndRowsShareOnePanel(t *testing.T) {
	page := projectsPage(t, "?status=done&q=fox")
	panel := strings.Index(page, `<div class="list-panel">`)
	tabs := strings.Index(page, `<nav class="view-tabs" id="project-tabs"`)
	filter := strings.Index(page, `<form id="project-filter-form"`)
	list := strings.Index(page, `<div id="project-buckets"`)
	if panel < 0 || tabs < 0 || filter < 0 || list < 0 {
		t.Fatalf("missing part: panel %d, tabs %d, filter %d, list %d", panel, tabs, filter, list)
	}
	if !(panel < tabs && tabs < filter && filter < list) {
		t.Errorf("the order must be panel, tabs, filter, rows (got %d, %d, %d, %d)", panel, tabs, filter, list)
	}
	// The tabs and the filter sit outside the swapped list.
	if strings.Contains(listPart(t, page), `class="view-tabs"`) {
		t.Error("the tabs are inside the swapped list")
	}
}

func TestProjects_EverySwapOfTheListAlsoSwapsTheTabs(t *testing.T) {
	page := projectsPage(t, "?status=done&q=fox")
	const oob = `hx-select-oob="#project-tabs"`
	tags := map[string]string{
		"tabs":      between(t, page, `<nav class="view-tabs" id="project-tabs"`, ">"),
		"list":      between(t, page, `<div id="project-buckets"`, ">"),
		"box":       between(t, page, `<input type="search" id="project-filter"`, ">"),
		"form":      between(t, page, `<form id="project-filter-form"`, ">"),
		"refresher": between(t, page, `<div hidden hx-get="/projects"`, ">"),
	}
	for name, tag := range tags {
		if !strings.Contains(tag, oob) {
			t.Errorf("the %s doesn't swap the tabs too:\n%s", name, tag)
		}
	}
	// A tab is outside the list now, so it names the swap itself.
	for _, want := range []string{`hx-target="#project-buckets"`, `hx-select="#project-buckets"`, `hx-swap="outerHTML"`, `hx-push-url="true"`} {
		if !strings.Contains(tags["tabs"], want) {
			t.Errorf("the tabs lack %s", want)
		}
	}
}

func TestProjects_HelpLinkStaysUnderThePanel(t *testing.T) {
	page := projectsPage(t, "")
	foot := strings.Index(page, `<p class="list-foot"><a href="/help#projects">How projects work</a></p>`)
	list := strings.Index(page, `<div id="project-buckets"`)
	if foot < 0 || foot < list {
		t.Errorf("the Help link must follow the list (foot %d, list %d)", foot, list)
	}
}

// projectsServerWith is the dashboard with research and the coding
// form switched on or off.
func projectsServerWith(t *testing.T, research, coding bool) string {
	t.Helper()
	a := newApp(projectsVault(t), "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	if research {
		a.forwarder.ResearchCreateToken = "tok"
	}
	if coding {
		a.coder = coder.New("http://127.0.0.1:1", "dash-tok")
		a.coderRepos = []string{"owner/one", "owner/two"}
	}
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return pageBody(t, srv.URL+"/projects")
}

func TestNew_OneButtonOffersResearchAndCoding(t *testing.T) {
	page := projectsServerWith(t, true, true)
	if n := strings.Count(page, `<details class="new-item"`); n != 1 {
		t.Fatalf("want one New button, got %d", n)
	}
	mustContain(t, page,
		`<summary>+ New</summary>`,
		`<fieldset class="new-kinds">`,
		`<input type="radio" name="new-kind" id="new-kind-research" value="research" checked>`,
		`<label for="new-kind-research">Research</label>`,
		`<input type="radio" name="new-kind" id="new-kind-coding" value="coding">`,
		`<label for="new-kind-coding">Coding task</label>`,
		`<div class="new-form" data-kind="research">`, `hx-post="/api/research-create"`,
		`<div class="new-form" data-kind="coding">`, `hx-post="/api/coding/propose"`,
	)
	for _, gone := range []string{"+ New research", "+ New coding task"} {
		if strings.Contains(page, gone) {
			t.Errorf("the old button %q is still there", gone)
		}
	}
	// The choice shows one form at a time without a script.
	mustContain(t, page,
		`details.new-item:has(#new-kind-coding:checked) .new-form[data-kind="research"]`,
		`details.new-item:has(#new-kind-research:checked) .new-form[data-kind="coding"]`,
	)
}

func TestNew_OneKindNeedsNoChoice(t *testing.T) {
	for _, c := range []struct {
		name             string
		research, coding bool
		want, unwanted   string
	}{
		{"research only", true, false, `hx-post="/api/research-create"`, `hx-post="/api/coding/propose"`},
		{"coding only", false, true, `hx-post="/api/coding/propose"`, `hx-post="/api/research-create"`},
	} {
		page := projectsServerWith(t, c.research, c.coding)
		if !strings.Contains(page, `<summary>+ New</summary>`) || !strings.Contains(page, c.want) {
			t.Errorf("%s: no New button with its form", c.name)
		}
		if strings.Contains(page, c.unwanted) || strings.Contains(page, `name="new-kind"`) {
			t.Errorf("%s: a choice or a form that isn't on", c.name)
		}
	}
}

func TestNew_NothingToStartShowsNoButton(t *testing.T) {
	page := projectsServerWith(t, false, false)
	if strings.Contains(page, `class="new-item"`) {
		t.Error("a New button with nothing behind it")
	}
	mustContain(t, page, "Research isn't set up here")
}
