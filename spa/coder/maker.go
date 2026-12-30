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
// marked set; or off and why. From 0.8.0 also the key in use by its
// fingerprint, where it came from and its changes (makerkey.go).
type MakerStatus struct {
	On             bool   `json:"on"`
	Off            string `json:"off"`
	AppID          string `json:"app_id"`
	InstallationID string `json:"installation_id"`
	Owner          string `json:"owner"`
	Key            string `json:"key"` // "set"; the value never travels
	Created        int    `json:"created"`

	// KeyWrites is "on", or "off: why"; empty from a service older than
	// 0.8.0, which takes no keys.
	KeyWrites   string `json:"key_writes"`
	KeySource   string `json:"key_source"` // dashboard | deploy | "" (no key)
	Fingerprint string `json:"fingerprint"`
	KeySetAt    string `json:"key_set_at"` // a dashboard key's: when and by whom
	KeySetBy    string `json:"key_set_by"`
	// DeployFingerprint is the deploy's key, in use or not; Previous is a
	// dashboard key it replaced, kept until GitHub refuses it.
	DeployFingerprint   string          `json:"deploy_fingerprint"`
	PreviousFingerprint string          `json:"previous_fingerprint"`
	KeyProblem          string          `json:"key_problem"` // why a stored key was set aside
	History             []MakerKeyEntry `json:"history"`     // newest first

	// From 0.9.0 the App itself can be made on the dashboard
	// (makerapp.go). AppWrites is "on", or "off: why"; empty from an older
	// service. AppSource says where the App in use came from: dashboard,
	// deploy, or "" for none. An App made here comes with its slug, who
	// made it and when, its settings page, and its install page until the
	// service has found its installation.
	Installed    bool   `json:"installed"`
	AppWrites    string `json:"app_writes"`
	AppSource    string `json:"app_source"`
	DeployAppID  string `json:"deploy_app_id"`
	AppSlug      string `json:"app_slug"`
	AppName      string `json:"app_name"`
	AppCreatedAt string `json:"app_created_at"`
	AppCreatedBy string `json:"app_created_by"`
	SettingsURL  string `json:"settings_url"`
	InstallURL   string `json:"install_url"`
}

// MakerApp is the App as GitHub describes it.
type MakerApp struct {
	ID          int64             `json:"id"`
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	Owner       string            `json:"owner"`
	URL         string            `json:"url"`
	SettingsURL string            `json:"settings_url"` // where keys are made and revoked
	InstallURL  string            `json:"install_url"`  // an App just made here: where it is installed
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
// Held is GitHub's word on the keys the service holds besides the one
// in use (0.8.0).
type MakerCheck struct {
	OK           bool               `json:"ok"`
	App          *MakerApp          `json:"app"`
	Installation *MakerInstallation `json:"installation"`
	Notes        []string           `json:"notes"`
	Held         []MakerHeld        `json:"held"`
	CheckedAt    string             `json:"checked_at"`
}

// MakerHeld is a key the service holds besides the one in use: the
// dashboard key it replaced ("previous"), or the deploy's while a
// dashboard key is in use ("deploy"). Dropped: GitHub refused the
// replaced key and the service deleted its copy.
type MakerHeld struct {
	Role        string `json:"role"`
	Fingerprint string `json:"fingerprint"`
	Accepted    bool   `json:"accepted"`
	Dropped     bool   `json:"dropped"`
	Err         string `json:"error"` // GitHub couldn't be asked
}

// MakerCheckFailed is GitHub refusing the key, or knowing no such
// installation (the service's 502): the reason in the service's words,
// the App when GitHub got that far, and the held keys. InstallURL is an
// App made on the dashboard that isn't installed yet (0.9.0).
type MakerCheckFailed struct {
	Reason     string
	App        *MakerApp
	Held       []MakerHeld
	InstallURL string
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
			Error      string      `json:"error"`
			App        *MakerApp   `json:"app"`
			Held       []MakerHeld `json:"held"`
			InstallURL string      `json:"install_url"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Error == "" {
			return nil, fmt.Errorf("the coding service answered HTTP %d", status)
		}
		return nil, &MakerCheckFailed{Reason: e.Error, App: e.App, Held: e.Held, InstallURL: e.InstallURL}
	}
	var out MakerCheck
	if err := interpret(status, raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
