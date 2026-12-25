package main

// C7, New project (docs/coding-agent.md, "New project"): a third kind
// under + New on the Projects page when the service offers it; the
// guide filled from the answers; Create's steps; the allowlist read
// from the service with the deploy's list standing in.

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

// fakeProjects plays scheff-coder 0.5.0's new-project routes in front
// of fakeCoder's: the allowlist, the stacks, healthz and POST /projects.
type fakeProjects struct {
	*fakeCoder
	pmu      sync.Mutex
	repos    []coder.Repo
	projects string // healthz's projects: "on", "off: …", or "" for an older service
	version  string
	code     int    // POST /projects answers this…
	reply    string // …with this body
	got      []map[string]any
}

var fakeStacks = []coder.Stack{
	{ID: "go", Label: "Go", Check: []string{"make check"}, Allow: []string{"go test", "go vet"}, Note: "Go, standard library first. `make check` runs gofmt, go vet and go test."},
	{ID: "site", Label: "Static site", Check: []string{"make check"}, Allow: []string{"node --check"}, Note: "A static site: HTML, CSS and plain JavaScript, no build step."},
}

func (f *fakeProjects) handler(w http.ResponseWriter, r *http.Request) {
	f.pmu.Lock()
	defer f.pmu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch r.Method + " " + r.URL.Path {
	case "GET /repos":
		if r.Header.Get("X-Coder-Token") != "dash-tok" {
			w.WriteHeader(401)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"repos": f.repos})
	case "GET /stacks":
		if r.Header.Get("X-Coder-Token") != "dash-tok" {
			w.WriteHeader(401)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"stacks": fakeStacks})
	case "GET /healthz":
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": f.version, "repos": len(f.repos), "projects": f.projects})
	case "POST /projects":
		if r.Header.Get("X-Coder-Token") != "dash-tok" {
			w.WriteHeader(401)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.got = append(f.got, body)
		if f.code == 201 {
			// The repository joins the allowlist, as the service's would.
			name, _ := body["name"].(string)
			f.repos = append(f.repos, coder.Repo{Name: "acme/" + name, Base: "main", Source: "created"})
		}
		w.WriteHeader(f.code)
		_, _ = w.Write([]byte(f.reply))
	default:
		f.fakeCoder.handler(w, r)
	}
}

func (f *fakeProjects) created() []map[string]any {
	f.pmu.Lock()
	defer f.pmu.Unlock()
	return append([]map[string]any(nil), f.got...)
}

const createdReply = `{"repo":"acme/tide","url":"https://github.com/acme/tide","base":"main","complete":true,"slug":"tide-first-task",
	"steps":[{"name":"reach","state":"done","note":"the coding App reaches acme"},{"name":"name","state":"done","note":"free"},
	{"name":"create","state":"done","note":"private, empty, at https://github.com/acme/tide"},{"name":"files","state":"done","note":"6 written, 0 already there"},
	{"name":"protect","state":"done","note":"main takes pull requests only, administrators included"},{"name":"list","state":"done","note":"on the allowlist, check make check"},
	{"name":"task","state":"done","note":"proposed tide-first-task; it waits for Approve"}]}`

// newProjectServer is the dashboard over a vault with one ordinary
// project, talking to a fake service that has new projects; the
// deploy's list names a repository the service doesn't, to tell the
// two apart.
func newProjectServer(t *testing.T, f *fakeProjects, research bool) *httptest.Server {
	t.Helper()
	root := t.TempDir()
	proj := filepath.Join(root, "04_Projects")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "my-piece.md"), []byte(projectFixture), 0o644); err != nil {
		t.Fatal(err)
	}
	if f.fakeCoder == nil {
		f.fakeCoder = &fakeCoder{tasks: map[string]*coder.Detail{}}
	}
	if f.version == "" {
		f.version = "0.5.0"
	}
	cs := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(cs.Close)
	a := newApp(root, "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	a.coder = coder.New(cs.URL, "dash-tok")
	a.coderRepos = []string{"env/only"}
	if research {
		a.forwarder.ResearchCreateToken = "tok"
	}
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return srv
}

func withProjects(state string) *fakeProjects {
	return &fakeProjects{fakeCoder: &fakeCoder{tasks: map[string]*coder.Detail{}}, projects: state, repos: []coder.Repo{
		{Name: "acme/alpha", Base: "main", Check: []string{"make check"}, Source: "settings"},
		{Name: "acme/made-here", Base: "main", Check: []string{"make check"}, Source: "created"},
	}}
}

