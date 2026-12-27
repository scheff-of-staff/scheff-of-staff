package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// The dashboard's usage pages read the gateway's spend log. The stub
// keeps none, so it answers with an empty one: the pages show their
// empty states, not an error.

func TestSpendLogIsEmpty(t *testing.T) {
	h := newServer(testKey)
	rec := do(t, h, "GET", "/spend/logs/v2?start_date=2026-12-01+00%3A00%3A00&end_date=2026-12-27+00%3A00%3A00&page=1&page_size=1000&session_id=research%2Fbike-lane-uptake%2F", "Bearer "+testKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("spend log: got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("spend log content type %q", ct)
	}
	var out struct {
		Data  []json.RawMessage `json:"data"`
		Total *int              `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("spend log: %v in %s", err, rec.Body)
	}
	if out.Data == nil || len(out.Data) != 0 {
		t.Errorf("spend log data %s, want an empty list", rec.Body)
	}
	if out.Total == nil || *out.Total != 0 {
		t.Errorf("spend log total missing or not zero: %s", rec.Body)
	}
}

func TestSpendTagsAreEmpty(t *testing.T) {
	h := newServer(testKey)
	for _, path := range []string{"/spend/tags", "/spend/tags?start_date=2026-12-01&end_date=2026-12-27"} {
		rec := do(t, h, "GET", path, "Bearer "+testKey, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: got %d", path, rec.Code)
		}
		if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
			t.Errorf("%s: got %s, want an empty list", path, got)
		}
	}
}

func TestSpendNeedsTheKey(t *testing.T) {
	h := newServer(testKey)
	for _, path := range []string{"/spend/logs/v2", "/spend/tags"} {
		for _, auth := range []string{"", "Bearer wrong", testKey} {
			if rec := do(t, h, "GET", path, auth, ""); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s with auth %q: got %d, want 401", path, auth, rec.Code)
			}
		}
	}
}

func TestSpendIsReadOnly(t *testing.T) {
	h := newServer(testKey)
	for _, path := range []string{"/spend/logs/v2", "/spend/tags"} {
		if rec := do(t, h, "POST", path, "Bearer "+testKey, `{}`); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: got %d, want 405", path, rec.Code)
		}
	}
}
