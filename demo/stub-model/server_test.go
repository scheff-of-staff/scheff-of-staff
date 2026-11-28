package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testKey = "not-a-secret"

func do(t *testing.T, h http.Handler, method, path, auth, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthzNeedsNoAuth(t *testing.T) {
	rec := do(t, newServer(testKey), "GET", "/healthz", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz: got %d", rec.Code)
	}
}

func TestAuthRequired(t *testing.T) {
	h := newServer(testKey)
	for _, path := range []string{"/v1/models", "/v1/chat/completions", "/v1/embeddings", "/chat/completions", "/embeddings"} {
		for _, auth := range []string{"", "Bearer wrong", "Basic " + testKey, testKey} {
			rec := do(t, h, "POST", path, auth, `{}`)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s with auth %q: got %d, want 401", path, auth, rec.Code)
			}
		}
	}
}

func TestEmptyKeyRefusesEverything(t *testing.T) {
	rec := do(t, newServer(""), "GET", "/v1/models", "Bearer ", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("empty key: got %d, want 401", rec.Code)
	}
}

func TestModelsListsGatewayAliases(t *testing.T) {
	rec := do(t, newServer(testKey), "GET", "/v1/models", "Bearer "+testKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d", rec.Code)
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, m := range out.Data {
		got[m.ID] = true
	}
	for _, want := range []string{"openai-fast", "openai-best", "claude-fast", "claude-best", "openai-embed", "research-utility"} {
		if !got[want] {
			t.Errorf("models list is missing %s", want)
		}
	}
}

func TestChatCompletionShape(t *testing.T) {
	h := newServer(testKey)
	body := `{"model":"openai-fast","messages":[{"role":"system","content":"Say hello."},{"role":"user","content":"hi"}]}`
	for _, path := range []string{"/v1/chat/completions", "/chat/completions"} {
		rec := do(t, h, "POST", path, "Bearer "+testKey, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: got %d: %s", path, rec.Code, rec.Body)
		}
		var out struct {
			Object  string `json:"object"`
			Model   string `json:"model"`
			Choices []struct {
				Message struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"message"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.Object != "chat.completion" || out.Model != "openai-fast" {
			t.Errorf("object/model: %q %q", out.Object, out.Model)
		}
		if len(out.Choices) != 1 || out.Choices[0].Message.Role != "assistant" || out.Choices[0].Message.Content == "" {
			t.Errorf("choices: %+v", out.Choices)
		}
		if out.Choices[0].FinishReason != "stop" {
			t.Errorf("finish_reason: %q", out.Choices[0].FinishReason)
		}
		if out.Usage.PromptTokens <= 0 || out.Usage.CompletionTokens <= 0 {
			t.Errorf("usage should be estimated: %+v", out.Usage)
		}
	}
}

func TestChatRejectsBadRequests(t *testing.T) {
	h := newServer(testKey)
	cases := []struct {
		name, method, body string
		want               int
	}{
		{"get", "GET", "", http.StatusMethodNotAllowed},
		{"not json", "POST", "{", http.StatusBadRequest},
		{"no messages", "POST", `{"model":"openai-fast","messages":[]}`, http.StatusBadRequest},
	}
	for _, c := range cases {
		rec := do(t, h, c.method, "/v1/chat/completions", "Bearer "+testKey, c.body)
		if rec.Code != c.want {
			t.Errorf("%s: got %d, want %d", c.name, rec.Code, c.want)
		}
	}
}

func TestChatRejectsOversizedBody(t *testing.T) {
	big := `{"model":"m","messages":[{"role":"user","content":"` + strings.Repeat("a", maxBody) + `"}]}`
	req := httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewReader([]byte(big)))
	req.Header.Set("Authorization", "Bearer "+testKey)
	rec := httptest.NewRecorder()
	newServer(testKey).ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("got %d, want 413", rec.Code)
	}
}

func TestUnknownPath(t *testing.T) {
	rec := do(t, newServer(testKey), "GET", "/v1/nope", "Bearer "+testKey, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("got %d, want 404", rec.Code)
	}
}

func TestEmbeddingsEndpoint(t *testing.T) {
	h := newServer(testKey)
	for _, tc := range []struct {
		body string
		n    int
	}{
		{`{"model":"openai-embed","input":"one text"}`, 1},
		{`{"model":"openai-embed","input":["a","b","c"]}`, 3},
	} {
		for _, path := range []string{"/v1/embeddings", "/embeddings"} {
			rec := do(t, h, "POST", path, "Bearer "+testKey, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: got %d: %s", path, rec.Code, rec.Body)
			}
			var out struct {
				Object string `json:"object"`
				Data   []struct {
					Index     int       `json:"index"`
					Embedding []float64 `json:"embedding"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if out.Object != "list" || len(out.Data) != tc.n {
				t.Fatalf("%s: object %q, %d vectors, want %d", path, out.Object, len(out.Data), tc.n)
			}
			for i, d := range out.Data {
				if d.Index != i || len(d.Embedding) != embedDim {
					t.Errorf("vector %d: index %d, dim %d", i, d.Index, len(d.Embedding))
				}
			}
		}
	}
}

func TestEmbeddingsRejectsBadInput(t *testing.T) {
	h := newServer(testKey)
	for _, body := range []string{`{`, `{"input":42}`, `{"input":[]}`, `{"input":[1,2]}`} {
		rec := do(t, h, "POST", "/v1/embeddings", "Bearer "+testKey, body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400", body, rec.Code)
		}
	}
}
