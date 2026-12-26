package main

// Run again: a stopped research project (failed, or parked on its
// budget) goes back in the queue from its own page. The dashboard asks
// the research runner (POST /retry, with the answer token), and the
// answer swaps the research panel in place: the new state, or the
// refusal beside the form with what was typed.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/scheff-of-staff/scheff-of-staff/spa/runner"
)

// retryRunner stands in for scheff-runner's POST /retry. Like the real
// one, it rewrites the project's file before it answers.
type retryRunner struct {
	mu     sync.Mutex
	root   string
	bodies []string
	tokens []string
	status int // 0: do it. Anything else: answer this, with reason.
	reason string
	lose   bool // do it, then lose the project's file
}

func (f *retryRunner) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method != http.MethodPost || r.URL.Path != "/retry" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	b, _ := io.ReadAll(r.Body)
	f.bodies = append(f.bodies, string(b))
	f.tokens = append(f.tokens, r.Header.Get("X-Runner-Token"))
	if f.status != 0 {
		w.WriteHeader(f.status)
		if f.reason != "" {
			_ = json.NewEncoder(w).Encode(map[string]string{"error": f.reason})
		}
		return
	}
	var in struct {
		Slug   string   `json:"slug"`
		Budget *float64 `json:"budget_usd"`
	}
	_ = json.Unmarshal(b, &in)
	kv := map[string]string{"research_status": "requested", "status": "active"}
	if in.Budget != nil {
		kv["budget_usd"] = strconv.FormatFloat(*in.Budget, 'f', -1, 64)
	}
	setFrontMatter(f.root, "04_Projects/"+in.Slug+".md", kv)
	if f.lose {
		_ = os.Remove(filepath.Join(f.root, "04_Projects", in.Slug+".md"))
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"slug": in.Slug, "requested": true, "queued": true})
}

// asked is what the runner was sent, one decoded body per call.
func (f *retryRunner) asked(t *testing.T) []map[string]any {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, b := range f.bodies {
		var m map[string]any
		if err := json.Unmarshal([]byte(b), &m); err != nil {
			t.Fatalf("the runner was sent %q: %v", b, err)
		}
		out = append(out, m)
	}
	return out
}

func researchFile(title, coarse, state, budget, spend string) string {
	return "---\ntype: project\nkind: research\ntitle: " + title + "\nstatus: " + coarse + "\nresearch_status: " + state +
		"\nlevel: deep\nbudget_usd: " + budget + "\nspend_usd: " + spend + "\n---\n\nBody.\n\n## Log\n\n- intake\n"
}

func retryServer(t *testing.T, withRunner bool) (*httptest.Server, *retryRunner, string) {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"failed-study":  researchFile("Failed study", "paused", "failed", "20", "0.1570"),
		"parked-study":  researchFile("Parked study", "paused", "parked-budget", "5", "5.0312"),
		"spent-study":   researchFile("Spent study", "paused", "failed", "3", "3.0000"),
		"capped-study":  researchFile("Capped study", "paused", "parked-budget", "100", "100.2000"),
		"nocap-study":   researchFile("No cap study", "paused", "failed", "0", "7.5000"),
		"running-study": researchFile("Running study", "active", "researching", "20", "1.0000"),
		"queued-study":  researchFile("Queued study", "active", "requested", "20", "0"),
		"waiting-study": researchFile("Waiting study", "active", "awaiting-input", "20", "0.0100"),
		"done-study":    researchFile("Done study", "done", "done", "20", "4.0000"),
		"nolog-study":   "---\ntype: project\nkind: research\ntitle: No log study\nstatus: paused\nresearch_status: failed\nbudget_usd: 20\nspend_usd: 0\n---\n\nBody.\n",
		"plain":         "---\ntype: project\ntitle: Plain\nstatus: paused\n---\n\nBody.\n",
	}
	for slug, content := range files {
		p := filepath.Join(root, "04_Projects", slug+".md")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fr := &retryRunner{root: root}
	rs := httptest.NewServer(http.HandlerFunc(fr.handler))
	t.Cleanup(rs.Close)
	a := newApp(root, "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	if withRunner {
		a.runner = runner.New(rs.URL, "answer-tok")
	}
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return srv, fr, root
}