func TestNewProject_IsOfferedWhenTheServiceHasIt(t *testing.T) {
	srv := newProjectServer(t, withProjects("on"), true)
	page := pageBody(t, srv.URL+"/projects")
	mustContain(t, page,
		// A third kind in the one chooser; research stays the default.
		`<input type="radio" name="new-kind" id="new-kind-research" value="research" checked>`,
		`<input type="radio" name="new-kind" id="new-kind-coding" value="coding">`,
		`<input type="radio" name="new-kind" id="new-kind-project" value="project"><label for="new-kind-project">New project</label>`,
		`details.new-item:has(#new-kind-project:checked) .new-form[data-kind="coding"]`,
		`details.new-item:has(#new-kind-research:checked) .new-form[data-kind="project"]`,
		// The form: answers that fill the guide, the guide's box, the
		// optional first task, Create.
		`<div class="new-form" data-kind="project">`,
		`hx-post="/api/coding/project"`,
		`class="np-answers" hx-post="/api/coding/project-guide" hx-trigger="input delay:400ms"`,
		`name="name" required maxlength="100" pattern="[a-z0-9][a-z0-9-]{0,99}"`,
		`<option value="go">Go</option>`, `<option value="site">Static site</option>`,
		`name="description" required maxlength="200"`, `name="for"`, `name="persona"`, `name="leave_alone"`,
		`<textarea id="np-guide" name="claude_md" maxlength="16384"`,
		`class="np-refill" hx-post="/api/coding/project-guide"`,
		`name="first_task_title"`, `name="first_task" minlength="20" maxlength="4000"`,
		`<button type="submit">Create</button>`,
		`<div id="np-result" class="np-result" aria-live="polite"></div>`,
		// The coding task form lists the service's allowlist, the created
		// repository included, not the deploy's.
		`<select name="repo" id="nc-repo" required>`,
		`<option value="acme/alpha">acme/alpha</option>`, `<option value="acme/made-here">acme/made-here</option>`,
	)
	if strings.Contains(page, "env/only") {
		t.Error("the deploy's list shows although the service answered")
	}
	// Every POST of the page is one the cross-origin check covers; the
	// guide's box is drawn empty.
	if strings.Contains(page, `hx-get="/api/coding/project`) || !strings.Contains(page, `hx-on:input="this.dataset.edited = '1'"></textarea>`) {
		t.Error("the form's wiring changed")
	}
}

func TestNewProject_SaysWhyWhenItIsOff(t *testing.T) {
	srv := newProjectServer(t, withProjects("off: the maker App is not configured"), false)
	page := pageBody(t, srv.URL+"/projects")
	mustContain(t, page,
		`<input type="radio" name="new-kind" id="new-kind-coding" value="coding" checked>`,
		`id="new-kind-project"`,
		`New projects are off: the maker App is not configured. Setting them up: docs/operations.md, &#34;New project&#34;.`,
	)
	if strings.Contains(page, `hx-post="/api/coding/project"`) {
		t.Error("the form is drawn although new projects are off")
	}
	// Create is refused the same way, without a call.
	f := withProjects("off: the maker App is not configured")
	srv = newProjectServer(t, f, false)
	_, body := htmxPost(t, srv.URL+"/api/coding/project", url.Values{"name": {"tide"}, "description": {"Tide tables."}, "stack": {"go"}})
	if !strings.Contains(body, "form-result err") || !strings.Contains(body, "New projects are off") || len(f.created()) != 0 {
		t.Fatalf("off: %s %v", body, f.created())
	}

	// An older service has no new projects; the page says which one.
	f = withProjects("")
	f.version = "0.4.1"
	page = pageBody(t, newProjectServer(t, f, false).URL+"/projects")
	mustContain(t, page, `id="new-kind-project"`, "New projects need scheff-coder 0.5.0 or later; this one is 0.4.1.")
}

func TestNewProject_HiddenAndListFromTheDeployWhenTheServiceDoesNotAnswer(t *testing.T) {
	// fakeCoder alone has no /repos and no /healthz: a service the page
	// can't ask. The coding task form falls back to SCHEFF_CODER_REPOS
	// and the New project kind isn't offered at all.
	srv, _ := codingServerRepos(t, "", []string{"env/only"})
	page := pageBody(t, srv.URL+"/projects")
	mustContain(t, page, `<option value="env/only">env/only</option>`)
	for _, gone := range []string{`id="new-kind-project"`, `<div class="new-form" data-kind="project">`, `name="new-kind"`} {
		if strings.Contains(page, gone) {
			t.Errorf("%s is on the page although the service didn't answer", gone)
		}
	}
}

