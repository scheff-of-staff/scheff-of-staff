// Package llm calls LiteLLM from the dashboard. Since P2d the only
// call is the semantic-search query embedding (embed.go); the writing
// surface's Transform and chat moved to scheff-writer.
package llm

import (
	"net/http"
	"strings"
	"time"
)

// Client posts requests to LiteLLM.
type Client struct {
	BaseURL    string // e.g. http://litellm:4000
	APIKey     string // the dashboard's search key (SPA_LITELLM_KEY, with "sk-"): embeddings only
	Model      string // default model alias
	HTTPClient *http.Client
}

// New returns a Client.
func New(baseURL, apiKey, model string) *Client {
	if baseURL == "" {
		baseURL = "http://litellm:4000"
	}
	return &Client{
		BaseURL:    baseURL,
		APIKey:     apiKey,
		Model:      model,
		HTTPClient: &http.Client{Timeout: 60 * time.Second},
	}
}

// truncate cuts a string to n bytes at a UTF-8 boundary and trims
// surrounding whitespace.
func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut]
}
