package main

// Making the maker App from the coding setup page (docs/coding-agent.md,
// "Making the maker App here"; scheff-coder 0.9.0). The signed-in
// operator asks for the maker's manifest; the page checks it is the
// maker's and posts it to GitHub's new-App form, with a state only this
// browser holds. GitHub makes the App on its own page and sends the
// browser back with a code; the page gives the code to the service only
// for the start that sent it, and the service trades it with GitHub for
// the App and its key. Then the App is installed on GitHub, and Check on
// GitHub finds the installation. The code and the state never reach a
// page or a log, and the page posts nowhere else than here and GitHub.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/scheff-of-staff/scheff-of-staff/spa/coder"
	"github.com/scheff-of-staff/scheff-of-staff/spa/signin"
)

const (
	appDash   = "https://dash.example"
	appReturn = appDash + "/coding/setup/maker-app/created"
	appCode   = "code-for-tests-0123"
	appCookie = "__Host-maker-app-state"
)

// makerStatus090 is scheff-coder 0.9.0's GET /maker with no maker App at
// all yet, and key and App writes on; edit changes it.
func makerStatus090(edit func(m map[string]any)) string {
	m := map[string]any{"on": false, "off": "no maker App yet: create it on the dashboard's Coding setup page, or with make coder-maker-app and a deploy",
		"app_id": "", "installation_id": "", "installed": false, "owner": "my-org", "key": "", "created": 0,
		"key_writes": "on", "app_writes": "on", "app_source": "", "deploy_app_id": "",
		"key_source": "", "fingerprint": "", "key_set_at": "", "key_set_by": "", "deploy_fingerprint": "", "previous_fingerprint": "",
		"key_problem": "", "history": []any{}}
	if edit != nil {
		edit(m)
	}
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// madeHere is the status once an App made here is in use, before it is
// installed.
func madeHere(m map[string]any) {
	m["off"] = "the maker App my-org-maker isn't installed on my-org yet: install it on GitHub (All repositories), then Check on GitHub on the dashboard's Coding setup page"
	m["app_id"], m["key"], m["app_source"] = "901", "set", "dashboard"
	m["app_slug"], m["app_name"], m["app_created_at"], m["app_created_by"] = "my-org-maker", "my-org-maker", "2026-12-29T14:03:00Z", keyLogin
	m["settings_url"] = "https://github.com/organizations/my-org/settings/apps/my-org-maker"
	m["install_url"] = "https://github.com/apps/my-org-maker/installations/new"
	m["key_source"], m["fingerprint"], m["key_set_at"], m["key_set_by"] = "dashboard", keyFpNew, "2026-12-29T14:03:00Z", keyLogin
	m["history"] = []map[string]any{{"at": "2026-12-29T14:03:00Z", "action": "app-created", "by": keyLogin, "app": "901", "slug": "my-org-maker",
		"fingerprint": keyFpNew, "ok": true}}
}

// installedHere is an App made here, installed.
func installedHere(m map[string]any) {
	madeHere(m)
	m["on"], m["installed"], m["installation_id"] = true, true, "9001"
	delete(m, "off")
	delete(m, "install_url")
}

// withDeployApp keeps the deploy's App 7 and its key configured.
func withDeployApp(m map[string]any) { m["deploy_app_id"], m["deploy_fingerprint"] = "7", keyFpDeploy }

// deployAppInUse is the deploy's App 7 in use, installed, with its key.
func deployAppInUse(m map[string]any) {
	withDeployApp(m)
	m["on"], m["app_id"], m["installation_id"], m["installed"], m["key"], m["app_source"] = true, "7", "77", true, "set", "deploy"
	m["key_source"], m["fingerprint"] = "deploy", keyFpDeploy
	delete(m, "off")
}

// makerManifestJSON is the manifest scheff-coder 0.9.0 builds; edit
// changes it.
func makerManifestJSON(edit func(m map[string]any)) string {
	m := map[string]any{"name": "my-org-maker", "url": "https://github.com/scheff-of-staff/scheff-coder",
		"description": "Scheff of Staff's coding agent, the maker: creates a new project's repository and protects its main branch.",
		"public":      false, "hook_attributes": map[string]any{"url": "https://github.com/scheff-of-staff/scheff-coder", "active": false},
		"redirect_url": appReturn, "default_permissions": map[string]any{"administration": "write", "contents": "write", "metadata": "read"},
		"default_events": []any{}}
	if edit != nil {
		edit(m)
	}
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// manifestAnswer is POST /maker/app/manifest's answer for owner.
func manifestAnswer(owner, manifest string) string {
	b, _ := json.Marshal(map[string]any{"post_to": "https://github.com/organizations/" + owner + "/settings/apps/new", "manifest": manifest,
		"owner": owner, "name": "my-org-maker"})
	return string(b)
}

const appMadeAnswer = `{"ok":true,"changed":true,"fingerprint":"` + keyFpNew + `","replaced":"",
"app":{"id":901,"slug":"my-org-maker","name":"my-org-maker","owner":"my-org","url":"https://github.com/apps/my-org-maker",
"settings_url":"https://github.com/organizations/my-org/settings/apps/my-org-maker","install_url":"https://github.com/apps/my-org-maker/installations/new"}}`

const strayAnswer = `{"error":"GitHub made the App other-maker, but it is on other-org, and new projects are made in my-org. This service won't use it: delete it on its settings page",
"app":{"slug":"other-maker","owner":"other-org","settings_url":"https://github.com/organizations/other-org/settings/apps/other-maker"}}`

// appAgrees is Check on GitHub's answer once the App made here is
// installed.
const appAgrees = `{"ok":true,"checked_at":"2026-12-29T14:20:00Z",
"app":{"id":901,"slug":"my-org-maker","name":"my-org-maker","owner":"my-org","url":"https://github.com/apps/my-org-maker",
"settings_url":"https://github.com/organizations/my-org/settings/apps/my-org-maker","permissions":{"administration":"write","contents":"write","metadata":"read"}},
"installation":{"id":9001,"account":"my-org","repository_selection":"all","permissions":{"administration":"write","contents":"write","metadata":"read"}},
"notes":[],"held":[]}`

const notInstalledYet = `{"ok":false,
"app":{"id":901,"slug":"my-org-maker","name":"my-org-maker","owner":"my-org","settings_url":"https://github.com/organizations/my-org/settings/apps/my-org-maker"},
"error":"the maker App my-org-maker isn't installed on my-org yet: install it on GitHub (All repositories), then Check on GitHub",
"install_url":"https://github.com/apps/my-org-maker/installations/new","held":[]}`

// appHubCall is one request the fake service took on /maker/app...
type appHubCall struct {
	Path, Token, Operator string
	Body                  map[string]any
}

// fakeApps plays scheff-coder 0.9.0's two App routes in front of the key
// fake: it records each call and answers as told (code 0 is 404, a
// service older than 0.9.0). An App it makes turns GET /maker's answer
// into made, when made is set.
type fakeApps struct {
	*fakeKeys
	amu          sync.Mutex
	manifestCode int
	manifest     string
	createCode   int
	create       string
	made         string
	appCalls     []appHubCall
}

func appsFake(status string) *fakeApps {
	return &fakeApps{fakeKeys: keysFake(status), manifestCode: 200, manifest: manifestAnswer("my-org", makerManifestJSON(nil)),
		createCode: 200, create: appMadeAnswer}
}

func (f *fakeApps) handler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/maker/app/manifest" && r.URL.Path != "/maker/app" {
		f.fakeKeys.handler(w, r)
		return
	}
	c := appHubCall{Path: r.URL.Path, Token: r.Header.Get("X-Coder-Token"), Operator: r.Header.Get("X-Coder-Operator")}
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &c.Body)
	f.amu.Lock()
	f.appCalls = append(f.appCalls, c)
	code, reply, made := f.manifestCode, f.manifest, f.made
	if r.URL.Path == "/maker/app" {
		code, reply = f.createCode, f.create
	}
	f.amu.Unlock()
	if code == 0 {
		w.WriteHeader(404)
		return
	}
	if r.URL.Path == "/maker/app" && code == 200 && made != "" {
		f.setStatus(made)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, reply)
}

func (f *fakeApps) answerManifest(code int, reply string) {
	f.amu.Lock()
	f.manifestCode, f.manifest = code, reply
	f.amu.Unlock()
}

func (f *fakeApps) answerCreate(code int, reply string) {
	f.amu.Lock()
	f.createCode, f.create = code, reply
	f.amu.Unlock()
}

// thenMade is GET /maker's answer once an App is made.
func (f *fakeApps) thenMade(s string) {
	f.amu.Lock()
	f.made = s
	f.amu.Unlock()
}

