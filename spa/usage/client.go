// Package usage reads the gateway's spend log for the dashboard: what
// each model call cost, which model answered, its tokens and how long it
// took, and the usage labels the packages put on it (contracts §5,
// "Usage labels"). It reads two routes and nothing else: the spend log a
// page at a time (/spend/logs/v2) and the totals per label (/spend/tags).
// The spend log's list route leaves out the request and the reply, and
// this package never asks for them, keeps them or returns them.
package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The kinds of run a project's usage is read for.
const (
	KindResearch = "research"
	KindCoding   = "coding"
)

const (
	// maxPageSize is the most rows the gateway gives in one page.
	maxPageSize = 1000
	// DefaultMaxCalls caps what Calls reads when the caller doesn't say.
	DefaultMaxCalls = 10000
	// maxPages stops a gateway that keeps sending full pages.
	maxPages = 200
	// maxBody caps one answer: a full page of rows is a few MB.
	maxBody = 64 << 20
	// queryTime is how the spend log's window is written (UTC).
	queryTime = "2006-01-02 15:04:05"
	queryDay  = "2006-01-02"
)

// ErrNoKey is returned, without asking, when the dashboard has no key
// for the gateway.
var ErrNoKey = errors.New("usage: the dashboard has no gateway key")

// StatusError is an answer from the gateway that isn't a success.
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("the gateway answered HTTP %d", e.Code) }

// Client reads the gateway's usage records.
type Client struct {
	Base     string
	Key      string
	HTTP     *http.Client
	PageSize int // rows per page; 0 means the gateway's most
}

// New returns a client for the gateway at base, asking with key.
func New(base, key string) *Client {
	return &Client{Base: strings.TrimRight(base, "/"), Key: key, HTTP: &http.Client{Timeout: 20 * time.Second}, PageSize: maxPageSize}
}

// Call is one model call, as the spend log has it.
type Call struct {
	ID       string
	Start    time.Time // UTC
	End      time.Time // UTC
	Model    string    // the alias that was asked for, else the model
	Spend    float64   // USD
	In       int       // prompt tokens
	Out      int       // completion tokens
	Tokens   int       // total tokens
	Duration time.Duration
	Failed   bool
	Session  string
	KeyAlias string   // the alias of the key the call was made with
	Tags     []string // the usage labels on it; any other tag is dropped
}

// Label is the value of one of the call's labels ("stage", say), or "".
func (c Call) Label(key string) string {
	for _, t := range c.Tags {
		if k, v, ok := splitLabel(t); ok && k == key {
			return v
		}
	}
	return ""
}

// Query picks calls from the spend log. The gateway matches Session and
// KeyAlias anywhere in the value ("contains"); callers check what comes
// back (RunOf). From and To are required: the gateway refuses a query
// without a window.
type Query struct {
	Session  string
	KeyAlias string
	From, To time.Time
}

// Calls reads the calls q picks, newest first, at most max of them
// (DefaultMaxCalls when max isn't positive). more says the spend log may
// hold older ones that weren't read.
func (c *Client) Calls(ctx context.Context, q Query, max int) (calls []Call, more bool, err error) {
	if c.Key == "" {
		return nil, false, ErrNoKey
	}
	if q.From.IsZero() || q.To.IsZero() {
		return nil, false, errors.New("usage: a spend-log query needs a start and an end")
	}
	if max <= 0 {
		max = DefaultMaxCalls
	}
	size := c.PageSize
	if size <= 0 || size > maxPageSize {
		size = maxPageSize
	}
	v := url.Values{
		"start_date": {q.From.UTC().Format(queryTime)},
		"end_date":   {q.To.UTC().Format(queryTime)},
		"sort_by":    {"startTime"},
		"sort_order": {"desc"},
		"page_size":  {strconv.Itoa(size)},
	}
	if q.Session != "" {
		v.Set("session_id", q.Session)
	}
	if q.KeyAlias != "" {
		v.Set("key_alias", q.KeyAlias)
	}
	for page := 1; page <= maxPages; page++ {
		v.Set("page", strconv.Itoa(page))
		var p struct {
			Data []map[string]json.RawMessage `json:"data"`
		}
		if err := c.get(ctx, "/spend/logs/v2", v, &p); err != nil {
			return nil, false, err
		}
		for _, r := range p.Data {
			calls = append(calls, readCall(r))
		}
		if len(calls) >= max {
			return calls[:max], len(calls) > max || len(p.Data) == size, nil
		}
		if len(p.Data) < size {
			return calls, false, nil
		}
	}
	return calls, true, nil
}