func TestProjectGuide_FramesTheOperatorsWords(t *testing.T) {
	g := guideAnswers{
		Name: "tide-tables", Description: "  Tide tables for the harbour,  on a phone. ",
		For:     "Rowers and\r\nkayakers who launch at dawn.",
		Persona: "Calm. Says the time and the height, **nothing else**.\n\n## Never\n\nNo ads.",
		Stack:   &fakeStacks[0],
	}
	got := projectGuide(g)
	want := "# tide-tables\n\n" +
		"Tide tables for the harbour,  on a phone.\n\n" +
		"## Who it is for\n\nRowers and\nkayakers who launch at dawn.\n\n" +
		"## Persona\n\nCalm. Says the time and the height, **nothing else**.\n\n## Never\n\nNo ads.\n\n" +
		"## Stack and checks\n\nGo, standard library first. `make check` runs gofmt, go vet and go test.\n\n" +
		"Run `make check` before you hand over; it must pass. You may also run `go test`, `go vet`.\n\n" +
		"## How to work\n\n" + howToWork + "\n"
	if got != want {
		t.Fatalf("guide:\n%s\nwant:\n%s", got, want)
	}
	// An answer left empty leaves its section out; no stack, no stack
	// section; nothing is invented.
	thin := projectGuide(guideAnswers{Name: "x", Description: "One line."})
	if thin != "# x\n\nOne line.\n\n## How to work\n\n"+howToWork+"\n" {
		t.Fatalf("thin guide:\n%s", thin)
	}
	if projectGuide(guideAnswers{}) != "## How to work\n\n"+howToWork+"\n" {
		t.Fatalf("empty guide: %q", projectGuide(guideAnswers{}))
	}
	if strings.HasPrefix(projectGuide(guideAnswers{Description: "Starts here."}), "\n") {
		t.Error("a guide without a name starts with a newline, which a text box would drop")
	}
}

func TestProjectGuide_FragmentIsTheBoxWithTheTextEscaped(t *testing.T) {
	srv := newProjectServer(t, withProjects("on"), false)
	_, body := htmxPost(t, srv.URL+"/api/coding/project-guide", url.Values{
		"name": {"tide"}, "description": {"Tide <tables> & more"}, "stack": {"site"}, "persona": {"<script>alert(1)</script>"},
	})
	mustContain(t, body,
		`<textarea id="np-guide" name="claude_md" maxlength="16384"`,
		`hx-on:input="this.dataset.edited = '1'"`,
		"# tide\n\nTide &lt;tables&gt; &amp; more\n\n## Persona\n\n&lt;script&gt;alert(1)&lt;/script&gt;",
		"A static site: HTML, CSS and plain JavaScript, no build step.",
		"`node --check`",
		"</textarea>")
	if strings.Contains(body, "<script>") {
		t.Fatal("the operator's text reached the page unescaped")
	}
	// An unknown stack fills the rest and leaves the stack out.
	_, body = htmxPost(t, srv.URL+"/api/coding/project-guide", url.Values{"name": {"tide"}, "stack": {"cobol"}})
	if !strings.Contains(body, "# tide") || strings.Contains(body, "Stack and checks") {
		t.Fatalf("unknown stack: %s", body)
	}
}

func TestNewProject_CreateShowsWhatWasMadeAndLinksIt(t *testing.T) {
	f := withProjects("on")
	f.code, f.reply = 201, createdReply
	srv := newProjectServer(t, f, false)
	guide := "# tide\n\nMy own words.\n"
	resp, body := htmxPost(t, srv.URL+"/api/coding/project", url.Values{
		"name": {"tide"}, "description": {" Tide tables  for the harbour. "}, "stack": {"go"},
		"for": {"Rowers."}, "persona": {"Calm."}, "leave_alone": {"The data files."},
		"claude_md":        {strings.ReplaceAll(guide, "\n", "\r\n")},
		"first_task_title": {"Tide: first screen"}, "first_task": {"Build the first screen: today's tides for one harbour."},
	})
	if resp.StatusCode != 200 || resp.Header.Get("HX-Trigger") != "projects-changed" {
		t.Fatalf("status %d, HX-Trigger %q", resp.StatusCode, resp.Header.Get("HX-Trigger"))
	}
	mustContain(t, body,
		`<div class="form-result ok">`,
		`Created <a href="https://github.com/acme/tide" target="_blank" rel="noopener noreferrer">acme/tide</a>: private, <code>main</code> protected, on the allowlist.`,
		`The first task <a href="/project?slug=tide-first-task">Tide: first screen</a> is proposed`,
		`<ol class="np-steps" aria-label="Steps">`,
		`<li class="done"><span class="what">Reach</span><span class="state">done</span><span class="note">the coding App reaches acme</span></li>`,
		`<span class="what">Protect main</span>`, `<span class="what">Allowlist</span>`, `<span class="what">First task</span>`,
		// The coding task form's list, out of band, with the new repository.
		`<select name="repo" id="nc-repo" required hx-swap-oob="true">`, `<option value="acme/tide">acme/tide</option>`, `<option value="acme/alpha">acme/alpha</option>`,
	)
	got := f.created()
	if len(got) != 1 {
		t.Fatalf("calls: %v", got)
	}
	// What the service got: the guide as typed (line endings normalised),
	// the one line tidied, the first task; never the answers themselves.
	want := map[string]any{"name": "tide", "description": "Tide tables for the harbour.", "claude_md": "# tide\n\nMy own words.", "stack": "go",
		"first_task_title": "Tide: first screen", "first_task": "Build the first screen: today's tides for one harbour."}
	if fmt.Sprint(got[0]) != fmt.Sprint(want) {
		t.Fatalf("sent %v\nwant %v", got[0], want)
	}
	for _, k := range []string{"for", "persona", "leave_alone"} {
		if _, there := got[0][k]; there {
			t.Errorf("%s was sent to the service", k)
		}
	}
}

