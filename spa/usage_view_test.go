package main

// Usage (slice 2 of usage tracking): a research or coding project's page
// loads its own Usage section from the gateway's spend log (the runs,
// newest first, each opening in place to its calls), and /usage shows a
// period's labelled spend by project, service, kind, stage and day. The
// dashboard only reads the gateway; a stand-in plays it here and checks
// what it was asked.

import (
	"encoding/json"
	"fmt"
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
	"time"

	"github.com/scheff-of-staff/scheff-of-staff/spa/usage"
)

// usageNow is the dashboard's clock in these tests: 27 December 2026,
// 15:00 UTC, so times show in UTC.
var usageNow = time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)

// usageGateway plays LiteLLM's two read routes. rows is the spend log,
// newest first; totals answers /spend/tags by "start|end".
type usageGateway struct {
	mu     sync.Mutex
	rows   []map[string]any
	totals map[string][]map[string]any
	status int
	// failDays fails the single-day totals only.
	failDays bool
	asked    []url.URL
}

func (g *usageGateway) handler(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked = append(g.asked, *r.URL)
	if g.status != 0 {
		w.WriteHeader(g.status)
		return
	}
	if r.Header.Get("Authorization") != "Bearer sk-test" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	switch r.URL.Path {
	case "/spend/logs/v2":
		var out []map[string]any
		for _, row := range g.rows {
			if s := q.Get("session_id"); s != "" && !strings.Contains(fmt.Sprint(row["session_id"]), s) {
				continue
			}
			if k := q.Get("key_alias"); k != "" {
				md, _ := row["metadata"].(map[string]any)
				if !strings.Contains(fmt.Sprint(md["user_api_key_alias"]), k) {
					continue
				}
			}
			out = append(out, row)
		}
		page, _ := strconv.Atoi(q.Get("page"))
		size, _ := strconv.Atoi(q.Get("page_size"))
		lo, hi := min((page-1)*size, len(out)), min(page*size, len(out))
		_ = json.NewEncoder(w).Encode(map[string]any{"data": out[lo:hi], "total": len(out)})
	case "/spend/tags":
		if g.failDays && q.Get("start_date") != "" && q.Get("start_date") == q.Get("end_date") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		rows := g.totals[q.Get("start_date")+"|"+q.Get("end_date")]
		if rows == nil {
			rows = []map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(rows)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (g *usageGateway) requests() []url.URL {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]url.URL(nil), g.asked...)
}

// spendRow is one spend-log row as the gateway sends it.
func spendRow(id, start string, secs int, model string, spend float64, session, alias string, tags ...string) map[string]any {
	s, err := time.Parse("2006-01-02T15:04:05", start)
	if err != nil {
		panic(err)
	}
	r := map[string]any{
		"request_id": id, "spend": spend, "total_tokens": 150, "prompt_tokens": 2103, "completion_tokens": 812,
		"startTime": start, "endTime": s.Add(time.Duration(secs) * time.Second).Format("2006-01-02T15:04:05"),
		"model": "underlying-model", "model_group": model, "request_tags": tags, "status": "success",
		"request_duration_ms": secs * 1000, "metadata": map[string]any{"user_api_key_alias": alias},
	}
	if session != "" {
		r["session_id"] = session
	} else {
		r["session_id"] = nil
	}
	return r
}

const (
	runA     = "20261226T090000Z"
	runB     = "20261226T140000Z"
	runCode  = "20261226T150000Z"
	runOld   = "20261215T100000Z"
	resTags  = "service:runner"
	codeTags = "service:coder"
)

func usageRows() []map[string]any {
	failed := spendRow("a-synth", "2026-12-26T09:30:00", 60, "gpt<b>x", 0.40, "research/metro-study/"+runA, "", resTags, "kind:research", "project:metro-study", "stage:synthesize")
	failed["status"] = "failure"
	coding := func(id, start string, spend float64) map[string]any {
		return spendRow(id, start, 20, "coding-best", spend, "coding/robot-arm/"+runCode, "coder-robot-arm-"+runCode,
			codeTags, "kind:coding", "project:robot-arm", "stage:engine", "effort:high")
	}
	return []map[string]any{ // newest first
		coding("c-2", "2026-12-26T15:10:00", 0.30),
		coding("c-1", "2026-12-26T15:02:10", 0.25), // the run started at 15:00, its id says

		spendRow("b-report", "2026-12-26T14:20:00", 30, "claude-best", 0.20, "research/metro-study/"+runB, "", resTags, "kind:research", "project:metro-study", "stage:report"),
		spendRow("b-plan", "2026-12-26T14:00:05", 10, "claude-best", 0.05, "research/metro-study/"+runB, "", resTags, "kind:research", "project:metro-study", "stage:plan"),
		spendRow("n-1", "2026-12-26T13:00:00", 10, "claude-best", 9.99, "research/metro-study-2/20261226T130000Z", "", resTags, "project:metro-study-2", "stage:plan"),
		spendRow("nc-1", "2026-12-26T12:00:00", 10, "coding-best", 7.77, "", "coder-robot-arm-2-20261226T120000Z"),
		failed,
		spendRow("a-score", "2026-12-26T09:09:00", 2, "research-utility", 0.02, "research/metro-study/"+runA, "", "service:forager", "kind:research", "project:metro-study", "stage:gather-score"),
		spendRow("a-plan", "2026-12-26T09:00:10", 10, "claude-best", 0.05, "research/metro-study/"+runA, "", resTags, "kind:research", "project:metro-study", "stage:plan"),
		spendRow("o-1", "2026-12-15T10:00:00", 20, "coding-best", 0.50, "", "coder-robot-arm-"+runOld),
	}
}

func usageTotals() map[string][]map[string]any {
	tag := func(t string, calls int, spend float64) map[string]any {
		return map[string]any{"individual_request_tag": t, "log_count": calls, "total_spend": spend}
	}
	period := []map[string]any{
		tag("service:runner", 30, 1.50), tag("service:coder", 60, 4.50), tag("service:forager", 10, 0.10),
		tag("project:metro-study", 40, 1.60), tag("project:robot-arm", 60, 4.50), tag("project:gone-project", 1, 0.01),
		tag("kind:research", 40, 1.60), tag("kind:coding", 60, 4.50), tag("stage:plan", 5, 0.30), tag("effort:high", 60, 4.50),
		tag("User-Agent: claude-cli/2.1", 60, 4.50),
	}
	return map[string][]map[string]any{
		"2026-11-28|2026-12-27": period,
		"|":                     period,
		"2026-12-26|2026-12-26": {tag("service:runner", 10, 0.72), tag("service:coder", 5, 0.55), tag("project:metro-study", 10, 0.72)},
		"2026-12-25|2026-12-25": {tag("service:coder", 3, 0.30)},
	}
}

// usageServer is the dashboard over a vault with a research project, a
// coding project and a plain one, reading the stand-in gateway.
func usageServer(t *testing.T, g *usageGateway, key string) *httptest.Server {
	t.Helper()
	gs := httptest.NewServer(http.HandlerFunc(g.handler))
	t.Cleanup(gs.Close)
	return usageServerAt(t, gs.URL, key)
}

// usageServerAt is usageServer reading the gateway at gateway.
func usageServerAt(t *testing.T, gateway, key string) *httptest.Server {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"metro-study": "---\ntype: project\nkind: research\ntitle: Metro study\nstatus: done\nresearch_status: done\ncreated: 2026-12-20\nbudget_usd: 20\nspend_usd: 0.6\n---\n\nBody.\n",
		"robot-arm":   "---\ntype: project\nkind: coding\ntitle: Robot arm\nstatus: active\ncoding_status: review\ncreated: \"2026-12-10T08:00:00Z\"\n---\n\n# Robot arm\n\n## Request\n\nBuild it.\n",
		"quiet-study": "---\ntype: project\nkind: research\ntitle: Quiet study\nstatus: active\nresearch_status: requested\n---\n\nBody.\n",
		"plain-notes": "---\ntype: project\ntitle: Plain notes\nstatus: active\n---\n\nBody.\n",
		// A project whose slug is also a stage's name.
		"plan": "---\ntype: project\ntitle: Plan\nstatus: active\n---\n\nBody.\n",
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
	// The dashboard reads usage at the gateway address and with the key
	// it has for search.
	a := newApp(root, "http://127.0.0.1:1", "", "", "", "", "", "", "", gateway, key, "openai-embed", "http://127.0.0.1:1")
	a.clock = func() time.Time { return usageNow }
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return srv
}

// usageGet fetches u, as htmx does when hx is set.
func usageGet(t *testing.T, u string, hx bool) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	if hx {
		req.Header.Set("HX-Request", "true")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func mustNotContain(t *testing.T, body string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(body, u) {
			t.Errorf("has %q", u)
		}
	}
}

func before(t *testing.T, body, first, second string) {
	t.Helper()
	i, j := strings.Index(body, first), strings.Index(body, second)
	if i < 0 || j < 0 || i > j {
		t.Errorf("%q should come before %q (at %d and %d)", first, second, i, j)
	}
}

func TestProjectUsage_ShowsAResearchProjectsRuns(t *testing.T) {
	g := &usageGateway{rows: usageRows()}
	srv := usageServer(t, g, "sk-test")
	code, body := usageGet(t, srv.URL+"/usage/project?slug=metro-study", true)
	if code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", code, body)
	}
	asked := g.requests()
	if len(asked) != 1 || asked[0].Path != "/spend/logs/v2" {
		t.Fatalf("asked %v", asked)
	}
	q := asked[0].Query()
	if q.Get("session_id") != "research/metro-study/" || q.Has("key_alias") {
		t.Errorf("filters %v, want the project's research sessions", q)
	}
	if q.Get("start_date") != "2026-12-19 00:00:00" || q.Get("end_date") != "2026-12-28 15:00:00" {
		t.Errorf("window %s to %s, want from the day before the project was created to a day ahead", q.Get("start_date"), q.Get("end_date"))
	}
	mustNotContain(t, body, "<html", "9.99", "metro-study-2", "gpt<b>x")
	mustContain(t, body,
		`<section class="usage" id="usage"`, "$0.72", "2 runs", "5 calls", "1 failed",
		"Sat 26 Dec, 14:00", "Sat 26 Dec, 09:00", "Research run",
		"plan, report", "plan, gather-score, synthesize", "claude-best", "gpt&lt;b&gt;x",
		`hx-get="/usage/run?slug=metro-study&amp;run=`+runB+`"`, `hx-trigger="toggle once"`,
		`hx-target="find .usage-calls"`, `href="/usage/run?slug=metro-study&amp;run=`+runA+`"`,
		"forager", `href="/usage"`, "31 min", "20 min")
	mustNotContain(t, body, "older ones may be missing")
	before(t, body, "Sat 26 Dec, 14:00", "Sat 26 Dec, 09:00")
}