// panelOf cuts the research panel out of a page or a fragment.
func panelOf(t *testing.T, body string) string {
	t.Helper()
	i := strings.Index(body, `<section class="research-panel"`)
	if i < 0 {
		t.Fatalf("no research panel in:\n%s", body)
	}
	j := strings.Index(body[i:], "</section>")
	if j < 0 {
		t.Fatalf("the research panel never closes:\n%s", body[i:])
	}
	return body[i : i+j+len("</section>")]
}

func projectFile(t *testing.T, root, slug string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "04_Projects", slug+".md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestStoppedResearch_OffersRunAgain(t *testing.T) {
	srv, _, _ := retryServer(t, true)
	page := pageBody(t, srv.URL+"/project?slug=failed-study")
	if strings.Contains(page, "hx-swap-oob") {
		t.Error("the page itself carries an out-of-band swap")
	}
	panel := panelOf(t, page)
	mustContain(t, panel,
		`hx-post="/api/research-retry"`, `hx-target="#research-panel"`, `hx-swap="outerHTML"`,
		`method="post" action="/api/research-retry"`, // works without scripts too
		`<input type="hidden" name="slug" value="failed-study">`,
		`name="budget"`, `value="20"`, `>Run again</button>`, `hx-disabled-elt="find button"`,
		`<label for="retry-budget">`, `id="retry-budget"`, `inputmode="decimal"`)
	for _, not := range []string{"research_status: requested", "every 30s", "required"} {
		if strings.Contains(panel, not) {
			t.Errorf("a failed project's panel has %q:\n%s", not, panel)
		}
	}
}

// A project that has spent its budget would park again at once, so the
// form says what it spent and starts from a budget with room in it.
func TestStoppedResearch_ASpentBudgetAsksForMore(t *testing.T) {
	srv, _, _ := retryServer(t, true)
	for slug, want := range map[string][]string{
		"parked-study": {"$5.03", `value="11"`}, // 5.03 spent of 5: suggests 5.03 + 5, rounded up
		"spent-study":  {"$3.00", `value="6"`},  // a failed project can have spent it too
	} {
		panel := panelOf(t, pageBody(t, srv.URL+"/project?slug="+slug))
		mustContain(t, panel, append(want, `hx-post="/api/research-retry"`, "required", `>Run again</button>`)...)
	}
}

// The suggestion never passes the most a budget can be.
func TestStoppedResearch_TheSuggestionStopsAtTheMost(t *testing.T) {
	srv, _, root := retryServer(t, true)
	setFrontMatter(root, "04_Projects/parked-study.md", map[string]string{"budget_usd": "60", "spend_usd": "61.5000"})
	panel := panelOf(t, pageBody(t, srv.URL+"/project?slug=parked-study"))
	mustContain(t, panel, "$61.50", `value="100"`, "required", `>Run again</button>`)
}

// Past the most a budget can be, no budget would do: say so, offer nothing.
func TestStoppedResearch_NoFormOnceTheMostIsSpent(t *testing.T) {
	srv, _, root := retryServer(t, true)
	panel := panelOf(t, pageBody(t, srv.URL+"/project?slug=capped-study"))
	mustContain(t, panel, "$100.20", "$100")
	if strings.Contains(panel, "<form") || strings.Contains(panel, "Run again</button>") {
		t.Fatalf("offers a run no budget allows:\n%s", panel)
	}
	// Exactly the most is spent too; a cent under it still has a cent.
	setFrontMatter(root, "04_Projects/capped-study.md", map[string]string{"spend_usd": "100"})
	panel = panelOf(t, pageBody(t, srv.URL+"/project?slug=capped-study"))
	mustContain(t, panel, "$100.00")
	if strings.Contains(panel, "<form") {
		t.Fatalf("offers a run at exactly the most:\n%s", panel)
	}
	setFrontMatter(root, "04_Projects/capped-study.md", map[string]string{"spend_usd": "99.99"})
	panel = panelOf(t, pageBody(t, srv.URL+"/project?slug=capped-study"))
	mustContain(t, panel, `value="100"`, `>Run again</button>`)
	if strings.Contains(panel, "required") {
		t.Fatalf("a budget with a cent left must not need a new one:\n%s", panel)
	}
	// Over a smaller budget but under the most: a budget of 100 still has room.
	setFrontMatter(root, "04_Projects/capped-study.md", map[string]string{"budget_usd": "50", "spend_usd": "99.5"})
	panel = panelOf(t, pageBody(t, srv.URL+"/project?slug=capped-study"))
	mustContain(t, panel, "$99.50", `value="100"`, "required", `>Run again</button>`)
}

