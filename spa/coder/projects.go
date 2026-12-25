package coder

// New projects (C7; docs/coding-agent.md, "New project"): the service
// makes a repository through its maker App and keeps the allowlist it
// grew by. The dashboard reads the allowlist and the stacks from the
// service, and sends the New project form to it.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Repo is one allowlist entry as GET /repos lists it: from settings,
// or created by the service.
type Repo struct {
	Name   string   `json:"name"`
	Base   string   `json:"base"`
	Check  []string `json:"check"`
	Allow  []string `json:"allow"`
	Source string   `json:"source"` // settings | created
}

// Stack is one project kind as GET /stacks lists it: the files a new
// repository starts with and the commands the agent may run there.
type Stack struct {
	ID    string   `json:"id"`
	Label string   `json:"label"`
	Check []string `json:"check"`
	Allow []string `json:"allow"`
	Note  string   `json:"note"` // one line for the project's guide
}

// Health is what the dashboard reads of GET /healthz.
type Health struct {
	Version string `json:"version"`
	// Running lists the slugs under way, Pending the queue's depth,
	// MaxRuns how many run at once; Model is the default alias; Sandbox
	// the sandbox as the service sees it.
	Running []string `json:"running"`
	Pending int      `json:"pending"`
	MaxRuns int      `json:"max_runs"`
	Model   string   `json:"model"`
	Repos   int      `json:"repos"`
	Sandbox string   `json:"sandbox"`
	// Projects is "on", "off: <reason>", or "" from a service older than
	// 0.5.0, which has no new projects; Checks the same for the text check.
	Projects string `json:"projects"`
	Checks   string `json:"checks"`
}

// Project is the New project form as POST /projects takes it: the
// repository's name, one line for the README, the guide (CLAUDE.md,
// the operator's text), the stack and an optional first task.
type Project struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	ClaudeMD       string `json:"claude_md"`
	Stack          string `json:"stack"`
	FirstTaskTitle string `json:"first_task_title,omitempty"`
	FirstTask      string `json:"first_task,omitempty"`
	// ProjectBrief is the operator's longer spec, committed as
	// docs/brief.md (scheff-coder 0.6.0). Sent only when there is one: an
	// older service refuses a field it doesn't know.
	ProjectBrief string `json:"project_brief,omitempty"`
}

// Step is one step of making a project and how it went: done, skipped
// (already so), failed, or pending (not reached).
type Step struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Note  string `json:"note"`
}

// ProjectResult is how far the service got.
type ProjectResult struct {
	Repo     string `json:"repo"`
	URL      string `json:"url"`
	Base     string `json:"base"`
	Steps    []Step `json:"steps"`
	Slug     string `json:"slug"` // the first task, when proposed
	Complete bool   `json:"complete"`
}

// ProjectStopped is a project the service couldn't finish: a step
// failed (Create again picks up there), or the name is taken by a
// repository the service didn't make. Reason is the service's words,
// safe to show; Result says how far it got.
type ProjectStopped struct {
	Reason string
	Taken  bool
	Result ProjectResult
}

func (e *ProjectStopped) Error() string { return e.Reason }

// projectTimeout is how long CreateProject waits: the service bounds a
// create at 90 s and moves its own write deadline past that.
const projectTimeout = 105 * time.Second

// Repos is the service's whole allowlist, settings first.
func (c *Client) Repos(ctx context.Context) ([]Repo, error) {
	var out struct {
		Repos []Repo `json:"repos"`
	}
	if err := c.do(ctx, http.MethodGet, "/repos", nil, &out); err != nil {
		return nil, err
	}
	return out.Repos, nil
}

// Stacks lists the project kinds, in the order the form shows them.
func (c *Client) Stacks(ctx context.Context) ([]Stack, error) {
	var out struct {
		Stacks []Stack `json:"stacks"`
	}
	if err := c.do(ctx, http.MethodGet, "/stacks", nil, &out); err != nil {
		return nil, err
	}
	return out.Stacks, nil
}

// Health reads the service's state.
func (c *Client) Health(ctx context.Context) (*Health, error) {
	var out Health
	if err := c.do(ctx, http.MethodGet, "/healthz", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateProject makes the project. It waits longer than the other
// calls: the service talks to GitHub a dozen times. A refusal (the
// form, or new projects off) is a *Refused; a project that stopped
// part-way is a *ProjectStopped with the steps.
func (c *Client) CreateProject(ctx context.Context, p Project) (*ProjectResult, error) {
	long := *c.HTTP
	long.Timeout = projectTimeout
	status, raw, err := c.send(ctx, &long, http.MethodPost, "/projects", p)
	if err != nil {
		return nil, err
	}
	switch status {
	case http.StatusConflict, http.StatusBadGateway:
		var e struct {
			ProjectResult
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Error == "" {
			return nil, fmt.Errorf("the coding service answered HTTP %d", status)
		}
		return nil, &ProjectStopped{Reason: e.Error, Taken: status == http.StatusConflict, Result: e.ProjectResult}
	}
	var out ProjectResult
	if err := interpret(status, raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