func TestProjectUsage_CodingProjectByItsRunKeys(t *testing.T) {
	g := &usageGateway{rows: usageRows()}
	srv := usageServer(t, g, "sk-test")
	_, body := usageGet(t, srv.URL+"/usage/project?slug=robot-arm", true)
	q := g.requests()[0].Query()
	if q.Get("key_alias") != "coder-robot-arm-" || q.Has("session_id") {
		t.Errorf("filters %v, want the project's run keys, which cover runs from before the labels too", q)
	}
	if q.Get("start_date") != "2026-12-09 08:00:00" {
		t.Errorf("start %s, want a day before the project was created", q.Get("start_date"))
	}
	mustNotContain(t, body, "7.77", "robot-arm-2", "0 failed")
	mustContain(t, body, "$1.05", "2 runs", "3 calls", "Coding run", "effort high", "coding-best",
		"Sat 26 Dec, 15:00", "Tue 15 Dec, 10:00", `run=`+runOld)
	before(t, body, "Sat 26 Dec, 15:00", "Tue 15 Dec, 10:00")
}

func TestProjectUsage_NothingYet(t *testing.T) {
	g := &usageGateway{rows: usageRows()}
	srv := usageServer(t, g, "sk-test")
	_, body := usageGet(t, srv.URL+"/usage/project?slug=quiet-study", true)
	mustContain(t, body, `id="usage"`, "No labelled calls yet", "scheff-runner 0.6.0")
	mustNotContain(t, body, "usage-runs")
	if q := g.requests()[0].Query(); q.Get("start_date") != "2024-12-27 15:00:00" {
		t.Errorf("without a creation date the window starts %s, want two years back", q.Get("start_date"))
	}
}

