package main

// List actions update in place: the handler answers with the changed
// row, block or a refresh event, never with a script that reloads the
// page. A failed action leaves the row alone and puts the message next
// to the control that was used.

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

const (
	capOpen     = "00_Inbox/2026-11-30-open.md"
	capSuggest  = "00_Inbox/2026-11-30-suggest.md"
	capLinked   = "00_Inbox/2026-11-30-linked.md"
	projSlug    = "home-lab"
	researchRel = "04_Projects/deep-dive.md"
)

// fakeWorkflows stands in for n8n: like the real workflows, it writes
// the change to the vault file before it answers.
type fakeWorkflows struct {
	root string
	mu   sync.Mutex
	fail bool
}

func (f *fakeWorkflows) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		http.Error(w, `{"message":"workflow failed"}`, http.StatusInternalServerError)
		return
	}
	var in map[string]any
	_ = json.NewDecoder(r.Body).Decode(&in)
	str := func(k string) string { s, _ := in[k].(string); return s }
	out := map[string]any{"ok": true}
	switch r.URL.Path {
	case "/webhook/capture-update":
		setFrontMatter(f.root, str("capture_path"), map[string]string{"status": str("status")})
	case "/webhook/capture-resolve":
		setFrontMatter(f.root, str("capture_path"), map[string]string{
			"project_resolved": str("slug"), "project_suggestion_type": "",
		})
	case "/webhook/project-update":
		setFrontMatter(f.root, "04_Projects/"+str("slug")+".md", map[string]string{"status": str("status")})
	case "/webhook/capture":
		out = map[string]any{"category": "task", "filename": "2026-11-30-new.md"}
	case "/webhook/morning-brief":
		out = map[string]any{"filename": "2026-11-30-morning-brief.md"}
	case "/webhook/research-create":
		out = map[string]any{"slug": "new-study"}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// setFrontMatter sets keys in a file's front matter; "" removes a key.
func setFrontMatter(root, rel string, kv map[string]string) {
	p := filepath.Join(root, rel)
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	parts := strings.SplitN(string(b), "---\n", 3)
	if len(parts) != 3 {
		return
	}
	var lines []string
	for _, ln := range strings.Split(strings.TrimRight(parts[1], "\n"), "\n") {
		key, _, _ := strings.Cut(ln, ":")
		if _, ok := kv[key]; !ok {
			lines = append(lines, ln)
		}
	}
	for k, v := range kv {
		if v != "" {
			lines = append(lines, k+": "+v)
		}
	}
	_ = os.WriteFile(p, []byte("---\n"+strings.Join(lines, "\n")+"\n---\n"+parts[2]), 0o644)
}

func newInPlaceServer(t *testing.T) (*httptest.Server, *fakeWorkflows) {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		capOpen:                                 "---\ntype: capture\ncategory: task\nstatus: open\n---\n\n# Buy cable\n\nThe long one.\n",
		capSuggest:                              "---\ntype: capture\ncategory: idea\nstatus: open\nproject_suggestion_type: existing\nproject_suggestion_slug: home-lab\n---\n\n# Rack idea\n",
		capLinked:                               "---\ntype: capture\ncategory: task\nstatus: open\nproject_resolved: home-lab\n---\n\n# Patch panel\n",
		"04_Projects/home-lab.md":               "---\ntype: project\ntitle: Home lab\nstatus: active\n---\n\nBody.\n",
		researchRel:                             "---\ntype: project\nkind: research\ntitle: Deep dive\nstatus: active\nresearch_status: researching\n---\n\nBody.\n",
		"05_Briefs/2026-11-30-morning-brief.md": "---\ntype: brief\n---\n\n# Morning brief\n\nDo the thing.\n",
	}
	for rel, content := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wf := &fakeWorkflows{root: root}
	n8n := httptest.NewServer(http.HandlerFunc(wf.handler))
	t.Cleanup(n8n.Close)
	a := newApp(root, n8n.URL, "cap", "brief", "resolve", "update", "proj-update", "", "",
		"http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	a.forwarder.ResearchCreateToken = "research"
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return srv, wf
}

func htmxPost(t *testing.T, u string, form url.Values) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func pageBody(t *testing.T, u string) string {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d", u, resp.StatusCode)
	}
	return string(b)
}

func assertNoReload(t *testing.T, body string) {
	t.Helper()
	if strings.Contains(body, "location.reload") || strings.Contains(body, "<script") {
		t.Errorf("response reloads the page or runs a script:\n%s", body)
	}
}

// liTag returns the opening tag of the first <li in body.
func liTag(t *testing.T, body string) string {
	t.Helper()
	m := regexp.MustCompile(`<li[^>]*>`).FindString(body)
	if m == "" {
		t.Fatalf("no <li> row in response:\n%s", body)
	}
	return m
}

