// Package reader is the dashboard's client for scheff-reader's picks
// (GET /api/v1/picks, contract 0.9): what to read next from the queue,
// each with its tracked link. It holds the picks token
// (READER_PICKS_TOKEN), which reads that one list and opens nothing
// else: the dashboard can't start a gather or write to the library.
package reader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// MaxPicks is the most the reader hands out in one answer.
const MaxPicks = 20

// Pick is one item to read next.
type Pick struct {
	Title string `json:"title"`
	// Path is the item's tracked link, relative to the reader's own
	// address: /go/<id>, with ?t=<signature> when the reader has a
	// sign-in token. Link to <reader address>+Path, never to URL.
	Path     string `json:"path"`
	URL      string `json:"url"` // where it leads, for display only
	Source   string `json:"source"`
	Interest string `json:"interest"`
	Score    int    `json:"score"`
	Summary  string `json:"summary"`
	AddedAt  string `json:"added_at"`
	New      bool   `json:"new"` // added in the last 24 hours
}

// Picks is the reader's answer. Queue and Unopened count the whole
// queue, not just the picks.
type Picks struct {
	Queue    int    `json:"queue"`
	Unopened int    `json:"unopened"`
	Picks    []Pick `json:"picks"`
}

// trackedPath is the only shape of Path the dashboard links to. The
// link is built by joining the reader's address and Path, so anything
// else ("@host/", "//host/", an extra parameter) is refused here.
var trackedPath = regexp.MustCompile(`^/go/[0-9a-f]{16}(\?t=[A-Za-z0-9_-]{22})?$`)

type Client struct {
	Base  string
	Token string
	HTTP  *http.Client
}

// New returns a client for the reader at base. The timeout is short:
// the dashboard asks on every load and shows its older strip instead
// when the reader is slow or down.
func New(base, token string) *Client {
	return &Client{Base: strings.TrimRight(base, "/"), Token: token, HTTP: &http.Client{Timeout: 2 * time.Second}}
}

// Picks asks for up to n items to read next. Picks that aren't a
// tracked link, or have no title, are dropped.
func (c *Client) Picks(ctx context.Context, n int) (*Picks, error) {
	if n < 1 || n > MaxPicks {
		return nil, fmt.Errorf("picks: n must be 1 to %d", MaxPicks)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/api/v1/picks?n="+strconv.Itoa(n), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, errors.New("the reader isn't answering (is the reader profile up?)")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, errors.New("the reader refused the dashboard's token (READER_PICKS_TOKEN)")
	case resp.StatusCode == http.StatusNotFound:
		return nil, errors.New("the reader has no picks (it needs scheff-reader 0.6.0 or newer with READER_PICKS_TOKEN set)")
	case resp.StatusCode/100 != 2:
		return nil, fmt.Errorf("the reader answered HTTP %d", resp.StatusCode)
	}
	var out Picks
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("unexpected reply from the reader: %w", err)
	}
	kept := out.Picks[:0]
	for _, p := range out.Picks {
		if trackedPath.MatchString(p.Path) && strings.TrimSpace(p.Title) != "" {
			kept = append(kept, p)
		}
	}
	out.Picks = kept
	return &out, nil
}
