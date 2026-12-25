package coder

// The text check (docs/coding-agent.md, "Text check"; scheff-coder
// 0.5.0): the service reads a brief, a project's guide or a prompt file
// for intent toward the agent itself and says what it finds. Advice for
// the operator, never a gate.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// CheckFinding is one thing the check points at: a rule's match with
// the line it tripped on, or a quote the model picked.
type CheckFinding struct {
	Check  string `json:"check"` // hidden_characters | encoded_blocks | instructions | secrets | guard_rails | model
	Level  string `json:"level"` // caution | refuse
	Quote  string `json:"quote"`
	Line   int    `json:"line"`
	Why    string `json:"why"`
	Source string `json:"source"` // rule | model
}

// CheckModel is the model's reading, or why there is none.
type CheckModel struct {
	Alias   string `json:"alias"`
	Verdict string `json:"verdict"`
	Summary string `json:"summary"`
	Error   string `json:"error"`
}

// CheckReport is POST /validate's answer.
type CheckReport struct {
	Kind     string            `json:"kind"`
	Verdict  string            `json:"verdict"` // clear | caution | refuse
	Checks   map[string]string `json:"checks"`
	Findings []CheckFinding    `json:"findings"`
	Model    *CheckModel       `json:"model"`
	Advisory string            `json:"advisory"`
}

// ErrNoCheck is a service without the route: older than 0.5.0.
var ErrNoCheck = errors.New("the coding service has no text check (older than 0.5.0)")

// checkTimeout is how long Check waits: the service gives the model 75
// seconds and moves its own write deadline past that.
const checkTimeout = 85 * time.Second

// Check reads text as kind (brief, guide or prompt_file), with the
// model unless told not to. The service's "busy" (two readings already
// on) is a *Refused with its words.
func (c *Client) Check(ctx context.Context, kind, text string, model bool) (*CheckReport, error) {
	long := *c.HTTP
	long.Timeout = checkTimeout
	status, raw, err := c.send(ctx, &long, http.MethodPost, "/validate", map[string]any{"kind": kind, "text": text, "model": model})
	if err != nil {
		return nil, err
	}
	switch status {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return nil, ErrNoCheck
	case http.StatusTooManyRequests:
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error == "" {
			e.Error = "the coding service is busy with other checks; try again in a moment"
		}
		return nil, &Refused{Reason: e.Error}
	}
	var out CheckReport
	if err := interpret(status, raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
