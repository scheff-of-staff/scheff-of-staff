// Package webhook forwards SPA UI actions to n8n's workflow webhooks.
//
// The SPA never exposes the webhook shared-secret tokens to the
// browser — that would let any tailnet device read them out of
// DevTools. Instead the SPA acts as a token-aware proxy: the browser
// POSTs to /api/capture (no token needed), the SPA looks up the right
// token from its own env, and re-issues the request to n8n with the
// X-Scheff-Token header attached.
package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Forwarder posts JSON bodies to n8n webhook URLs, attaching the
// shared-secret token header n8n requires.
type Forwarder struct {
	BaseURL             string // e.g. http://n8n:5678
	CaptureToken        string // value of $N8N_CAPTURE_WEBHOOK_TOKEN
	MorningBriefToken   string // value of $N8N_MORNING_BRIEF_WEBHOOK_TOKEN
	CaptureResolveToken string // value of $N8N_CAPTURE_RESOLVE_WEBHOOK_TOKEN
	CaptureUpdateToken  string // value of $N8N_CAPTURE_UPDATE_WEBHOOK_TOKEN
	ProjectUpdateToken  string // value of $N8N_PROJECT_UPDATE_WEBHOOK_TOKEN
	ProjectRenameToken  string // value of $N8N_PROJECT_RENAME_WEBHOOK_TOKEN
	VaultReindexToken   string // value of $N8N_VAULT_REINDEX_WEBHOOK_TOKEN
	ResearchCreateToken   string // value of $N8N_RESEARCH_CREATE_WEBHOOK_TOKEN (set after New)
	HTTPClient          *http.Client
}

// New returns a Forwarder with a sensible default HTTP client.
// Timeouts are chosen to fail fast on a misconfigured n8n and still
// allow a slow LLM call to complete:
//
//	connect/headers: 5s   (n8n is on the same docker network)
//	request total:   90s  (morning-brief workflow needs the LLM)
func New(baseURL, captureTok, briefTok, resolveTok, captureUpdateTok, projectUpdateTok, projectRenameTok, vaultReindexTok string) *Forwarder {
	return &Forwarder{
		BaseURL:                     baseURL,
		CaptureToken:                captureTok,
		MorningBriefToken:           briefTok,
		CaptureResolveToken:         resolveTok,
		CaptureUpdateToken:          captureUpdateTok,
		ProjectUpdateToken:          projectUpdateTok,
		ProjectRenameToken:          projectRenameTok,
		VaultReindexToken:           vaultReindexTok,
		HTTPClient: &http.Client{
			Timeout: 600 * time.Second, // vault reindex on a large vault can take minutes
		},
	}
}

// Capture posts {"text": text} to /webhook/capture. Returns the
// JSON-decoded response body for the caller to render. Errors include
// the HTTP status code so the SPA can decide whether to retry.
func (f *Forwarder) Capture(ctx context.Context, text string) (map[string]any, error) {
	if f.CaptureToken == "" {
		return nil, errors.New("capture token not configured")
	}
	return f.post(ctx, "/webhook/capture", f.CaptureToken,
		map[string]any{"text": text})
}

// RefreshMorningBrief posts {"hours": hours} to /webhook/morning-brief.
// `hours` is clamped server-side in the workflow itself; we pass it
// through unchanged.
func (f *Forwarder) RefreshMorningBrief(ctx context.Context, hours int) (map[string]any, error) {
	if f.MorningBriefToken == "" {
		return nil, errors.New("morning-brief token not configured")
	}
	return f.post(ctx, "/webhook/morning-brief", f.MorningBriefToken,
		map[string]any{"hours": hours})
}

// UpdateProject posts to /webhook/project-update to flip a project's
// status (active|done|paused|archived) and/or replace the operator-
// editable body above the auto-managed ## Log section. Each field is
// independently optional; the workflow rejects an empty update.
//
//	slug    kebab-case project slug
//	status  "" to leave unchanged; one of the 4 enum values to set
//	body    "" to leave unchanged; otherwise the new editable body
//	         (the workflow re-splices the Log section)
func (f *Forwarder) UpdateProject(ctx context.Context, slug, status, body string) (map[string]any, error) {
	if f.ProjectUpdateToken == "" {
		return nil, errors.New("project-update token not configured")
	}
	payload := map[string]any{"slug": slug}
	if status != "" {
		payload["status"] = status
	}
	if body != "" {
		payload["body"] = body
	}
	return f.post(ctx, "/webhook/project-update", f.ProjectUpdateToken, payload)
}