func TestProjectUsage_WhenTheGatewayFails(t *testing.T) {
	cases := []struct {
		name   string
		status int
		key    string
		want   string
	}{
		{"down", http.StatusInternalServerError, "sk-test", "The gateway didn&#39;t answer"},
		{"refused", http.StatusUnauthorized, "sk-test", "The gateway refused the dashboard&#39;s key"},
		{"forbidden", http.StatusForbidden, "sk-test", "The gateway refused the dashboard&#39;s key"},
		{"no key", 0, "", "LITELLM_MASTER_KEY"},
	}
	for _, tc := range cases {
		g := &usageGateway{rows: usageRows(), status: tc.status}
		srv := usageServer(t, g, tc.key)
		code, body := usageGet(t, srv.URL+"/usage/project?slug=metro-study", true)
		if code != http.StatusOK {
			t.Errorf("%s: HTTP %d, want 200 so the section swaps in with its message", tc.name, code)
		}
		if !strings.Contains(body, tc.want) || !strings.Contains(body, `id="usage"`) {
			t.Errorf("%s: body lacks %q:\n%s", tc.name, tc.want, body)
		}
		if tc.key == "" && len(g.requests()) != 0 {
			t.Errorf("%s: asked the gateway without a key", tc.name)
		}
	}
}

