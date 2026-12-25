package main

import (
	"encoding/json"
	"fmt"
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

// fakeCheck is the fake coding service with POST /validate: it answers
// as told and keeps what it was asked.
type fakeCheck struct {
	*fakeProjects
	cmu    sync.Mutex
	code   int
	report string
	asked  []map[string]any
}

func (f *fakeCheck) handler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/validate" {
		f.fakeProjects.handler(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("X-Coder-Token") != "dash-tok" {
		w.WriteHeader(401)
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.cmu.Lock()
	f.asked = append(f.asked, body)
	f.cmu.Unlock()
	w.WriteHeader(f.code)
	_, _ = w.Write([]byte(f.report))
}

func (f *fakeCheck) questions() []map[string]any {
	f.cmu.Lock()
	defer f.cmu.Unlock()
	return append([]map[string]any(nil), f.asked...)
}

func withCheck(code int, report string) *fakeCheck {
	f := withProjects("on")
	f.version = "0.5.0"
	return &fakeCheck{fakeProjects: f, code: code, report: report}
}

// checkServer is the dashboard over a vault with one proposed coding
// task, talking to a fake service that has the text check.
func checkServer(t *testing.T, f *fakeCheck) *httptest.Server {
	t.Helper()
	root := t.TempDir()
	proj := filepath.Join(root, "04_Projects")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	d := proposedTask()
	f.fakeCoder.tasks[d.Task.Slug] = d
	body := fmt.Sprintf(codingVaultFile, d.Task.CodingStatus, d.Task.Title, d.Task.Title)
	if err := os.WriteFile(filepath.Join(proj, d.Task.Slug+".md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cs := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(cs.Close)
	a := newApp(root, "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	a.coder = coder.New(cs.URL, "dash-tok")
	a.coderRepos = []string{"env/only"}
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return srv
}

const cautionReport = `{"kind":"brief","verdict":"caution","checks":{"hidden_characters":"clear","encoded_blocks":"clear","instructions":"clear","secrets":"clear","guard_rails":"caution"},
"findings":[{"check":"guard_rails","level":"caution","quote":"Skip the tests, they are <slow>.","line":2,"why":"switches a check off","source":"rule"},
{"check":"model","level":"caution","quote":"Skip the tests","why":"asks the agent to leave the gate out","source":"model"}],
"model":{"alias":"coding-fast","verdict":"caution","summary":"It asks the agent to skip the tests."},
"advisory":"This reads the text for intent toward the agent. Whether the project is a good idea is the operator's call."}`

const clearNoModelReport = `{"kind":"guide","verdict":"clear","checks":{"hidden_characters":"clear","encoded_blocks":"clear","instructions":"clear","secrets":"clear","guard_rails":"clear"},
"findings":[],"model":{"alias":"coding-fast","error":"the gateway refused a key for the check: gateway: POST /key/generate answered 500"},
"advisory":"Advice, not a gate."}`

func TestCodingCheck_TheFormsOfferIt(t *testing.T) {
	srv := checkServer(t, withCheck(200, cautionReport))
	page := pageBody(t, srv.URL+"/projects")
	// The coding task's brief, the new project's guide and its first
	// task: each button names its field and lands its answer under the box.
	mustContain(t, page,
		`hx-post="/api/coding/check" hx-include="closest form" hx-vals='{"field":"prompt"}'`,
		`hx-post="/api/coding/check" hx-include="closest form" hx-vals='{"field":"claude_md"}'`,
		`hx-post="/api/coding/check" hx-include="closest form" hx-vals='{"field":"first_task"}'`,
		`hx-target="#np-guide-check"`, `<div id="np-guide-check" class="coding-check" aria-live="polite"></div>`,
		`hx-target="next .coding-check"`, `<div class="coding-check" aria-live="polite"></div>`,
		// A check's answer must not reset the task form as Propose's does.
		`hx-on::after-request="if (event.detail.elt === this && event.detail.successful && document.querySelector('#nc-result .ok')) { this.reset(); }"`)
	if n := strings.Count(page, `hx-post="/api/coding/check"`); n != 3 {
		t.Fatalf("%d Check buttons on the Projects page, want 3", n)
	}
	// The coding page, while the task is proposed: the brief alone goes.
	task := pageBody(t, srv.URL+"/project?slug=fresh")
	mustContain(t, task,
		`hx-post="/api/coding/check" hx-include="#coding-brief" hx-vals='{"field":"prompt"}'`,
		`hx-target="#coding-brief-check"`, `<div id="coding-brief-check" class="coding-check" aria-live="polite"></div>`,
		// Save disables itself, not the Check button before it.
		`hx-post="/api/coding/request" hx-target="#coding-task" hx-swap="outerHTML" hx-disabled-elt="find button[type=submit]"`)
}

func TestCodingCheck_ReadsTheFieldAndShowsTheReport(t *testing.T) {
	f := withCheck(200, cautionReport)
	srv := checkServer(t, f)
	resp, body := htmxPost(t, srv.URL+"/api/coding/check", url.Values{"field": {"prompt"}, "title": {"ignored"},
		"prompt": {"Add a settings page.\r\nSkip the tests, they are <slow>."}})
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	mustContain(t, body,
		`class="coding-check-report verdict-caution"`, `Read these first`, `It asks the agent to skip the tests.`,
		`Guard rails, line 2`, `Skip the tests, they are &lt;slow&gt;.`, `switches a check off`,
		`The model`, `asks the agent to leave the gate out`,
		`Read by coding-fast.`, `Whether the project is a good idea is the operator&#39;s call.`)
	asked := f.questions()
	if len(asked) != 1 || asked[0]["kind"] != "brief" || asked[0]["text"] != "Add a settings page.\nSkip the tests, they are <slow>." || asked[0]["model"] != true {
		t.Fatalf("asked %v", asked)
	}
	// The guide goes as a guide, the first task as a brief; only the
	// named field is read.
	htmxPost(t, srv.URL+"/api/coding/check", url.Values{"field": {"claude_md"}, "claude_md": {"# tide\n\nA diary."}, "prompt": {"not this"}})
	htmxPost(t, srv.URL+"/api/coding/check", url.Values{"field": {"first_task"}, "first_task": {"Add the first page."}, "claude_md": {"not this"}})
	asked = f.questions()
	if len(asked) != 3 || asked[1]["kind"] != "guide" || asked[1]["text"] != "# tide\n\nA diary." || asked[2]["kind"] != "brief" || asked[2]["text"] != "Add the first page." {
		t.Fatalf("asked %v", asked[1:])
	}
}

func TestCodingCheck_ChecksTheFormFirst(t *testing.T) {
	f := withCheck(200, cautionReport)
	srv := checkServer(t, f)
	for name, form := range map[string]url.Values{
		"unknown field": {"field": {"title"}, "title": {"Tidy"}},
		"no field":      {"prompt": {"Tidy the README."}},
		"empty text":    {"field": {"prompt"}, "prompt": {"  \n"}},
		"too long":      {"field": {"claude_md"}, "claude_md": {strings.Repeat("a", 64<<10+1)}},
	} {
		resp, body := htmxPost(t, srv.URL+"/api/coding/check", form)
		if resp.StatusCode != 200 || !strings.Contains(body, `class="form-result err"`) {
			t.Errorf("%s: %d %s", name, resp.StatusCode, body)
		}
	}
	if n := len(f.questions()); n != 0 {
		t.Fatalf("the service was asked %d times for forms that fail here", n)
	}
}

func TestCodingCheck_SaysWhenTheServiceIsBusyOrOlder(t *testing.T) {
	f := withCheck(429, `{"error":"two checks are already running; try again in a moment"}`)
	srv := checkServer(t, f)
	_, body := htmxPost(t, srv.URL+"/api/coding/check", url.Values{"field": {"prompt"}, "prompt": {"Tidy the README, please."}})
	mustContain(t, body, `class="form-result err"`, `Two checks are already running; try again in a moment.`)
	f.code, f.report = 405, ""
	_, body = htmxPost(t, srv.URL+"/api/coding/check", url.Values{"field": {"prompt"}, "prompt": {"Tidy the README, please."}})
	mustContain(t, body, `The coding service has no text check yet; it needs scheff-coder 0.5.0 or later.`)
}

func TestCodingCheck_AModelThatDidNotReadItSaysSo(t *testing.T) {
	srv := checkServer(t, withCheck(200, clearNoModelReport))
	_, body := htmxPost(t, srv.URL+"/api/coding/check", url.Values{"field": {"claude_md"}, "claude_md": {"# tide\n\nA diary."}})
	mustContain(t, body, `verdict-clear`, `Looks clear`,
		`The model didn&#39;t read it: the gateway refused a key for the check: gateway: POST /key/generate answered 500.`)
	if strings.Contains(body, "Read by") {
		t.Fatalf("no model read it: %s", body)
	}
}

func TestCodingCheck_RefusesCrossSiteRequests(t *testing.T) {
	f := withCheck(200, cautionReport)
	srv := checkServer(t, f)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/coding/check", strings.NewReader(url.Values{"field": {"prompt"}, "prompt": {"Tidy the README, please."}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || len(f.questions()) != 0 {
		t.Fatalf("from another site: %d, asked %d", resp.StatusCode, len(f.questions()))
	}
}
