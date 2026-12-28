package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// searchLabels are the usage labels on a search query's embedding, so
// the gateway's spend log counts search (contracts §5, "Usage labels").
// A query is no run, so there is no session.
const searchLabels = "service:dashboard,kind:search,stage:query"

// Embed posts to LiteLLM's /embeddings endpoint (OpenAI-compatible)
// and returns one embedding vector per input string. Used by the
// semantic-search endpoint to embed the operator's query at request
// time; the reindex pipeline embeds via n8n directly and does not
// touch this path.
//
// The model alias is passed per-call because embedding lives in a
// different config lane than chat: the client's default Model is
// tuned for chat (Sonnet-class); embedding uses a distinct alias
// (openai-embed → text-embedding-3-small) declared in LiteLLM's
// config.yaml.
func (c *Client) Embed(ctx context.Context, model string, inputs []string) ([][]float32, error) {
	if c.APIKey == "" {
		return nil, errors.New("LITELLM_MASTER_KEY not configured")
	}
	if model == "" {
		return nil, errors.New("embed model is empty")
	}
	if len(inputs) == 0 {
		return nil, errors.New("embed inputs is empty")
	}

	body := map[string]any{
		"model": model,
		"input": inputs,
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST",
		c.BaseURL+"/embeddings", bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-litellm-tags", searchLabels)

	resp, err := c.HTTPClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("post litellm embed: %w", err)
	}
	defer resp.Body.Close()

	rawResp, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("litellm embed %d: %s", resp.StatusCode, truncate(string(rawResp), 400))
	}

	var out struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
			Index     int       `json:"index"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawResp, &out); err != nil {
		return nil, fmt.Errorf("decode embed response: %w", err)
	}
	if len(out.Data) != len(inputs) {
		return nil, fmt.Errorf("embed response size mismatch: got %d for %d inputs", len(out.Data), len(inputs))
	}

	vectors := make([][]float32, len(out.Data))
	for _, d := range out.Data {
		if d.Index < 0 || d.Index >= len(vectors) {
			return nil, fmt.Errorf("embed response bad index: %d", d.Index)
		}
		vectors[d.Index] = d.Embedding
	}
	return vectors, nil
}
