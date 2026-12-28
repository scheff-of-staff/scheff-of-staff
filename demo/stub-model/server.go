package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
)

// maxBody caps a request. The writer sends a PDF source as base64
// (30 MB of PDF is about 40 MB encoded), so the cap sits above that.
const maxBody = 48 << 20

// aliases are the gateway model names the stack asks for. The stub
// answers every one of them the same way; the list only exists so
// /v1/models looks like the gateway it stands in for.
var aliases = []string{"openai-fast", "openai-best", "claude-fast", "claude-best", "openai-embed", "research-utility"}

type message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// text returns the message's text: a plain string, or the text parts
// of a content array (image and file parts are ignored).
func (m message) text() string {
	var s string
	if json.Unmarshal(m.Content, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(m.Content, &parts) != nil {
		return ""
	}
	var out []string
	for _, p := range parts {
		if p.Type == "text" {
			out = append(out, p.Text)
		}
	}
	return strings.Join(out, "\n")
}

type responseFormat struct {
	Type string `json:"type"`
}

type chatRequest struct {
	Model          string          `json:"model"`
	Messages       []message       `json:"messages"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

func newServer(key string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok\n"))
	})
	// The key as is, or with LiteLLM's "sk-" in front: the dashboard
	// adds it to its keys, as every real gateway key starts with it.
	authed := func(h http.HandlerFunc) http.HandlerFunc {
		want := []byte("Bearer " + key)
		wantPrefixed := []byte("Bearer sk-" + key)
		return func(w http.ResponseWriter, r *http.Request) {
			got := []byte(r.Header.Get("Authorization"))
			ok := subtle.ConstantTimeCompare(got, want) | subtle.ConstantTimeCompare(got, wantPrefixed)
			if key == "" || ok != 1 {
				writeError(w, http.StatusUnauthorized, "missing or wrong bearer token")
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("/v1/models", authed(handleModels))
	mux.HandleFunc("/models", authed(handleModels))
	mux.HandleFunc("/v1/chat/completions", authed(handleChat))
	mux.HandleFunc("/chat/completions", authed(handleChat))
	mux.HandleFunc("/v1/embeddings", authed(handleEmbeddings))
	mux.HandleFunc("/embeddings", authed(handleEmbeddings))
	// The dashboard's usage pages read the gateway's spend log. The
	// stub keeps none, so both answers are empty.
	mux.HandleFunc("GET /spend/logs/v2", authed(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"data": []any{}, "total": 0, "page": 1, "total_pages": 0})
	}))
	mux.HandleFunc("GET /spend/tags", authed(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	}))
	return logRequests(mux)
}

// logRequests logs metadata only: never a prompt, a reply or a header.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path != "/healthz" {
			log.Printf("%s %s %d %s", r.Method, r.URL.Path, rec.status, time.Since(start).Round(time.Millisecond))
		}
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"message": msg}})
}

// decode reads a size-capped JSON body, answering the error itself.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST only")
		return false
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v)
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return false
	case err != nil:
		writeError(w, http.StatusBadRequest, "request body is not valid JSON for this endpoint")
		return false
	}
	return true
}

func handleModels(w http.ResponseWriter, r *http.Request) {
	data := make([]map[string]string, 0, len(aliases))
	for _, a := range aliases {
		data = append(data, map[string]string{"id": a, "object": "model", "owned_by": "demo-stub"})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func handleChat(w http.ResponseWriter, r *http.Request) {
	var req chatRequest
	if !decode(w, r, &req) {
		return
	}
	if len(req.Messages) == 0 {
		writeError(w, http.StatusBadRequest, "messages is empty")
		return
	}
	reply := respond(req, time.Now())
	promptChars := 0
	for _, m := range req.Messages {
		promptChars += len(m.text())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      "chatcmpl-demo",
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   req.Model,
		"choices": []map[string]any{{
			"index":         0,
			"message":       map[string]string{"role": "assistant", "content": reply},
			"finish_reason": "stop",
		}},
		"usage": map[string]int{
			"prompt_tokens":     tokens(promptChars),
			"completion_tokens": tokens(len(reply)),
			"total_tokens":      tokens(promptChars) + tokens(len(reply)),
		},
	})
}

// tokens is a rough estimate (four characters a token), enough for
// the callers that record usage.
func tokens(chars int) int { return chars/4 + 1 }

func handleEmbeddings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string          `json:"model"`
		Input json.RawMessage `json:"input"`
	}
	if !decode(w, r, &req) {
		return
	}
	var inputs []string
	var one string
	if json.Unmarshal(req.Input, &one) == nil {
		inputs = []string{one}
	} else if json.Unmarshal(req.Input, &inputs) != nil || len(inputs) == 0 {
		writeError(w, http.StatusBadRequest, "input must be a string or a non-empty array of strings")
		return
	}
	data := make([]map[string]any, len(inputs))
	chars := 0
	for i, s := range inputs {
		data[i] = map[string]any{"object": "embedding", "index": i, "embedding": embed(s)}
		chars += len(s)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"model":  req.Model,
		"data":   data,
		"usage":  map[string]int{"prompt_tokens": tokens(chars), "total_tokens": tokens(chars)},
	})
}
