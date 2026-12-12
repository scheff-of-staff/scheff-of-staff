package reader

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const goodPath = "/go/6e45250835cc6d0d?t=AAAAAAAAAAAAAAAAAAAAAA"

func serve(t *testing.T, status int, body string, seen *[]string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = append(*seen, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL+"/", "picks-tok")
}

func TestPicks_AsksWithItsTokenAndReadsTheList(t *testing.T) {
	var seen []string
	c := serve(t, 200, `{"generated_at":"2026-11-22T07:00:00.000Z","queue":158,"unopened":150,"picks":[
		{"title":"Beta","path":"`+goodPath+`","url":"https://example.org/beta","source":"web","interest":"Security","score":9,"summary":"Why it matters.","added_at":"2026-11-22T06:30:00.000Z","new":true},
		{"title":"Plain","path":"/go/26de53f81ded2ccf","url":"https://example.org/alpha","interest":"Space","score":8}
	]}`, &seen)
	got, err := c.Picks(context.Background(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != "GET /api/v1/picks?n=3 Bearer picks-tok" {
		t.Fatalf("request = %v", seen)
	}
	if got.Queue != 158 || got.Unopened != 150 || len(got.Picks) != 2 {
		t.Fatalf("got %+v", got)
	}
	p := got.Picks[0]
	if p.Title != "Beta" || p.Path != goodPath || p.URL != "https://example.org/beta" || p.Interest != "Security" ||
		p.Score != 9 || p.Summary != "Why it matters." || !p.New {
		t.Fatalf("first = %+v", p)
	}
	// A reader without a sign-in token hands out unsigned links.
	if got.Picks[1].Path != "/go/26de53f81ded2ccf" {
		t.Fatalf("second = %+v", got.Picks[1])
	}
}

// The dashboard builds a link as <reader address> + path, so a path
// that isn't a tracked link could lead anywhere ("@evil.example/" turns
// the reader's address into a user name). Those picks are dropped.
func TestPicks_DropsAnythingThatIsNotATrackedLink(t *testing.T) {
	bad := []string{
		"@evil.example/", "//evil.example/x", "https://evil.example/", "/saved", "/go/", "/go/../saved",
		"/go/6e45250835cc6d0d/x", "/go/6E45250835CC6D0D", "/go/6e45250835cc6d0d?t=short",
		goodPath + "&next=//evil.example/", goodPath + "#x", " " + goodPath, "",
	}
	var items []string
	for _, p := range bad {
		items = append(items, `{"title":"Bad","path":"`+p+`","url":"https://example.org/x"}`)
	}
	items = append(items, `{"title":"","path":"`+goodPath+`","url":"https://example.org/untitled"}`)
	items = append(items, `{"title":"Good","path":"`+goodPath+`","url":"https://example.org/good"}`)
	c := serve(t, 200, `{"queue":20,"unopened":20,"picks":[`+strings.Join(items, ",")+`]}`, nil)
	got, err := c.Picks(context.Background(), 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Picks) != 1 || got.Picks[0].Title != "Good" {
		t.Fatalf("kept %+v", got.Picks)
	}
}

func TestPicks_AnEmptyListIsAnAnswer(t *testing.T) {
	c := serve(t, 200, `{"queue":4,"unopened":0,"picks":[]}`, nil)
	got, err := c.Picks(context.Background(), 3)
	if err != nil || got == nil || len(got.Picks) != 0 || got.Queue != 4 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestPicks_Errors(t *testing.T) {
	ctx := context.Background()
	if _, err := serve(t, 401, `{"error":"picks token required"}`, nil).Picks(ctx, 3); err == nil || !strings.Contains(err.Error(), "READER_PICKS_TOKEN") {
		t.Errorf("401: %v", err)
	}
	if _, err := serve(t, 404, `not found`, nil).Picks(ctx, 3); err == nil || !strings.Contains(err.Error(), "0.6.0") {
		t.Errorf("404 should say which reader has picks: %v", err)
	}
	if _, err := serve(t, 500, `{"error":"x"}`, nil).Picks(ctx, 3); err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("500: %v", err)
	}
	if _, err := serve(t, 200, `<html>`, nil).Picks(ctx, 3); err == nil {
		t.Error("garbage was accepted")
	}
	for _, n := range []int{0, -1, 21} {
		if _, err := serve(t, 200, `{}`, nil).Picks(ctx, n); err == nil {
			t.Errorf("n=%d was sent", n)
		}
	}
	down := New("http://127.0.0.1:1", "picks-tok")
	if _, err := down.Picks(ctx, 3); err == nil || !strings.Contains(err.Error(), "isn't answering") {
		t.Errorf("down: %v", err)
	}
}

// The dashboard waits for this on every load: a slow reader must not
// hold the page.
func TestPicks_GivesUpOnASlowReader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "picks-tok")
	c.HTTP.Timeout = 50 * time.Millisecond
	start := time.Now()
	if _, err := c.Picks(context.Background(), 3); err == nil {
		t.Fatal("no error from a reader that never answered")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("waited %s", time.Since(start))
	}
	if New("http://x", "t").HTTP.Timeout > 3*time.Second {
		t.Fatal("the default timeout is longer than a page load should wait")
	}
}