func TestNewProject_WithoutAGuideTypedTheAnswersMakeOne(t *testing.T) {
	f := withProjects("on")
	f.code, f.reply = 201, `{"repo":"acme/tide","url":"https://github.com/acme/tide","base":"main","complete":true,"steps":[]}`
	srv := newProjectServer(t, f, false)
	_, body := htmxPost(t, srv.URL+"/api/coding/project", url.Values{
		"name": {"tide"}, "description": {"Tide tables."}, "stack": {"site"}, "for": {"Rowers."},
	})
	mustContain(t, body, `<div class="form-result ok">`, "Propose a coding task on it when you're ready.")
	got := f.created()
	if len(got) != 1 || !strings.HasPrefix(got[0]["claude_md"].(string), "# tide\n\nTide tables.\n\n## Who it is for\n\nRowers.\n\n## Stack and checks\n\nA static site") {
		t.Fatalf("guide sent: %v", got)
	}
	if _, there := got[0]["first_task"]; there {
		t.Error("an empty first task was sent")
	}
}

func TestNewProject_AStepThatFailedSaysWhereAndHowToGoOn(t *testing.T) {
	f := withProjects("on")
	f.code, f.reply = 502, `{"error":"protect failed: GitHub refused to protect main: 403 Resource not accessible by integration","repo":"acme/tide",
		"url":"https://github.com/acme/tide","base":"main","complete":false,
		"steps":[{"name":"reach","state":"done","note":"the coding App reaches acme"},{"name":"name","state":"done","note":"free"},
		{"name":"create","state":"done","note":"private, empty, at https://github.com/acme/tide"},{"name":"files","state":"done","note":"6 written, 0 already there"},
		{"name":"protect","state":"failed","note":"GitHub refused to protect main"},{"name":"list","state":"pending"},{"name":"task","state":"pending"}]}`
	srv := newProjectServer(t, f, false)
	resp, body := htmxPost(t, srv.URL+"/api/coding/project", url.Values{"name": {"tide"}, "description": {"Tide tables."}, "stack": {"go"}})
	if resp.Header.Get("HX-Trigger") != "" {
		t.Error("a stopped project announced a change")
	}
	mustContain(t, body,
		`<div class="form-result err">`,
		"Protect failed: GitHub refused to protect main: 403 Resource not accessible by integration. Create again with the same name to go on from the first step not done; nothing is deleted.",
		`<li class="failed"><span class="what">Protect main</span><span class="state">failed</span><span class="note">GitHub refused to protect main</span></li>`,
		`<li class="pending"><span class="what">Allowlist</span><span class="state">pending</span></li>`,
		`<li class="pending"><span class="what">First task</span><span class="state">pending</span></li>`,
	)
	if strings.Contains(body, "Pick another name") {
		t.Error("a failed step reads as a taken name")
	}

	f.code, f.reply = 409, `{"error":"a repository by that name exists already and the service didn't make it","repo":"acme/tide","complete":false,
		"steps":[{"name":"reach","state":"done","note":"the coding App reaches acme"},{"name":"name","state":"failed","note":"a repository by that name exists already and the service didn't make it"}]}`
	_, body = htmxPost(t, srv.URL+"/api/coding/project", url.Values{"name": {"tide"}, "description": {"Tide tables."}, "stack": {"go"}})
	mustContain(t, body, `<div class="form-result err">`,
		// The service's words, escaped by the template on their way out.
		"A repository by that name exists already and the service didn&#39;t make it. Pick another name.",
		`<li class="failed"><span class="what">Name</span>`)
	if strings.Contains(body, "Create again") || strings.Contains(body, `hx-swap-oob`) {
		t.Error("a taken name offers to go on, or swaps the list")
	}

	// The service's refusals and silence read as sentences.
	f.code, f.reply = 503, `{"error":"new projects are off: runs are off"}`
	_, body = htmxPost(t, srv.URL+"/api/coding/project", url.Values{"name": {"tide"}, "description": {"Tide tables."}, "stack": {"go"}})
	mustContain(t, body, `<div class="form-result err">`, "New projects are off: runs are off.")
	if strings.Contains(body, "np-steps") {
		t.Error("a refusal drew steps")
	}
}

