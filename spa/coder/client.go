// Package coder is the dashboard's client for scheff-coder's API
// (docs/coding-agent.md, "Service API"). It holds the dashboard's token
// (CODER_DASHBOARD_TOKEN), never the service's own: it can propose,
// approve, reply, stop, close and read tasks.
package coder

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Task is one coding task's row, as GET /tasks lists it.
type Task struct {
	Slug            string  `json:"slug"`
	Title           string  `json:"title"`
	CodingStatus    string  `json:"coding_status"`
	Status          string  `json:"status"`
	Repo            string  `json:"repo"`
	Base            string  `json:"base"`
	Branch          string  `json:"branch"`
	BudgetUSD       float64 `json:"budget_usd"`
	SpendUSD        float64 `json:"spend_usd"`
	TimeLimitMin    int     `json:"time_limit_min"`
	Created         string  `json:"created"`
	ApprovedAt      string  `json:"approved_at"`
	Started         string  `json:"started"`
	Finished        string  `json:"finished"`
	PRURL           string  `json:"pr_url"`
	PRNumber        string  `json:"pr_number"`
	BlockedReason   string  `json:"blocked_reason"`
	Commits         string  `json:"commits"`
	FilesChanged    string  `json:"files_changed"`
	ThreadBudgetUSD float64 `json:"thread_budget_usd"`
	Runs            int     `json:"runs"`
	AutoRuns        int     `json:"auto_runs"`
	Outcome         string  `json:"outcome"`
	Head            string  `json:"head"`
	YourTurn        bool    `json:"your_turn"`
	YourTurnSince   string  `json:"your_turn_since"`
}

// Entry is one entry of a task's thread: the brief, an operator's
// message, or a run's answer (model output).
type Entry struct {
	At      string `json:"at"`
	Who     string `json:"who"` // operator | agent
	Brief   bool   `json:"brief"`
	RunID   string `json:"run_id"`
	Outcome string `json:"outcome"`
	Meta    string `json:"meta"`
	Text    string `json:"text"`
}

// Live is a running task's numbers from the sandbox: never its words.
type Live struct {
	State        string         `json:"state"`
	ElapsedMs    int64          `json:"elapsed_ms"`
	Turns        int            `json:"turns"`
	ToolCalls    int            `json:"tool_calls"`
	Tools        map[string]int `json:"tools"`
	ToolErrors   int            `json:"tool_errors"`
	Denied       int            `json:"denied"`
	BudgetUSD    float64        `json:"budget_usd"`
	TimeLimitMin int            `json:"time_limit_min"`
	MaxTurns     int            `json:"max_turns"`
}

// Detail is GET /tasks/{slug}: the row, the brief, the thread and, while
// a run works, its live numbers.
type Detail struct {
	Task     Task    `json:"task"`
	Request  string  `json:"request"`
	YourTurn bool    `json:"your_turn"`
	Thread   []Entry `json:"thread"`
	Live     *Live   `json:"live"`
}

// Proposal is a new task, as POST /propose takes it. Zero values are
// left out, so the service's defaults apply.
type Proposal struct {
	Title           string  `json:"title"`
	Repo            string  `json:"repo"`
	Base            string  `json:"base,omitempty"`
	Prompt          string  `json:"prompt"`
	BudgetUSD       float64 `json:"budget_usd,omitempty"`
	TimeLimitMin    int     `json:"time_limit_min,omitempty"`
	ThreadBudgetUSD float64 `json:"thread_budget_usd,omitempty"`
}

// Refused is the service declining a request (400, 409 or 503): its
// reason, safe to show the operator.
type Refused struct{ Reason string }

func (e *Refused) Error() string { return e.Reason }

// ErrNotFound is the service's 404: no such coding task.
var ErrNotFound = errors.New("no such coding task")

type Client struct {
	Base  string
	Token string
	HTTP  *http.Client
}

// New is a client for the service at base. Stop waits on the sandbox, so
// the timeout is longer than a read needs.
func New(base, token string) *Client {
	return &Client{Base: strings.TrimRight(base, "/"), Token: token, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("X-Coder-Token", c.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return errors.New("the coding service isn't answering (is the coding profile up?)")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusConflict, http.StatusRequestEntityTooLarge, http.StatusServiceUnavailable:
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error == "" {
			e.Error = fmt.Sprintf("the coding service refused it (HTTP %d)", resp.StatusCode)
		}
		return &Refused{Reason: e.Error}
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusUnauthorized:
		return errors.New("the coding service refused the dashboard's token (CODER_DASHBOARD_TOKEN)")
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("the coding service answered HTTP %d", resp.StatusCode)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("unexpected reply from the coding service: %w", err)
		}
	}
	return nil
}