func TestProjectUsage_RefusesBadInput(t *testing.T) {
	g := &usageGateway{rows: usageRows()}
	srv := usageServer(t, g, "sk-test")
	for _, tc := range []struct {
		path string
		code int
	}{
		{"/usage/project?slug=..%2Fsecrets", http.StatusBadRequest},
		{"/usage/project", http.StatusBadRequest},
		{"/usage/project?slug=no-such-project", http.StatusNotFound},
		{"/usage/run?slug=metro-study&run=yesterday", http.StatusBadRequest},
		{"/usage/run?slug=metro-study&run=" + url.QueryEscape(runA+"/../x"), http.StatusBadRequest},
		{"/usage/run?slug=Metro&run=" + runA, http.StatusBadRequest},
		{"/usage/run?slug=no-such-project&run=" + runA, http.StatusNotFound},
		{"/usage/run?slug=plain-notes&run=" + runA, http.StatusNotFound},
	} {
		if code, _ := usageGet(t, srv.URL+tc.path, true); code != tc.code {
			t.Errorf("%s: HTTP %d, want %d", tc.path, code, tc.code)
		}
	}
	_, body := usageGet(t, srv.URL+"/usage/project?slug=plain-notes", true)
	mustContain(t, body, `id="usage"`, "research and coding projects")
	if n := len(g.requests()); n != 0 {
		t.Errorf("asked the gateway %d times for refused or plain requests", n)
	}
}

func TestProjectUsage_OwnPageWithoutScripts(t *testing.T) {
	g := &usageGateway{rows: usageRows()}
	srv := usageServer(t, g, "sk-test")
	_, body := usageGet(t, srv.URL+"/usage/project?slug=metro-study", false)
	mustContain(t, body, "<html", `href="/static/site.css"`, `href="/static/usage.css"`,
		`<a href="/project?slug=metro-study">Metro study</a>`, `id="usage"`, "$0.72")
	_, body = usageGet(t, srv.URL+"/usage/run?slug=metro-study&run="+runA, false)
	mustContain(t, body, "<html", `<a href="/project?slug=metro-study">Metro study</a>`, `<a href="/usage/project?slug=metro-study">Usage</a>`,
		"Research run, Sat 26 Dec, 09:00", "09:00:10")
}