func (f *fakeApps) calls() []appHubCall {
	f.amu.Lock()
	defer f.amu.Unlock()
	return append([]appHubCall(nil), f.appCalls...)
}

// codesSent is how many codes went to the service.
func (f *fakeApps) codesSent() int {
	n := 0
	for _, c := range f.calls() {
		if c.Path == "/maker/app" {
			n++
		}
	}
	return n
}

// appsServer is the dashboard as the server runs it, behind its sign-in
// gate, over the fake service, with dash as its own address.
func appsServer(t *testing.T, f *fakeApps, sign signin.Config, dash string) *httptest.Server {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "04_Projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := newApp(root, "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	cs := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(cs.Close)
	a.coder = coder.New(cs.URL, "dash-tok")
	a.dashboardURL = dash
	gate, err := signin.New(sign, a.refuse)
	if err != nil {
		t.Fatal(err)
	}
	gate.Logf = func(string, ...any) {}
	srv := httptest.NewServer(a.handler(gate))
	t.Cleanup(srv.Close)
	return srv
}

// stateCookie is the state cookie a response sets, or nil.
func stateCookie(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == appCookie {
			return c
		}
	}
	return nil
}

// startApp asks for the manifest as the signed-in operator and gives
// back the state the page sent to GitHub.
func startApp(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	resp, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/start", url.Values{}, keyLogin, nil)
	c := stateCookie(resp)
	if c == nil || c.Value == "" {
		t.Fatalf("no state: %s", frag)
	}
	return c.Value
}

// backFromGitHub is the browser coming back from GitHub's page with q,
// signed in as login (none when empty), holding the state cookie
// (none when empty). Redirects are not followed.
func backFromGitHub(t *testing.T, srv *httptest.Server, q url.Values, login, cookie string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/coding/setup/maker-app/created?"+q.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// GitHub's page sends the browser here: a navigation from another site.
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	if login != "" {
		req.Header.Set("Tailscale-User-Login", login)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: appCookie, Value: cookie})
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

// cleared says the response deletes the state cookie.
func cleared(resp *http.Response) bool {
	c := stateCookie(resp)
	return c != nil && c.Value == "" && c.MaxAge < 0 && c.Path == "/" && c.Secure && c.HttpOnly
}

func TestMakerApp_ThePageOffersToMakeItWhenThereIsNone(t *testing.T) {
	srv := appsServer(t, appsFake(makerStatus090(nil)), gateOn, appDash)
	page := operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `<span class="cs-off">Off</span>: No maker App yet`,
		`<h3>Make it here</h3>`,
		`method="post" action="/api/coding/maker-app/start" hx-post="/api/coding/maker-app/start" hx-target="#maker-app-start"`,
		`<button type="submit" class="cs-secondary">Create the maker App…</button>`,
		`<div id="maker-app-start" class="setup-result" aria-live="polite"></div>`,
		// The controller's way stays.
		`make coder-maker-app ORG=…`,
		// No key to paste before there is an App: it comes with the App.
		`There&#39;s no maker App yet to set a key for: make it above, and its key comes with it.`,
		`<script src="/static/coding-setup.js"></script>`)
	for _, never := range []string{"<textarea", ">Check on GitHub</button>", "settings/apps/new"} {
		if strings.Contains(page, never) {
			t.Errorf("the page has %q", never)
		}
	}
}

func TestMakerApp_NotOfferedWhereThePageCantMakeIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		sign signin.Config
		dash string
		want string
	}{
		{"the sign-in off", signin.Config{Mode: signin.ModeOff}, appDash, `Making the maker App here needs the dashboard&#39;s sign-in, and it is off (SCHEFF_SIGN_IN=off)`},
		{"no address of its own", gateOn, "", `Making the maker App here needs SCHEFF_DASHBOARD_URL`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := appsFake(makerStatus090(nil))
			srv := appsServer(t, f, tc.sign, tc.dash)
			_, page := asOperator(t, http.MethodGet, srv.URL+"/coding/setup", nil, keyLogin, nil)
			mustContain(t, page, tc.want, `make coder-maker-app ORG=…`)
			if strings.Contains(page, `action="/api/coding/maker-app/start"`) {
				t.Fatal("the page offers to make the App")
			}
			// The route refuses too, and the service isn't asked.
			resp, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/start", url.Values{}, keyLogin, nil)
			mustContain(t, frag, `class="form-result err"`, tc.want)
			if stateCookie(resp) != nil || len(f.calls()) != 0 {
				t.Fatalf("a state was set or the service asked: %+v", f.calls())
			}
		})
	}
	// App writes off at the service: its reason, and the controller's way.
	f := appsFake(makerStatus090(func(m map[string]any) {
		m["app_writes"] = "off: CODER_MAKER_KEY_SEAL is not set (the deploy generates it)"
		m["key_writes"] = m["app_writes"]
	}))
	srv := appsServer(t, f, gateOn, appDash)
	mustContain(t, operatorPage(t, srv.URL+"/coding/setup"), `Making the maker App here is off: CODER_MAKER_KEY_SEAL is not set (the deploy generates it).`,
		`make coder-maker-app ORG=…`)
	// A service older than 0.9.0 says nothing of App writes: the page as
	// before.
	srv = appsServer(t, appsFake(`{"on":false,"off":"the maker App is not configured"}`), gateOn, appDash)
	page := operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `make coder-maker-app ORG=…</code> on the controller`)
	if strings.Contains(page, `action="/api/coding/maker-app/start"`) {
		t.Fatal("an older service, yet the page offers to make the App")
	}
}

func TestMakerApp_StartAsksForTheManifestAndSendsTheBrowserToGitHub(t *testing.T) {
	f := appsFake(makerStatus090(nil))
	srv := appsServer(t, f, gateOn, appDash)
	logs := dashboardLog(t)
	// A browser can't name the operator: the sign-in does.
	resp, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/start", url.Values{}, keyLogin,
		http.Header{"X-Coder-Operator": {"someone-else"}})
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("HX-Retarget") != "" {
		t.Fatalf("%d, cache %q, retarget %q", resp.StatusCode, resp.Header.Get("Cache-Control"), resp.Header.Get("HX-Retarget"))
	}
	calls := f.calls()
	if len(calls) != 1 || calls[0].Path != "/maker/app/manifest" || calls[0].Token != "dash-tok" || calls[0].Operator != keyLogin ||
		calls[0].Body["redirect_url"] != appReturn || len(calls[0].Body) != 1 {
		t.Fatalf("the service was sent %+v", calls)
	}
	// The state: random, one a start, in a cookie only this site gets
	// back, for a quarter of an hour.
	st := stateCookie(resp)
	if st == nil || len(st.Value) != 43 || st.Path != "/" || st.Domain != "" || st.MaxAge != 900 || !st.HttpOnly || !st.Secure ||
		st.SameSite != http.SameSiteLaxMode {
		t.Fatalf("state cookie %+v", st)
	}
	mustContain(t, frag, `class="cs-check ok"`, `GitHub makes the App on its own page.`,
		`<dt>Name</dt><dd><span class="cs-mono">my-org-maker</span>, which you can change there</dd>`,
		`<dt>On</dt><dd>my-org</dd>`,
		`<dt>Permissions</dt><dd>administration: write · contents: write · metadata: read</dd>`,
		`<dt>Back to</dt><dd><span class="cs-mono">`+appReturn+`</span></dd>`,
		// A form of its own, to GitHub's page: the browser goes there.
		`<form class="cs-actions" method="post" action="https://github.com/organizations/my-org/settings/apps/new?state=`+st.Value+`">`,
		`<input type="hidden" name="manifest" value="{&#34;name&#34;:&#34;my-org-maker&#34;,&#34;url&#34;:&#34;https://github.com/scheff-of-staff/scheff-coder&#34;,`,
		`&#34;public&#34;:false,&#34;hook_attributes&#34;:{&#34;url&#34;:&#34;https://github.com/scheff-of-staff/scheff-coder&#34;,&#34;active&#34;:false},`,
		`&#34;redirect_url&#34;:&#34;`+appReturn+`&#34;,`,
		`&#34;default_permissions&#34;:{&#34;administration&#34;:&#34;write&#34;,&#34;contents&#34;:&#34;write&#34;,&#34;metadata&#34;:&#34;read&#34;},&#34;default_events&#34;:[]}">`,
		`<button type="submit">Continue to GitHub</button>`)
	if strings.Contains(frag, "hx-post") {
		t.Fatal("the way to GitHub is a page of its own, not a swap")
	}
	// Another start, another state.
	resp, _ = asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/start", url.Values{}, keyLogin, nil)
	if again := stateCookie(resp); again == nil || again.Value == st.Value {
		t.Fatalf("the same state twice: %+v", again)
	}
	if strings.Contains(logs.String(), st.Value) {
		t.Fatal("the state went into the log")
	}
}

