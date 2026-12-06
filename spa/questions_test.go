package main

// R4: the research runner can stop and ask; the dashboard's Questions page
// lists what it's waiting on and sends the answers back (runner POST
// /answer, with the answer-only token). Answering swaps the card in place.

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

	"github.com/scheff-of-staff/scheff-of-staff/spa/runner"
)

type fakeRunner struct {
	mu       sync.Mutex
	open     bool
	answered []string
	refuse   string
	tokens   []string
}

func (f *fakeRunner) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens = append(f.tokens, r.Header.Get("X-Runner-Token"))
	if r.Header.Get("X-Runner-Token") != "answer-tok" {
		w.WriteHeader(401)
		return
	}
	switch {
	case r.Method == "GET" && r.URL.Path == "/questions":
		waiting := []map[string]any{}
		if f.open {
			waiting = append(waiting, map[string]any{"slug": "deep-dive", "title": "Deep dive", "stage": "clarify",
				"questions": []string{"Which network, metro or long-haul?", "Since what year?"}, "asked_at": "2026-12-06T10:00:00Z"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"waiting": waiting})
	case r.Method == "GET" && r.URL.Path == "/housekeeper":
		_ = json.NewEncoder(w).Encode(map[string]any{"enabled": true, "dry_run": true, "every_hours": 24,
			"last": map[string]any{"at": "2026-12-06T09:00:00Z", "dry_run": true,
				"counts": map[string]int{"prune-state": 1, "delete-finding": 3, "fold-finding": 2}}})
	case r.Method == "POST" && r.URL.Path == "/answer":
		var body struct {
			Slug    string   `json:"slug"`
			Answers []string `json:"answers"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if f.refuse != "" {
			w.WriteHeader(409)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": f.refuse})
			return
		}
		f.answered = body.Answers
		f.open = false
		_ = json.NewEncoder(w).Encode(map[string]any{"slug": body.Slug, "resuming": true})
	default:
		w.WriteHeader(404)
	}
}

func questionsServer(t *testing.T, withRunner bool) (*httptest.Server, *fakeRunner, string) {
	t.Helper()
	root := t.TempDir()
	p := filepath.Join(root, "04_Projects", "deep-dive.md")
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, []byte("---\ntype: project\nkind: research\ntitle: Deep dive\nstatus: active\nresearch_status: awaiting-input\nquestions_open: 2\n---\n\nBody.\n"), 0o644)
	fr := &fakeRunner{open: true}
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

func TestQuestionsPageListsWhatTheRunnerWaitsOn(t *testing.T) {
	srv, _, _ := questionsServer(t, true)
	body := pageBody(t, srv.URL+"/questions")
	for _, want := range []string{"Deep dive", "Which network, metro or long-haul?", "Since what year?",
		`name="answer"`, `maxlength="1000"`, `href="/project?slug=deep-dive"`, "/static/site.css"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q:\n%s", want, body)
		}
	}
	if strings.Count(body, "<textarea") != 2 {
		t.Fatalf("want one answer box per question:\n%s", body)
	}
}

func TestAnsweringSwapsTheCardInPlace(t *testing.T) {
	srv, fr, _ := questionsServer(t, true)
	resp, body := htmxPost(t, srv.URL+"/api/answer-questions", url.Values{
		"slug": {"deep-dive"}, "answer": {"metro fibre", "2020"}})
	if resp.StatusCode != 200 {
		t.Fatalf("status %d:\n%s", resp.StatusCode, body)
	}
	assertNoReload(t, body)
	if strings.Join(fr.answered, "|") != "metro fibre|2020" {
		t.Fatalf("runner got %v", fr.answered)
	}
	if !strings.Contains(body, "resuming") || !strings.Contains(body, `id="q-deep-dive"`) || strings.Contains(body, "<textarea") {
		t.Fatalf("answered card:\n%s", body)
	}
}

func TestARefusalKeepsTheAnswers(t *testing.T) {
	srv, fr, _ := questionsServer(t, true)
	fr.refuse = "2 answer(s) for 3 question(s)"
	_, body := htmxPost(t, srv.URL+"/api/answer-questions", url.Values{
		"slug": {"deep-dive"}, "answer": {"metro fibre", "2020"}})
	if !strings.Contains(body, "2 answer(s) for 3 question(s)") || !strings.Contains(body, "metro fibre") || !strings.Contains(body, "<textarea") {
		t.Fatalf("refusal card:\n%s", body)
	}
}

func TestAnswerFormRejectsBadInputBeforeTheRunner(t *testing.T) {
	srv, fr, _ := questionsServer(t, true)
	for _, form := range []url.Values{
		{"slug": {"../x"}, "answer": {"a"}},
		{"slug": {"deep-dive"}, "answer": {strings.Repeat("x", 1001), "b"}},
	} {
		resp, _ := htmxPost(t, srv.URL+"/api/answer-questions", form)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%v: status %d", form, resp.StatusCode)
		}
	}
	if fr.answered != nil {
		t.Fatal("bad input reached the runner")
	}
}

func TestQuestionsWithoutARunner(t *testing.T) {
	srv, _, _ := questionsServer(t, false)
	body := pageBody(t, srv.URL+"/questions")
	if !strings.Contains(body, "research runner isn't set up") {
		t.Fatalf("no-runner note missing:\n%s", body)
	}
}

func TestDashboardShowsQuestionsWaiting(t *testing.T) {
	srv, _, _ := questionsServer(t, true)
	body := pageBody(t, srv.URL+"/")
	if !strings.Contains(body, `href="/questions"`) || !strings.Contains(body, "1 research project waiting for your answers") {
		t.Fatalf("dashboard notice missing")
	}
	resp, err := http.Get(srv.URL + "/project?slug=deep-dive")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(b), `href="/questions#q-deep-dive"`) {
		t.Fatalf("project page doesn't link to its questions")
	}
}

func TestDashboardShowsTheHousekeepersLastRun(t *testing.T) {
	srv, _, _ := questionsServer(t, true)
	body := pageBody(t, srv.URL+"/")
	for _, want := range []string{"Housekeeper (dry run)", "would prune 1 saved state", "remove 3 irrelevant findings", "fold 2 noted findings"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q", want)
		}
	}
}

func TestDashboardWithoutTheRunnerHasNoHousekeeperLine(t *testing.T) {
	srv, _, _ := questionsServer(t, false)
	if body := pageBody(t, srv.URL+"/"); strings.Contains(body, "Housekeeper") {
		t.Fatal("housekeeper line without a runner")
	}
}

func TestHousekeeperLineWording(t *testing.T) {
	at := "2026-12-06T09:00:00Z"
	cases := []struct {
		s    runner.HousekeeperSummary
		want string
	}{
		{runner.HousekeeperSummary{Enabled: false}, ""},
		{runner.HousekeeperSummary{Enabled: true, DryRun: true}, "Housekeeper (dry run): first run soon."},
		{runner.HousekeeperSummary{Enabled: true, Last: &runner.HousekeeperRun{At: at}}, "Housekeeper · Sun 6 Dec: nothing to tidy."},
		{runner.HousekeeperSummary{Enabled: true, Last: &runner.HousekeeperRun{At: at, Counts: map[string]int{"delete-finding": 1, "expire-waiting": 1, "prune-state": 1}}},
			"Housekeeper · Sun 6 Dec: pruned 1 saved state, stopped 1 project that waited too long, removed 1 irrelevant finding."},
	}
	for _, c := range cases {
		if got := housekeeperLine(&c.s); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}
