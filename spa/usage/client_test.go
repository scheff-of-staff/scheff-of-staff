package usage

// The client reads two of the gateway's routes and nothing else: the
// spend log, a page at a time (/spend/logs/v2), and the totals per label
// (/spend/tags). These tests stand in for the gateway and check what is
// asked (the key, the window, the filters) and how an answer is read,
// including the shapes the gateway is known to send: JSON columns that
// come back as text, numbers that may be null, times with or without a
// zone.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"
)

// gateway stands in for LiteLLM. rows are the spend log, newest first
// (the order the dashboard asks for); tags is /spend/tags' answer.
type gateway struct {
	mu     sync.Mutex
	rows   []map[string]any
	tags   []map[string]any
	status int    // answer this instead, when set
	raw    string // answer this body instead, when set
	asked  []url.URL
	auth   []string
}

func (g *gateway) handler(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked = append(g.asked, *r.URL)
	g.auth = append(g.auth, r.Header.Get("Authorization"))
	if g.status != 0 {
		w.WriteHeader(g.status)
		_, _ = w.Write([]byte(`{"error":{"message":"no"}}`))
		return
	}
	if g.raw != "" {
		_, _ = w.Write([]byte(g.raw))
		return
	}
	switch r.URL.Path {
	case "/spend/logs/v2":
		q := r.URL.Query()
		page, _ := strconv.Atoi(q.Get("page"))
		size, _ := strconv.Atoi(q.Get("page_size"))
		lo := (page - 1) * size
		hi := lo + size
		if lo > len(g.rows) {
			lo = len(g.rows)
		}
		if hi > len(g.rows) {
			hi = len(g.rows)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": g.rows[lo:hi], "total": len(g.rows), "page": page, "page_size": size})
	case "/spend/tags":
		_ = json.NewEncoder(w).Encode(g.tags)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newGateway(t *testing.T, g *gateway) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(g.handler))
	t.Cleanup(srv.Close)
	return New(srv.URL+"/", "sk-test")
}

func row(id, start string, extra map[string]any) map[string]any {
	r := map[string]any{
		"request_id": id, "call_type": "acompletion", "api_key": "hashed", "spend": 0.01,
		"total_tokens": 30, "prompt_tokens": 20, "completion_tokens": 10,
		"startTime": start, "endTime": start, "model": "claude-x", "model_group": "claude-best",
		"metadata": map[string]any{"user_api_key_alias": nil}, "request_tags": []string{},
		"session_id": nil, "status": "success", "request_duration_ms": 1000,
	}
	for k, v := range extra {
		r[k] = v
	}
	return r
}

var (
	winFrom = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	winTo   = time.Date(2026, 12, 27, 12, 30, 5, 0, time.UTC)
)

func TestCalls_AsksTheSpendLogWithTheKeyAndTheWindow(t *testing.T) {
	g := &gateway{}
	c := newGateway(t, g)
	toronto := time.FixedZone("EST", -5*3600)
	_, _, err := c.Calls(context.Background(), Query{Session: "research/metro/", From: winFrom.In(toronto), To: winTo}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.asked) != 1 {
		t.Fatalf("asked %d times, want once", len(g.asked))
	}
	u := g.asked[0]
	if u.Path != "/spend/logs/v2" {
		t.Errorf("asked %s, want /spend/logs/v2", u.Path)
	}
	want := url.Values{
		"start_date": {"2026-12-01 00:00:00"}, "end_date": {"2026-12-27 12:30:05"},
		"session_id": {"research/metro/"}, "sort_by": {"startTime"}, "sort_order": {"desc"},
		"page": {"1"}, "page_size": {"1000"},
	}
	if got := u.Query(); !reflect.DeepEqual(got, want) {
		t.Errorf("query\n got %v\nwant %v", got, want)
	}
	if g.auth[0] != "Bearer sk-test" {
		t.Errorf("Authorization %q, want the key as a bearer token", g.auth[0])
	}
}

func TestCalls_FiltersByKeyAliasWhenAsked(t *testing.T) {
	g := &gateway{}
	c := newGateway(t, g)
	if _, _, err := c.Calls(context.Background(), Query{KeyAlias: "coder-metro-", From: winFrom, To: winTo}, 100); err != nil {
		t.Fatal(err)
	}
	q := g.asked[0].Query()
	if q.Get("key_alias") != "coder-metro-" || q.Has("session_id") {
		t.Errorf("query %v, want key_alias and no session_id", q)
	}
}

func TestCalls_ReadsARow(t *testing.T) {
	g := &gateway{rows: []map[string]any{
		row("r1", "2026-12-26T14:02:11.250000", map[string]any{
			"endTime": "2026-12-26T14:02:15.750000", "spend": 0.0312, "prompt_tokens": 2103,
			"completion_tokens": 812, "total_tokens": 2915, "request_duration_ms": 4500,
			"session_id": "research/metro/20261226T140200Z",
			"request_tags": []string{"service:runner", "project:metro", "stage:plan", "User-Agent: Go-http-client/1.1",
				"Kind:research", "stage:plan;x", "stage:two words"},
			"metadata": map[string]any{"user_api_key_alias": "coder-x-1", "spend_logs_metadata": map[string]any{"a": 1}},
		}),
	}}
	c := newGateway(t, g)
	calls, more, err := c.Calls(context.Background(), Query{From: winFrom, To: winTo}, 100)
	if err != nil || more || len(calls) != 1 {
		t.Fatalf("calls %v more %v err %v", calls, more, err)
	}
	got := calls[0]
	want := Call{
		ID:       "r1",
		Start:    time.Date(2026, 12, 26, 14, 2, 11, 250e6, time.UTC),
		End:      time.Date(2026, 12, 26, 14, 2, 15, 750e6, time.UTC),
		Model:    "claude-best",
		Spend:    0.0312,
		In:       2103,
		Out:      812,
		Tokens:   2915,
		Duration: 4500 * time.Millisecond,
		Session:  "research/metro/20261226T140200Z",
		KeyAlias: "coder-x-1",
		Tags:     []string{"service:runner", "project:metro", "stage:plan"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("call\n got %+v\nwant %+v", got, want)
	}
	if got.Label("stage") != "plan" || got.Label("project") != "metro" || got.Label("effort") != "" {
		t.Errorf("labels: stage %q project %q effort %q", got.Label("stage"), got.Label("project"), got.Label("effort"))
	}
}

// The gateway's raw query hands JSON columns back as text in some
// versions (it re-reads metadata itself, not request_tags), and leaves
// nulls where nothing was recorded.
func TestCalls_ReadsTheShapesTheGatewaySends(t *testing.T) {
	g := &gateway{rows: []map[string]any{
		row("text-json", "2026-12-26T14:02:11Z", map[string]any{
			"request_tags": `["service:coder", "effort:high"]`,
			"metadata":     `{"user_api_key_alias": "coder-metro-20261226T140200Z"}`,
		}),
		row("zoned", "2026-12-26T09:02:11.5-05:00", map[string]any{"model_group": "", "model": "gpt-x"}),
		row("spaced", "2026-12-26 14:02:11.123", map[string]any{"model_group": nil, "model": "gpt-y"}),
		row("spaced-zoned", "2026-12-26 09:02:11-05:00", nil),
		row("nulls", "2026-12-26T14:02:11", map[string]any{
			"spend": nil, "total_tokens": nil, "prompt_tokens": nil, "completion_tokens": nil,
			"request_tags": nil, "metadata": nil, "request_duration_ms": nil, "status": nil,
		}),
		row("failed", "2026-12-26T14:02:11", map[string]any{"status": "failure", "request_duration_ms": 12.7}),
	}}
	c := newGateway(t, g)
	calls, _, err := c.Calls(context.Background(), Query{From: winFrom, To: winTo}, 100)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]Call{}
	for _, k := range calls {
		by[k.ID] = k
	}
	if k := by["text-json"]; !reflect.DeepEqual(k.Tags, []string{"service:coder", "effort:high"}) || k.KeyAlias != "coder-metro-20261226T140200Z" {
		t.Errorf("JSON held as text: tags %v alias %q", k.Tags, k.KeyAlias)
	}
	at := time.Date(2026, 12, 26, 14, 2, 11, 0, time.UTC)
	if k := by["text-json"]; !k.Start.Equal(at) {
		t.Errorf("Z time read as %v", k.Start)
	}
	if k := by["zoned"]; !k.Start.Equal(at.Add(500*time.Millisecond)) || k.Model != "gpt-x" {
		t.Errorf("zoned time %v (want %v), model %q (the model, when there's no alias)", k.Start, at.Add(500*time.Millisecond), k.Model)
	}
	if k := by["spaced"]; !k.Start.Equal(at.Add(123*time.Millisecond)) || k.Model != "gpt-y" {
		t.Errorf("spaced time %v, model %q", k.Start, k.Model)
	}
	if k := by["spaced-zoned"]; !k.Start.Equal(at) {
		t.Errorf("spaced time with a zone read as %v", k.Start)
	}
	if k := by["zoned"]; k.Start.Location() != time.UTC {
		t.Errorf("times come back in UTC, got %v", k.Start.Location())
	}
	if k := by["nulls"]; k.Spend != 0 || k.Tokens != 0 || k.Tags != nil || k.KeyAlias != "" || k.Failed || !k.Start.Equal(at) {
		t.Errorf("nulls read as %+v", k)
	}
	if k := by["failed"]; !k.Failed || k.Duration != 12*time.Millisecond {
		t.Errorf("a failure read as failed %v, duration %v", k.Failed, k.Duration)
	}
	if k := by["zoned"]; k.Failed {
		t.Error("a success read as failed")
	}
}

func TestCalls_PagesUntilAShortPage(t *testing.T) {
	g := &gateway{}
	for i := 0; i < 5; i++ {
		g.rows = append(g.rows, row("r"+strconv.Itoa(i), "2026-12-26T14:00:00", nil))
	}
	c := newGateway(t, g)
	c.PageSize = 2
	calls, more, err := c.Calls(context.Background(), Query{From: winFrom, To: winTo}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 5 || more {
		t.Errorf("got %d calls (more %v), want all 5", len(calls), more)
	}
	if len(g.asked) != 3 {
		t.Fatalf("asked %d pages, want 3", len(g.asked))
	}
	for i, u := range g.asked {
		if p := u.Query().Get("page"); p != strconv.Itoa(i+1) {
			t.Errorf("request %d asked page %s", i, p)
		}
	}
	if calls[0].ID != "r0" || calls[4].ID != "r4" {
		t.Errorf("order changed: first %s last %s", calls[0].ID, calls[4].ID)
	}
}

func TestCalls_StopsAtTheCap(t *testing.T) {
	g := &gateway{}
	for i := 0; i < 7; i++ {
		g.rows = append(g.rows, row("r"+strconv.Itoa(i), "2026-12-26T14:00:00", nil))
	}
	c := newGateway(t, g)
	c.PageSize = 2
	calls, more, err := c.Calls(context.Background(), Query{From: winFrom, To: winTo}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 || !more {
		t.Errorf("got %d calls (more %v), want the newest 3 and more", len(calls), more)
	}
	if len(g.asked) != 2 {
		t.Errorf("asked %d pages, want 2", len(g.asked))
	}
	if calls[2].ID != "r2" {
		t.Errorf("kept %s last, want r2", calls[2].ID)
	}
}

func TestCalls_ReadsAllWhenNoCapIsGiven(t *testing.T) {
	g := &gateway{}
	for i := 0; i < 5; i++ {
		g.rows = append(g.rows, row("r"+strconv.Itoa(i), "2026-12-26T14:00:00", nil))
	}
	c := newGateway(t, g)
	c.PageSize = 2
	calls, more, err := c.Calls(context.Background(), Query{From: winFrom, To: winTo}, 0)
	if err != nil || len(calls) != 5 || more {
		t.Errorf("got %d calls (more %v, err %v), want all 5 under the default cap", len(calls), more, err)
	}
}

func TestCalls_AsksAtMostAThousandAPage(t *testing.T) {
	g := &gateway{}
	c := newGateway(t, g)
	c.PageSize = 5000
	if _, _, err := c.Calls(context.Background(), Query{From: winFrom, To: winTo}, 100); err != nil {
		t.Fatal(err)
	}
	if got := g.asked[0].Query().Get("page_size"); got != "1000" {
		t.Errorf("page_size %s, want the gateway's most, 1000", got)
	}
}

func TestCalls_StopsAGatewayThatNeverEnds(t *testing.T) {
	g := &gateway{}
	for i := 0; i < 300; i++ {
		g.rows = append(g.rows, row("r"+strconv.Itoa(i), "2026-12-26T14:00:00", nil))
	}
	c := newGateway(t, g)
	c.PageSize = 1
	calls, more, err := c.Calls(context.Background(), Query{From: winFrom, To: winTo}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.asked) != 200 || len(calls) != 200 || !more {
		t.Errorf("asked %d pages for %d calls (more %v), want to stop at 200 pages and say there may be more", len(g.asked), len(calls), more)
	}
}

func TestCalls_RefusesWithoutAKeyOrAWindow(t *testing.T) {
	g := &gateway{}
	c := newGateway(t, g)
	c.Key = ""
	if _, _, err := c.Calls(context.Background(), Query{From: winFrom, To: winTo}, 10); !errors.Is(err, ErrNoKey) {
		t.Errorf("no key: err %v, want ErrNoKey", err)
	}
	c.Key = "sk-test"
	if _, _, err := c.Calls(context.Background(), Query{To: winTo}, 10); err == nil {
		t.Error("no start: no error")
	}
	if _, _, err := c.Calls(context.Background(), Query{From: winFrom}, 10); err == nil {
		t.Error("no end: no error")
	}
	if len(g.asked) != 0 {
		t.Errorf("asked the gateway %d times", len(g.asked))
	}
}

func TestCalls_SaysWhatTheGatewayAnswered(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusBadRequest, http.StatusInternalServerError} {
		g := &gateway{status: code}
		c := newGateway(t, g)
		_, _, err := c.Calls(context.Background(), Query{From: winFrom, To: winTo}, 10)
		var se *StatusError
		if !errors.As(err, &se) || se.Code != code {
			t.Errorf("HTTP %d: err %v, want a StatusError with the code", code, err)
		}
	}
	g := &gateway{raw: `{"data": [`}
	c := newGateway(t, g)
	if _, _, err := c.Calls(context.Background(), Query{From: winFrom, To: winTo}, 10); err == nil {
		t.Error("a broken answer gave no error")
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	c = New(srv.URL, "sk-test")
	if _, _, err := c.Calls(context.Background(), Query{From: winFrom, To: winTo}, 10); err == nil {
		t.Error("a gateway that isn't there gave no error")
	}
}

func TestTagTotals_SplitsTheLabels(t *testing.T) {
	g := &gateway{tags: []map[string]any{
		{"individual_request_tag": "service:runner", "log_count": 12, "total_spend": 0.53},
		{"individual_request_tag": "project:metro", "log_count": "7", "total_spend": "0.25"},
		{"individual_request_tag": "stage:plan", "log_count": 2, "total_spend": nil},
		{"individual_request_tag": "User-Agent: claude-cli/2.1", "log_count": 40, "total_spend": 9.0},
		{"individual_request_tag": "no-colon", "log_count": 1, "total_spend": 1.0},
	}}
	c := newGateway(t, g)
	got, err := c.TagTotals(context.Background(), winFrom, winTo)
	if err != nil {
		t.Fatal(err)
	}
	want := []TagTotal{
		{Key: "service", Value: "runner", Calls: 12, Spend: 0.53},
		{Key: "project", Value: "metro", Calls: 7, Spend: 0.25},
		{Key: "stage", Value: "plan", Calls: 2, Spend: 0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("totals\n got %+v\nwant %+v", got, want)
	}
	u := g.asked[0]
	if u.Path != "/spend/tags" {
		t.Errorf("asked %s", u.Path)
	}
	if q := u.Query(); !reflect.DeepEqual(q, url.Values{"start_date": {"2026-12-01"}, "end_date": {"2026-12-27"}}) {
		t.Errorf("query %v, want whole days", q)
	}
	if g.auth[0] != "Bearer sk-test" {
		t.Errorf("Authorization %q", g.auth[0])
	}
}

func TestTagTotals_AllTimeAsksWithoutDates(t *testing.T) {
	g := &gateway{tags: []map[string]any{}}
	c := newGateway(t, g)
	got, err := c.TagTotals(context.Background(), time.Time{}, time.Time{})
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v err %v", got, err)
	}
	if q := g.asked[0].Query(); len(q) != 0 {
		t.Errorf("query %v, want none", q)
	}
}

func TestTagTotals_Errors(t *testing.T) {
	g := &gateway{status: http.StatusForbidden}
	c := newGateway(t, g)
	var se *StatusError
	if _, err := c.TagTotals(context.Background(), winFrom, winTo); !errors.As(err, &se) || se.Code != http.StatusForbidden {
		t.Errorf("err %v, want a StatusError 403", err)
	}
	c.Key = ""
	if _, err := c.TagTotals(context.Background(), winFrom, winTo); !errors.Is(err, ErrNoKey) {
		t.Errorf("no key: err %v", err)
	}
}
