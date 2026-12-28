package main

// The maker key on the coding setup page (docs/coding-agent.md, "The
// maker key"; scheff-coder 0.8.0). The signed-in operator pastes a key;
// Check this key has the service prove it with GitHub before anything
// changes; Use this key sends the fingerprint the check showed, and the
// cards are drawn again from the service's new state. Go back to the
// deploy's key asks GitHub about that key first. The pasted text goes
// to the service and nowhere else: never back to the page, never into a
// log. Without the sign-in, with a service that takes no keys, or with
// key writes off there, the page offers no form and the routes refuse.

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/scheff-of-staff/scheff-of-staff/spa/coder"
	"github.com/scheff-of-staff/scheff-of-staff/spa/signin"
)

const (
	keyLogin    = "op@example.com"
	keyFpNew    = "SHA256:bmV3LWtleS1mb3ItdGVzdHMtb25seS0wMDAwMDAwMDA="
	keyFpDeploy = "SHA256:ZGVwbG95LWtleS1mb3ItdGVzdHMtb25seS0wMDAwMDA="
	keyFpOld    = "SHA256:b2xkLWtleS1mb3ItdGVzdHMtb25seS0wMDAwMDAwMDA="
	// The dashboard never reads a pasted key, so the tests' paste is
	// plain text: what matters is where it goes.
	keyPaste = "pasted key text for tests"
)

// gateOn is the tailnet sign-in, with loopback standing in for Serve's
// path: the tests' requests go from 127.0.0.1 to 127.0.0.1, as Serve's
// come from the front network's gateway to the dashboard's address.
var gateOn = signin.Config{Mode: signin.ModeTailnet, Login: keyLogin, Proxy: "127.0.0.1", Network: "127.0.0.0/8"}

// makerStatus080 is scheff-coder 0.8.0's GET /maker with the deploy's
// key in use and key writes on; edit changes it.
func makerStatus080(edit func(m map[string]any)) string {
	m := map[string]any{"on": true, "app_id": "7", "installation_id": "77", "owner": "my-org", "key": "set", "created": 1,
		"key_writes": "on", "key_source": "deploy", "fingerprint": keyFpDeploy, "key_set_at": "", "key_set_by": "",
		"deploy_fingerprint": keyFpDeploy, "previous_fingerprint": "", "key_problem": "", "history": []any{}}
	if edit != nil {
		edit(m)
	}
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// pastedInUse is the status once the pasted key is in use.
func pastedInUse(m map[string]any) {
	m["key_source"], m["fingerprint"], m["key_set_at"], m["key_set_by"] = "dashboard", keyFpNew, "2026-12-27T14:03:00Z", keyLogin
}

// keyHubCall is one request the fake service took on /maker/key.
type keyHubCall struct {
	Method, Token, Operator string
	Body                    map[string]any
}

// fakeKeys plays scheff-coder 0.8.0's /maker/key in front of the maker
// fake: it records each call and answers code with reply (0 is 404, a
// service older than 0.8.0). A change it takes (200, not a dry run)
// turns GET /maker's answer into after, when after is set.
type fakeKeys struct {
	*fakeMaker
	kmu   sync.Mutex
	code  int
	reply string
	after string
	calls []keyHubCall
}

func keysFake(status string) *fakeKeys {
	return &fakeKeys{fakeMaker: withMaker(status, 200, makerAgrees)}
}

func (f *fakeKeys) handler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/maker/key" {
		f.fakeMaker.handler(w, r)
		return
	}
	c := keyHubCall{Method: r.Method, Token: r.Header.Get("X-Coder-Token"), Operator: r.Header.Get("X-Coder-Operator")}
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &c.Body)
	f.kmu.Lock()
	f.calls = append(f.calls, c)
	code, reply, after := f.code, f.reply, f.after
	f.kmu.Unlock()
	if code == 0 {
		w.WriteHeader(404)
		return
	}
	if code == 200 && c.Body["dry_run"] != true && after != "" {
		f.setStatus(after)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, reply)
}

func (f *fakeKeys) answer(code int, reply string) {
	f.kmu.Lock()
	f.code, f.reply = code, reply
	f.kmu.Unlock()
}