// A budget the page can't read as an amount counts as no cap, and a
// spend it can't read as nothing spent: the runner has the last word.
func TestStoppedResearch_OddAmountsCountAsNone(t *testing.T) {
	srv, _, root := retryServer(t, true)
	odd := []string{"NaN", "Inf", "-5", "lots", ""}
	for _, v := range odd {
		setFrontMatter(root, "04_Projects/failed-study.md", map[string]string{"budget_usd": v, "spend_usd": "7"})
		panel := panelOf(t, pageBody(t, srv.URL+"/project?slug=failed-study"))
		mustContain(t, panel, `name="budget"`, `value=""`)
		if strings.Contains(panel, "required") {
			t.Errorf("budget %q: the box must not need filling:\n%s", v, panel)
		}
	}
	for _, v := range odd {
		setFrontMatter(root, "04_Projects/failed-study.md", map[string]string{"budget_usd": "20", "spend_usd": v})
		panel := panelOf(t, pageBody(t, srv.URL+"/project?slug=failed-study"))
		mustContain(t, panel, `value="20"`, `>Run again</button>`)
		if strings.Contains(panel, "required") {
			t.Errorf("spend %q: the box must not need filling:\n%s", v, panel)
		}
	}
}

func TestStoppedResearch_AProjectWithoutACapLeavesTheBudgetEmpty(t *testing.T) {
	srv, _, _ := retryServer(t, true)
	panel := panelOf(t, pageBody(t, srv.URL+"/project?slug=nocap-study"))
	mustContain(t, panel, `hx-post="/api/research-retry"`, `name="budget"`, `value=""`)
	if strings.Contains(panel, "required") {
		t.Fatalf("a project without a cap must not need a budget:\n%s", panel)
	}
}

// The reason a run stopped is in the project's Log, further down the
// page: the panel links it when there is one.
func TestStoppedResearch_PointsAtTheLog(t *testing.T) {
	srv, _, _ := retryServer(t, true)
	page := pageBody(t, srv.URL+"/project?slug=failed-study")
	mustContain(t, page, `id="log"`)
	mustContain(t, panelOf(t, page), `<a href="#log">`)
	page = pageBody(t, srv.URL+"/project?slug=nolog-study")
	panel := panelOf(t, page)
	mustContain(t, panel, `>Run again</button>`)
	if strings.Contains(page, `id="log"`) || strings.Contains(panel, `#log`) {
		t.Fatalf("links a Log the page doesn't have:\n%s", panel)
	}
}

func TestOnlyStoppedResearchOffersRunAgain(t *testing.T) {
	srv, _, _ := retryServer(t, true)
	for _, slug := range []string{"running-study", "queued-study", "waiting-study", "done-study", "plain"} {
		if page := pageBody(t, srv.URL+"/project?slug="+slug); strings.Contains(page, "/api/research-retry") || strings.Contains(page, "Run again") {
			t.Errorf("%s offers Run again", slug)
		}
	}
}

