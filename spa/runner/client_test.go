package runner

// Run again: the client asks the runner to put a stopped project back in
// the queue (POST /retry), and tells a refusal from a runner too old to
// have the route.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type seen struct {
	method, path, token, contentType, body string
}

func retryStub(t *testing.T, code int, reply string) (*Client, *[]seen) {
	t.Helper()
	var got []seen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, seen{r.Method, r.URL.Path, r.Header.Get("X-Runner-Token"), r.Header.Get("Content-Type"), string(b)})
		w.WriteHeader(code)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL+"/", "answer-tok"), &got
}

func TestRetry_SendsTheSlugTheBudgetAndTheToken(t *testing.T) {
	c, got := retryStub(t, 200, `{"slug":"metro","requested":true,"queued":true}`)
	budget := 12.5
	if err := c.Retry(context.Background(), "metro", &budget); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 1 {
		t.Fatalf("calls: %v", *got)
	}
	g := (*got)[0]
	if g.method != "POST" || g.path != "/retry" || g.token != "answer-tok" || g.contentType != "application/json" {
		t.Fatalf("request: %+v", g)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(g.body), &body); err != nil || len(body) != 2 || body["slug"] != "metro" || body["budget_usd"] != 12.5 {
		t.Fatalf("body: %s", g.body)
	}
}

// No budget means "keep the project's own": the field must be absent,
// not null and not zero.
func TestRetry_NoBudgetSendsNoField(t *testing.T) {
	c, got := retryStub(t, 200, `{}`)
	if err := c.Retry(context.Background(), "metro", nil); err != nil {
		t.Fatal(err)
	}
	if body := (*got)[0].body; strings.Contains(body, "budget") || !strings.Contains(body, `"slug":"metro"`) {
		t.Fatalf("body: %s", body)
	}
}

func TestRetry_ARefusalCarriesTheRunnersWords(t *testing.T) {
	c, _ := retryStub(t, 409, `{"error":"metro isn't stopped: it is researching"}`)
	err := c.Retry(context.Background(), "metro", nil)
	var refused *Refused
	if !errors.As(err, &refused) || refused.Reason != "metro isn't stopped: it is researching" {
		t.Fatalf("err = %#v", err)
	}
}

// A 409 with no words gets words about this action, not about answers.
func TestRetry_ARefusalWithoutWords(t *testing.T) {
	c, _ := retryStub(t, 409, ``)
	err := c.Retry(context.Background(), "metro", nil)
	var refused *Refused
	if !errors.As(err, &refused) || strings.Contains(err.Error(), "answers") || !strings.Contains(err.Error(), "run") {
		t.Fatalf("err = %v", err)
	}
}

func TestRetry_AnOlderRunnerIsNotARefusal(t *testing.T) {
	for _, code := range []int{404, 405} {
		c, _ := retryStub(t, code, "404 page not found\n")
		err := c.Retry(context.Background(), "metro", nil)
		var refused *Refused
		if err == nil || errors.As(err, &refused) || !strings.Contains(err.Error(), "scheff-runner 0.5.5") {
			t.Fatalf("HTTP %d: err = %v", code, err)
		}
	}
}

func TestRetry_OtherFailuresKeepTheirWords(t *testing.T) {
	c, _ := retryStub(t, 401, ``)
	if err := c.Retry(context.Background(), "metro", nil); err == nil || !strings.Contains(err.Error(), "RUNNER_ANSWER_TOKEN") {
		t.Fatalf("401: %v", err)
	}
	c, _ = retryStub(t, 500, ``)
	if err := c.Retry(context.Background(), "metro", nil); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("500: %v", err)
	}
	down := New("http://127.0.0.1:1", "answer-tok")
	if err := down.Retry(context.Background(), "metro", nil); err == nil || !strings.Contains(err.Error(), "isn't answering") {
		t.Fatalf("down: %v", err)
	}
}

// The other calls keep their own words for a 404: only Run again reads
// it as an older runner.
func TestAnswer_A404IsStillJustA404(t *testing.T) {
	c, _ := retryStub(t, 404, ``)
	if err := c.Answer(context.Background(), "metro", []string{"a"}); err == nil || strings.Contains(err.Error(), "0.5.5") || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("err = %v", err)
	}
}