func TestMakerApp_StartSendsGitHubOnlyWhatItChecked(t *testing.T) {
	// A key the parser reads twice: the page sends GitHub the manifest
	// it checked, never the text it was given.
	f := appsFake(makerStatus090(nil))
	twice := strings.Replace(makerManifestJSON(nil), `"redirect_url":`, `"redirect_url":"https://elsewhere.example/created","redirect_url":`, 1)
	f.answerManifest(200, manifestAnswer("my-org", twice))
	srv := appsServer(t, f, gateOn, appDash)
	_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/start", url.Values{}, keyLogin, nil)
	mustContain(t, frag, `<button type="submit">Continue to GitHub</button>`, `&#34;redirect_url&#34;:&#34;`+appReturn+`&#34;`)
	if strings.Contains(frag, "elsewhere.example") {
		t.Fatalf("the text went to GitHub as it came: %s", frag)
	}
}

func TestMakerApp_StartRefusesAManifestThatIsntTheMakers(t *testing.T) {
	for _, tc := range []struct {
		name, owner, manifest string
	}{
		{"another return", "my-org", makerManifestJSON(func(m map[string]any) { m["redirect_url"] = "https://elsewhere.example/coding/setup/maker-app/created" })},
		{"a public App", "my-org", makerManifestJSON(func(m map[string]any) { m["public"] = true })},
		{"a live hook", "my-org", makerManifestJSON(func(m map[string]any) {
			m["hook_attributes"] = map[string]any{"url": "https://elsewhere.example/hook", "active": true}
		})},
		{"events", "my-org", makerManifestJSON(func(m map[string]any) { m["default_events"] = []any{"push"} })},
		{"more permissions", "my-org", makerManifestJSON(func(m map[string]any) {
			m["default_permissions"] = map[string]any{"administration": "write", "contents": "write", "metadata": "read", "members": "write"}
		})},
		{"other permissions", "my-org", makerManifestJSON(func(m map[string]any) {
			m["default_permissions"] = map[string]any{"administration": "write", "contents": "read", "metadata": "read"}
		})},
		{"a setup page", "my-org", makerManifestJSON(func(m map[string]any) { m["setup_url"] = "https://elsewhere.example/setup" })},
		{"user sign-in", "my-org", makerManifestJSON(func(m map[string]any) {
			m["callback_urls"] = []any{"https://elsewhere.example/callback"}
			m["request_oauth_on_install"] = true
		})},
		{"no name", "my-org", makerManifestJSON(func(m map[string]any) { m["name"] = "" })},
		{"not JSON", "my-org", "not json"},
		{"something after it", "my-org", makerManifestJSON(nil) + `{"public":true}`},
		{"an owner that isn't a login", "my-org/../../elsewhere", makerManifestJSON(nil)},
		{"no owner", "", makerManifestJSON(nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := appsFake(makerStatus090(nil))
			f.answerManifest(200, manifestAnswer(tc.owner, tc.manifest))
			srv := appsServer(t, f, gateOn, appDash)
			resp, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/start", url.Values{}, keyLogin, nil)
			mustContain(t, frag, `class="form-result err"`, `The coding service&#39;s manifest isn&#39;t the maker&#39;s`, `Nothing went to GitHub.`)
			if strings.Contains(frag, "<form") || strings.Contains(frag, "settings/apps/new") || stateCookie(resp) != nil {
				t.Fatalf("on its way to GitHub all the same: %s", frag)
			}
		})
	}
}

func TestMakerApp_StartRefusalsAreTheServicesWords(t *testing.T) {
	for _, tc := range []struct {
		code  int
		reply string
		want  string
	}{
		{503, errorJSON("making the maker App here is off: CODER_MAKER_KEY_SEAL is not set (the deploy generates it)"),
			`Making the maker App here is off: CODER_MAKER_KEY_SEAL is not set (the deploy generates it).`},
		{400, errorJSON("the return address must be plain https: no user, query or fragment, at most 512 characters"),
			`The return address must be plain https: no user, query or fragment, at most 512 characters.`},
		{403, errorJSON("maker App changes are taken with the dashboard's token only, from its signed-in page"),
			`Maker App changes are taken with the dashboard&#39;s token only, from its signed-in page.`},
		{0, "", `The coding service can&#39;t make the maker App yet; it needs scheff-coder 0.9.0 or later.`},
	} {
		f := appsFake(makerStatus090(nil))
		f.answerManifest(tc.code, tc.reply)
		srv := appsServer(t, f, gateOn, appDash)
		resp, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/start", url.Values{}, keyLogin, nil)
		mustContain(t, frag, `class="form-result err"`, tc.want)
		if stateCookie(resp) != nil {
			t.Errorf("%d: a state was set", tc.code)
		}
	}
}

func TestMakerApp_TheReturnTradesTheCodeForTheStartThatSentIt(t *testing.T) {
	f := appsFake(makerStatus090(nil))
	f.thenMade(makerStatus090(madeHere))
	srv := appsServer(t, f, gateOn, appDash)
	logs := dashboardLog(t)
	state := startApp(t, srv)
	resp, _ := backFromGitHub(t, srv, url.Values{"code": {appCode}, "state": {state}}, keyLogin, state)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/coding/setup?made=app#cs-maker" {
		t.Fatalf("%d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Referrer-Policy") != "no-referrer" || !cleared(resp) {
		t.Fatalf("cache %q, referrer %q, cookie %+v", resp.Header.Get("Cache-Control"), resp.Header.Get("Referrer-Policy"), stateCookie(resp))
	}
	calls := f.calls()
	if len(calls) != 2 || calls[1].Path != "/maker/app" || calls[1].Token != "dash-tok" || calls[1].Operator != keyLogin ||
		calls[1].Body["code"] != appCode || len(calls[1].Body) != 1 {
		t.Fatalf("the service was sent %+v", calls)
	}
	// Where it lands: the App made, and the next step, installing it.
	page := operatorPage(t, srv.URL+"/coding/setup?made=app")
	mustContain(t, page, `<div id="maker-app-done" class="cs-check ok" role="status">`,
		`GitHub made the maker App, and the coding service keeps its key.`,
		`Next, install it on my-org, on All repositories: new projects wait for that.`,
		`<a class="cs-button" href="https://github.com/apps/my-org-maker/installations/new" target="_blank" rel="noopener" data-maker-install>Install it on my-org ↗</a>`,
		`data-maker-install-check hx-post="/api/coding/maker-app/check" hx-target="#maker-check"`)
	if strings.Contains(page, appCode) || strings.Contains(logs.String(), appCode) || strings.Contains(logs.String(), state) {
		t.Fatal("the code or the state reached the page or the log")
	}
	// The same return again: the state was spent.
	resp, page = backFromGitHub(t, srv, url.Values{"code": {appCode}, "state": {state}}, keyLogin, "")
	if resp.StatusCode != http.StatusBadRequest || f.codesSent() != 1 {
		t.Fatalf("again: %d, %d codes sent", resp.StatusCode, f.codesSent())
	}
	mustContain(t, page, `The dashboard didn&#39;t use GitHub&#39;s code.`)
}

func TestMakerApp_AReturnWithoutItsStartIsNotUsed(t *testing.T) {
	const s1, s2 = "c3RhdGUtb25lLWZvci10ZXN0cy0wMDAwMDAwMDAwMDAw", "c3RhdGUtdHdvLWZvci10ZXN0cy0wMDAwMDAwMDAwMDAw"
	for _, tc := range []struct {
		name   string
		q      url.Values
		cookie string
		sign   signin.Config
		login  string
		want   string
	}{
		{"no start on this browser", url.Values{"code": {appCode}, "state": {s1}}, "", gateOn, keyLogin, `not from a start on this browser`},
		{"another start's state", url.Values{"code": {appCode}, "state": {s1}}, s2, gateOn, keyLogin, `not from a start on this browser`},
		{"no state", url.Values{"code": {appCode}}, s1, gateOn, keyLogin, `not from a start on this browser`},
		{"no code", url.Values{"state": {s1}}, s1, gateOn, keyLogin, `didn&#39;t carry a code`},
		{"a code that isn't one", url.Values{"code": {"code/../../x"}, "state": {s1}}, s1, gateOn, keyLogin, `didn&#39;t carry a code`},
		{"the sign-in off", url.Values{"code": {appCode}, "state": {s1}}, s1, signin.Config{Mode: signin.ModeOff}, "", `needs the dashboard&#39;s sign-in`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := appsFake(makerStatus090(nil))
			srv := appsServer(t, f, tc.sign, appDash)
			resp, page := backFromGitHub(t, srv, tc.q, tc.login, tc.cookie)
			if resp.StatusCode != http.StatusBadRequest || resp.Header.Get("Referrer-Policy") != "no-referrer" || !cleared(resp) {
				t.Fatalf("%d, referrer %q, cookie %+v", resp.StatusCode, resp.Header.Get("Referrer-Policy"), stateCookie(resp))
			}
			mustContain(t, page, `<div id="maker-app-result" class="cs-check bad" role="alert">`, `The dashboard didn&#39;t use GitHub&#39;s code.`, tc.want,
				// Where to delete an App GitHub made all the same.
				`<a href="https://github.com/organizations/my-org/settings/apps" target="_blank" rel="noopener noreferrer">my-org&#39;s GitHub Apps ↗</a>`)
			if f.codesSent() != 0 || strings.Contains(page, appCode) {
				t.Fatalf("the code was used or shown: %d sent", f.codesSent())
			}
		})
	}
}

