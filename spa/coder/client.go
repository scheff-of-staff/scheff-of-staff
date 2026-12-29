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
	// What the next run uses: a gateway alias and the engine's effort
	// ("" for its default). Empty from a service older than 0.4.0.
	Model  string `json:"model"`
	Effort string `json:"effort"`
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
	Task Task `json:"task"`
	// Choices are what the model and effort may be set to; nil from a
	// service older than 0.4.0, which cannot change them.
	Choices  *Choices `json:"choices"`
	Request  string   `json:"request"`
	YourTurn bool     `json:"your_turn"`
	Thread   []Entry  `json:"thread"`
	Live     *Live    `json:"live"`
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
	status, raw, err := c.send(ctx, c.HTTP, method, path, body)
	if err != nil {
		return err
	}
	return interpret(status, raw, out)
}

// send makes one request with hc (the client's own, or one with a
// longer timeout) and returns the status and the body, up to 1 MiB.
func (c *Client) send(ctx context.Context, hc *http.Client, method, path string, body any) (int, []byte, error) {
	return c.sendAs(ctx, hc, method, path, body, "")
}

// sendAs is send naming the signed-in operator, for a change that must
// say who made it (makerkey.go); empty names nobody.
func (c *Client) sendAs(ctx context.Context, hc *http.Client, method, path string, body any, operator string) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Coder-Token", c.Token)
	if operator != "" {
		req.Header.Set(OperatorHeader, operator)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, nil, errors.New("the coding service isn't answering (is the coding profile up?)")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, raw, nil
}

// interpret turns the service's answer into out, or into the error the
// page shows: a refusal's reason, not found, the token, or the status.
func interpret(status int, raw []byte, out any) error {
	switch status {
	case http.StatusBadRequest, http.StatusConflict, http.StatusServiceUnavailable:
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error == "" {
			e.Error = fmt.Sprintf("the coding service refused it (HTTP %d)", status)
		}
		return &Refused{Reason: e.Error}
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusUnauthorized:
		return errors.New("the coding service refused the dashboard's token (CODER_DASHBOARD_TOKEN)")
	}
	if status/100 != 2 {
		return fmt.Errorf("the coding service answered HTTP %d", status)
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

// Choices are the models (gateway aliases) and efforts a task may use.
type Choices struct {
	Models  []string `json:"models"`
	Efforts []string `json:"efforts"`
}

// RunSettings changes the model, the effort or both for the next run;
// nil leaves one as it is.
type RunSettings struct {
	Model  *string
	Effort *string
}

// Empty says whether there is nothing to change.
func (rs RunSettings) Empty() bool { return rs.Model == nil && rs.Effort == nil }

func (rs RunSettings) into(body map[string]any) {
	if rs.Model != nil {
		body["model"] = *rs.Model
	}
	if rs.Effort != nil {
		body["effort"] = *rs.Effort
	}
}

// SetSettings sets the next run's model and effort, before approval or
// on the operator's turn.
func (c *Client) SetSettings(ctx context.Context, slug string, rs RunSettings) error {
	body := map[string]any{"slug": slug}
	rs.into(body)
	return c.do(ctx, http.MethodPost, "/settings", body, nil)
}

// SetRequest replaces a proposed task's brief.
func (c *Client) SetRequest(ctx context.Context, slug, prompt string) error {
	return c.do(ctx, http.MethodPost, "/request", map[string]string{"slug": slug, "prompt": prompt}, nil)
}

// Reply is the operator's message on their turn; threadBudget, when
// above zero, sets the thread's budget too.
func (c *Client) Reply(ctx context.Context, slug, message string, threadBudget float64) error {
	return c.ReplyWith(ctx, slug, message, threadBudget, RunSettings{})
}

// ReplyWith is Reply that also changes the next run's model or effort.
func (c *Client) ReplyWith(ctx context.Context, slug, message string, threadBudget float64, rs RunSettings) error {
	body := map[string]any{"slug": slug, "message": message}
	if threadBudget > 0 {
		body["thread_budget_usd"] = threadBudget
	}
	rs.into(body)
	return c.do(ctx, http.MethodPost, "/reply", body, nil)
}
