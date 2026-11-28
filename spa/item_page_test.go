package main

// /item serves two callers. The inbox and project pages load it with
// htmx into their detail modal (a fragment); the dashboard's Focus rows
// and "Read the full brief" (via /brief) link to it directly, and a
// direct visit must get a full, styled page, not the bare fragment.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newItemServer(t *testing.T) *httptest.Server {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"00_Inbox/2026-11-22-test.md":           "---\ntype: capture\nstatus: active\n---\n\n# Test <b>note</b>\n\nThis is a test message.\n",
		"05_Briefs/2026-11-22-morning-brief.md": "---\ntype: brief\n---\n\n# Morning brief\n\n## Focus\n\nDo the thing.\n",
	}
	for rel, content := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := newApp(root, "http://127.0.0.1:1", "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return srv
}

func getItem(t *testing.T, u string, htmx bool) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(buf)
		b.Write(buf[:n])
		if rerr != nil {
			break
		}
	}
	return resp, b.String()
}

const testItemPath = "00_Inbox/2026-11-22-test.md"

func TestItemHtmxGetsModalFragment(t *testing.T) {
	srv := newItemServer(t)
	resp, body := getItem(t, srv.URL+"/item?path="+url.QueryEscape(testItemPath), true)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if strings.Contains(strings.ToLower(body), "<html") || !strings.Contains(body, `class="detail-header"`) {
		t.Fatalf("htmx request should get the modal fragment, got:\n%s", body)
	}
	if !strings.Contains(body, "This is a test message.") {
		t.Fatalf("fragment lacks the note body:\n%s", body)
	}
}

func TestItemDirectVisitGetsFullPage(t *testing.T) {
	srv := newItemServer(t)
	resp, body := getItem(t, srv.URL+"/item?path="+url.QueryEscape(testItemPath), false)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	for _, want := range []string{
		"<!doctype html>",
		`href="/static/tokens.css"`,
		`<header class="site">`,
		`href="/inbox"`,
		"This is a test message.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("full page lacks %q", want)
		}
	}
	// The modal's close button calls a function only the modal pages define.
	if strings.Contains(body, "closeDetailModal") {
		t.Error("full page must not carry the modal's close button")
	}
	// The note lives in the inbox: the breadcrumb leads back there.
	if !strings.Contains(body, `<a href="/inbox">Inbox</a> /`) {
		t.Error("breadcrumb should lead back to the inbox")
	}
}

func TestItemPageEscapesTitle(t *testing.T) {
	srv := newItemServer(t)
	_, body := getItem(t, srv.URL+"/item?path="+url.QueryEscape(testItemPath), false)
	if strings.Contains(body, "<title>Test <b>note</b>") {
		t.Fatal("title rendered unescaped")
	}
}

func TestItemVaryHeader(t *testing.T) {
	srv := newItemServer(t)
	resp, _ := getItem(t, srv.URL+"/item?path="+url.QueryEscape(testItemPath), false)
	if !strings.Contains(resp.Header.Get("Vary"), "HX-Request") {
		t.Fatalf("Vary = %q; the response differs by HX-Request", resp.Header.Get("Vary"))
	}
}

func TestBriefLinkGetsFullPage(t *testing.T) {
	srv := newItemServer(t)
	// /brief redirects to /item; the browser follows it without htmx.
	resp, body := getItem(t, srv.URL+"/brief", false)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if !strings.Contains(body, "<!doctype html>") || !strings.Contains(body, "Do the thing.") {
		t.Fatalf("/brief should land on the full brief page:\n%s", body)
	}
	if !strings.Contains(body, `<a href="/">Dashboard</a> /`) {
		t.Error("a brief's breadcrumb should lead back to the dashboard")
	}
}

func TestItemMissingStill404(t *testing.T) {
	srv := newItemServer(t)
	for _, htmx := range []bool{true, false} {
		resp, _ := getItem(t, srv.URL+"/item?path="+url.QueryEscape("00_Inbox/nope.md"), htmx)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("htmx=%v: status %d", htmx, resp.StatusCode)
		}
	}
	resp, _ := getItem(t, srv.URL+"/item?path="+url.QueryEscape("../etc/passwd"), false)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("traversal: status %d", resp.StatusCode)
	}
}