func TestRunAgain_SwapsThePanelInPlace(t *testing.T) {
	srv, fr, root := retryServer(t, true)
	resp, body := htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {"failed-study"}, "budget": {"25"}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d:\n%s", resp.StatusCode, body)
	}
	assertNoReload(t, body)
	if got := resp.Header.Get("HX-Retarget"); got != "" {
		t.Errorf("the answer is the panel itself, not a retarget: %q", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q", got)
	}
	asked := fr.asked(t)
	if len(asked) != 1 || asked[0]["slug"] != "failed-study" || asked[0]["budget_usd"] != 25.0 || len(asked[0]) != 2 {
		t.Fatalf("the runner was asked %v", asked)
	}
	if strings.Join(fr.tokens, ",") != "answer-tok" {
		t.Fatalf("tokens %v", fr.tokens)
	}
	if strings.Contains(body, "<html") || strings.Contains(body, "<header") {
		t.Fatalf("the answer is a whole page:\n%s", body)
	}
	panel := panelOf(t, body)
	mustContain(t, panel, `id="research-panel"`, `class="badge-kind requested"`, `hx-trigger="every 30s"`, "budget $25")
	if strings.Contains(panel, "Run again") || strings.Contains(panel, `role="alert"`) {
		t.Fatalf("a queued project still offers Run again:\n%s", panel)
	}
	// The coarse status beside the title follows, out of band.
	mustContain(t, body, `<span class="project-status" hx-swap-oob="outerHTML:.project-status">`, `class="badge-status active"`)
	if !strings.Contains(projectFile(t, root, "failed-study"), "research_status: requested") {
		t.Fatal("the fake runner didn't queue it")
	}
}

func TestRunAgain_AnEmptyBudgetSendsNone(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	_, body := htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {"nocap-study"}, "budget": {"  "}})
	asked := fr.asked(t)
	if len(asked) != 1 || asked[0]["slug"] != "nocap-study" || len(asked[0]) != 1 {
		t.Fatalf("the runner was asked %v", asked)
	}
	mustContain(t, panelOf(t, body), `class="badge-kind requested"`)
}

func TestRunAgain_ARefusalStaysAtTheFormWithWhatWasTyped(t *testing.T) {
	srv, fr, root := retryServer(t, true)
	fr.status, fr.reason = http.StatusConflict, "parked-study has spent $5.03: it needs a budget above that to run again"
	before := projectFile(t, root, "parked-study")
	resp, body := htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {"parked-study"}, "budget": {"5.02"}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	assertNoReload(t, body)
	panel := panelOf(t, body)
	mustContain(t, panel, `role="alert"`, "parked-study has spent $5.03: it needs a budget above that to run again",
		`value="5.02"`, `hx-post="/api/research-retry"`, `class="badge-kind parked-budget"`,
		`role="alert" tabindex="-1" autofocus`) // the refusal takes the focus, to be read out
	if strings.Contains(body, "hx-swap-oob") {
		t.Fatalf("a refusal changed the status beside the title:\n%s", body)
	}
	if projectFile(t, root, "parked-study") != before {
		t.Fatal("a refusal changed the project")
	}
}

func TestRunAgain_TheRunnersWordsAreText(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	fr.status, fr.reason = http.StatusConflict, `<script>alert(1)</script><a href="https://example.org">x</a>`
	_, body := htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {"failed-study"}, "budget": {"20"}})
	assertNoReload(t, body)
	if !strings.Contains(body, "&lt;script&gt;alert(1)") || strings.Contains(body, `<a href="https://example.org"`) {
		t.Fatalf("the runner's words reached the page as markup:\n%s", body)
	}
	_, body = htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {"failed-study"}, "budget": {`"><img src=x>`}})
	if strings.Contains(body, "<img") || !strings.Contains(body, "&#34;&gt;&lt;img src=x&gt;") {
		t.Fatalf("what was typed reached the page as markup:\n%s", body)
	}
}

func TestRunAgain_ABadBudgetNeverReachesTheRunner(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	for _, bad := range []string{"lots", "0", "-3", "100.01", "NaN", "Inf", "-Inf", "1e400", "20 dollars", "20,5"} {
		resp, body := htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {"failed-study"}, "budget": {bad}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("budget %q: status %d", bad, resp.StatusCode)
		}
		panel := panelOf(t, body)
		mustContain(t, panel, `role="alert"`, "at most 100", `value="`+bad+`"`, `class="badge-kind failed"`)
	}
	if asked := fr.asked(t); len(asked) != 0 {
		t.Fatalf("a bad budget reached the runner: %v", asked)
	}
	// The limits themselves are budgets. One stopped project each: a
	// queued one isn't asked about a second time.
	for _, good := range [][2]string{{"failed-study", "0.01"}, {"parked-study", "100"}, {"spent-study", " 42.5 "}} {
		htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {good[0]}, "budget": {good[1]}})
	}
	asked := fr.asked(t)
	if len(asked) != 3 || asked[0]["budget_usd"] != 0.01 || asked[1]["budget_usd"] != 100.0 || asked[2]["budget_usd"] != 42.5 {
		t.Fatalf("the runner was asked %v", asked)
	}
}