func TestMakerApp_AnAppTheServiceWontUseIsNamedToDelete(t *testing.T) {
	f := appsFake(makerStatus090(nil))
	f.answerCreate(422, strayAnswer)
	srv := appsServer(t, f, gateOn, appDash)
	state := startApp(t, srv)
	resp, page := backFromGitHub(t, srv, url.Values{"code": {appCode}, "state": {state}}, keyLogin, state)
	if resp.StatusCode != http.StatusUnprocessableEntity || !cleared(resp) {
		t.Fatalf("%d, cookie %+v", resp.StatusCode, stateCookie(resp))
	}
	mustContain(t, page, `<div id="maker-app-result" class="cs-check bad" role="alert">`, `The coding service didn&#39;t take the App.`,
		`GitHub made the App other-maker, but it is on other-org, and new projects are made in my-org. This service won&#39;t use it: delete it on its settings page.`,
		`<a href="https://github.com/organizations/other-org/settings/apps/other-maker" target="_blank" rel="noopener noreferrer">other-maker on GitHub ↗</a>`,
		// The setup page below, as it is.
		`<h2>The maker App</h2>`)

	// A settings page that isn't GitHub's is named, never linked.
	f.answerCreate(422, strings.Replace(strayAnswer, "https://github.com/organizations/other-org/settings/apps/other-maker", "https://elsewhere.example/apps", 1))
	state = startApp(t, srv)
	_, page = backFromGitHub(t, srv, url.Values{"code": {appCode}, "state": {state}}, keyLogin, state)
	mustContain(t, page, `The coding service didn&#39;t take the App.`, `other-maker`)
	if strings.Contains(page, "elsewhere.example") {
		t.Fatal("a link that isn't GitHub's was drawn")
	}

	// The service's other refusals, in its words.
	for _, tc := range []struct {
		code       int
		reply      string
		status     int
		head, want string
	}{
		{422, errorJSON("GitHub doesn't know this code: it was used already, or it is more than an hour old. Make the App again from the setup page (if GitHub made one, delete it on its page)"),
			422, `The coding service didn&#39;t take the App.`, `GitHub doesn&#39;t know this code: it was used already, or it is more than an hour old.`},
		{429, errorJSON("too many key requests: at most 10 an hour; try again in 12 min"), 429, `The coding service didn&#39;t take the App.`,
			`Too many key requests: at most 10 an hour; try again in 12 min.`},
		{502, errorJSON("couldn't collect the App from GitHub: timeout"), 502, `The coding service didn&#39;t take the App.`,
			`Couldn&#39;t collect the App from GitHub: timeout.`},
		{0, "", 502, `The coding service didn&#39;t take the App.`, `it needs scheff-coder 0.9.0 or later`},
	} {
		f.answerManifest(200, manifestAnswer("my-org", makerManifestJSON(nil)))
		f.answerCreate(tc.code, tc.reply)
		state = startApp(t, srv)
		resp, page = backFromGitHub(t, srv, url.Values{"code": {appCode}, "state": {state}}, keyLogin, state)
		if resp.StatusCode != tc.status {
			t.Errorf("%d: answered %d", tc.code, resp.StatusCode)
		}
		mustContain(t, page, tc.head, tc.want)
	}
}

func TestMakerApp_AnAppMadeHereWaitsForItsInstallation(t *testing.T) {
	srv := appsServer(t, appsFake(makerStatus090(madeHere)), gateOn, appDash)
	page := operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `<span class="cs-off">Off</span>: The maker App my-org-maker isn&#39;t installed on my-org yet`,
		`<dt>App</dt><dd><a href="https://github.com/organizations/my-org/settings/apps/my-org-maker" target="_blank" rel="noopener">my-org-maker ↗</a>, id <span class="cs-mono">901</span></dd>`,
		`<dt>New projects go to</dt><dd>my-org</dd>`,
		`<dt>Made</dt><dd>Here, `, `, by op@example.com.</dd>`,
		`<a class="cs-button" href="https://github.com/apps/my-org-maker/installations/new" target="_blank" rel="noopener" data-maker-install>Install it on my-org ↗</a>`,
		`<button type="button" class="cs-secondary" data-maker-install-check hx-post="/api/coding/maker-app/check" hx-target="#maker-check"`,
		`<div id="maker-check" class="setup-result" aria-live="polite"></div>`,
		`choose <em>All repositories</em>`)
	if strings.Contains(page, `id="maker-app-done"`) {
		t.Fatal("the made box without coming back from GitHub")
	}

	// Pages on another site are never linked.
	srv = appsServer(t, appsFake(makerStatus090(func(m map[string]any) {
		madeHere(m)
		m["install_url"], m["settings_url"] = "https://elsewhere.example/install", "javascript:alert(1)"
	})), gateOn, appDash)
	page = operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `<dt>App</dt><dd>my-org-maker, id <span class="cs-mono">901</span></dd>`, `data-maker-install-check`)
	for _, never := range []string{"elsewhere.example", "javascript:", "data-maker-install>"} {
		if strings.Contains(page, never) {
			t.Errorf("the page has %q", never)
		}
	}
}

func TestMakerApp_TheInstallCheckDrawsTheCardsAgainOnceGitHubAgrees(t *testing.T) {
	f := appsFake(makerStatus090(madeHere))
	f.setCheck(502, notInstalledYet)
	srv := appsServer(t, f, gateOn, appDash)
	resp, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/check", url.Values{}, keyLogin, nil)
	if resp.Header.Get("HX-Retarget") != "" || f.checks() != 1 {
		t.Fatalf("retarget %q, %d checks", resp.Header.Get("HX-Retarget"), f.checks())
	}
	mustContain(t, frag, `class="cs-check bad"`, `GitHub knows the App, but not the installation.`,
		`The maker App my-org-maker isn&#39;t installed on my-org yet`,
		`<a class="cs-button" href="https://github.com/apps/my-org-maker/installations/new" target="_blank" rel="noopener" data-maker-install>Install it on my-org ↗</a>`)

	// Installed: the service recorded it, and the cards come back drawn
	// from its new state, with what happened at the top of the App's.
	f.setCheck(200, appAgrees)
	f.setStatus(makerStatus090(installedHere))
	resp, frag = asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/check", url.Values{}, keyLogin, nil)
	if resp.Header.Get("HX-Retarget") != "#cs-cards" || resp.Header.Get("HX-Reselect") != "#cs-cards" ||
		resp.Header.Get("HX-Reswap") != "outerHTML show:#maker-app-done:top" {
		t.Fatalf("retarget %q, reselect %q, reswap %q", resp.Header.Get("HX-Retarget"), resp.Header.Get("HX-Reselect"), resp.Header.Get("HX-Reswap"))
	}
	mustContain(t, frag, `<div id="cs-cards">`, `<div id="maker-app-done" class="cs-check ok" role="status">`,
		`Installed: GitHub agrees, and new projects are on.`,
		`<dt>Installation id</dt><dd><span class="cs-mono">9001</span></dd>`, `<dt>Made</dt><dd>Here, `)
	if strings.Contains(frag, "data-maker-install>") {
		t.Fatal("the install link is still offered once it is installed")
	}

	// Installed, with something to look at: the notes come with it.
	f.setCheck(200, strings.Replace(strings.Replace(appAgrees, `"ok":true`, `"ok":false`, 1), `"notes":[]`,
		`"notes":["installed on selected repositories only: a repository it creates may be outside them"]`, 1))
	_, frag = asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/check", url.Values{}, keyLogin, nil)
	mustContain(t, frag, `<div id="maker-app-done" class="cs-check warn" role="status">`, `Installed, with one thing to look at.`,
		`<li>installed on selected repositories only: a repository it creates may be outside them</li>`)
}

