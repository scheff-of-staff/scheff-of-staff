package main

// The coding setup page and Check on GitHub (docs/coding-agent.md, "New
// project"): the service's state and the maker App's ids without the
// key; GitHub's answer with what is off; the page without a service,
// with an older one, and with the maker off.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/scheff-of-staff/scheff-of-staff/spa/coder"
)

// fakeMaker plays scheff-coder 0.5.0's maker routes in front of the
// new-project fake's: GET /maker answers status ("" is 404, an older
// service), POST /maker/check answers checkCode and check.
type fakeMaker struct {
	*fakeProjects
	mmu       sync.Mutex
	status    string
	checkCode int
	check     string
	asked     int
}

func (f *fakeMaker) handler(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + r.URL.Path {
	case "GET /maker", "POST /maker/check":
	default:
		f.fakeProjects.handler(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("X-Coder-Token") != "dash-tok" {
		w.WriteHeader(401)
		return
	}
	f.mmu.Lock()
	defer f.mmu.Unlock()
	if r.Method == http.MethodGet {
		if f.status == "" {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write([]byte(f.status))
		return
	}
	f.asked++
	if f.checkCode == 0 {
		w.WriteHeader(404)
		return
	}
	w.WriteHeader(f.checkCode)
	_, _ = w.Write([]byte(f.check))
}

func (f *fakeMaker) checks() int {
	f.mmu.Lock()
	defer f.mmu.Unlock()
	return f.asked
}

const makerOn = `{"on":true,"app_id":"7","installation_id":"77","owner":"my-org","key":"set","created":1}`

const makerAgrees = `{"ok":true,"checked_at":"2026-12-07T12:00:00Z",
"app":{"id":7,"slug":"my-org-maker","name":"my-org maker","owner":"my-org","url":"https://github.com/apps/my-org-maker",
"settings_url":"https://github.com/organizations/my-org/settings/apps/my-org-maker","permissions":{"administration":"write","contents":"write","metadata":"read"}},
"installation":{"id":77,"account":"my-org","repository_selection":"all","permissions":{"administration":"write","contents":"write","metadata":"read"}},
"notes":[]}`

const makerNotes = `{"ok":false,"checked_at":"2026-12-07T12:00:00Z",
"app":{"id":7,"slug":"my-org-maker","name":"my-org maker","owner":"my-org","url":"https://github.com/apps/my-org-maker",
"settings_url":"https://github.com/organizations/my-org/settings/apps/my-org-maker","permissions":{"contents":"write","metadata":"read"}},
"installation":{"id":77,"account":"other-org","repository_selection":"selected","permissions":{"contents":"write","metadata":"read"}},
"notes":["the installation is on other-org, not on my-org (new_repo_owner)","the App lacks administration: write (has none)","installed on selected repositories only: a repository it creates may be outside them"]}`

func withMaker(status string, checkCode int, check string) *fakeMaker {
	f := withProjects("on")
	f.version = "0.5.0"
	return &fakeMaker{fakeProjects: f, status: status, checkCode: checkCode, check: check}
}

// setupServer is the dashboard over an empty vault, talking to a fake
// service that has the maker routes; coder nil leaves the service out.
func setupServer(t *testing.T, f *fakeMaker, withService bool) *httptest.Server {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "04_Projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := newApp(root, "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	if withService {
		cs := httptest.NewServer(http.HandlerFunc(f.handler))
		t.Cleanup(cs.Close)
		a.coder = coder.New(cs.URL, "dash-tok")
		a.coderRepos = []string{"env/only"}
	}
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return srv
}

func TestCodingSetup_ShowsTheServiceAndTheMakerWithoutTheKey(t *testing.T) {
	srv := setupServer(t, withMaker(makerOn, 200, makerAgrees), true)
	resp, err := http.Get(srv.URL + "/coding/setup")
	if err != nil {
		t.Fatal(err)
	}
	page := body(t, resp)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Security-Policy") == "" {
		t.Fatalf("%d, CSP %q", resp.StatusCode, resp.Header.Get("Content-Security-Policy"))
	}
	mustContain(t, page, `<h1 class="page-title">Coding setup</h1>`,
		// The service: version, the allowlist, new projects on; the text
		// check isn't in this fake's healthz, so the page says so.
		`<dt>Version</dt><dd>0.5.0</dd>`, `<dt>Runs</dt><dd>none running · 0 queued</dd>`, `2 repositories, from settings and made here`,
		`<dt>New projects</dt>
                <dd><span class="cs-on">On</span></dd>`, `<dt>Text check</dt>
                <dd>Not in this version (0.5.0 or later).</dd>`,
		// The maker: ids and the owner, the key as set, never a value.
		`<dt>App id</dt><dd><span class="cs-mono">7</span></dd>`, `<dt>Installation id</dt><dd><span class="cs-mono">77</span></dd>`,
		`<dt>New projects go to</dt><dd>my-org</dd>`, `Set, in the server's secrets store. Its value is never shown here.`, `<dt>Repositories made here</dt><dd>1</dd>`,
		`hx-post="/api/coding/maker-check" hx-target="#maker-check"`, `<div id="maker-check" class="setup-result" aria-live="polite"></div>`,
		// How the key is managed, without a form for it.
		`<h2>The key</h2>`, `make secrets-set NAME=CODER_MAKER_APP_KEY`, `make coder-maker-app ORG=… REPLACE=1`)
	for _, never := range []string{"BEGIN", "<input", "<textarea"} {
		if strings.Contains(page, never) {
			t.Errorf("the setup page has %q: it takes and shows no key", never)
		}
	}
}

func TestCodingSetup_SaysWhenTheMakerIsOff(t *testing.T) {
	f := withMaker(`{"on":false,"off":"the maker App is not configured"}`, 503, `{"error":"new projects are off: the maker App is not configured"}`)
	f.projects = "off: the maker App is not configured"
	srv := setupServer(t, f, true)
	page := pageBody(t, srv.URL+"/coding/setup")
	mustContain(t, page, `<span class="cs-off">Off</span>: the maker App is not configured`, `<span class="cs-off">Off</span>: The maker App is not configured.`,
		`make coder-maker-app ORG=…</code> on the controller`)
	if strings.Contains(page, "Check on GitHub") {
		t.Fatalf("a check is offered while the maker is off: %s", page)
	}
	// The check route answers the refusal all the same.
	_, frag := htmxPost(t, srv.URL+"/api/coding/maker-check", url.Values{})
	mustContain(t, frag, `class="form-result err"`, `New projects are off: the maker App is not configured.`)
}

func TestCodingSetup_WithoutAServiceOrWithAnOlderOne(t *testing.T) {
	srv := setupServer(t, nil, false)
	page := pageBody(t, srv.URL+"/coding/setup")
	mustContain(t, page, templateEscape(codingOffNote))
	if strings.Contains(page, "<h2>The service</h2>") {
		t.Fatalf("no service, yet the page draws one: %s", page)
	}
	_, frag := htmxPost(t, srv.URL+"/api/coding/maker-check", url.Values{})
	mustContain(t, frag, `class="form-result err"`, templateEscape(codingOffNote))

	f := withMaker("", 0, "")
	f.version, f.projects = "0.4.1", ""
	srv = setupServer(t, f, true)
	page = pageBody(t, srv.URL+"/coding/setup")
	mustContain(t, page, `<dt>Version</dt><dd>0.4.1</dd>`, `Not in this version (0.5.0 or later).`,
		`This service has no maker status to show; it needs scheff-coder 0.5.0 or later (this one is 0.4.1).`)
	if strings.Contains(page, "<h2>The key</h2>") || strings.Contains(page, "Check on GitHub") {
		t.Fatalf("an older service, yet the page offers the key steps or a check: %s", page)
	}
	_, frag = htmxPost(t, srv.URL+"/api/coding/maker-check", url.Values{})
	mustContain(t, frag, `The coding service has no maker status yet; it needs scheff-coder 0.5.0 or later.`)
}

func TestMakerCheck_ShowsGitHubsAnswerAndWhatIsOff(t *testing.T) {
	f := withMaker(makerOn, 200, makerNotes)
	srv := setupServer(t, f, true)
	resp, frag := htmxPost(t, srv.URL+"/api/coding/maker-check", url.Values{})
	if resp.StatusCode != 200 || f.checks() != 1 {
		t.Fatalf("%d, asked %d: %s", resp.StatusCode, f.checks(), frag)
	}
	mustContain(t, frag, `class="cs-check warn"`, `The key works; 3 things to look at.`,
		`<a href="https://github.com/apps/my-org-maker" target="_blank" rel="noopener">my-org maker</a> <span class="cs-mono">my-org-maker</span>, owned by my-org`,
		`<dt>Permissions</dt><dd>contents: write · metadata: read</dd>`,
		`<a href="https://github.com/organizations/my-org/settings/apps/my-org-maker" target="_blank" rel="noopener">The App's settings page on GitHub ↗</a>, where keys are made and revoked.`,
		`<dt>Installed on</dt><dd>other-org, selected repositories only</dd>`,
		`<li>the installation is on other-org, not on my-org (new_repo_owner)</li>`, `<li>the App lacks administration: write (has none)</li>`,
		`<li>installed on selected repositories only: a repository it creates may be outside them</li>`, `Checked `)
	// GitHub agreeing: one line, the App and the installation, no notes.
	f.check = makerAgrees
	_, frag = htmxPost(t, srv.URL+"/api/coding/maker-check", url.Values{})
	mustContain(t, frag, `class="cs-check ok"`, `GitHub agrees: the key works and the App is installed where new projects go.`,
		`<dt>Permissions</dt><dd>administration: write · contents: write · metadata: read</dd>`, `<dt>Installed on</dt><dd>my-org, all of its repositories</dd>`)
	if strings.Contains(frag, "<ul") {
		t.Fatalf("notes drawn when there are none: %s", frag)
	}
}

func TestMakerCheck_DrawsOnlyGitHubLinks(t *testing.T) {
	f := withMaker(makerOn, 200, strings.NewReplacer(
		"https://github.com/organizations/my-org/settings/apps/my-org-maker", "https://evil.example/settings",
		"https://github.com/apps/my-org-maker", "javascript:alert(1)").Replace(makerAgrees))
	srv := setupServer(t, f, true)
	_, frag := htmxPost(t, srv.URL+"/api/coding/maker-check", url.Values{})
	mustContain(t, frag, `<dt>App</dt><dd>my-org maker <span class="cs-mono">my-org-maker</span>`)
	for _, never := range []string{"evil.example", "javascript:", "<dt>Keys</dt>"} {
		if strings.Contains(frag, never) {
			t.Errorf("a link that isn't GitHub's was drawn (%q): %s", never, frag)
		}
	}
}

func TestMakerCheck_SaysWhenGitHubRefusesTheKey(t *testing.T) {
	f := withMaker(makerOn, 502, `{"ok":false,"error":"GitHub didn't accept the maker App's key: github: GET /app answered 401 Bad credentials"}`)
	srv := setupServer(t, f, true)
	_, frag := htmxPost(t, srv.URL+"/api/coding/maker-check", url.Values{})
	mustContain(t, frag, `class="cs-check bad"`, `GitHub didn&#39;t accept the key.`,
		`GitHub didn&#39;t accept the maker App&#39;s key: github: GET /app answered 401 Bad credentials.`)
	if strings.Contains(frag, "<dt>App</dt>") {
		t.Fatalf("an App drawn when GitHub named none: %s", frag)
	}
	// The App is known, the installation isn't: the App's page is linked
	// so the operator can go and fix it.
	f.check = `{"ok":false,"app":{"id":7,"slug":"my-org-maker","name":"my-org maker","owner":"my-org","settings_url":"https://github.com/organizations/my-org/settings/apps/my-org-maker"},
	"error":"GitHub has no installation 77 for this App: github: GET /app/installations/77 answered 404"}`
	_, frag = htmxPost(t, srv.URL+"/api/coding/maker-check", url.Values{})
	mustContain(t, frag, `class="cs-check bad"`, `GitHub knows the App, but not the installation.`, `GitHub has no installation 77 for this App`,
		`<dt>App</dt><dd>my-org maker <span class="cs-mono">my-org-maker</span>, owned by my-org</dd>`, `<dt>Keys</dt>`)
}

func TestMakerCheck_RefusesCrossSiteRequests(t *testing.T) {
	f := withMaker(makerOn, 200, makerAgrees)
	srv := setupServer(t, f, true)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/coding/maker-check", strings.NewReader(""))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || f.checks() != 0 {
		t.Fatalf("from another site: %d, asked %d", resp.StatusCode, f.checks())
	}
}

func TestCodingSetup_IsLinkedFromNewProjectAndHelp(t *testing.T) {
	// With the maker off, the note links the page; with it on, the form's
	// closing hint does.
	f := withMaker(`{"on":false,"off":"the maker App is not configured"}`, 503, "")
	f.projects = "off: the maker App is not configured"
	srv := setupServer(t, f, true)
	mustContain(t, pageBody(t, srv.URL+"/projects"), `<a href="/coding/setup">Coding setup</a>`)
	srv = setupServer(t, withMaker(makerOn, 200, makerAgrees), true)
	mustContain(t, pageBody(t, srv.URL+"/projects"), `<a href="/coding/setup">Coding setup</a>`)
	mustContain(t, pageBody(t, srv.URL+"/help"), `<a href="/coding/setup">Coding setup</a>`)
}