// thenStatus is GET /maker's answer once a change is taken.
func (f *fakeKeys) thenStatus(s string) {
	f.kmu.Lock()
	f.after = s
	f.kmu.Unlock()
}

func (f *fakeKeys) keyCalls() []keyHubCall {
	f.kmu.Lock()
	defer f.kmu.Unlock()
	return append([]keyHubCall(nil), f.calls...)
}

func (f *fakeMaker) setStatus(s string) {
	f.mmu.Lock()
	f.status = s
	f.mmu.Unlock()
}

func (f *fakeMaker) setCheck(code int, reply string) {
	f.mmu.Lock()
	f.checkCode, f.check = code, reply
	f.mmu.Unlock()
}

// keysServer is the dashboard as the server runs it, behind its sign-in
// gate, over the fake service.
func keysServer(t *testing.T, f *fakeKeys, sign signin.Config) *httptest.Server {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "04_Projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := newApp(root, "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	cs := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(cs.Close)
	a.coder = coder.New(cs.URL, "dash-tok")
	gate, err := signin.New(sign, a.refuse)
	if err != nil {
		t.Fatal(err)
	}
	gate.Logf = func(string, ...any) {}
	srv := httptest.NewServer(a.handler(gate))
	t.Cleanup(srv.Close)
	return srv
}