func TestMakerApp_AnInstalledAppMadeHereAndANewOne(t *testing.T) {
	srv := appsServer(t, appsFake(makerStatus090(func(m map[string]any) { installedHere(m); withDeployApp(m) })), gateOn, appDash)
	page := operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `<dt>App id</dt><dd><span class="cs-mono">901</span></dd>`, `<dt>Installation id</dt><dd><span class="cs-mono">9001</span></dd>`,
		`<dt>App</dt><dd><a href="https://github.com/organizations/my-org/settings/apps/my-org-maker" target="_blank" rel="noopener">my-org-maker ↗</a></dd>`,
		`<dt>Made</dt><dd>Here, `,
		`From GitHub, when the App was made here; the key card below says which. Its value is never shown here.`,
		`>Check on GitHub</button>`,
		`<h3>A new maker App</h3>`, `It replaces my-org-maker at once`,
		`<button type="submit" class="cs-secondary">Create a new maker App…</button>`,
		// The key card: going back is to the deploy's App.
		`<h3>Go back to the deploy&#39;s App</h3>`, `>Go back to the deploy&#39;s App…</button>`)
	if strings.Contains(page, "data-maker-install>") || strings.Contains(page, "<h3>Make it here</h3>") {
		t.Fatal("an installed App, yet the page offers to install or make one")
	}

	// The deploy's App in use: a new one can be made here too.
	srv = appsServer(t, appsFake(makerStatus090(deployAppInUse)), gateOn, appDash)
	page = operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `<h3>A new maker App</h3>`, `It replaces App 7 at once`, `Create a new maker App…`,
		`Set, in the server's secrets store. Its value is never shown here.`)
	if strings.Contains(page, "<dt>Made</dt>") {
		t.Fatal("the deploy's App drawn as made here")
	}
}

func TestMakerApp_GoingBackFromAnAppMadeHere(t *testing.T) {
	deployHeld := func(accepted bool) string {
		state := "false"
		if accepted {
			state = "true"
		}
		return `"held":[{"role":"deploy","fingerprint":"` + keyFpDeploy + `","accepted":` + state + `,"dropped":false}],`
	}
	for _, tc := range []struct {
		name       string
		edit       func(m map[string]any)
		held       string
		head, butt string
	}{
		{"the deploy's App works", func(m map[string]any) { installedHere(m); withDeployApp(m) }, deployHeld(true),
			`GitHub still takes the deploy&#39;s App and key.`, `>Go back to the deploy&#39;s App</button>`},
		{"GitHub refuses the deploy's key", func(m map[string]any) { installedHere(m); withDeployApp(m) }, deployHeld(false),
			`GitHub refuses the deploy&#39;s key.`, `>Go back anyway</button>`},
		{"no deploy App", installedHere, `"held":[],`, `The deploy has no maker App of its own.`, `>Stop using the App made here</button>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := appsFake(makerStatus090(tc.edit))
			f.setCheck(200, strings.Replace(appAgrees, `"held":[]`, strings.TrimSuffix(tc.held, ","), 1))
			srv := appsServer(t, f, gateOn, appDash)
			_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key/remove", keyStep("check"), keyLogin, nil)
			mustContain(t, frag, tc.head, tc.butt, `<input type="hidden" name="confirm" value="`+keyFpNew+`">`, `my-org-maker`)
		})
	}

	// Going back: the cards drawn again, and the App made here named.
	f := appsFake(makerStatus090(func(m map[string]any) { installedHere(m); withDeployApp(m) }))
	f.answer(200, `{"ok":true,"changed":true,"dry_run":false,"in_use":"`+keyFpDeploy+`","previous":"`+keyFpNew+`"}`)
	f.thenStatus(makerStatus090(deployAppInUse))
	srv := appsServer(t, f, gateOn, appDash)
	resp, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key/remove", keyStep("go", "confirm", keyFpNew), keyLogin, nil)
	if calls := f.keyCalls(); len(calls) != 1 || calls[0].Method != "DELETE" || calls[0].Body["confirm"] != keyFpNew {
		t.Fatalf("the service was sent %+v", calls)
	}
	if resp.Header.Get("HX-Retarget") != "#cs-cards" {
		t.Fatalf("retarget %q", resp.Header.Get("HX-Retarget"))
	}
	mustContain(t, frag, `<div id="maker-key-done" class="cs-check ok" role="status">`, `Back on the deploy&#39;s App.`,
		`The App made here (my-org-maker) stays on GitHub until you delete it on its settings page.`)

	// No deploy App: none in use after.
	f = appsFake(makerStatus090(installedHere))
	f.answer(200, `{"ok":true,"changed":true,"dry_run":false,"in_use":"","previous":"`+keyFpNew+`"}`)
	f.thenStatus(makerStatus090(nil))
	srv = appsServer(t, f, gateOn, appDash)
	_, frag = asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key/remove", keyStep("go", "confirm", keyFpNew), keyLogin, nil)
	mustContain(t, frag, `The App made here is set aside, and no maker App is in use: new projects are off until one is made again.`,
		`<h3>Make it here</h3>`)
}

func TestMakerApp_TheChangesNameTheApps(t *testing.T) {
	f := appsFake(makerStatus090(func(m map[string]any) {
		deployAppInUse(m)
		m["history"] = []map[string]any{
			{"at": "2026-12-29T15:10:00Z", "action": "remove", "by": keyLogin, "app": "901", "slug": "my-org-maker", "fingerprint": keyFpDeploy,
				"previous": keyFpNew, "ok": true, "reason": "the maker App my-org-maker made on the dashboard is no longer used (it stays on GitHub); the deploy's App 7 is in use"},
			{"at": "2026-12-29T14:20:00Z", "action": "installed", "app": "901", "slug": "my-org-maker", "ok": true,
				"reason": "installed on my-org as installation 9001 (repositories: all)"},
			{"at": "2026-12-29T14:03:00Z", "action": "app-created", "by": keyLogin, "app": "901", "slug": "my-org-maker", "fingerprint": keyFpNew,
				"ok": true, "reason": "in use instead of the deploy's App 7, which stays configured: removing this App goes back to it"},
			{"at": "2026-12-29T13:50:00Z", "action": "app-refused", "by": keyLogin, "app": "902", "slug": "other-maker", "ok": false,
				"reason": "GitHub made the App other-maker, but it is on other-org, and new projects are made in my-org. This service won't use it: delete it on its settings page"},
			{"at": "2026-12-29T13:40:00Z", "action": "remove", "by": keyLogin, "app": "7", "previous": keyFpOld, "ok": true},
		}
	}))
	srv := appsServer(t, f, gateOn, appDash)
	page := operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `<h3>Changes</h3>`,
		`Stopped using the App <span class="cs-mono">my-org-maker</span> made here; back to the deploy&#39;s App and its key <span class="cs-mono">SHA256:ZGVwbG95…</span>`,
		`Found the App <span class="cs-mono">my-org-maker</span> installed on my-org as installation 9001 (repositories: all)`,
		`Made the maker App <span class="cs-mono">my-org-maker</span> with the key <span class="cs-mono">SHA256:bmV3LWtl…</span>; in use instead of the deploy&#39;s App 7, which stays configured: removing this App goes back to it`,
		`Refused: GitHub made the App other-maker, but it is on other-org, and new projects are made in my-org. This service won&#39;t use it: delete it on its settings page.`,
		// A key's removal reads as before.
		`Removed <span class="cs-mono">SHA256:b2xkLWtl…</span>; the deploy has no key, so none is in use`)
}

func TestMakerApp_TheSetupPageMayPostToGitHubAndNoOtherPageMay(t *testing.T) {
	srv := appsServer(t, appsFake(makerStatus090(nil)), gateOn, appDash)
	resp, _ := asOperator(t, http.MethodGet, srv.URL+"/coding/setup", nil, keyLogin, nil)
	if got := resp.Header.Get("Content-Security-Policy"); got != setupCSP {
		t.Fatalf("CSP %q", got)
	}
	if setupCSP != strings.Replace(codingCSP, "form-action 'self';", "form-action 'self' https://github.com;", 1) || setupCSP == codingCSP {
		t.Fatalf("the setup page's policy is the coding page's and GitHub's form, nothing more: %q", setupCSP)
	}
	// The return page draws under the same policy, and keeps its address
	// to itself.
	resp, _ = backFromGitHub(t, srv, url.Values{"code": {appCode}, "state": {"no-such-start"}}, keyLogin, "")
	if resp.Header.Get("Content-Security-Policy") != setupCSP || resp.Header.Get("Referrer-Policy") != "no-referrer" ||
		resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("CSP %q, referrer %q, cache %q", resp.Header.Get("Content-Security-Policy"), resp.Header.Get("Referrer-Policy"), resp.Header.Get("Cache-Control"))
	}
	// The script that asks GitHub again on coming back is the page's own.
	resp, err := http.Get(srv.URL + "/static/coding-setup.js")
	if err != nil {
		t.Fatal(err)
	}
	js := body(t, resp)
	if resp.StatusCode != 200 || !strings.Contains(js, "data-maker-install-check") || !strings.Contains(js, "visibilitychange") {
		t.Fatalf("%d: %s", resp.StatusCode, js)
	}
}