func TestRunUsage_ShowsARunsCalls(t *testing.T) {
	g := &usageGateway{rows: usageRows()}
	srv := usageServer(t, g, "sk-test")
	code, body := usageGet(t, srv.URL+"/usage/run?slug=metro-study&run="+runA, true)
	if code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", code, body)
	}
	q := g.requests()[0].Query()
	if q.Get("session_id") != "research/metro-study/"+runA || q.Has("key_alias") {
		t.Errorf("filters %v, want the run's session", q)
	}
	if q.Get("start_date") != "2026-12-26 08:00:00" || q.Get("end_date") != "2026-12-29 09:00:00" {
		t.Errorf("window %s to %s, want an hour before the run started to three days after", q.Get("start_date"), q.Get("end_date"))
	}
	mustNotContain(t, body, "<html", "b-plan", "14:00:05", "Only the newest")
	mustContain(t, body, "research/metro-study/"+runA, "09:00:10", "09:09:00", "09:30:00",
		"plan", "gather-score", "synthesize", "research-utility", "2,103 in", "812 out", "$0.0500", "$0.4000",
		`class="failed"`, "10 s")
	before(t, body, "09:00:10", "09:30:00")
}

func TestRunUsage_CodingRunByItsKey(t *testing.T) {
	// A call the key matched whose session names another run belongs to
	// that run, not this one.
	stray := spendRow("s-1", "2026-12-15T10:05:00", 5, "stray-model", 0.01, "coding/robot-arm/"+runCode, "coder-robot-arm-"+runOld)
	g := &usageGateway{rows: append(usageRows(), stray)}
	srv := usageServer(t, g, "sk-test")
	_, body := usageGet(t, srv.URL+"/usage/run?slug=robot-arm&run="+runOld, true)
	q := g.requests()[0].Query()
	if q.Get("key_alias") != "coder-robot-arm-"+runOld || q.Has("session_id") {
		t.Errorf("filters %v, want the run's key", q)
	}
	// The call has no stage label: the model names it, once.
	mustContain(t, body, "10:00:00", `<span class="usage-call-title">coding-best</span>`, "$0.5000")
	if n := strings.Count(body, "coding-best"); n != 1 {
		t.Errorf("the model shows %d times, want once", n)
	}
	mustNotContain(t, body, "stray-model")
}

func TestRunUsage_NoCalls(t *testing.T) {
	g := &usageGateway{rows: usageRows()}
	srv := usageServer(t, g, "sk-test")
	_, body := usageGet(t, srv.URL+"/usage/run?slug=metro-study&run=20261201T000000Z", true)
	mustContain(t, body, "has no calls for this run")
	mustNotContain(t, body, "usage-call-list")
}

func TestRunUsage_SaysWhenItStoppedAtTheCap(t *testing.T) {
	var rows []map[string]any
	start := time.Date(2026, 12, 26, 9, 0, 10, 0, time.UTC)
	for i := 2000; i > 0; i-- { // newest first
		rows = append(rows, spendRow(fmt.Sprintf("r-%d", i), start.Add(time.Duration(i)*time.Second).Format("2006-01-02T15:04:05"),
			1, "claude-best", 0.001, "research/metro-study/"+runA, "", resTags, "stage:plan"))
	}
	g := &usageGateway{rows: rows}
	srv := usageServer(t, g, "sk-test")
	_, body := usageGet(t, srv.URL+"/usage/run?slug=metro-study&run="+runA, true)
	mustContain(t, body, "Only the newest 2,000 calls are listed.")
}

func TestProjectUsage_SaysWhenItStoppedAtTheCap(t *testing.T) {
	var rows []map[string]any
	start := time.Date(2026, 12, 26, 9, 0, 10, 0, time.UTC)
	for i := usage.DefaultMaxCalls; i > 0; i-- { // newest first
		rows = append(rows, spendRow(fmt.Sprintf("r-%d", i), start.Add(time.Duration(i)*time.Second).Format("2006-01-02T15:04:05"),
			1, "claude-best", 0.001, "research/metro-study/"+runA, "", resTags, "stage:plan"))
	}
	g := &usageGateway{rows: rows}
	srv := usageServer(t, g, "sk-test")
	_, body := usageGet(t, srv.URL+"/usage/project?slug=metro-study", true)
	mustContain(t, body, "10,000 calls", "This counts the newest 10,000 calls; older ones may be missing.")
}