// A runner from before Run again has no /retry: say what is needed.
func TestRunAgain_AnOlderRunnerSaysWhatItNeeds(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	for _, code := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		fr.status = code
		_, body := htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {"failed-study"}, "budget": {"20"}})
		mustContain(t, panelOf(t, body), `role="alert"`, "scheff-runner 0.5.5", `>Run again</button>`)
	}
}

func TestRunAgain_ARunnerThatIsDownSaysSo(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	fr.status = http.StatusInternalServerError
	_, body := htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {"failed-study"}, "budget": {"20"}})
	mustContain(t, panelOf(t, body), `role="alert"`, "the research runner answered HTTP 500", `value="20"`)
}

func TestRunAgain_WithoutTheRunnerSaysWhy(t *testing.T) {
	srv, fr, _ := retryServer(t, false)
	panel := panelOf(t, pageBody(t, srv.URL+"/project?slug=failed-study"))
	mustContain(t, panel, "RUNNER_ANSWER_TOKEN")
	if strings.Contains(panel, "<form") || strings.Contains(panel, "Run again</button>") {
		t.Fatalf("offers a button that can't work:\n%s", panel)
	}
	resp, body := htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {"failed-study"}, "budget": {"20"}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	mustContain(t, panelOf(t, body), "RUNNER_ANSWER_TOKEN", `class="badge-kind failed"`)
	if len(fr.asked(t)) != 0 {
		t.Fatal("a dashboard without the runner called one")
	}
}

// Another tab ran it again, or it finished meanwhile: the answer is
// where the project stands now, and the runner isn't asked twice.
func TestRunAgain_AProjectThatIsNotStoppedShowsWhereItStands(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	for slug, want := range map[string]string{"running-study": "researching", "queued-study": "requested", "done-study": "done", "waiting-study": "awaiting-input"} {
		resp, body := htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {slug}, "budget": {"30"}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", slug, resp.StatusCode)
		}
		panel := panelOf(t, body)
		mustContain(t, panel, `class="badge-kind `+want+`"`)
		if strings.Contains(body, "Run again") || strings.Contains(body, `role="alert"`) || strings.Contains(body, "hx-swap-oob") {
			t.Errorf("%s:\n%s", slug, body)
		}
	}
	if asked := fr.asked(t); len(asked) != 0 {
		t.Fatalf("the runner was asked about a project that isn't stopped: %v", asked)
	}
}

// Nothing is offered for these, so nothing is asked, whatever is posted.
func TestRunAgain_NothingIsAskedWhenNothingIsOffered(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	_, body := htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {"capped-study"}, "budget": {"100"}})
	panel := panelOf(t, body)
	mustContain(t, panel, "$100.20", `class="badge-kind parked-budget"`)
	if strings.Contains(panel, "<form") || len(fr.asked(t)) != 0 {
		t.Fatalf("asked %v:\n%s", fr.asked(t), panel)
	}
}

// The runner queued it and the file can't be read back: go to the
// project's page, which says what is there, instead of a stale panel.
func TestRunAgain_QueuedButUnreadableGoesToThePage(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	fr.lose = true
	resp, body := htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {"failed-study"}, "budget": {"20"}})
	if resp.StatusCode != http.StatusOK || resp.Header.Get("HX-Redirect") != "/project?slug=failed-study" {
		t.Fatalf("%d, HX-Redirect %q:\n%s", resp.StatusCode, resp.Header.Get("HX-Redirect"), body)
	}
	if strings.Contains(body, "Run again") {
		t.Fatalf("still offers the run it just queued:\n%s", body)
	}
}