func TestMakerApp_RefusesCrossSiteRequests(t *testing.T) {
	f := appsFake(makerStatus090(madeHere))
	f.setCheck(200, appAgrees)
	srv := appsServer(t, f, gateOn, appDash)
	for _, path := range []string{"/api/coding/maker-app/start", "/api/coding/maker-app/check"} {
		resp, _ := asOperator(t, http.MethodPost, srv.URL+path, url.Values{}, keyLogin,
			http.Header{"Sec-Fetch-Site": {"cross-site"}, "Origin": {"https://evil.example"}})
		if resp.StatusCode != http.StatusForbidden || stateCookie(resp) != nil {
			t.Errorf("%s from another site: %d", path, resp.StatusCode)
		}
	}
	if len(f.calls()) != 0 || f.checks() != 0 {
		t.Fatalf("the service was asked: %+v, %d checks", f.calls(), f.checks())
	}
}

func TestDashboardBase_TakesAPlainHTTPSAddressOnly(t *testing.T) {
	for in, want := range map[string]string{
		"https://dash.example":                "https://dash.example",
		"https://dash.example/":               "https://dash.example",
		" https://dash.example:8444/ ":        "https://dash.example:8444",
		"https://host.my-tailnet.ts.net:8444": "https://host.my-tailnet.ts.net:8444",
	} {
		if got, err := dashboardBase(in); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "http://dash.example", "https://", "https://u:p@dash.example", "https://dash.example/coding",
		"https://dash.example?x=1", "https://dash.example#x", "dash.example", "javascript:alert(1)", "https://dash example"} {
		if got, err := dashboardBase(bad); err == nil {
			t.Errorf("%q taken as %q", bad, got)
		}
	}
}

func TestDashboardBase_LowerCaseAndNoEmptyPort(t *testing.T) {
	if got, err := dashboardBase("https://Dash.EXAMPLE:8444"); err != nil || got != "https://dash.example:8444" {
		t.Fatalf("mixed case: %q, %v", got, err)
	}
	if got, err := dashboardBase("https://dash.example:"); err == nil {
		t.Fatalf("an empty port taken as %q", got)
	}
}

func TestCheckMakerManifest_TheOwnerIsALoginAndTheManifestIsSmall(t *testing.T) {
	good := makerManifestJSON(nil)
	for _, owner := range []string{"my-org", "a", "My-Org-2", strings.Repeat("a", 39)} {
		if _, err := checkMakerManifest(&coder.MakerAppManifest{Owner: owner, Manifest: good}, appReturn); err != nil {
			t.Errorf("%q: %v", owner, err)
		}
	}
	for _, owner := range []string{"-my-org", strings.Repeat("a", 40), "my_org", "my org", "my-org/"} {
		if _, err := checkMakerManifest(&coder.MakerAppManifest{Owner: owner, Manifest: good}, appReturn); err == nil {
			t.Errorf("%q taken as an organisation", owner)
		}
	}
	big := makerManifestJSON(func(m map[string]any) { m["description"] = strings.Repeat("x", maxManifest) })
	if _, err := checkMakerManifest(&coder.MakerAppManifest{Owner: "my-org", Manifest: big}, appReturn); err == nil ||
		!strings.Contains(err.Error(), "longer than a manifest") {
		t.Fatalf("a manifest of %d bytes: %v", len(big), err)
	}
}

func TestMakerApp_StartSendsGitHubTheManifestsNameAndNoEvents(t *testing.T) {
	// A manifest without events: GitHub is told none, as a list. The name
	// shown is the manifest's, the one GitHub gets.
	f := appsFake(makerStatus090(nil))
	f.answerManifest(200, manifestAnswer("my-org", makerManifestJSON(func(m map[string]any) {
		delete(m, "default_events")
		m["name"] = "my-org-maker-2"
	})))
	srv := appsServer(t, f, gateOn, appDash)
	_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/start", url.Values{}, keyLogin, nil)
	mustContain(t, frag, `&#34;default_events&#34;:[]}">`, `&#34;name&#34;:&#34;my-org-maker-2&#34;`,
		`<dt>Name</dt><dd><span class="cs-mono">my-org-maker-2</span>, which you can change there</dd>`)
}

func TestMakerApp_NothingToDoWithoutTheCodingService(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "04_Projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := newApp(root, "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	a.dashboardURL = appDash
	gate, err := signin.New(gateOn, a.refuse)
	if err != nil {
		t.Fatal(err)
	}
	gate.Logf = func(string, ...any) {}
	srv := httptest.NewServer(a.handler(gate))
	t.Cleanup(srv.Close)
	for _, path := range []string{"/api/coding/maker-app/start", "/api/coding/maker-app/check"} {
		resp, frag := asOperator(t, http.MethodPost, srv.URL+path, url.Values{}, keyLogin, nil)
		mustContain(t, frag, `class="form-result err"`, templateEscape(codingOffNote))
		if stateCookie(resp) != nil {
			t.Errorf("%s set a state", path)
		}
	}
	resp, page := backFromGitHub(t, srv, url.Values{"code": {appCode}, "state": {"s"}}, keyLogin, "s")
	if resp.StatusCode != http.StatusBadRequest || !cleared(resp) {
		t.Fatalf("the return: %d, cookie %+v", resp.StatusCode, stateCookie(resp))
	}
	mustContain(t, page, templateEscape(codingOffNote))
}

func TestMakerApp_TheSignInsRefusalIsTheOnlyAnswer(t *testing.T) {
	srv := appsServer(t, appsFake(makerStatus090(nil)), signin.Config{Mode: signin.ModeOff}, appDash)
	_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/start", url.Values{}, keyLogin, nil)
	if n := strings.Count(frag, `class="form-result`); n != 1 {
		t.Fatalf("%d answers: %s", n, frag)
	}
}

func TestMakerApp_ALoginThatCantTravelMakesNoApp(t *testing.T) {
	// The login goes to the service in a header: plain ASCII only.
	f := appsFake(makerStatus090(nil))
	sign := gateOn
	sign.Login = "opé@example.com"
	srv := appsServer(t, f, sign, appDash)
	const sent = "=?utf-8?q?op=C3=A9=40example.com?="
	_, page := asOperator(t, http.MethodGet, srv.URL+"/coding/setup", nil, sent, nil)
	mustContain(t, page, `Making the maker App here needs a sign-in login of plain ASCII characters`)
	if strings.Contains(page, `action="/api/coding/maker-app/start"`) {
		t.Fatal("the page offers to make the App")
	}
	_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/start", url.Values{}, sent, nil)
	mustContain(t, frag, `class="form-result err"`, `plain ASCII`)
	resp, page := backFromGitHub(t, srv, url.Values{"code": {appCode}, "state": {"s"}}, sent, "s")
	if resp.StatusCode != http.StatusBadRequest || !cleared(resp) {
		t.Fatalf("the return: %d, cookie %+v", resp.StatusCode, stateCookie(resp))
	}
	mustContain(t, page, `The dashboard didn&#39;t use GitHub&#39;s code.`, `plain ASCII`)
	if len(f.calls()) != 0 {
		t.Fatalf("the service was asked: %+v", f.calls())
	}
}

func TestMakerApp_AnEmptyStateIsNoStart(t *testing.T) {
	f := appsFake(makerStatus090(nil))
	srv := appsServer(t, f, gateOn, appDash)
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/coding/setup/maker-app/created?code="+appCode, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Tailscale-User-Login", keyLogin)
	req.Header.Set("Cookie", appCookie+"=")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	page := body(t, resp)
	if resp.StatusCode != http.StatusBadRequest || f.codesSent() != 0 {
		t.Fatalf("%d, %d codes sent", resp.StatusCode, f.codesSent())
	}
	mustContain(t, page, `not from a start on this browser`)
}

func TestMakerApp_ACodeIsWhatTheServiceTakes(t *testing.T) {
	f := appsFake(makerStatus090(nil))
	srv := appsServer(t, f, gateOn, appDash)
	for code, used := range map[string]bool{
		strings.Repeat("a", 200): true,
		"abc_DEF-123":            true,
		strings.Repeat("a", 201): false,
		"abc.def":                false,
	} {
		state := startApp(t, srv)
		before := f.codesSent()
		resp, _ := backFromGitHub(t, srv, url.Values{"code": {code}, "state": {state}}, keyLogin, state)
		if sent := f.codesSent() > before; sent != used || (resp.StatusCode == http.StatusSeeOther) != used {
			t.Errorf("%q: sent %v, answered %d", code, sent, resp.StatusCode)
		}
	}
}

