// Package qdrant is a minimal HTTP client for the Qdrant vector
// database. Only the operations the SPA needs at request time:
// collection info (health / debug) and points/search (the meat of
// the semantic-search endpoint). Upsert lives in the n8n reindex
// workflow, not here — the SPA is read-only against the vault, and
// the same principle applies to the vector index.
package qdrant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Client posts JSON to a Qdrant HTTP endpoint. No auth — the container
// is on the internal docker network only, no host port publication,
// no tailscale-serve rule.
type Client struct {
	BaseURL    string // e.g. http://qdrant:6333
	Collection string // e.g. scheff_vault
	HTTPClient *http.Client
}

// New returns a Client with a sensible default HTTP client.
// Timeout is short — Qdrant is on the same docker network and search
// on a personal-scale collection is sub-second.
func New(baseURL, collection string) *Client {
	if baseURL == "" {
		baseURL = "http://qdrant:6333"
	}
	if collection == "" {
		collection = "scheff_vault"
	}
	return &Client{
		BaseURL:    baseURL,
		Collection: collection,
		HTTPClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

// Hit is one search result. Payload is what the reindex workflow
// stored: rel_path, title, excerpt, kind, category, project_slug, mtime.
type Hit struct {
	ID      string
	Score   float32
	RelPath string
	Title   string
	Excerpt string
	Kind    string
	// Category is the capture category ("task", "idea", ...) for
	// captures; empty for other kinds.
	Category    string
	ProjectSlug string
	MTime       time.Time
}

// Search runs a cosine similarity search against the query vector.
// Returns up to `limit` results ranked by score descending.
func (c *Client) Search(ctx context.Context, vector []float32, limit int) ([]Hit, error) {
	if len(vector) == 0 {
		return nil, errors.New("search vector is empty")
	}
	if limit <= 0 {
		limit = 20
	}
	body := map[string]any{
		"vector":       vector,
		"limit":        limit,
		"with_payload": true,
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST",
		c.BaseURL+"/collections/"+c.Collection+"/points/search", bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("qdrant search: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("qdrant search %d: %s", resp.StatusCode, truncate(string(raw), 400))
	}

	var out struct {
		Result []struct {
			ID      any     `json:"id"`
			Score   float32 `json:"score"`
			Payload struct {
				RelPath     string `json:"rel_path"`
				Title       string `json:"title"`
				Excerpt     string `json:"excerpt"`
				Kind        string `json:"kind"`
				Category    string `json:"category"`
				ProjectSlug string `json:"project_slug"`
				MTime       string `json:"mtime"`
			} `json:"payload"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode qdrant search: %w", err)
	}

	hits := make([]Hit, 0, len(out.Result))
	for _, r := range out.Result {
		hit := Hit{
			Score:       r.Score,
			RelPath:     r.Payload.RelPath,
			Title:       r.Payload.Title,
			Excerpt:     r.Payload.Excerpt,
			Kind:        r.Payload.Kind,
			Category:    r.Payload.Category,
			ProjectSlug: r.Payload.ProjectSlug,
		}
		// ID may be a string (UUID) or a number depending on how the
		// reindex workflow generated it — stringify defensively.
		hit.ID = fmt.Sprintf("%v", r.ID)
		if t, err := time.Parse(time.RFC3339, r.Payload.MTime); err == nil {
			hit.MTime = t
		}
		hits = append(hits, hit)
	}
	return hits, nil
}

// PointsCount asks Qdrant how many points live in the collection.
// Used by the Search page's status line ("indexing 342 items")
// and to short-circuit the search endpoint when the collection is
// empty (e.g. first-time deploy before the reindex workflow has run).
func (c *Client) PointsCount(ctx context.Context) (int, error) {
	req, err := http.NewRequestWithContext(ctx, "POST",
		c.BaseURL+"/collections/"+c.Collection+"/points/count", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("qdrant count: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	// Collection not found (before the first reindex) is not an error
	// per se — return 0 so the UI can show "index is empty, run
	// reindex" instead of a scary red error.
	if resp.StatusCode == http.StatusNotFound {
		return 0, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("qdrant count %d: %s", resp.StatusCode, truncate(string(raw), 400))
	}

	var out struct {
		Result struct {
			Count int `json:"count"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return 0, fmt.Errorf("decode qdrant count: %w", err)
	}
	return out.Result.Count, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
