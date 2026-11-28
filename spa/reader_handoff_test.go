package main

// P3d: the reading list lives in scheff-reader. The dashboard redirects
// /reading there, no longer triages or edits interests itself, and
// keeps only read-only glimpses (the inbox teaser, the home page's
// saved card, the "already saved" marks on brief links).

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testReaderURL = "https://reader.example:8446"

func newReaderHandoffServer(t *testing.T, reader string) (*httptest.Server, *n8nRecorder) {
	t.Helper()
	root := t.TempDir()
	added := time.Now().UTC().Add(-time.Hour).Format("2006-01-02T15:04:05.000Z")
	files := map[string]string{
		"07_Reading/queue/2026-11-22-fresh.md": "---\nkind: reading-item\nurl: \"https://example.org/fresh\"\ntitle: \"Fresh item\"\nsource: web\nadded_at: " + added + "\n---\n\n## Fresh item\n",
		"07_Reading/saved/2026-11-20-kept.md":  "---\nsaved_at: 2026-11-20T10:00:00.000Z\nurl: \"https://example.org/kept\"\nkind: reading-saved\n---\n\n## Kept item\n\n[Read the source ↗](https://example.org/kept)\n",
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
	rec := &n8nRecorder{}
	n8n := httptest.NewServer(http.HandlerFunc(rec.handler))
	t.Cleanup(n8n.Close)

	prev := readerURL
	readerURL = reader
	t.Cleanup(func() { readerURL = prev })

	a := newApp(root, n8n.URL, "", "", "", "", "", "", "", "http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return srv, rec
}

func TestReadingRedirectsToReader(t *testing.T) {
	for _, base := range []string{testReaderURL, testReaderURL + "/"} {
		srv, _ := newReaderHandoffServer(t, base)
		for path, want := range map[string]string{"/reading": testReaderURL + "/", "/reading/saved": testReaderURL + "/saved"} {
			resp, _ := getBody(t, noRedirect(), srv.URL+path)
			if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != want {
				t.Errorf("base %q %s: %d → %q", base, path, resp.StatusCode, resp.Header.Get("Location"))
			}
		}
	}
}

func TestReadingWithoutReaderURL(t *testing.T) {
	srv, _ := newReaderHandoffServer(t, "")
	resp, body := getBody(t, noRedirect(), srv.URL+"/reading")
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, "SCHEFF_READER_URL") {
		t.Fatalf("status %d body %q", resp.StatusCode, body)
	}
}

func TestReadingRoutesRemoved(t *testing.T) {
	srv, rec := newReaderHandoffServer(t, testReaderURL)
	for _, p := range []string{"/api/reading-triage", "/api/reading-item", "/api/reading-interests-add", "/api/reading-interests-remove", "/api/reading-untriage"} {
		resp, err := http.PostForm(srv.URL+p, url.Values{"item_path": {"07_Reading/queue/2026-11-22-fresh.md"}, "action": {"save"}, "topic": {"x"}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: %d", p, resp.StatusCode)
		}
	}
	if rec.count() != 0 {
		t.Fatal("a removed reading route reached n8n")
	}
}

func TestReadingGlimpsesStay(t *testing.T) {
	srv, _ := newReaderHandoffServer(t, testReaderURL)
	_, inbox := getBody(t, http.DefaultClient, srv.URL+"/inbox")
	if !strings.Contains(inbox, `class="reading-teaser"`) || !strings.Contains(inbox, "<strong>1</strong> new today") {
		t.Error("inbox reading teaser missing or wrong")
	}
	if strings.Contains(inbox, "/api/reading-triage") {
		t.Error("inbox still carries the legacy digest triage form")
	}
	_, home := getBody(t, http.DefaultClient, srv.URL+"/")
	if !strings.Contains(home, "Kept item") {
		t.Error("home page saved card missing")
	}
}