func TestNewProject_ChecksTheFormBeforeCalling(t *testing.T) {
	f := withProjects("on")
	f.code, f.reply = 201, createdReply
	srv := newProjectServer(t, f, false)
	ok := url.Values{"name": {"tide"}, "description": {"Tide tables."}, "stack": {"go"}}
	for _, c := range []struct{ field, value, want string }{
		{"name", "Tide Tables", "lower-case letters, digits and hyphens"},
		{"name", "-tide", "lower-case letters, digits and hyphens"},
		{"name", "", "lower-case letters, digits and hyphens"},
		{"description", "   ", "Say what it is in one line"},
		{"description", strings.Repeat("x", 201), "Say what it is in one line"},
		{"stack", "cobol", "Pick a stack from the list."},
		{"stack", "", "Pick a stack from the list."},
		{"persona", strings.Repeat("p", 4001), "Each answer is up to 4000 characters."},
		{"claude_md", strings.Repeat("g", 16385), "CLAUDE.md is up to 16 KB"},
		{"claude_md", "bad \x00 byte", "CLAUDE.md must be plain text."},
		{"first_task", "Too short.", "The first task needs a brief of 20 to 4000 characters"},
		{"first_task_title", "Lonely title", "The first task needs a brief, or leave both empty."},
		{"first_task_title", strings.Repeat("t", 201), "The first task title is up to 200 characters."},
	} {
		form := url.Values{}
		for k, v := range ok {
			form[k] = v
		}
		form.Set(c.field, c.value)
		if c.field == "first_task_title" && len(c.value) > 200 {
			form.Set("first_task", "A brief long enough to pass the check.")
		}
		_, body := htmxPost(t, srv.URL+"/api/coding/project", form)
		if !strings.Contains(body, "form-result err") || !strings.Contains(body, c.want) {
			t.Errorf("%s=%q: %s", c.field, c.value, body)
		}
	}
	if n := len(f.created()); n != 0 {
		t.Fatalf("%d bad forms reached the service", n)
	}
}

func TestNewProject_RefusesCrossSiteRequests(t *testing.T) {
	f := withProjects("on")
	f.code, f.reply = 201, createdReply
	srv := newProjectServer(t, f, false)
	for _, path := range []string{"/api/coding/project", "/api/coding/project-guide"} {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(url.Values{"name": {"tide"}, "description": {"Tide tables."}, "stack": {"go"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Origin", "https://evil.example")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s from another site: %d", path, resp.StatusCode)
		}
	}
	if n := len(f.created()); n != 0 {
		t.Fatalf("a cross-site request made a project: %d", n)
	}
}

func TestNewProject_TheServicesListFeedsTheCodingTaskForm(t *testing.T) {
	// The coding task form proposes on a repository the service created,
	// which the deploy's environment never named.
	f := withProjects("on")
	f.newSlug = "made-here-tests"
	srv := newProjectServer(t, f, false)
	_, body := htmxPost(t, srv.URL+"/api/coding/propose", url.Values{"title": {"Tests"}, "repo": {"acme/made-here"}, "prompt": {"Add tests for the store, please."}})
	if !strings.Contains(body, "form-result ok") || !strings.Contains(body, "/project?slug=made-here-tests") {
		t.Fatalf("propose: %s", body)
	}
	// With the service's list empty, the form says so, whatever the deploy named.
	empty := &fakeProjects{projects: "on"}
	srv = newProjectServer(t, empty, false)
	_, body = htmxPost(t, srv.URL+"/api/coding/propose", url.Values{"title": {"Tests"}, "repo": {"env/only"}, "prompt": {"Add tests for the store, please."}})
	if !strings.Contains(body, "form-result err") || !strings.Contains(body, "No repositories on the coding allowlist yet") {
		t.Fatalf("empty list: %s", body)
	}
}