// asOperator sends a request as the page would, signed in as login
// (none when empty), with extra headers.
func asOperator(t *testing.T, method, u string, form url.Values, login string, extra http.Header) (*http.Response, string) {
	t.Helper()
	var rd io.Reader
	if form != nil {
		rd = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, u, rd)
	if err != nil {
		t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
	}
	if login != "" {
		req.Header.Set("Tailscale-User-Login", login)
	}
	for k, vs := range extra {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func operatorPage(t *testing.T, u string) string {
	t.Helper()
	resp, page := asOperator(t, http.MethodGet, u, nil, keyLogin, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d", u, resp.StatusCode)
	}
	return page
}

// lockedBuffer collects the dashboard's log lines; the server writes
// them from its own goroutines.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// dashboardLog collects what the dashboard logs until the test ends.
func dashboardLog(t *testing.T) *lockedBuffer {
	t.Helper()
	buf := &lockedBuffer{}
	prev := log.Writer()
	log.SetOutput(buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return buf
}

func keyStep(step string, kv ...string) url.Values {
	v := url.Values{"step": {step}}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return v
}

func errorJSON(reason string) string {
	b, _ := json.Marshal(map[string]string{"error": reason})
	return string(b)
}

const keyChecked = `{"ok":true,"changed":false,"dry_run":true,"in_use":"` + keyFpDeploy + `","previous":"","fingerprint":"` + keyFpNew + `",
"app":{"id":7,"slug":"my-org-maker","name":"my-org maker","owner":"my-org","url":"https://github.com/apps/my-org-maker",
"settings_url":"https://github.com/organizations/my-org/settings/apps/my-org-maker"}}`

const keyUsed = `{"ok":true,"changed":true,"dry_run":false,"in_use":"` + keyFpNew + `","previous":"` + keyFpDeploy + `","fingerprint":"` + keyFpNew + `",
"app":{"id":7,"slug":"my-org-maker","name":"my-org maker","owner":"my-org"}}`

func TestMakerKey_TheSignedInOperatorGetsTheForm(t *testing.T) {
	srv := keysServer(t, keysFake(makerStatus080(nil)), gateOn)
	page := operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `<div id="cs-cards">`, `<h2>The key</h2>`,
		`<dt>In use</dt><dd>The deploy&#39;s, from the server&#39;s secrets store.</dd>`,
		`<dt>Fingerprint</dt><dd><span class="cs-mono">`+keyFpDeploy+`</span></dd>`,
		// A plain POST if htmx never loads: the key never goes into a URL.
		`method="post" action="/api/coding/maker-key"`, `hx-post="/api/coding/maker-key" hx-target="#maker-key-result"`,
		`<input type="hidden" name="step" value="check">`,
		`<textarea id="maker-key-pem" name="pem"`, `autocomplete="off"`, `autocapitalize="off"`, `spellcheck="false"`,
		`>Check this key</button>`, `<div id="maker-key-result" class="setup-result" aria-live="polite"></div>`,
		// The secrets store stays the other way in.
		`make secrets-set NAME=CODER_MAKER_APP_KEY`)
	for _, never := range []string{"BEGIN", "Go back to the deploy", "it changes nothing", "<h3>Changes</h3>"} {
		if strings.Contains(page, never) {
			t.Errorf("the page has %q", never)
		}
	}
}

func TestMakerKey_NoFormWithoutTheSignIn(t *testing.T) {
	f := keysFake(makerStatus080(nil))
	f.answer(200, keyChecked)
	srv := keysServer(t, f, signin.Config{Mode: signin.ModeOff})
	page := pageBody(t, srv.URL+"/coding/setup")
	mustContain(t, page, `<h2>The key</h2>`, `Pasting a key here needs the dashboard&#39;s sign-in`, `make secrets-set NAME=CODER_MAKER_APP_KEY`)
	if strings.Contains(page, "<textarea") || strings.Contains(page, `name="pem"`) {
		t.Fatal("the form is offered with the sign-in off")
	}
	// The routes refuse too, whoever the request says sent it.
	for _, tc := range []struct {
		path string
		form url.Values
	}{
		{"/api/coding/maker-key", keyStep("check", "pem", keyPaste)},
		{"/api/coding/maker-key", keyStep("use", "pem", keyPaste, "confirm", keyFpNew)},
		{"/api/coding/maker-key/remove", keyStep("check")},
		{"/api/coding/maker-key/remove", keyStep("go", "confirm", keyFpNew)},
	} {
		_, frag := asOperator(t, http.MethodPost, srv.URL+tc.path, tc.form, keyLogin, http.Header{"X-Coder-Operator": {keyLogin}})
		mustContain(t, frag, `class="form-result err"`, `needs the dashboard&#39;s sign-in`)
	}
	if calls := f.keyCalls(); len(calls) != 0 || f.checks() != 0 {
		t.Fatalf("the service was asked: %+v, %d checks", calls, f.checks())
	}
}

func TestMakerKey_ALoginThatCantTravelGetsNoForm(t *testing.T) {
	// The login goes to the service in a header: plain ASCII only.
	f := keysFake(makerStatus080(nil))
	f.answer(200, keyChecked)
	sign := gateOn
	sign.Login = "opé@example.com"
	srv := keysServer(t, f, sign)
	const sent = "=?utf-8?q?op=C3=A9=40example.com?="
	resp, page := asOperator(t, http.MethodGet, srv.URL+"/coding/setup", nil, sent, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the operator was turned away: %d", resp.StatusCode)
	}
	mustContain(t, page, `plain ASCII`)
	if strings.Contains(page, "<textarea") {
		t.Fatal("the form is offered to a login that can't travel")
	}
	_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key", keyStep("check", "pem", keyPaste), sent, nil)
	mustContain(t, frag, `class="form-result err"`, `plain ASCII`)
	if calls := f.keyCalls(); len(calls) != 0 {
		t.Fatalf("the service was asked: %+v", calls)
	}
}

func TestMakerKey_NoFormWhenTheServiceTakesNoKeys(t *testing.T) {
	// 0.8.0 with key writes off: the reason, and the secrets store's way.
	f := keysFake(makerStatus080(func(m map[string]any) {
		m["key_writes"] = "off: CODER_MAKER_KEY_SEAL is not set (the deploy generates it)"
	}))
	srv := keysServer(t, f, gateOn)
	page := operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `Pasting a key here is off: CODER_MAKER_KEY_SEAL is not set (the deploy generates it).`,
		`make secrets-set NAME=CODER_MAKER_APP_KEY`, `<dt>Fingerprint</dt><dd><span class="cs-mono">`+keyFpDeploy+`</span></dd>`)
	if strings.Contains(page, "<textarea") {
		t.Fatal("the form is offered while the service keeps no key")
	}
	// A service older than 0.8.0: the key card as before, and the route
	// says what it needs.
	f = keysFake(makerOn)
	srv = keysServer(t, f, gateOn)
	page = operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `Set, in the server&#39;s secrets store. Its value is never shown here.`, `make secrets-set NAME=CODER_MAKER_APP_KEY`)
	if strings.Contains(page, "<textarea") || strings.Contains(page, "<dt>Fingerprint</dt>") {
		t.Fatal("an older service, yet the page offers the form or a fingerprint")
	}
	_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key", keyStep("check", "pem", keyPaste), keyLogin, nil)
	mustContain(t, frag, `class="form-result err"`, `needs scheff-coder 0.8.0 or later`)
}