func TestProjectUsage_WhenTheGatewayIsUnreachable(t *testing.T) {
	srv := usageServerAt(t, "http://127.0.0.1:1", "sk-test")
	code, body := usageGet(t, srv.URL+"/usage/project?slug=metro-study", true)
	if code != http.StatusOK {
		t.Errorf("HTTP %d", code)
	}
	mustContain(t, body, `id="usage"`, "The gateway didn&#39;t answer. Try again")
}

func TestUsagePages_CarryThePolicy(t *testing.T) {
	g := &usageGateway{rows: usageRows(), totals: usageTotals()}
	srv := usageServer(t, g, "sk-test")
	for _, path := range []string{"/usage", "/usage/project?slug=metro-study", "/usage/run?slug=metro-study&run=" + runA} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got := resp.Header.Get("Content-Security-Policy"); got != codingCSP {
			t.Errorf("%s: policy %q, want the coding page's (no inline script)", path, got)
		}
	}
}

func TestUsagePage_PeriodTotals(t *testing.T) {
	g := &usageGateway{totals: usageTotals()}
	srv := usageServer(t, g, "sk-test")
	code, body := usageGet(t, srv.URL+"/usage", false)
	if code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", code, body)
	}
	asked := g.requests()
	if len(asked) != 31 {
		t.Fatalf("asked %d times, want the period once and each of its 30 days", len(asked))
	}
	if q := asked[0].Query(); asked[0].Path != "/spend/tags" || q.Get("start_date") != "2026-11-28" || q.Get("end_date") != "2026-12-27" {
		t.Errorf("first ask %s?%s, want the last 30 days", asked[0].Path, asked[0].RawQuery)
	}
	days := map[string]bool{}
	for _, u := range asked[1:] {
		q := u.Query()
		if q.Get("start_date") != q.Get("end_date") {
			t.Errorf("a day's ask spans %s to %s", q.Get("start_date"), q.Get("end_date"))
		}
		days[q.Get("start_date")] = true
	}
	if len(days) != 30 || !days["2026-11-28"] || !days["2026-12-27"] {
		t.Errorf("days asked: %v", days)
	}
	mustContain(t, body, "<html", `href="/static/usage.css"`, "Last 30 days", "$6.10", "100 labelled calls",
		`<a href="/project?slug=robot-arm#usage">Robot arm</a>`, `<a href="/project?slug=metro-study#usage">Metro study</a>`,
		"gone-project", "By project", "By service", "Coding agent", "Research runner", "Forager", "By kind", "By stage",
		"By effort", "74%", "26%", "under 1%", "By day", "$1.27", `aria-current="page"`, `href="/usage?period=7d"`, `href="/usage?period=all"`)
	mustNotContain(t, body, "User-Agent", `<a href="/project?slug=gone-project`, "By owner", `href="/project?slug=plan#usage"`)
	before(t, body, "Robot arm", "Metro study")
	before(t, body, "2026-12-27", "2026-12-26")
	if n := strings.Count(body, `<li class="usage-day"`); n != 30 {
		t.Errorf("%d days listed, want 30", n)
	}
	mustContain(t, body, `style="width: 100%"`, `style="width: 24%"`,
		`<span class="usage-day-spend">$1.27</span>`, `<span class="usage-day-spend zero">$0.00</span>`)
	if n := strings.Count(body, `usage-day-spend zero`); n != 28 {
		t.Errorf("%d days marked as without spend, want 28", n)
	}
}

