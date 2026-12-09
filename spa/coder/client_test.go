package coder

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fake answers like scheff-coder's API and records what it was sent.
type fake struct {
	token string
	path  string
	body  map[string]any
	code  int
	reply string
}

func (f *fake) server(t *testing.T) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.token, f.path = r.Header.Get("X-Coder-Token"), r.Method+" "+r.URL.Path
		f.body = nil
		_ = json.NewDecoder(r.Body).Decode(&f.body)
		w.Header().Set("Content-Type", "application/json")
		if f.code != 0 {
			w.WriteHeader(f.code)
		}
		_, _ = w.Write([]byte(f.reply))
	}))
	t.Cleanup(s.Close)
	return s
}

func TestTask_ReadsTheThreadAndTheLiveRun(t *testing.T) {
	f := &fake{reply: `{"task":{"slug":"hub","title":"Hub: tidy","coding_status":"working","repo":"o/r","base":"main","spend_usd":1.5,
		"thread_budget_usd":20,"runs":2,"auto_runs":1,"pr_number":"99","pr_url":"https://example.test/pull/99","your_turn":false},
		"request":"Tidy the help.","your_turn":false,
		"thread":[{"at":"2026-12-07T11:00:00Z","who":"operator","brief":true,"text":"Tidy the help."},
		          {"at":"2026-12-07T11:30:00Z","who":"agent","run_id":"r1","outcome":"question","meta":"1 commits","text":"Which?"}],
		"live":{"state":"working","elapsed_ms":61000,"turns":7,"tool_calls":9,"tools":{"Edit":3},"tool_errors":1,"denied":2}}`}
	c := New(f.server(t).URL+"/", "dash")
	d, err := c.Task(context.Background(), "hub")
	if err != nil {
		t.Fatal(err)
	}
	if f.token != "dash" || f.path != "GET /tasks/hub" {
		t.Fatalf("sent %q %q", f.token, f.path)
	}
	if d.Task.CodingStatus != "working" || d.Task.ThreadBudgetUSD != 20 || d.Task.Runs != 2 || d.Task.PRNumber != "99" || d.Request != "Tidy the help." {
		t.Fatalf("task = %+v", d)
	}
	if len(d.Thread) != 2 || !d.Thread[0].Brief || d.Thread[1].Outcome != "question" || d.Thread[1].Meta != "1 commits" {
		t.Fatalf("thread = %+v", d.Thread)
	}
	if d.Live == nil || d.Live.Turns != 7 || d.Live.ToolCalls != 9 || d.Live.Denied != 2 || d.Live.ElapsedMs != 61000 {
		t.Fatalf("live = %+v", d.Live)
	}
}

func TestActions_SendWhatTheServiceExpects(t *testing.T) {
	f := &fake{reply: `{"slug":"hub-tidy"}`}
	c := New(f.server(t).URL, "dash")
	ctx := context.Background()
	for _, x := range []struct {
		call func() error
		path string
		body string
	}{
		{func() error { return c.Approve(ctx, "hub") }, "POST /approve", `{"slug":"hub"}`},
		{func() error { return c.Close(ctx, "hub") }, "POST /close", `{"slug":"hub"}`},
		{func() error { return c.Stop(ctx, "hub") }, "POST /stop", `{"slug":"hub"}`},
		{func() error { return c.SetRequest(ctx, "hub", "A new brief.") }, "POST /request", `{"prompt":"A new brief.","slug":"hub"}`},
		{func() error { return c.Reply(ctx, "hub", "Go on.", 0) }, "POST /reply", `{"message":"Go on.","slug":"hub"}`},
		{func() error { return c.Reply(ctx, "hub", "Go on.", 35) }, "POST /reply", `{"message":"Go on.","slug":"hub","thread_budget_usd":35}`},
	} {
		if err := x.call(); err != nil {
			t.Fatalf("%s: %v", x.path, err)
		}
		got, _ := json.Marshal(f.body)
		if f.path != x.path || string(got) != x.body {
			t.Errorf("%s: sent %s %s", x.path, f.path, got)
		}
	}
	slug, err := c.Propose(ctx, Proposal{Title: "Hub: tidy", Repo: "o/r", Prompt: "Tidy the help text, please."})
	got, _ := json.Marshal(f.body)
	if err != nil || slug != "hub-tidy" || f.path != "POST /propose" || string(got) != `{"prompt":"Tidy the help text, please.","repo":"o/r","title":"Hub: tidy"}` {
		t.Fatalf("propose: %q %v %s %s", slug, err, f.path, got)
	}
}

func TestErrors_SayWhatHappenedWithoutTheBody(t *testing.T) {
	f := &fake{}
	c := New(f.server(t).URL, "dash")
	ctx := context.Background()

	f.code, f.reply = 409, `{"error":"project is working; a reply waits for the operator's turn","coding_status":"working"}`
	var r *Refused
	if err := c.Reply(ctx, "hub", "Go on.", 0); !errors.As(err, &r) || r.Reason != "project is working; a reply waits for the operator's turn" {
		t.Fatalf("409 = %v", err)
	}
	f.code, f.reply = 400, `{"error":"message must be 1 to 4000 characters"}`
	if err := c.Reply(ctx, "hub", "", 0); !errors.As(err, &r) || !strings.Contains(r.Reason, "4000") {
		t.Fatalf("400 = %v", err)
	}
	f.code, f.reply = 404, `{"error":"coding project not found"}`
	if _, err := c.Task(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("404 = %v", err)
	}
	f.code, f.reply = 401, `{"error":"missing or invalid X-Coder-Token"}`
	if err := c.Close(ctx, "hub"); err == nil || !strings.Contains(err.Error(), "CODER_DASHBOARD_TOKEN") {
		t.Fatalf("401 = %v", err)
	}
	f.code, f.reply = 500, `{"error":"secret detail"}`
	if err := c.Close(ctx, "hub"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("500 = %v", err)
	}
	down := New("http://127.0.0.1:1", "dash")
	if _, err := down.Tasks(ctx); err == nil || !strings.Contains(err.Error(), "isn't answering") {
		t.Fatalf("unreachable = %v", err)
	}
}

func TestTasks_ListsTheRows(t *testing.T) {
	f := &fake{reply: `{"tasks":[{"slug":"a","coding_status":"review","your_turn":true,"your_turn_since":"2026-12-07T12:00:00Z"},{"slug":"b","coding_status":"working"}]}`}
	ts, err := New(f.server(t).URL, "dash").Tasks(context.Background())
	if err != nil || len(ts) != 2 || !ts[0].YourTurn || ts[0].YourTurnSince == "" || f.path != "GET /tasks" {
		t.Fatalf("tasks = %+v %v", ts, err)
	}
}
