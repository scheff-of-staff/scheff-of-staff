package coder

// Making the maker App from the dashboard (scheff-coder 0.9.0; docs/
// coding-agent.md, "Making the maker App here"). MakerAppManifest asks
// the service for the maker's manifest, which the setup page posts to
// GitHub's new-App form; GitHub makes the App on its own page and sends
// the browser back with a one-time code. CreateMakerApp gives the
// service that code, which it trades with GitHub for the App and its
// key: the key goes from GitHub to the service and never through the
// dashboard. Both calls carry the dashboard's token and the operator
// the sign-in let in, as key changes do. The client never logs the code.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// MakerAppManifest is the maker's manifest: GitHub's new-App form for
// the owner new projects go to, the manifest's JSON for the form's
// manifest field, and the App's proposed name.
type MakerAppManifest struct {
	PostTo   string `json:"post_to"`
	Manifest string `json:"manifest"`
	Owner    string `json:"owner"`
	Name     string `json:"name"`
}

// MakerAppMade is the App GitHub made, now in use: its key's
// fingerprint, and the App it replaced, if any.
type MakerAppMade struct {
	Fingerprint string    `json:"fingerprint"`
	Replaced    string    `json:"replaced"`
	App         *MakerApp `json:"app"`
}

// ErrNoAppRoutes is a service older than 0.9.0: it can't make the App.
var ErrNoAppRoutes = errors.New("the coding service can't make the maker App (older than 0.9.0)")

// MakerAppManifest asks for the maker's manifest, with the address
// GitHub is to send the browser back to. Nothing changes.
func (c *Client) MakerAppManifest(ctx context.Context, by, redirectURL string) (*MakerAppManifest, error) {
	var out MakerAppManifest
	if err := c.appCall(ctx, by, "/maker/app/manifest", map[string]string{"redirect_url": redirectURL}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateMakerApp gives the service the code GitHub sent back; the
// service trades it for the App and its key and uses both at once.
func (c *Client) CreateMakerApp(ctx context.Context, by, code string) (*MakerAppMade, error) {
	var out MakerAppMade
	if err := c.appCall(ctx, by, "/maker/app", map[string]string{"code": code}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) appCall(ctx context.Context, by, path string, body any, out any) error {
	if !ValidOperator(by) {
		return ErrOperator
	}
	long := *c.HTTP
	long.Timeout = makerCheckTimeout
	status, raw, err := c.sendAs(ctx, &long, http.MethodPost, path, body, by)
	if err != nil {
		return err
	}
	switch {
	case status == http.StatusNotFound, status == http.StatusMethodNotAllowed:
		return ErrNoAppRoutes
	case status == http.StatusUnauthorized:
		return interpret(status, raw, nil)
	case status/100 != 2:
		var e struct {
			Error string    `json:"error"`
			App   *MakerApp `json:"app"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Error == "" {
			return fmt.Errorf("the coding service answered HTTP %d", status)
		}
		return &KeyRefused{Status: status, Reason: e.Error, Stray: e.App}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("unexpected reply from the coding service: %w", err)
	}
	return nil
}
