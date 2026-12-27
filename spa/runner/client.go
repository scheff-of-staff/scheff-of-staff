// Package runner is the dashboard's client for scheff-runner
// (docs/research-network.md §5). It holds the dashboard's token
// (RUNNER_ANSWER_TOKEN): it can list questions, post answers, read the
// housekeeper's summary and ask for a stopped project to run again. It
// can't create a project or call the runner's job routes.
package runner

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

// Waiting is one project's open round of questions.
type Waiting struct {
	Slug      string   `json:"slug"`
	Title     string   `json:"title"`
	Stage     string   `json:"stage"`
	Questions []string `json:"questions"`
	AskedAt   string   `json:"asked_at"`
}

// Refused is a 409 from the runner: the reason, safe to show.
type Refused struct{ Reason string }

func (e *Refused) Error() string { return e.Reason }

// refusedAnswers is the reason given for a 409 that carries none.
const refusedAnswers = "the runner refused the answers"

// StatusError is any other answer from the runner that isn't a success.
type StatusError struct{ Code int }

func (e *StatusError) Error() string {
	return fmt.Sprintf("the research runner answered HTTP %d", e.Code)
}

type Client struct {
	Base  string
	Token string
	HTTP  *http.Client
}

func New(base, token string) *Client {
	return &Client{Base: strings.TrimRight(base, "/"), Token: token, HTTP: &http.Client{Timeout: 10 * time.Second}}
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
	req.Header.Set("X-Runner-Token", c.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return errors.New("the research runner isn't answering (is the research profile up?)")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	switch {
	case resp.StatusCode == http.StatusConflict:
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error == "" {
			e.Error = refusedAnswers
		}
		return &Refused{Reason: e.Error}
	case resp.StatusCode == http.StatusUnauthorized:
		return errors.New("the research runner refused the dashboard's token (RUNNER_ANSWER_TOKEN)")
	case resp.StatusCode/100 != 2:
		return &StatusError{Code: resp.StatusCode}
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("unexpected reply from the research runner: %w", err)
		}
	}
	return nil
}

// Waiting lists every project with open questions.
func (c *Client) Waiting(ctx context.Context) ([]Waiting, error) {
	var out struct {
		Waiting []Waiting `json:"waiting"`
	}
	if err := c.do(ctx, http.MethodGet, "/questions", nil, &out); err != nil {
		return nil, err
	}
	return out.Waiting, nil
}

// Answer sends one answer per question; the runner resumes the project.
func (c *Client) Answer(ctx context.Context, slug string, answers []string) error {
	return c.do(ctx, http.MethodPost, "/answer", map[string]any{"slug": slug, "answers": answers}, nil)
}

// RetryNeeds is the first scheff-runner with POST /retry.
const RetryNeeds = "0.5.5"

// Retry asks the runner to put a stopped project (failed, or parked on
// its budget) back in the queue. budgetUSD becomes the project's budget;
// nil keeps its own. The runner decides: a *Refused carries its reason.
// An older runner has no such route, and the error says what is needed.
func (c *Client) Retry(ctx context.Context, slug string, budgetUSD *float64) error {
	body := map[string]any{"slug": slug}
	if budgetUSD != nil {
		body["budget_usd"] = *budgetUSD
	}
	err := c.do(ctx, http.MethodPost, "/retry", body, nil)
	var status *StatusError
	if errors.As(err, &status) && (status.Code == http.StatusNotFound || status.Code == http.StatusMethodNotAllowed) {
		return errors.New("this research runner can't run a project again: that needs scheff-runner " + RetryNeeds + " or later")
	}
	var refused *Refused
	if errors.As(err, &refused) && refused.Reason == refusedAnswers {
		refused.Reason = "the runner refused to run it again"
	}
	return err
}

// HousekeeperRun is the runner housekeeper's last run (H0).
type HousekeeperRun struct {
	At     string         `json:"at"`
	DryRun bool           `json:"dry_run"`
	Counts map[string]int `json:"counts"`
	Errors []string       `json:"errors"`
}

// HousekeeperSummary is GET /housekeeper.
type HousekeeperSummary struct {
	Enabled bool            `json:"enabled"`
	DryRun  bool            `json:"dry_run"`
	Last    *HousekeeperRun `json:"last"`
}

// Housekeeper reads the housekeeper's state and last run.
func (c *Client) Housekeeper(ctx context.Context) (*HousekeeperSummary, error) {
	var out HousekeeperSummary
	if err := c.do(ctx, http.MethodGet, "/housekeeper", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