func TestMakerKey_CheckShowsGitHubsWordAndAsksToConfirm(t *testing.T) {
	f := keysFake(makerStatus080(nil))
	f.answer(200, keyChecked)
	srv := keysServer(t, f, gateOn)
	logs := dashboardLog(t)
	// A browser can't name the operator: the sign-in does.
	resp, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key", keyStep("check", "pem", keyPaste), keyLogin,
		http.Header{"X-Coder-Operator": {"someone-else"}})
	if resp.StatusCode != 200 || resp.Header.Get("HX-Retarget") != "" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%d, retarget %q, cache %q", resp.StatusCode, resp.Header.Get("HX-Retarget"), resp.Header.Get("Cache-Control"))
	}
	calls := f.keyCalls()
	if len(calls) != 1 {
		t.Fatalf("calls %+v", calls)
	}
	c := calls[0]
	if c.Method != "POST" || c.Token != "dash-tok" || c.Operator != keyLogin || c.Body["pem"] != keyPaste || c.Body["dry_run"] != true || c.Body["confirm"] != nil {
		t.Fatalf("the service was sent %+v", c)
	}
	mustContain(t, frag, `class="cs-check ok"`, `GitHub says this key is the maker App&#39;s.`,
		`<a href="https://github.com/apps/my-org-maker" target="_blank" rel="noopener">my-org maker</a> <span class="cs-mono">my-org-maker</span>, owned by my-org`,
		`<dt>This key</dt><dd><span class="cs-mono">`+keyFpNew+`</span></dd>`,
		`<dt>It replaces</dt><dd><span class="cs-mono">`+keyFpDeploy+`</span>`,
		`<a href="https://github.com/organizations/my-org/settings/apps/my-org-maker" target="_blank" rel="noopener">`,
		`method="post" action="/api/coding/maker-key"`, `hx-include="#maker-key-pem"`,
		`<input type="hidden" name="step" value="use">`, `<input type="hidden" name="confirm" value="`+keyFpNew+`">`,
		`>Use this key</button>`)
	if strings.Contains(frag, keyPaste) || strings.Contains(logs.String(), keyPaste) {
		t.Fatal("the pasted text came back to the page or went into the log")
	}
}