// RenameProject posts {"old_slug","new_slug"} to /webhook/project-rename.
// The workflow performs the full atomic rename:
//
//   - Renames 04_Projects/<old>.md → 04_Projects/<new>.md
//   - Rewrites the project's front-matter `slug:` field
//   - Renames the sibling revisions directory 04_Projects/<old>/
//     → 04_Projects/<new>/ if it exists
//   - Scans every capture in 00_Inbox and 99_Archive, updating
//     `project_resolved` and `project_suggestion_slug` from <old>
//     → <new> where they match
//
// Preflight halts before any mutation if the source is missing or a
// target name is already taken, so a partial rename can't leave the
// vault inconsistent.
func (f *Forwarder) RenameProject(ctx context.Context, oldSlug, newSlug string) (map[string]any, error) {
	if f.ProjectRenameToken == "" {
		return nil, errors.New("project-rename token not configured")
	}
	return f.post(ctx, "/webhook/project-rename", f.ProjectRenameToken, map[string]any{
		"old_slug": oldSlug,
		"new_slug": newSlug,
	})
}

// ReindexVault triggers the vault-reindex workflow (walks the vault,
// embeds every file, upserts to Qdrant). Fired from the SPA's
// "Re-index vault" button on the Search page for on-demand refresh
// between the scheduled nightly runs. The workflow can take minutes
// on a large vault — the caller's context should carry a matching
// deadline, and the Forwarder's HTTP client timeout is raised to 10
// minutes to accommodate it.
func (f *Forwarder) ReindexVault(ctx context.Context) (map[string]any, error) {
	if f.VaultReindexToken == "" {
		return nil, errors.New("vault-reindex token not configured")
	}
	return f.post(ctx, "/webhook/vault-reindex", f.VaultReindexToken, map[string]any{})
}

// ResearchCreate posts a new research request to
// /webhook/research-create. The workflow creates the kind: research
// project exactly like email intake does and nudges the runner.
// Returns the workflow's {slug, path, ...} response.
func (f *Forwarder) ResearchCreate(ctx context.Context, payload map[string]any) (map[string]any, error) {
	if f.ResearchCreateToken == "" {
		return nil, errors.New("research-create token not configured")
	}
	return f.post(ctx, "/webhook/research-create", f.ResearchCreateToken, payload)
}

// UpdateCapture posts to /webhook/capture-update to flip a capture's
// status (open|done|deferred|future|tbd) and/or set its due date /
// priority. Each field is independently optional; the workflow
// rejects an empty update.
//
//	capturePath  vault-relative path, e.g. "00_Inbox/2026-05-19-...md"
//	status       "" to leave unchanged; one of the 5 enum values to set
//	due          "" to leave unchanged; "null" to clear; YYYY-MM-DD to set
//	priority     "" to leave unchanged; "null" to clear; one of high|med|low
//
// The workflow re-validates each field server-side; this method just
// forwards. "" → omit from body so the workflow's "at least one field"
// check passes correctly when only some fields are being changed.
func (f *Forwarder) UpdateCapture(ctx context.Context, capturePath, status, due, priority string) (map[string]any, error) {
	if f.CaptureUpdateToken == "" {
		return nil, errors.New("capture-update token not configured")
	}
	body := map[string]any{"capture_path": capturePath}
	if status != "" {
		body["status"] = status
	}
	if due != "" {
		if due == "null" {
			body["due"] = nil
		} else {
			body["due"] = due
		}
	}
	if priority != "" {
		if priority == "null" {
			body["priority"] = nil
		} else {
			body["priority"] = priority
		}
	}
	return f.post(ctx, "/webhook/capture-update", f.CaptureUpdateToken, body)
}

// ResolveCapture posts to /webhook/capture-resolve to confirm, change,
// create, or reject the LLM's project suggestion for a given capture.
// The workflow enforces its own validation; this method just forwards.
//
//	action      one of "confirm", "change", "new", "reject"
//	capturePath vault-relative path, e.g. "00_Inbox/2026-05-19-...md"
//	slug        kebab-case project slug (ignored for action=reject)
//	description optional one-liner shown on the new project page
//	             (only used for action=new)
func (f *Forwarder) ResolveCapture(ctx context.Context, capturePath, action, slug, description string) (map[string]any, error) {
	if f.CaptureResolveToken == "" {
		return nil, errors.New("capture-resolve token not configured")
	}
	body := map[string]any{
		"capture_path": capturePath,
		"action":       action,
		"slug":         slug,
		"description":  description,
	}
	return f.post(ctx, "/webhook/capture-resolve", f.CaptureResolveToken, body)
}

