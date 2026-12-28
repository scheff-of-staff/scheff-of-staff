package llm

import (
	"context"
	"strings"
	"testing"
)

// The dashboard embeds search queries with its own key, SPA_LITELLM_KEY
// (embeddings only), not the gateway's master key.
func TestEmbed_WithoutAKeyNamesTheSearchKey(t *testing.T) {
	_, err := New("http://127.0.0.1:1", "", "openai-embed").Embed(context.Background(), "openai-embed", []string{"q"})
	if err == nil || !strings.Contains(err.Error(), "SPA_LITELLM_KEY") {
		t.Fatalf("Embed without a key = %v; want an error naming SPA_LITELLM_KEY", err)
	}
}