func TestMakerKey_UseChangesTheKeyAndRedrawsTheCards(t *testing.T) {
	f := keysFake(makerStatus080(nil))
	f.answer(200, keyUsed)
	f.thenStatus(makerStatus080(func(m map[string]any) {
		pastedInUse(m)
		m["history"] = []map[string]any{{"at": "2026-12-27T14:03:00Z", "action": "replace", "by": keyLogin, "app": "7",
			"fingerprint": keyFpNew, "previous": keyFpDeploy, "ok": true}}
	}))
	srv := keysServer(t, f, gateOn)
	logs := dashboardLog(t)
	resp, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key", keyStep("use", "pem", keyPaste, "confirm", keyFpNew), keyLogin, nil)
	calls := f.keyCalls()
	if len(calls) != 1 || calls[0].Method != "POST" || calls[0].Operator != keyLogin || calls[0].Body["pem"] != keyPaste ||
		calls[0].Body["confirm"] != keyFpNew || calls[0].Body["dry_run"] == true {
		t.Fatalf("the service was sent %+v", calls)
	}
	// The cards are drawn again from the service's new state, and the
	// page scrolls to what happened.
	if resp.Header.Get("HX-Retarget") != "#cs-cards" || resp.Header.Get("HX-Reselect") != "#cs-cards" ||
		resp.Header.Get("HX-Reswap") != "outerHTML show:#maker-key-done:top" {
		t.Fatalf("retarget %q, reselect %q, reswap %q", resp.Header.Get("HX-Retarget"), resp.Header.Get("HX-Reselect"), resp.Header.Get("HX-Reswap"))
	}
	mustContain(t, frag, `<div id="cs-cards">`, `<div id="maker-key-done" class="cs-check ok" role="status">`,
		`In use: new projects sign in with this key now.`,
		`The key it replaced (`+keyFpDeploy+`) still works on GitHub until you delete it`,
		`<dt>In use</dt><dd>Pasted here, `, ` by op@example.com.</dd>`,
		`<dt>Fingerprint</dt><dd><span class="cs-mono">`+keyFpNew+`</span></dd>`,
		`<dt>The deploy&#39;s key</dt><dd><span class="cs-mono">`+keyFpDeploy+`</span>`,
		`>Go back to the deploy&#39;s key…</button>`, `<h3>Changes</h3>`,
		`Set from this page; the key card below says which. Its value is never shown here.`,
		// The form is back, empty: the key has left the page.
		`<textarea id="maker-key-pem" name="pem"`)
	if strings.Contains(frag, keyPaste) || strings.Contains(logs.String(), keyPaste) {
		t.Fatal("the pasted text came back to the page or went into the log")
	}
}

func TestMakerKey_RefusalsLandUnderTheFormInTheServicesWords(t *testing.T) {
	for _, tc := range []struct {
		code   int
		reason string
		want   string
	}{
		{422, "GitHub didn't accept this key for App 7: it isn't one of that App's keys, or it was deleted on the App's page",
			`GitHub didn&#39;t accept this key for App 7: it isn&#39;t one of that App&#39;s keys, or it was deleted on the App&#39;s page.`},
		{409, "confirm with the fingerprint the check showed: this key is " + keyFpOld, `Confirm with the fingerprint the check showed: this key is ` + keyFpOld},
		{429, "too many key requests: at most 10 an hour; try again in 12 min", `Too many key requests: at most 10 an hour; try again in 12 min.`},
		{400, "that isn't a private key as GitHub makes them (no PEM block)", `That isn&#39;t a private key as GitHub makes them (no PEM block)`},
		{502, "couldn't ask GitHub about this key: timeout", `Couldn&#39;t ask GitHub about this key: timeout.`},
		{503, "key changes are off: CODER_MAKER_KEY_SEAL is not set (the deploy generates it)", `Key changes are off: CODER_MAKER_KEY_SEAL is not set`},
		{500, "the key couldn't be kept: storing the key: disk full", `The key couldn&#39;t be kept: storing the key: disk full.`},
	} {
		f := keysFake(makerStatus080(nil))
		f.answer(tc.code, errorJSON(tc.reason))
		srv := keysServer(t, f, gateOn)
		for _, form := range []url.Values{keyStep("check", "pem", keyPaste), keyStep("use", "pem", keyPaste, "confirm", keyFpNew)} {
			resp, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key", form, keyLogin, nil)
			if resp.Header.Get("HX-Retarget") != "" {
				t.Errorf("%d on %s: the cards would be redrawn", tc.code, form.Get("step"))
			}
			mustContain(t, frag, `class="form-result err"`, tc.want)
			if strings.Contains(frag, keyPaste) {
				t.Errorf("%d on %s: the pasted text came back", tc.code, form.Get("step"))
			}
		}
	}
}

