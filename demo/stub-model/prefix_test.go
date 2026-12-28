package main

import (
	"net/http"
	"testing"
)

// The dashboard puts LiteLLM's "sk-" in front of its gateway keys, as
// every real gateway key starts with it. The stub, standing in for the
// gateway, takes its key with that prefix too, and nothing else new.
func TestAuthTakesTheKeyWithLiteLLMsPrefix(t *testing.T) {
	h := newServer(testKey)
	for _, path := range []string{"/v1/models", "/v1/embeddings", "/spend/tags"} {
		method, body := "GET", ""
		if path == "/v1/embeddings" {
			method, body = "POST", `{"model":"openai-embed","input":["q"]}`
		}
		if rec := do(t, h, method, path, "Bearer sk-"+testKey, body); rec.Code != http.StatusOK {
			t.Errorf("%s with the sk- key: got %d, want 200", path, rec.Code)
		}
		for _, auth := range []string{"Bearer sk-", "Bearer sk-wrong", "Bearer sk-sk-" + testKey, "sk-" + testKey} {
			if rec := do(t, h, method, path, auth, body); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s with auth %q: got %d, want 401", path, auth, rec.Code)
			}
		}
	}
	if rec := do(t, newServer(""), "GET", "/v1/models", "Bearer sk-", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("empty key with a bare sk-: got %d, want 401", rec.Code)
	}
}
