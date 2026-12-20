package coder

// The maker App's status and GitHub's word on it (scheff-coder 0.5.0;
// docs/coding-agent.md, "New project"): what the service has set for
// new projects, never the key, and a check that signs in as the App and
// asks GitHub who it is and where it is installed.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// MakerStatus is GET /maker: on, with the ids, the owner and the key
// marked set; or off and why.
type MakerStatus struct {
	On             bool   `json:"on"`
	Off            string `json:"off"`
	AppID          string `json:"app_id"`
	InstallationID string `json:"installation_id"`
	Owner          string `json:"owner"`
	Key            string `json:"key"` // "set"; the value never travels
	Created        int    `json:"created"`
}

// MakerApp is the App as GitHub describes it.
type MakerApp struct {
	ID          int64             `json:"id"`
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	Owner       string            `json:"owner"`
	URL         string            `json:"url"`
	SettingsURL string            `json:"settings_url"` // where keys are made and revoked
	Permissions map[string]string `json:"permissions"`
}

// MakerInstallation is where the App is installed.
type MakerInstallation struct {
	ID                  int64             `json:"id"`
	Account             string            `json:"account"`
	RepositorySelection string            `json:"repository_selection"` // all | selected
	Permissions         map[string]string `json:"permissions"`
}

// MakerCheck is POST /maker/check's answer: GitHub accepted the key and
// knows the installation; Notes lists what is off (an installation on
// another owner, a missing permission, selected repositories only).
type MakerCheck struct {
	OK           bool               `json:"ok"`
	App          *MakerApp          `json:"app"`
	Installation *MakerInstallation `json:"installation"`
	Notes        []string           `json:"notes"`
	CheckedAt    string             `json:"checked_at"`
}

// MakerCheckFailed is GitHub refusing the key, or knowing no such
// installation (the service's 502): the reason in the service's words,
// and the App when GitHub got that far.
type MakerCheckFailed struct {
	Reason string
	App    *MakerApp
}

func (e *MakerCheckFailed) Error() string { return e.Reason }

// ErrNoMaker is a service older than 0.5.0: it has no maker status.
var ErrNoMaker = errors.New("the coding service has no maker status (older than 0.5.0)")

// makerCheckTimeout: the service bounds its two GitHub calls at 20 s.
const makerCheckTimeout = 30 * time.Second

// Maker reads what is set for new projects.
func (c *Client) Maker(ctx context.Context) (*MakerStatus, error) {
	var out MakerStatus
	err := c.do(ctx, http.MethodGet, "/maker", nil, &out)
	switch {
	case errors.Is(err, ErrNotFound):
		return nil, ErrNoMaker
	case err != nil:
		return nil, err
	}
	return &out, nil
}

// CheckMaker has the service ask GitHub about the App and its
// installation. New projects off is a *Refused; GitHub refusing is a
// *MakerCheckFailed.
func (c *Client) CheckMaker(ctx context.Context) (*MakerCheck, error) {
	long := *c.HTTP
	long.Timeout = makerCheckTimeout
	status, raw, err := c.send(ctx, &long, http.MethodPost, "/maker/check", nil)
	if err != nil {
		return nil, err
	}
	switch status {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return nil, ErrNoMaker
	case http.StatusBadGateway:
		var e struct {
			Error string    `json:"error"`
			App   *MakerApp `json:"app"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Error == "" {
			return nil, fmt.Errorf("the coding service answered HTTP %d", status)
		}
		return nil, &MakerCheckFailed{Reason: e.Error, App: e.App}
	}
	var out MakerCheck
	if err := interpret(status, raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