func TestStatusChangeSwapsTheRow(t *testing.T) {
	for _, row := range []string{"active", "bucket", "project"} {
		t.Run(row, func(t *testing.T) {
			srv, _ := newInPlaceServer(t)
			path := capOpen
			if row == "project" {
				path = capLinked
			}
			resp, body := htmxPost(t, srv.URL+"/api/update-capture", url.Values{
				"capture_path": {path}, "status": {"done"}, "row": {row},
			})
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status %d: %s", resp.StatusCode, body)
			}
			assertNoReload(t, body)
			if resp.Header.Get("HX-Retarget") != "" {
				t.Errorf("success must swap the row, not retarget")
			}
			if tag := liTag(t, body); !strings.Contains(tag, "done") {
				t.Errorf("row isn't marked done: %s", tag)
			}
			if row == "project" {
				// A project page's row keeps its controls and its note.
				if !strings.Contains(body, `value="open" class="quick reopen"`) {
					t.Errorf("done row should offer reopen:\n%s", body)
				}
				if !strings.Contains(body, "Status: <strong>done</strong>") {
					t.Errorf("row should say what changed:\n%s", body)
				}
			} else if strings.Contains(body, "<form") || !strings.Contains(body, `<span class="state">done</span>`) {
				// An inbox row is one line in its new state; the note is
				// in the window (capture_window_test.go).
				t.Errorf("inbox row should be one line, marked done:\n%s", body)
			}
			if strings.Count(body, "<li") != 1 {
				t.Errorf("want exactly one row, got:\n%s", body)
			}
		})
	}
}

func TestActiveRowKeepsItsKind(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	_, body := htmxPost(t, srv.URL+"/api/update-capture", url.Values{
		"capture_path": {capOpen}, "status": {"deferred"}, "row": {"active"},
	})
	// The swapped row keeps its id (the window's answers find it by it)
	// and shows the new state.
	if tag := liTag(t, body); !strings.Contains(tag, `id="`+captureRowID(capOpen)+`"`) || !strings.Contains(tag, "parked") {
		t.Errorf("the row lost its id or its state: %s", tag)
	}
	if !strings.Contains(body, `<span class="state">parked</span>`) {
		t.Errorf("the row doesn't say it is parked:\n%s", body)
	}
}

func TestFailedStatusChangeStaysAtTheControl(t *testing.T) {
	srv, wf := newInPlaceServer(t)
	wf.fail = true
	resp, body := htmxPost(t, srv.URL+"/api/update-capture", url.Values{
		"capture_path": {capOpen}, "status": {"done"}, "row": {"active"},
	})
	if got := resp.Header.Get("HX-Retarget"); got != "next .status-result" {
		t.Errorf("HX-Retarget = %q", got)
	}
	if got := resp.Header.Get("HX-Reswap"); got != "innerHTML" {
		t.Errorf("HX-Reswap = %q", got)
	}
	if strings.Contains(body, "<li") || !strings.Contains(body, "form-result err") {
		t.Errorf("want only an error message:\n%s", body)
	}
	assertNoReload(t, body)
}

func TestInvalidStatusChangeStaysAtTheControl(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	resp, _ := htmxPost(t, srv.URL+"/api/update-capture", url.Values{
		"capture_path": {capOpen}, "status": {"bogus"}, "row": {"active"},
	})
	if got := resp.Header.Get("HX-Retarget"); got != "next .status-result" {
		t.Errorf("HX-Retarget = %q", got)
	}
}