// Tasks lists every coding task.
func (c *Client) Tasks(ctx context.Context) ([]Task, error) {
	var out struct {
		Tasks []Task `json:"tasks"`
	}
	if err := c.do(ctx, http.MethodGet, "/tasks", nil, &out); err != nil {
		return nil, err
	}
	return out.Tasks, nil
}

// Task reads one task with its thread. The caller validates slug.
func (c *Client) Task(ctx context.Context, slug string) (*Detail, error) {
	var out Detail
	if err := c.do(ctx, http.MethodGet, "/tasks/"+slug, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Propose writes a new task (proposed) and returns its slug.
func (c *Client) Propose(ctx context.Context, p Proposal) (string, error) {
	var out struct {
		Slug string `json:"slug"`
	}
	if err := c.do(ctx, http.MethodPost, "/propose", p, &out); err != nil {
		return "", err
	}
	return out.Slug, nil
}

func (c *Client) slugOnly(ctx context.Context, path, slug string) error {
	return c.do(ctx, http.MethodPost, path, map[string]string{"slug": slug}, nil)
}

// Approve queues a proposed task's first run.
func (c *Client) Approve(ctx context.Context, slug string) error {
	return c.slugOnly(ctx, "/approve", slug)
}

// Close ends a task on the operator's turn (or drops a proposal).
func (c *Client) Close(ctx context.Context, slug string) error {
	return c.slugOnly(ctx, "/close", slug)
}

// Stop asks the sandbox to stop a working run.
func (c *Client) Stop(ctx context.Context, slug string) error { return c.slugOnly(ctx, "/stop", slug) }

// SetRequest replaces a proposed task's brief.
func (c *Client) SetRequest(ctx context.Context, slug, prompt string) error {
	return c.do(ctx, http.MethodPost, "/request", map[string]string{"slug": slug, "prompt": prompt}, nil)
}

// Reply is the operator's message on their turn; threadBudget, when
// above zero, sets the thread's budget too.
func (c *Client) Reply(ctx context.Context, slug, message string, threadBudget float64) error {
	body := map[string]any{"slug": slug, "message": message}
	if threadBudget > 0 {
		body["thread_budget_usd"] = threadBudget
	}
	return c.do(ctx, http.MethodPost, "/reply", body, nil)
}

// ProjectGuide is the repository's CLAUDE.md as the next run gets it
// (GET /context's "project"): not sent (guide: false), not there, there
// with its text, or an error reading it.
type ProjectGuide struct {
	Sent    bool   `json:"sent"`
	Base    string `json:"base"`
	Present bool   `json:"present"`
	Bytes   int    `json:"bytes"`
	Text    string `json:"text"`
	Error   string `json:"error"`
}

// Context is GET /context: what the next run on repo is told. The
// dashboard reads the overall guide and the prompt files from the vault
// itself; the repository's guide only the service can read.
type Context struct {
	Repo    string       `json:"repo"`
	Project ProjectGuide `json:"project"`
}

// Context asks what the next run on repo is told.
func (c *Client) Context(ctx context.Context, repo string) (*Context, error) {
	var out Context
	if err := c.do(ctx, http.MethodGet, "/context?repo="+url.QueryEscape(repo), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SaveOverall saves the operator's overall guide; previous is the hash of
// the guide as the page showed it ("none" for a new one).
func (c *Client) SaveOverall(ctx context.Context, text, previous string) error {
	return c.do(ctx, http.MethodPost, "/guides/overall", map[string]string{"text": text, "previous_sha256": previous}, nil)
}

// SaveLocal saves one prompt file for repo.
func (c *Client) SaveLocal(ctx context.Context, repo, name, text, previous string) error {
	return c.do(ctx, http.MethodPost, "/local", map[string]string{"repo": repo, "name": name, "text": text, "previous_sha256": previous}, nil)
}

// RemoveLocal removes one prompt file; ErrNotFound when it's gone.
func (c *Client) RemoveLocal(ctx context.Context, repo, name string) error {
	return c.do(ctx, http.MethodPost, "/local/delete", map[string]string{"repo": repo, "name": name}, nil)
}
