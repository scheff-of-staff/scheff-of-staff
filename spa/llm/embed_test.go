package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The search query's embedding is the dashboard's one model call; it
// carries usage labels so the gateway's spend log can count search
// (contracts §5, "Usage labels").
func TestEmbedSendsTheUsageLabels(t *testing.T) {
	var got http.Header
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		if r.URL.Path != "/embeddings" {
			t.Errorf("path %q", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"index": 0, "embedding": []float32{0.5, -1}}}})
	}))
	defer srv.Close()

	vectors, err := New(srv.URL, "sk-search", "unused").Embed(context.Background(), "openai-embed", []string{"a query"})
	if err != nil {
		t.Fatal(err)
	}
	if len(vectors) != 1 || len(vectors[0]) != 2 || vectors[0][0] != 0.5 {
		t.Fatalf("vectors %v", vectors)
	}
	if v := got.Get("x-litellm-tags"); v != "service:dashboard,kind:search,stage:query" {
		t.Errorf("tags header %q", v)
	}
	if _, ok := got["X-Litellm-Session-Id"]; ok {
		t.Error("a search query is no run: no session")
	}
	if v := got.Get("Authorization"); v != "Bearer sk-search" {
		t.Errorf("authorization %q", v)
	}
	if v := got.Get("Content-Type"); v != "application/json" {
		t.Errorf("content type %q", v)
	}
	if body["model"] != "openai-embed" {
		t.Errorf("body %v", body)
	}
}