func TestMakerApp_TheOrganisationsAppsPageOnlyWhereItHelps(t *testing.T) {
	// GitHub made an App the service names without its slug: nothing to
	// name it by, so the organisation's Apps page instead.
	f := appsFake(makerStatus090(nil))
	f.answerCreate(422, `{"error":"GitHub made an App this service won't use","app":{"owner":"other-org"}}`)
	srv := appsServer(t, f, gateOn, appDash)
	state := startApp(t, srv)
	_, page := backFromGitHub(t, srv, url.Values{"code": {appCode}, "state": {state}}, keyLogin, state)
	mustContain(t, page, `The coding service didn&#39;t take the App.`, `my-org&#39;s GitHub Apps ↗</a>`)
	if strings.Contains(page, "The App GitHub made:") {
		t.Fatal("an App named without a name")
	}
	// A named App: its own page, not the organisation's.
	f.answerCreate(422, strayAnswer)
	state = startApp(t, srv)
	_, page = backFromGitHub(t, srv, url.Values{"code": {appCode}, "state": {state}}, keyLogin, state)
	mustContain(t, page, `other-maker on GitHub ↗</a>`)
	if strings.Contains(page, "GitHub Apps ↗") {
		t.Fatal("the organisation's Apps page next to the App's own")
	}
	// An owner that isn't a login: no link is made from it.
	srv = appsServer(t, appsFake(makerStatus090(func(m map[string]any) { m["owner"] = "../elsewhere" })), gateOn, appDash)
	_, page = backFromGitHub(t, srv, url.Values{"code": {appCode}, "state": {"s"}}, keyLogin, "")
	mustContain(t, page, `The dashboard didn&#39;t use GitHub&#39;s code.`)
	if strings.Contains(page, "GitHub Apps ↗") || strings.Contains(page, "elsewhere/settings") {
		t.Fatal("a link made from an owner that isn't a login")
	}
}

func TestMakerApp_TheMadeBoxSaysWhatComesNext(t *testing.T) {
	srv := appsServer(t, appsFake(makerStatus090(installedHere)), gateOn, appDash)
	mustContain(t, operatorPage(t, srv.URL+"/coding/setup?made=app"), `<div id="maker-app-done" class="cs-check ok" role="status">`,
		`It is installed on my-org, and new projects are on.`)
	// Installed, with something else in the way: the Off line says what.
	srv = appsServer(t, appsFake(makerStatus090(func(m map[string]any) {
		madeHere(m)
		m["installed"], m["installation_id"] = true, "9001"
		m["off"] = "the maker App's installation on my-org can't administer repositories: give it administration: write on GitHub"
		delete(m, "install_url")
	})), gateOn, appDash)
	mustContain(t, operatorPage(t, srv.URL+"/coding/setup?made=app"),
		`It is installed on my-org; the line below says what new projects still wait for.`)
	// The deploy's App in use: no made box, whatever the address says.
	srv = appsServer(t, appsFake(makerStatus090(deployAppInUse)), gateOn, appDash)
	if page := operatorPage(t, srv.URL+"/coding/setup?made=app"); strings.Contains(page, `id="maker-app-done"`) {
		t.Fatal("a made box for the deploy's App")
	}
}

func TestMakerApp_OnlyAnAppMadeHereIsNamedBySlug(t *testing.T) {
	// The deploy's App in use, its status naming a slug all the same: the
	// page goes by where the App came from.
	srv := appsServer(t, appsFake(makerStatus090(func(m map[string]any) {
		deployAppInUse(m)
		m["app_slug"], m["app_created_by"] = "my-org-maker", keyLogin
		m["settings_url"] = "https://github.com/organizations/my-org/settings/apps/my-org-maker"
	})), gateOn, appDash)
	page := operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `It replaces App 7 at once`)
	if strings.Contains(page, "<dt>Made</dt>") || strings.Contains(page, "my-org-maker ↗") {
		t.Fatal("the deploy's App drawn as made here")
	}
}

func TestMakerApp_TheMadeLine(t *testing.T) {
	const at = "2026-12-29T14:03:00Z"
	for _, tc := range []struct{ at, by, want string }{
		{at, keyLogin, "Here, " + whenLabel(at) + ", by " + keyLogin + "."},
		{"", keyLogin, "Here, by " + keyLogin + "."},
		{at, "", "Here, " + whenLabel(at) + "."},
		{"", "", "Here."},
	} {
		if got := madeLine(&coder.MakerStatus{AppCreatedAt: tc.at, AppCreatedBy: tc.by}); got != tc.want {
			t.Errorf("%q, %q: %q", tc.at, tc.by, got)
		}
	}
}

func TestMakerApp_TheNewAppOfferInEveryState(t *testing.T) {
	// The deploy's ids set, its key missing: a new App can be made here.
	srv := appsServer(t, appsFake(makerStatus090(func(m map[string]any) {
		withDeployApp(m)
		m["app_id"], m["installation_id"], m["app_source"], m["deploy_fingerprint"] = "7", "77", "deploy", ""
		m["off"] = "the maker App's key isn't set: paste it on the dashboard's Coding setup page or set it in the secrets store"
	})), gateOn, appDash)
	mustContain(t, operatorPage(t, srv.URL+"/coding/setup"), `it needs a key: see <em>The key</em> below.</p>`,
		`<h3>A new maker App</h3>`, `It replaces App 7 at once`,
		`and the deploy's App stays configured, to go back to from the key card below.`)
	// An App made here, installed or still waiting for it: the old one
	// stays on GitHub.
	for _, state := range []func(m map[string]any){installedHere, madeHere} {
		srv = appsServer(t, appsFake(makerStatus090(state)), gateOn, appDash)
		mustContain(t, operatorPage(t, srv.URL+"/coding/setup"), `<h3>A new maker App</h3>`,
			`It replaces my-org-maker at once: new projects wait until the new App is installed, and the old one stays on GitHub until you delete it there.`)
	}
	// No App yet: the controller's way is the other one, or the way, when
	// the page can't make it.
	srv = appsServer(t, appsFake(makerStatus090(nil)), gateOn, appDash)
	mustContain(t, operatorPage(t, srv.URL+"/coding/setup"), `<p class="cs-note">The other way: <code>make coder-maker-app ORG=…</code>`)
	srv = appsServer(t, appsFake(makerStatus090(nil)), gateOn, "")
	mustContain(t, operatorPage(t, srv.URL+"/coding/setup"), `<p class="cs-note">Setting it up: <code>make coder-maker-app ORG=…</code>`)
	// No owner named: the organisation new projects go to.
	srv = appsServer(t, appsFake(makerStatus090(func(m map[string]any) { m["owner"] = "" })), gateOn, appDash)
	mustContain(t, operatorPage(t, srv.URL+"/coding/setup"), `a private App on the organisation new projects go to with the three permissions`)
}

func TestMakerApp_WithoutADeployAppTheKeyCardStopsUsingTheOneMadeHere(t *testing.T) {
	srv := appsServer(t, appsFake(makerStatus090(installedHere)), gateOn, appDash)
	mustContain(t, operatorPage(t, srv.URL+"/coding/setup"), `<h3>Stop using the App made here</h3>`,
		`the deploy has no App of its own, so new projects are off until a maker App is made again`,
		`>Stop using the App made here…</button>`)
}

func TestMakerApp_GoingBackWhenTheDeploysKeyIsMissingOrCantBeChecked(t *testing.T) {
	ask := func(t *testing.T, edit func(m map[string]any), checkCode int, checkReply string) string {
		t.Helper()
		f := appsFake(makerStatus090(edit))
		f.setCheck(checkCode, checkReply)
		srv := appsServer(t, f, gateOn, appDash)
		_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key/remove", keyStep("check"), keyLogin, nil)
		return frag
	}
	// The deploy's App without a key.
	frag := ask(t, func(m map[string]any) { installedHere(m); m["deploy_app_id"] = "7" }, 200, appAgrees)
	mustContain(t, frag, `The deploy&#39;s App has no key.`, `for the deploy&#39;s App 7, which has no key`, `>Go back anyway</button>`)
	// GitHub couldn't be asked about the deploy's key: the service's words.
	frag = ask(t, func(m map[string]any) { installedHere(m); withDeployApp(m) }, 200, strings.Replace(appAgrees, `"held":[]`,
		`"held":[{"role":"deploy","fingerprint":"`+keyFpDeploy+`","accepted":false,"dropped":false,"error":"GitHub didn't answer: timeout"}]`, 1))
	mustContain(t, frag, `GitHub couldn&#39;t be asked about the deploy&#39;s key.`, `The service couldn&#39;t check it: GitHub didn&#39;t answer: timeout.`,
		`uses the deploy&#39;s App 7 and its key (`, `>Go back anyway</button>`)
	// The check itself failed: the dashboard says why.
	frag = ask(t, func(m map[string]any) { installedHere(m); withDeployApp(m) }, 500, `oops`)
	mustContain(t, frag, `GitHub couldn&#39;t be asked about the deploy&#39;s key.`, `uses the deploy&#39;s App 7 and its key (`)
}