func TestMakerKey_NothingWorthSendingIsRefusedHere(t *testing.T) {
	f := keysFake(makerStatus080(func(m map[string]any) { pastedInUse(m) }))
	f.answer(200, keyChecked)
	srv := keysServer(t, f, gateOn)
	for _, tc := range []struct {
		name, path string
		form       url.Values
		want       string
	}{
		{"nothing pasted", "/api/coding/maker-key", keyStep("check", "pem", "  \n "), `Paste the key file&#39;s text first.`},
		{"use without a check", "/api/coding/maker-key", keyStep("use", "pem", keyPaste), `Check the key first`},
		{"use with nothing pasted", "/api/coding/maker-key", keyStep("use", "pem", "", "confirm", keyFpNew), `Paste the key file&#39;s text first.`},
		{"no step", "/api/coding/maker-key", url.Values{"pem": {keyPaste}}, `That isn&#39;t a step this page takes.`},
		{"more than a key", "/api/coding/maker-key", keyStep("check", "pem", strings.Repeat("A", 20<<10)), `more than a key file holds`},
		{"going back without the check", "/api/coding/maker-key/remove", keyStep("go"), `Ask about the deploy&#39;s key first`},
		{"no step to go back", "/api/coding/maker-key/remove", url.Values{}, `That isn&#39;t a step this page takes.`},
	} {
		_, frag := asOperator(t, http.MethodPost, srv.URL+tc.path, tc.form, keyLogin, nil)
		if !strings.Contains(frag, `class="form-result err"`) || !strings.Contains(frag, tc.want) {
			t.Errorf("%s: %s", tc.name, frag)
		}
	}
	if calls := f.keyCalls(); len(calls) != 0 || f.checks() != 0 {
		t.Fatalf("the service was asked: %+v, %d checks", calls, f.checks())
	}
}

