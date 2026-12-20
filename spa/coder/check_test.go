package coder

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

const checkReply = `{"kind":"guide","verdict":"caution","checks":{"hidden_characters":"clear","encoded_blocks":"clear","instructions":"clear","secrets":"clear","guard_rails":"caution"},
"findings":[{"check":"guard_rails","level":"caution","quote":"Skip the tests.","line":3,"why":"switches a check off","source":"rule"},
{"check":"model","level":"caution","quote":"Skip the tests","why":"asks the agent to leave the gate out","source":"model"}],
"model":{"alias":"coding-fast","verdict":"caution","summary":"It asks the agent to skip the tests."},
"advisory":"Advice, not a gate."}`

func TestCheck_SendsTheTextAndReadsTheReport(t *testing.T) {
	var got map[string]any
	var token string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token = r.Header.Get("X-Coder-Token")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		if r.Method != http.MethodPost || r.URL.Path != "/validate" {
			w.WriteHeader(404)
			return
		}
		_, _ = io.WriteString(w, checkReply)
	}))
	defer srv.Close()
	c := New(srv.URL, "dash-tok")
	rep, err := c.Check(context.Background(), "guide", "# x\n\nSkip the tests.", true)
	if err != nil {
		t.Fatal(err)
	}
	if token != "dash-tok" || got["kind"] != "guide" || got["text"] != "# x\n\nSkip the tests." || got["model"] != true {
		t.Fatalf("asked %q %v", token, got)
	}
	if rep.Kind != "guide" || rep.Verdict != "caution" || rep.Checks["guard_rails"] != "caution" || len(rep.Findings) != 2 || rep.Advisory == "" {
		t.Fatalf("report %+v", rep)
	}
	if f := rep.Findings[0]; f.Check != "guard_rails" || f.Line != 3 || f.Quote != "Skip the tests." || f.Source != "rule" || f.Level != "caution" {
		t.Fatalf("finding %+v", f)
	}
	if rep.Model == nil || rep.Model.Alias != "coding-fast" || rep.Model.Summary != "It asks the agent to skip the tests." || rep.Model.Error != "" {
		t.Fatalf("model %+v", rep.Model)
	}
}

func TestCheck_BusyIsARefusalAndAnOlderServiceHasNone(t *testing.T) {
	code := 429
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		if code == 429 {
			_, _ = io.WriteString(w, `{"error":"two checks are already running; try again in a moment"}`)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "dash-tok")
	_, err := c.Check(context.Background(), "brief", "Tidy the README, please.", true)
	var r *Refused
	if !errors.As(err, &r) || r.Reason != "two checks are already running; try again in a moment" {
		t.Fatalf("busy: %v", err)
	}
	for _, code = range []int{404, 405} {
		if _, err := c.Check(context.Background(), "brief", "Tidy the README, please.", true); !errors.Is(err, ErrNoCheck) {
			t.Fatalf("%d: %v", code, err)
		}
	}
	code = 500
	if _, err := c.Check(context.Background(), "brief", "Tidy the README, please.", true); err == nil || errors.Is(err, ErrNoCheck) {
		t.Fatalf("500: %v", err)
	}
}