func TestMakerApp_GoingBackLinksTheAppMadeHereOnGitHub(t *testing.T) {
	goBack := func(t *testing.T, settings string) string {
		t.Helper()
		f := appsFake(makerStatus090(func(m map[string]any) { installedHere(m); withDeployApp(m); m["settings_url"] = settings }))
		f.answer(200, `{"ok":true,"changed":true,"dry_run":false,"in_use":"`+keyFpDeploy+`","previous":"`+keyFpNew+`"}`)
		f.thenStatus(makerStatus090(deployAppInUse))
		srv := appsServer(t, f, gateOn, appDash)
		_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key/remove", keyStep("go", "confirm", keyFpNew), keyLogin, nil)
		return frag
	}
	mustContain(t, goBack(t, "https://github.com/organizations/my-org/settings/apps/my-org-maker"),
		`<a href="https://github.com/organizations/my-org/settings/apps/my-org-maker" target="_blank" rel="noopener">my-org-maker on GitHub ↗</a>`)
	if frag := goBack(t, "https://elsewhere.example/apps/my-org-maker"); strings.Contains(frag, "elsewhere.example") || strings.Contains(frag, "my-org-maker on GitHub ↗") {
		t.Fatalf("a page that isn't GitHub's was linked: %s", frag)
	}
}

func TestMakerApp_TheInstallCheckAnswersEveryWay(t *testing.T) {
	f := appsFake(makerStatus090(madeHere))
	srv := appsServer(t, f, gateOn, appDash)
	check := func() (*http.Response, string) {
		return asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/check", url.Values{}, keyLogin, nil)
	}
	// A service without the check.
	f.setCheck(0, "")
	_, frag := check()
	mustContain(t, frag, `class="form-result err"`, `it needs scheff-coder 0.5.0 or later`)
	// Installed, with notes though GitHub's answer is ok: they come with it.
	f.setStatus(makerStatus090(installedHere))
	f.setCheck(200, strings.Replace(appAgrees, `"notes":[]`, `"notes":["the first thing","the second thing"]`, 1))
	_, frag = check()
	mustContain(t, frag, `<div id="maker-app-done" class="cs-check warn" role="status">`, `Installed, with 2 things to look at.`,
		`<li>the first thing</li>`, `<li>the second thing</li>`)
	// Not ok, and no notes: not "GitHub agrees".
	f.setCheck(200, strings.Replace(appAgrees, `"ok":true`, `"ok":false`, 1))
	_, frag = check()
	mustContain(t, frag, `<div id="maker-app-done" class="cs-check warn" role="status">`)
	if strings.Contains(frag, "Installed: GitHub agrees") {
		t.Fatal("not ok, yet GitHub agrees")
	}
	// GitHub agrees, but the service's state can't be read now: the word,
	// and a reload.
	f.setCheck(200, appAgrees)
	f.setStatus("")
	resp, frag := check()
	if resp.Header.Get("HX-Retarget") != "" {
		t.Fatalf("retarget %q", resp.Header.Get("HX-Retarget"))
	}
	mustContain(t, frag, `<div class="form-result ok">Installed: GitHub agrees, and new projects are on. Reload to see the new state.</div>`)
}

func TestMakerCheck_TheInstallLinkIsGitHubsOwn(t *testing.T) {
	f := appsFake(makerStatus090(madeHere))
	srv := appsServer(t, f, gateOn, appDash)
	// No App in the answer: the link names GitHub.
	f.setCheck(502, `{"ok":false,"error":"the maker App isn't installed yet","install_url":"https://github.com/apps/my-org-maker/installations/new","held":[]}`)
	_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/check", url.Values{}, keyLogin, nil)
	mustContain(t, frag, `data-maker-install>Install it on GitHub ↗</a>`)
	// A page on another site is never linked.
	f.setCheck(502, strings.Replace(notInstalledYet, "https://github.com/apps/my-org-maker/installations/new", "https://elsewhere.example/install", 1))
	_, frag = asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-app/check", url.Values{}, keyLogin, nil)
	if strings.Contains(frag, "elsewhere.example") || strings.Contains(frag, "data-maker-install>") {
		t.Fatalf("a page that isn't GitHub's was linked: %s", frag)
	}
}

func TestMakerKey_TheCardBeforeThereIsAnApp(t *testing.T) {
	// 0.9.0, no App yet: no key in use, and none to set before the App.
	srv := appsServer(t, appsFake(makerStatus090(nil)), gateOn, appDash)
	mustContain(t, operatorPage(t, srv.URL+"/coding/setup"), `None: there&#39;s no maker App yet.`,
		`A new App, made on this page (the maker App card, above) or with <code>make coder-maker-app ORG=… REPLACE=1</code> on the controller, comes with its key`,
		`go back to the deploy's key here if one was pasted (or stop using an App made here)`)
	// 0.8.0 without an App's ids: as before, a key to wait for.
	srv = appsServer(t, appsFake(makerStatus080(func(m map[string]any) {
		m["on"], m["app_id"], m["installation_id"], m["key"] = false, "", "", ""
		m["key_source"], m["fingerprint"], m["deploy_fingerprint"] = "", "", ""
	})), gateOn, appDash)
	page := operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `None: new projects wait for a key, pasted here or set in the secrets store.`, `<textarea`)
	for _, never := range []string{"no maker App yet", "(or stop using an App made here)", "A new App, made on this page"} {
		if strings.Contains(page, never) {
			t.Errorf("an older service, yet the page has %q", never)
		}
	}
}

func TestMakerKey_TheChangesWithoutASlugOrAKey(t *testing.T) {
	srv := appsServer(t, appsFake(makerStatus090(func(m map[string]any) {
		m["history"] = []map[string]any{
			{"at": "2026-12-29T15:10:00Z", "action": "remove", "by": keyLogin, "app": "901", "slug": "my-org-maker", "previous": keyFpNew, "ok": true},
			{"at": "2026-12-29T14:20:00Z", "action": "installed", "app": "901", "ok": true},
		}
	})), gateOn, appDash)
	mustContain(t, operatorPage(t, srv.URL+"/coding/setup"),
		`Stopped using the App <span class="cs-mono">my-org-maker</span> made here; no maker App is in use`,
		`Found the App <span class="cs-mono">901</span> installed`)
}

func TestMakerKey_FromGitHubOnlyForTheKeyTheAppMadeHereCameWith(t *testing.T) {
	entry := func(action, fp string) map[string]any {
		return map[string]any{"at": "2026-12-29T14:03:00Z", "action": action, "by": keyLogin, "app": "901", "slug": "my-org-maker", "fingerprint": fp, "ok": true}
	}
	for _, tc := range []struct {
		name string
		edit func(m map[string]any)
		want string
	}{
		{"made here, the key set a moment apart", func(m map[string]any) { madeHere(m); m["key_set_at"] = "2026-12-29T14:03:01Z" },
			"From GitHub, when the App was made here, "},
		{"made here, before the changes kept", func(m map[string]any) { madeHere(m); m["history"] = []any{} },
			"From GitHub, when the App was made here, "},
		{"a key pasted since", func(m map[string]any) {
			madeHere(m)
			m["fingerprint"], m["key_set_at"] = keyFpOld, "2026-12-29T15:00:00Z"
			m["history"] = []map[string]any{entry("replace", keyFpOld), entry("app-created", keyFpNew)}
		}, "Pasted here, "},
		{"the App's own key, a newer change about another", func(m map[string]any) {
			madeHere(m)
			m["key_set_at"] = "2026-12-29T14:03:01Z"
			m["history"] = []map[string]any{entry("replace", keyFpOld), entry("app-created", keyFpNew)}
		}, "From GitHub, when the App was made here, "},
		{"no times and no changes", func(m map[string]any) {
			madeHere(m)
			m["key_set_at"], m["app_created_at"], m["history"] = "", "", []any{}
		}, "Pasted here"},
		{"a key pasted for the deploy's App", func(m map[string]any) {
			deployAppInUse(m)
			pastedInUse(m)
			m["history"] = []map[string]any{entry("app-created", keyFpNew)}
		}, "Pasted here, "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var m coder.MakerStatus
			if err := json.Unmarshal([]byte(makerStatus090(tc.edit)), &m); err != nil {
				t.Fatal(err)
			}
			if k := setupKeyOf(&m, keyLogin, true); !strings.HasPrefix(k.InUse, tc.want) {
				t.Fatalf("in use: %q", k.InUse)
			}
		})
	}
}