func TestMakerKey_GoBackAsksGitHubAboutTheDeploysKeyFirst(t *testing.T) {
	deployHeld := func(accepted bool) string {
		return `"held":[{"role":"deploy","fingerprint":"` + keyFpDeploy + `","accepted":` + strconv.FormatBool(accepted) + `,"dropped":false}],`
	}
	for _, tc := range []struct {
		name       string
		edit       func(m map[string]any)
		held       string
		head, butt string
	}{
		{"the deploy's key works", nil, deployHeld(true), `GitHub still takes the deploy&#39;s key.`, `>Go back to the deploy&#39;s key</button>`},
		{"GitHub refuses it", nil, deployHeld(false), `GitHub refuses the deploy&#39;s key.`, `>Go back anyway</button>`},
		{"no deploy key", func(m map[string]any) { m["deploy_fingerprint"] = "" }, `"held":[],`, `The deploy has no key of its own.`, `>Go back anyway</button>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := keysFake(makerStatus080(func(m map[string]any) {
				pastedInUse(m)
				if tc.edit != nil {
					tc.edit(m)
				}
			}))
			f.setCheck(200, strings.Replace(makerAgrees, `"notes":`, tc.held+`"notes":`, 1))
			srv := keysServer(t, f, gateOn)
			resp, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key/remove", keyStep("check"), keyLogin, nil)
			if resp.Header.Get("HX-Retarget") != "" || f.checks() != 1 || len(f.keyCalls()) != 0 {
				t.Fatalf("retarget %q, %d checks, calls %+v", resp.Header.Get("HX-Retarget"), f.checks(), f.keyCalls())
			}
			mustContain(t, frag, tc.head, tc.butt, `method="post" action="/api/coding/maker-key/remove"`,
				`<input type="hidden" name="step" value="go">`, `<input type="hidden" name="confirm" value="`+keyFpNew+`">`)
		})
	}

	// GitHub refusing the key in use doesn't block the way back: the
	// held keys come with the refusal.
	f := keysFake(makerStatus080(pastedInUse))
	f.setCheck(502, `{"ok":false,"error":"GitHub didn't accept the maker App's key: github: GET /app answered 401",`+
		`"held":[{"role":"deploy","fingerprint":"`+keyFpDeploy+`","accepted":true,"dropped":false}]}`)
	srv := keysServer(t, f, gateOn)
	_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key/remove", keyStep("check"), keyLogin, nil)
	mustContain(t, frag, `GitHub still takes the deploy&#39;s key.`, `>Go back to the deploy&#39;s key</button>`)

	// Going back: a DELETE with the fingerprint shown, then the cards
	// drawn again.
	f.answer(200, `{"ok":true,"changed":true,"dry_run":false,"in_use":"`+keyFpDeploy+`","previous":"`+keyFpNew+`"}`)
	f.thenStatus(makerStatus080(func(m map[string]any) {
		m["history"] = []map[string]any{{"at": "2026-12-27T14:10:00Z", "action": "remove", "by": keyLogin, "app": "7",
			"fingerprint": keyFpDeploy, "previous": keyFpNew, "ok": true}}
	}))
	resp, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key/remove", keyStep("go", "confirm", keyFpNew), keyLogin, nil)
	calls := f.keyCalls()
	if len(calls) != 1 || calls[0].Method != "DELETE" || calls[0].Operator != keyLogin || calls[0].Body["confirm"] != keyFpNew {
		t.Fatalf("the service was sent %+v", calls)
	}
	if resp.Header.Get("HX-Retarget") != "#cs-cards" || resp.Header.Get("HX-Reswap") != "outerHTML show:#maker-key-done:top" {
		t.Fatalf("retarget %q, reswap %q", resp.Header.Get("HX-Retarget"), resp.Header.Get("HX-Reswap"))
	}
	mustContain(t, frag, `<div id="maker-key-done" class="cs-check ok" role="status">`, `Back on the deploy&#39;s key.`,
		`The key pasted here (`+keyFpNew+`) still works on GitHub until you delete it`,
		`<dt>In use</dt><dd>The deploy&#39;s, from the server&#39;s secrets store.</dd>`)
	if strings.Contains(frag, `>Go back to the deploy&#39;s key…</button>`) {
		t.Fatal("going back is still offered with the deploy's key in use")
	}

	// Nothing to go back from: the deploy's key is in use, so GitHub
	// isn't asked.
	f = keysFake(makerStatus080(nil))
	srv = keysServer(t, f, gateOn)
	_, frag = asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key/remove", keyStep("check"), keyLogin, nil)
	mustContain(t, frag, `class="form-result err"`, `nothing to go back from`)
	if f.checks() != 0 {
		t.Fatalf("GitHub was asked %d times", f.checks())
	}
}

func TestMakerKey_ThePageShowsTheChangesAndWhatWasSetAside(t *testing.T) {
	f := keysFake(makerStatus080(func(m map[string]any) {
		m["key_problem"] = "the key set from the dashboard doesn't open with this CODER_MAKER_KEY_SEAL (was it changed?); the deploy's key is in use"
		m["history"] = []map[string]any{
			{"at": "2026-12-27T15:00:00Z", "action": "previous-revoked", "app": "7", "fingerprint": keyFpOld, "ok": true},
			{"at": "2026-12-27T14:10:00Z", "action": "remove", "by": keyLogin, "app": "7", "fingerprint": keyFpDeploy, "previous": keyFpNew, "ok": true},
			{"at": "2026-12-27T14:03:00Z", "action": "replace", "by": keyLogin, "app": "7", "fingerprint": keyFpNew, "previous": keyFpDeploy, "ok": true},
			{"at": "2026-12-27T13:50:00Z", "action": "refused", "by": keyLogin, "app": "7", "fingerprint": keyFpOld, "ok": false,
				"reason": "GitHub says this key is App 8's, not App 7's"},
		}
	}))
	srv := keysServer(t, f, gateOn)
	page := operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `<span class="cs-off">Set aside</span>: The key set from the dashboard doesn&#39;t open with this CODER_MAKER_KEY_SEAL (was it changed?); the deploy&#39;s key is in use.`,
		`<h3>Changes</h3>`,
		`GitHub refuses the replaced key <span class="cs-mono">SHA256:b2xkLWtl…</span>; the service let go of its copy`,
		`Went back to the deploy&#39;s key <span class="cs-mono">SHA256:ZGVwbG95…</span>`,
		`Replaced <span class="cs-mono">SHA256:ZGVwbG95…</span> with <span class="cs-mono">SHA256:bmV3LWtl…</span>`,
		`Refused <span class="cs-mono">SHA256:b2xkLWtl…</span>: GitHub says this key is App 8&#39;s, not App 7&#39;s.`,
		` · op@example.com</li>`)

	// The key it replaced, while the service still holds it.
	f = keysFake(makerStatus080(func(m map[string]any) { pastedInUse(m); m["previous_fingerprint"] = keyFpOld }))
	srv = keysServer(t, f, gateOn)
	page = operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `<dt>The one it replaced</dt><dd><span class="cs-mono">`+keyFpOld+`</span>, kept until GitHub refuses it`)

	// No key at all: new projects wait for one.
	f = keysFake(makerStatus080(func(m map[string]any) {
		m["on"], m["key"], m["off"] = false, "", "the maker App has no key: paste one on the dashboard's Coding setup page, or set CODER_MAKER_APP_KEY"
		m["key_source"], m["fingerprint"], m["deploy_fingerprint"] = "", "", ""
	}))
	srv = keysServer(t, f, gateOn)
	page = operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `<dt>In use</dt><dd>None: new projects wait for a key, pasted here or set in the secrets store.</dd>`, `<textarea id="maker-key-pem"`)
}