func TestUsagePage_AllTimeAndOddPeriods(t *testing.T) {
	g := &usageGateway{totals: usageTotals()}
	srv := usageServer(t, g, "sk-test")
	_, body := usageGet(t, srv.URL+"/usage?period=all", false)
	asked := g.requests()
	if len(asked) != 1 || len(asked[0].Query()) != 0 {
		t.Fatalf("all time asked %v, want once without dates", asked)
	}
	mustContain(t, body, "All time", "$6.10")
	mustNotContain(t, body, "By day")

	g = &usageGateway{totals: usageTotals()}
	srv = usageServer(t, g, "sk-test")
	_, body = usageGet(t, srv.URL+"/usage?period=%3Cscript%3E", false)
	mustContain(t, body, "Last 30 days")
	mustNotContain(t, body, "<script>alert", "%3Cscript")
}

func TestUsagePage_NoCallsInThePeriod(t *testing.T) {
	g := &usageGateway{totals: map[string][]map[string]any{}}
	srv := usageServer(t, g, "sk-test")
	_, body := usageGet(t, srv.URL+"/usage", false)
	mustContain(t, body, "No labelled calls in this period.")
	mustNotContain(t, body, "By day", "By project")
	if n := len(g.requests()); n != 1 {
		t.Errorf("asked %d times, want once: an empty period has no days to ask for", n)
	}
}

func TestUsagePage_ADayTheGatewayDoesntAnswer(t *testing.T) {
	g := &usageGateway{totals: usageTotals(), failDays: true}
	srv := usageServer(t, g, "sk-test")
	_, body := usageGet(t, srv.URL+"/usage", false)
	mustContain(t, body, "$6.10", "By project", "By day", "The gateway didn&#39;t answer for every day")
	mustNotContain(t, body, `<li class="usage-day"`)
}

func TestUsagePage_WhenTheGatewayFails(t *testing.T) {
	g := &usageGateway{status: http.StatusBadGateway}
	srv := usageServer(t, g, "sk-test")
	code, body := usageGet(t, srv.URL+"/usage", false)
	if code != http.StatusOK {
		t.Errorf("HTTP %d", code)
	}
	mustContain(t, body, "<html", "The gateway didn&#39;t answer")
	if n := len(g.requests()); n != 1 {
		t.Errorf("asked %d times after the first failure, want 1", n)
	}
}

func TestProjectPages_LoadTheirUsage(t *testing.T) {
	g := &usageGateway{rows: usageRows()}
	srv := usageServer(t, g, "sk-test")
	page := pageBody(t, srv.URL+"/project?slug=metro-study")
	mustContain(t, page, `id="usage"`, `hx-get="/usage/project?slug=metro-study"`, `hx-trigger="revealed"`,
		`href="/static/usage.css"`, `href="/usage/project?slug=metro-study"`)
	// The coding project, without the coding service: the plain project page.
	mustContain(t, pageBody(t, srv.URL+"/project?slug=robot-arm"), `hx-get="/usage/project?slug=robot-arm"`)
	mustNotContain(t, pageBody(t, srv.URL+"/project?slug=plain-notes"), `id="usage"`)
	if n := len(g.requests()); n != 0 {
		t.Errorf("the pages asked the gateway %d times themselves; the section loads on its own", n)
	}
	mustContain(t, pageBody(t, srv.URL+"/projects"), `href="/usage"`)
	mustContain(t, pageBody(t, srv.URL+"/help"), `href="/usage"`)
}

func TestCodingPage_LoadsItsUsage(t *testing.T) {
	srv, _ := codingServer(t, "")
	_, body := getBody(t, http.DefaultClient, srv.URL+"/project?slug=hub-tidy")
	mustContain(t, body, `hx-get="/usage/project?slug=hub-tidy"`, `href="/static/usage.css"`)
	// A coding service that doesn't answer doesn't take the section away.
	srv, _ = codingServer(t, "http://127.0.0.1:1")
	_, body = getBody(t, http.DefaultClient, srv.URL+"/project?slug=hub-tidy")
	mustContain(t, body, `hx-get="/usage/project?slug=hub-tidy"`)
}