func TestResolveSwapsTheRow(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	resp, body := htmxPost(t, srv.URL+"/api/resolve-capture", url.Values{
		"capture_path": {capSuggest}, "action": {"confirm"}, "slug": {projSlug}, "row": {"active"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	assertNoReload(t, body)
	if strings.Contains(body, "resolve-banner") {
		t.Errorf("banner should be gone once linked:\n%s", body)
	}
	if !strings.Contains(body, "→ "+projSlug) {
		t.Errorf("row should show the project link:\n%s", body)
	}
	// The note ("Linked to project") is in the window's answer
	// (capture_window_test.go); a bare row has nowhere to put it.
}

func TestFailedResolveStaysAtTheControl(t *testing.T) {
	srv, wf := newInPlaceServer(t)
	wf.fail = true
	resp, body := htmxPost(t, srv.URL+"/api/resolve-capture", url.Values{
		"capture_path": {capSuggest}, "action": {"confirm"}, "slug": {projSlug}, "row": {"active"},
	})
	if got := resp.Header.Get("HX-Retarget"); got != "next .resolve-result" {
		t.Errorf("HX-Retarget = %q", got)
	}
	if strings.Contains(body, "<li") {
		t.Errorf("a failure must not replace the row:\n%s", body)
	}
}

func TestQuickCaptureRefreshesActiveList(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	resp, body := htmxPost(t, srv.URL+"/api/capture", url.Values{"text": {"call the plumber"}})
	assertNoReload(t, body)
	if got := resp.Header.Get("HX-Trigger"); got != "captures-changed" {
		t.Errorf("HX-Trigger = %q", got)
	}
	inbox := pageBody(t, srv.URL+"/inbox")
	if !strings.Contains(inbox, `id="inbox-rows"`) ||
		!strings.Contains(inbox, `hx-trigger="captures-changed from:body"`) {
		t.Errorf("inbox doesn't refresh the rows on captures-changed")
	}
}

func TestRefreshBriefUpdatesInPlace(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	resp, body := htmxPost(t, srv.URL+"/api/refresh-brief", url.Values{})
	assertNoReload(t, body)
	if got := resp.Header.Get("HX-Trigger"); got != "brief-refreshed" {
		t.Errorf("HX-Trigger = %q", got)
	}
	inbox := pageBody(t, srv.URL+"/inbox")
	if !strings.Contains(inbox, `id="brief-strip"`) ||
		!strings.Contains(inbox, `hx-trigger="brief-refreshed from:body"`) {
		t.Errorf("inbox doesn't refresh the brief on brief-refreshed")
	}
	dash := pageBody(t, srv.URL+"/")
	if !strings.Contains(dash, `hx-target="#dash-refresh-result"`) {
		t.Errorf("dashboard's Refresh brief has no result next to it")
	}
	if !strings.Contains(dash, `id="dash-body"`) ||
		!strings.Contains(dash, `hx-trigger="brief-refreshed from:body"`) {
		t.Errorf("dashboard doesn't refresh on brief-refreshed")
	}
}

func TestProjectStatusSwapsTheBlock(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	resp, body := htmxPost(t, srv.URL+"/api/update-project", url.Values{
		"slug": {projSlug}, "status": {"paused"},
	})
	assertNoReload(t, body)
	if resp.Header.Get("HX-Retarget") != "" {
		t.Errorf("success must swap the status block")
	}
	if !strings.Contains(body, `class="project-status"`) ||
		!strings.Contains(body, `class="badge-status paused"`) {
		t.Errorf("want the status block with the new badge:\n%s", body)
	}
	if !strings.Contains(body, `<option value="paused"   selected>`) {
		t.Errorf("select should show the new status:\n%s", body)
	}
}

func TestFailedProjectStatusStaysAtTheControl(t *testing.T) {
	srv, wf := newInPlaceServer(t)
	wf.fail = true
	resp, _ := htmxPost(t, srv.URL+"/api/update-project", url.Values{
		"slug": {projSlug}, "status": {"paused"},
	})
	if got := resp.Header.Get("HX-Retarget"); got != "next .status-result" {
		t.Errorf("HX-Retarget = %q", got)
	}
}

func TestNewResearchRefreshesProjectList(t *testing.T) {
	srv, _ := newInPlaceServer(t)
	resp, body := htmxPost(t, srv.URL+"/api/research-create", url.Values{
		"title": {"New study"}, "request": {"What changed?"}, "level": {"brief"},
	})
	if !strings.Contains(body, "form-result ok") {
		t.Fatalf("research-create failed:\n%s", body)
	}
	if got := resp.Header.Get("HX-Trigger"); got != "projects-changed" {
		t.Errorf("HX-Trigger = %q", got)
	}
	page := pageBody(t, srv.URL+"/projects")
	if !strings.Contains(page, `id="project-buckets"`) ||
		!strings.Contains(page, `hx-trigger="projects-changed from:body"`) {
		t.Errorf("projects page doesn't refresh its list on projects-changed")
	}
}

func TestResearchPanelPollsOnlyWhileRunning(t *testing.T) {
	srv, wf := newInPlaceServer(t)
	page := pageBody(t, srv.URL+"/project?slug=deep-dive")
	if !strings.Contains(page, `hx-trigger="every 30s"`) {
		t.Errorf("a running research panel should update itself")
	}
	if strings.Contains(page, "refresh in a few minutes") {
		t.Errorf("page still asks for a manual refresh")
	}
	setFrontMatter(wf.root, researchRel, map[string]string{"research_status": "complete"})
	if strings.Contains(pageBody(t, srv.URL+"/project?slug=deep-dive"), "every 30s") {
		t.Errorf("a finished research panel should stop polling")
	}
}

// Every full page that uses htmx attributes must load htmx; without it
// the forms fall back to a plain GET of the same page (the dashboard's
// Refresh brief did exactly that).
func TestPagesWithHtmxLoadIt(t *testing.T) {
	names, err := fs.Glob(templateFiles, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		b, err := fs.ReadFile(templateFiles, name)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if !strings.Contains(s, "<html") || !regexp.MustCompile(`hx-(get|post)=`).MatchString(s) {
			continue
		}
		if !strings.Contains(s, `/static/htmx.min.js`) {
			t.Errorf("%s uses htmx attributes but never loads htmx", name)
		}
	}
}