func TestMakerCheck_SaysWhatGitHubThinksOfTheKeysHeld(t *testing.T) {
	held := `"held":[{"role":"previous","fingerprint":"` + keyFpOld + `","accepted":false,"dropped":true},` +
		`{"role":"deploy","fingerprint":"` + keyFpDeploy + `","accepted":true,"dropped":false}],`
	f := keysFake(makerStatus080(pastedInUse))
	f.setCheck(200, strings.Replace(makerAgrees, `"notes":`, held+`"notes":`, 1))
	srv := keysServer(t, f, gateOn)
	_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-check", url.Values{}, keyLogin, nil)
	mustContain(t, frag, `class="cs-check ok"`, `<ul class="cs-notes cs-held">`,
		`GitHub refuses the key it replaced (`+keyFpOld+`); the service has let go of its copy.`,
		`The deploy&#39;s key (`+keyFpDeploy+`) still works on GitHub, if you go back to it.`)

	held = `"held":[{"role":"previous","fingerprint":"` + keyFpOld + `","accepted":true,"dropped":false},` +
		`{"role":"deploy","fingerprint":"` + keyFpDeploy + `","accepted":false,"dropped":false},` +
		`{"role":"previous","fingerprint":"` + keyFpOld + `","accepted":false,"dropped":false,"error":"github: GET /app: timeout"}],`
	f.setCheck(200, strings.Replace(makerAgrees, `"notes":`, held+`"notes":`, 1))
	_, frag = asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-check", url.Values{}, keyLogin, nil)
	mustContain(t, frag, `The key it replaced (`+keyFpOld+`) still works on GitHub: delete it on the App&#39;s settings page.`,
		`GitHub refuses the deploy&#39;s key (`+keyFpDeploy+`): going back to it would stop new projects.`,
		`The key it replaced (`+keyFpOld+`) couldn&#39;t be checked: github: GET /app: timeout.`)

	// GitHub refusing the key in use: what it thinks of the others comes
	// with the refusal.
	f.setCheck(502, `{"ok":false,"error":"GitHub didn't accept the maker App's key: github: GET /app answered 401",`+
		`"held":[{"role":"deploy","fingerprint":"`+keyFpDeploy+`","accepted":true,"dropped":false}]}`)
	_, frag = asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-check", url.Values{}, keyLogin, nil)
	mustContain(t, frag, `class="cs-check bad"`, `The deploy&#39;s key (`+keyFpDeploy+`) still works on GitHub, if you go back to it.`)
}

func TestMakerKey_RefusesCrossSiteRequests(t *testing.T) {
	f := keysFake(makerStatus080(pastedInUse))
	f.answer(200, keyUsed)
	srv := keysServer(t, f, gateOn)
	for _, tc := range []struct {
		path string
		form url.Values
	}{
		{"/api/coding/maker-key", keyStep("use", "pem", keyPaste, "confirm", keyFpNew)},
		{"/api/coding/maker-key/remove", keyStep("go", "confirm", keyFpNew)},
	} {
		resp, _ := asOperator(t, http.MethodPost, srv.URL+tc.path, tc.form, keyLogin,
			http.Header{"Sec-Fetch-Site": {"cross-site"}, "Origin": {"https://evil.example"}})
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s from another site: %d", tc.path, resp.StatusCode)
		}
	}
	if calls := f.keyCalls(); len(calls) != 0 {
		t.Fatalf("the service was asked: %+v", calls)
	}
}