func (f *Forwarder) post(ctx context.Context, path, token string, body map[string]any) (map[string]any, error) {
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		f.BaseURL+path, bytes.NewReader(buf))
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Scheff-Token", token)

	resp, err := f.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("post %s: %w", path, err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Extract n8n's error message so the SPA can surface the real
		// reason (e.g. "HTTP 403 GET https://darkreading.com/..." when
		// a source-ingest fetch is blocked by Cloudflare) instead of a
		// generic "n8n returned 500". The extractor caps message length
		// to keep prompt-injected error text from bloating a UI toast.
		return nil, &UpstreamError{
			StatusCode: resp.StatusCode,
			Message:    extractN8nMessage(respBody),
			Endpoint:   path,
		}
	}
	// n8n returns the workflow's last-node output as JSON. Decode it
	// best-effort; empty or non-JSON responses are fine too.
	var decoded map[string]any
	if len(respBody) > 0 {
		_ = json.Unmarshal(respBody, &decoded)
	}
	return decoded, nil
}

// UpstreamError wraps a non-2xx response from n8n so handlers can
// surface the underlying failure to the operator instead of a
// generic "n8n returned 500". Message is a human-readable string
// extracted from n8n's response body — typically whatever a Code
// node threw (e.g. "HTTP 403 GET https://darkreading.com/..." when
// Cloudflare bot-blocks a source fetch), or n8n's own error envelope
// when the workflow itself failed to execute. Endpoint is the
// webhook path we posted to; useful for logging and for building
// error strings ("Ingest failed" vs. "Chat failed" etc).
type UpstreamError struct {
	StatusCode int
	Message    string
	Endpoint   string
}

// Error's shape lets handlers that don't unwrap us still show
// something useful. Handlers that DO unwrap (errors.As) can format
// their own toast with the raw fields.
func (e *UpstreamError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("n8n %s returned HTTP %d", e.Endpoint, e.StatusCode)
}

// extractN8nMessage pulls a human-readable error string out of an
// n8n webhook error body. n8n's error shapes over the versions we've
// used include:
//
//	{"code": 0, "message": "..."}                        (webhook-node error)
//	{"message": "...", "hint": "..."}                    (Code-node throw)
//	{"message": "wrapper", "cause": {"message": "..."}}  (nested execution error)
//	{"error": {"message": "..."}}                        (older envelope)
//
// Walks all four; falls back to a bounded plain-text preview if the
// body isn't JSON. Caps output at 400 chars so a runaway error can't
// paint half the screen with a stack trace.
func extractN8nMessage(body []byte) string {
	const maxLen = 400
	trim := func(s string) string {
		s = strings.TrimSpace(s)
		if len(s) > maxLen {
			return s[:maxLen] + "…"
		}
		return s
	}
	if len(body) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err == nil {
		// Prefer the deepest `cause.message` we can reach — n8n often
		// nests the actual thrown-in-Code-node error under a wrapper
		// like "Workflow execution failed".
		if cause, ok := m["cause"].(map[string]any); ok {
			if s, ok := cause["message"].(string); ok && s != "" {
				return trim(s)
			}
		}
		if s, ok := m["message"].(string); ok && s != "" {
			return trim(s)
		}
		if e, ok := m["error"].(map[string]any); ok {
			if s, ok := e["message"].(string); ok && s != "" {
				return trim(s)
			}
		}
	}
	// Not JSON we recognise — take a plain-text preview. Strips HTML
	// tags so an accidental HTML error page (from a reverse proxy in
	// front of n8n, for instance) doesn't render as markup.
	s := string(body)
	if strings.Contains(s, "<") {
		s = htmlTagRe.ReplaceAllString(s, " ")
	}
	return trim(s)
}

// htmlTagRe strips tags from a text preview. Not defence-in-depth
// XSS protection (the SPA already escapes template output) — just a
// readability filter for accidental HTML error pages.
var htmlTagRe = regexp.MustCompile(`<[^>]+>`)