func TestRunAgain_OnlyAResearchProject(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	for slug, want := range map[string]int{"plain": 400, "no-such-project": 404, "../failed-study": 400, "": 400, "Failed-Study": 400} {
		resp, _ := htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {slug}, "budget": {"20"}})
		if resp.StatusCode != want {
			t.Errorf("slug %q: %d, want %d", slug, resp.StatusCode, want)
		}
	}
	if len(fr.asked(t)) != 0 {
		t.Fatalf("the runner was asked about a project that isn't research: %v", fr.asked(t))
	}
}

// Only the form's own fields count: an address can't carry the request.
func TestRunAgain_ReadsTheFormNotTheAddress(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	resp, _ := htmxPost(t, srv.URL+"/api/research-retry?slug=failed-study&budget=20", url.Values{})
	if resp.StatusCode != http.StatusBadRequest || len(fr.asked(t)) != 0 {
		t.Fatalf("%d, the runner was asked %d times", resp.StatusCode, len(fr.asked(t)))
	}
	htmxPost(t, srv.URL+"/api/research-retry?budget=99", url.Values{"slug": {"failed-study"}})
	if asked := fr.asked(t); len(asked) != 1 || len(asked[0]) != 1 {
		t.Fatalf("a budget in the address reached the runner: %v", asked)
	}
}

// The form is two short fields: anything much larger isn't it.
func TestRunAgain_ABodyTooLargeIsRefused(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	resp, _ := htmxPost(t, srv.URL+"/api/research-retry", url.Values{"slug": {"failed-study"}, "budget": {strings.Repeat("1", 5000)}})
	if resp.StatusCode != http.StatusBadRequest || len(fr.asked(t)) != 0 {
		t.Fatalf("%d, the runner was asked %d times", resp.StatusCode, len(fr.asked(t)))
	}
}

func TestRunAgain_WithoutScriptsGoesBackToTheProject(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.PostForm(srv.URL+"/api/research-retry", url.Values{"slug": {"failed-study"}, "budget": {"20"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/project?slug=failed-study" {
		t.Fatalf("%d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if len(fr.asked(t)) != 1 {
		t.Fatalf("the runner was asked %d times", len(fr.asked(t)))
	}
}

// Without scripts there is no panel to answer into: a failure is said
// in plain words with its status, not hidden behind a redirect.
func TestRunAgain_WithoutScriptsAFailureIsSaid(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	post := func(budget string) (int, string) {
		t.Helper()
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.PostForm(srv.URL+"/api/research-retry", url.Values{"slug": {"failed-study"}, "budget": {budget}})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Errorf("a failure without scripts is %q", ct)
		}
		return resp.StatusCode, string(b)
	}
	if code, body := post("lots"); code != http.StatusBadRequest || !strings.Contains(body, "at most 100") {
		t.Errorf("a bad budget: %d %q", code, body)
	}
	fr.status, fr.reason = http.StatusConflict, "failed-study isn't stopped: it is researching"
	if code, body := post("20"); code != http.StatusConflict || !strings.Contains(body, "isn't stopped: it is researching") {
		t.Errorf("a refusal: %d %q", code, body)
	}
	fr.status, fr.reason = http.StatusInternalServerError, ""
	if code, body := post("20"); code != http.StatusBadGateway || !strings.Contains(body, "the research runner answered HTTP 500") {
		t.Errorf("a runner in trouble: %d %q", code, body)
	}
}

func TestRunAgain_RefusesCrossSiteRequests(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/research-retry", strings.NewReader(url.Values{"slug": {"failed-study"}, "budget": {"100"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || len(fr.asked(t)) != 0 {
		t.Fatalf("from another site: %d, the runner was asked %d times", resp.StatusCode, len(fr.asked(t)))
	}
}

func TestRunAgain_IsAPost(t *testing.T) {
	srv, fr, _ := retryServer(t, true)
	resp, err := http.Get(srv.URL + "/api/research-retry?slug=failed-study&budget=20")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed || len(fr.asked(t)) != 0 {
		t.Fatalf("GET: %d, the runner was asked %d times", resp.StatusCode, len(fr.asked(t)))
	}
}