// TagTotal is what the gateway counted for one label over a period.
type TagTotal struct {
	Key, Value string
	Calls      int
	Spend      float64
}

// TagTotals reads the calls and spend per label over the whole UTC days
// from..to. A zero time leaves that end open. Tags that aren't usage
// labels are dropped.
func (c *Client) TagTotals(ctx context.Context, from, to time.Time) ([]TagTotal, error) {
	v := url.Values{}
	if !from.IsZero() {
		v.Set("start_date", from.UTC().Format(queryDay))
	}
	if !to.IsZero() {
		v.Set("end_date", to.UTC().Format(queryDay))
	}
	var rows []map[string]json.RawMessage
	if err := c.get(ctx, "/spend/tags", v, &rows); err != nil {
		return nil, err
	}
	var out []TagTotal
	for _, r := range rows {
		k, val, ok := splitLabel(str(r["individual_request_tag"]))
		if !ok {
			continue
		}
		out = append(out, TagTotal{Key: k, Value: val, Calls: int(number(r["log_count"])), Spend: number(r["total_spend"])})
	}
	return out, nil
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	if c.Key == "" {
		return ErrNoKey
	}
	u := c.Base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("usage: asking the gateway: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return &StatusError{Code: resp.StatusCode}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		return fmt.Errorf("usage: reading the gateway's answer: %w", err)
	}
	return nil
}

// labelRe is the shape of a usage label (contracts §5): a lower-case
// key, a colon, a value of letters, digits and . _ / -.
var labelRe = regexp.MustCompile(`^([a-z][a-z0-9_-]{0,31}):([A-Za-z0-9._/-]{1,64})$`)

func splitLabel(s string) (key, value string, ok bool) {
	m := labelRe.FindStringSubmatch(s)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// readCall reads one spend-log row field by field, so one field of an
// unexpected shape costs that field, not the page.
func readCall(r map[string]json.RawMessage) Call {
	model := str(r["model_group"])
	if model == "" {
		model = str(r["model"])
	}
	status := str(r["status"])
	return Call{
		ID:       str(r["request_id"]),
		Start:    when(r["startTime"]),
		End:      when(r["endTime"]),
		Model:    model,
		Spend:    number(r["spend"]),
		In:       int(number(r["prompt_tokens"])),
		Out:      int(number(r["completion_tokens"])),
		Tokens:   int(number(r["total_tokens"])),
		Duration: time.Duration(number(r["request_duration_ms"])) * time.Millisecond,
		Failed:   status != "" && status != "success",
		Session:  str(r["session_id"]),
		KeyAlias: keyAlias(r["metadata"]),
		Tags:     labels(r["request_tags"]),
	}
}

// str is a JSON string's value, or "" for anything else.
func str(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// number is a JSON number's value, or a number written as a string;
// 0 for anything else (null, say).
func number(raw json.RawMessage) float64 {
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		return f
	}
	if f, err := strconv.ParseFloat(strings.TrimSpace(str(raw)), 64); err == nil {
		return f
	}
	return 0
}

// timeLayouts are the ways the gateway has written a time: with a zone
// or without one (UTC), with a T or a space.
var timeLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999",
}

func when(raw json.RawMessage) time.Time {
	s := strings.TrimSpace(str(raw))
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// unwrap returns what a JSON column holds: the column itself, or, when
// the gateway sent it as text, the JSON inside the text.
func unwrap(raw json.RawMessage) json.RawMessage {
	if s := str(raw); s != "" {
		return json.RawMessage(s)
	}
	return raw
}

func labels(raw json.RawMessage) []string {
	var tags []string
	if json.Unmarshal(unwrap(raw), &tags) != nil {
		return nil
	}
	var out []string
	for _, t := range tags {
		if _, _, ok := splitLabel(t); ok {
			out = append(out, t)
		}
	}
	return out
}

func keyAlias(raw json.RawMessage) string {
	var md struct {
		Alias json.RawMessage `json:"user_api_key_alias"`
	}
	if json.Unmarshal(unwrap(raw), &md) != nil {
		return ""
	}
	return str(md.Alias)
}
