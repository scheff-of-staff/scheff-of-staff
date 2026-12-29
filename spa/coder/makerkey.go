package coder

// The maker key from the dashboard (scheff-coder 0.8.0; docs/coding-
// agent.md, "The maker key"). A pasted key goes to the service, which
// proves it with GitHub before anything changes (CheckMakerKey), then
// keeps it sealed and uses it at once when the fingerprint the check
// showed comes back (UseMakerKey); RemoveMakerKey goes back to the
// deploy's key. Each change carries the dashboard's token and the
// operator its sign-in let in; the service audits who and refuses any
// other token. The client never reads, keeps or logs the key.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
)

// OperatorHeader carries the signed-in operator on a key change.
const OperatorHeader = "X-Coder-Operator"

// operatorRe is a login as the service takes it in the header:
// printable ASCII, no spaces.
var operatorRe = regexp.MustCompile(`^[\x21-\x7e]{1,254}$`)

// ValidOperator says a login can travel to the service.
func ValidOperator(login string) bool { return operatorRe.MatchString(login) }

// ErrOperator is a login that can't travel: the change isn't sent.
var ErrOperator = errors.New("key changes need a sign-in login of plain ASCII characters, without spaces (1 to 254)")

// ErrNoKeyRoutes is a service older than 0.8.0: it takes no keys.
var ErrNoKeyRoutes = errors.New("the coding service takes no keys (older than 0.8.0)")

// MakerKeyEntry is one line of the key's history: replace, remove,
// refused (GitHub turned a pasted key down) or previous-revoked (GitHub
// refuses a replaced key, and the service let go of it); from 0.9.0 also
// app-created, app-refused and installed, for an App made on the
// dashboard, which Slug names.
type MakerKeyEntry struct {
	At          string `json:"at"`
	Action      string `json:"action"`
	By          string `json:"by"`
	App         string `json:"app"`
	Slug        string `json:"slug"`
	Fingerprint string `json:"fingerprint"` // the key the change is about, or the one now in use
	Previous    string `json:"previous"`    // the one it replaced
	OK          bool   `json:"ok"`
	Reason      string `json:"reason"`
}

// MakerKeyResult is a key change's answer. A check (DryRun) says which
// App GitHub took the key for and its fingerprint; a change says what
// is in use now and what it replaced.
type MakerKeyResult struct {
	Changed     bool      `json:"changed"`
	DryRun      bool      `json:"dry_run"`
	InUse       string    `json:"in_use"`
	Previous    string    `json:"previous"`
	Fingerprint string    `json:"fingerprint"`
	App         *MakerApp `json:"app"`
}

// KeyRefused is the service turning a key change down, in its words,
// with its status: 400 not a key, 403 not the dashboard's token, 409
// not confirmed or nothing to do, 422 GitHub refused the key, 429 too
// many tries, 500 not kept, 502 GitHub didn't answer, 503 key changes
// off. Stray is an App GitHub made from the manifest that the service
// won't use, named with its settings page to delete it there
// (makerapp.go).
type KeyRefused struct {
	Status int
	Reason string
	Stray  *MakerApp
}

func (e *KeyRefused) Error() string { return e.Reason }

type keyChange struct {
	PEM     string `json:"pem,omitempty"`
	DryRun  bool   `json:"dry_run,omitempty"`
	Confirm string `json:"confirm,omitempty"`
}

// CheckMakerKey has the service ask GitHub whether pem is the maker
// App's key. Nothing changes.
func (c *Client) CheckMakerKey(ctx context.Context, by, pem string) (*MakerKeyResult, error) {
	return c.keyCall(ctx, http.MethodPost, by, keyChange{PEM: pem, DryRun: true})
}

// UseMakerKey puts pem in use, if confirm is its fingerprint and GitHub
// takes it once more.
func (c *Client) UseMakerKey(ctx context.Context, by, pem, confirm string) (*MakerKeyResult, error) {
	return c.keyCall(ctx, http.MethodPost, by, keyChange{PEM: pem, Confirm: confirm})
}

// RemoveMakerKey goes back to the deploy's key: the key set from the
// dashboard, whose fingerprint confirm is, is deleted from the service.
func (c *Client) RemoveMakerKey(ctx context.Context, by, confirm string) (*MakerKeyResult, error) {
	return c.keyCall(ctx, http.MethodDelete, by, keyChange{Confirm: confirm})
}

func (c *Client) keyCall(ctx context.Context, method, by string, body keyChange) (*MakerKeyResult, error) {
	if !ValidOperator(by) {
		return nil, ErrOperator
	}
	long := *c.HTTP
	long.Timeout = makerCheckTimeout
	status, raw, err := c.sendAs(ctx, &long, method, "/maker/key", body, by)
	if err != nil {
		return nil, err
	}
	switch {
	case status == http.StatusNotFound, status == http.StatusMethodNotAllowed:
		return nil, ErrNoKeyRoutes
	case status == http.StatusUnauthorized:
		return nil, interpret(status, raw, nil)
	case status/100 != 2:
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Error == "" {
			return nil, fmt.Errorf("the coding service answered HTTP %d", status)
		}
		return nil, &KeyRefused{Status: status, Reason: e.Error}
	}
	var out MakerKeyResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("unexpected reply from the coding service: %w", err)
	}
	return &out, nil
}