func TestProjectWindow(t *testing.T) {
	day := 24 * time.Hour
	for _, tc := range []struct {
		name    string
		created any
		from    time.Time
	}{
		{"a date", "2026-12-20", time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)},
		{"a time with its zone", "2026-12-10T08:00:00-05:00", time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)},
		{"a parsed time", time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC), time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)},
		{"none", nil, usageNow.Add(-730 * day)},
		{"not a date", "last week", usageNow.Add(-730 * day)},
		{"after now", "2027-01-05", usageNow.Add(-730 * day)},
	} {
		fm := map[string]any{}
		if tc.created != nil {
			fm["created"] = tc.created
		}
		from, to := projectWindow(fm, usageNow)
		if !from.Equal(tc.from) || !to.Equal(usageNow.Add(day)) {
			t.Errorf("%s: %s to %s, want %s to %s", tc.name, from, to, tc.from, usageNow.Add(day))
		}
	}
}

func TestUsageFormats(t *testing.T) {
	sec := time.Second
	for _, tc := range []struct{ got, want string }{
		{usageMoney(0), "$0.00"},
		{usageMoney(0.004), "under $0.01"},
		{usageMoney(0.72), "$0.72"},
		{usageMoney(1234.5), "$1,234.50"},
		{usageMoney(-1.5), "-$1.50"},
		{usageCallMoney(0), "$0.0000"},
		{usageCallMoney(0.00004), "under $0.0001"},
		{usageCallMoney(0.05), "$0.0500"},
		{usageShare(0), "0%"},
		{usageShare(0.004), "under 1%"},
		{usageShare(0.006), "1%"},
		{usageShare(0.7377), "74%"},
		{usageShare(1), "100%"},
		{usageDuration(2500 * time.Millisecond), "2.5 s"},
		{usageDuration(2 * sec), "2 s"},
		{usageDuration(7500 * time.Millisecond), "7.5 s"},
		{usageDuration(10 * sec), "10 s"},
		{usageDuration(45 * sec), "45 s"},
		{usageDuration(59*sec + 600*time.Millisecond), "1 min"},
		{usageDuration(90 * sec), "2 min"},
		{usageDuration(59 * time.Minute), "59 min"},
		{usageDuration(59*time.Minute + 40*sec), "1 h"},
		{usageDuration(62 * time.Minute), "1 h 2 min"},
		{usageDuration(3 * time.Hour), "3 h"},
		{usageWhen(time.Date(2026, 12, 26, 14, 0, 5, 0, time.UTC), usageNow), "Sat 26 Dec, 14:00"},
		{usageWhen(time.Date(2025, 12, 31, 10, 0, 0, 0, time.UTC), usageNow), "Wed 31 Dec 2025, 10:00"},
		{usageCallTime(time.Date(2026, 12, 26, 23, 59, 0, 0, time.UTC), time.Date(2026, 12, 26, 23, 50, 0, 0, time.UTC), usageNow), "23:59:00"},
		{usageCallTime(time.Date(2026, 12, 27, 0, 10, 5, 0, time.UTC), time.Date(2026, 12, 26, 23, 50, 0, 0, time.UTC), usageNow), "Sun 27 Dec, 00:10:05"},
		{usageCallTime(time.Date(2027, 12, 26, 9, 0, 0, 0, time.UTC), time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC), usageNow), "Sun 26 Dec, 09:00:00"},
		{dayRange(time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)), "28 Nov to 27 Dec 2026"},
		{dayRange(time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)), "20 Dec 2026 to 2 Jan 2027"},
		{countOf(1, "run"), "1 run"},
		{countOf(0, "run"), "0 runs"},
		{countOf(1200, "call"), "1,200 calls"},
		{commas(999), "999"},
		{commas(1000), "1,000"},
		{commas(1234567), "1,234,567"},
		{commas(-1234), "-1,234"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
	// Times show in the dashboard's zone.
	toronto, err := time.LoadLocation("America/Toronto")
	if err != nil {
		t.Fatal(err)
	}
	if got := usageWhen(time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC), usageNow.In(toronto)); got != "Sat 26 Dec, 09:00" {
		t.Errorf("in Toronto: %q", got)
	}
}
