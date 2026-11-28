package main

// P2d: the writing surface lives in scheff-writer. The dashboard links
// to it, redirects old /article bookmarks, keeps the project status
// picker (status is the orchestrator's), and no longer edits bodies,
// chat, sources or attachments itself.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const testWriterURL = "https://writer.example:8445"

const projectFixture = "---\ntype: project\ntitle: My Piece\nstatus: active\n---\n\n" +
	"The body paragraph.\n\n![](attachments/2026-01-02-030405-0123abcd.png)\n\n## Log\n\n- 2026-01-02 a capture\n"

// pngBytes is a minimal PNG signature plus padding.
var pngBytes = append([]byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, make([]byte, 32)...)

type n8nRecorder struct {
	mu    sync.Mutex
	calls []map[string]any
	paths []string
}

func (n *n8nRecorder) handler(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	n.mu.Lock()
	n.calls = append(n.calls, body)
	n.paths = append(n.paths, r.URL.Path)
	n.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"ok":true}`)
}

func (n *n8nRecorder) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.calls)
}

// newHandoffServer builds the dashboard over a temp vault with one
// project and one attachment, and a recording fake n8n.
func newHandoffServer(t *testing.T, writer string) (*httptest.Server, *n8nRecorder) {
	t.Helper()
	root := t.TempDir()
	proj := filepath.Join(root, "04_Projects")
	if err := os.MkdirAll(filepath.Join(proj, "my-piece", "attachments"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "my-piece.md"), []byte(projectFixture), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "my-piece", "attachments", "2026-01-02-030405-0123abcd.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	rec := &n8nRecorder{}
	n8n := httptest.NewServer(http.HandlerFunc(rec.handler))
	t.Cleanup(n8n.Close)

	prev := writerURL
	writerURL = writer
	t.Cleanup(func() { writerURL = prev })

	a := newApp(root, n8n.URL, "", "", "", "", "project-update-tok", "", "",
		"http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return srv, rec
}

func noRedirect() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func getBody(t *testing.T, c *http.Client, u string) (*http.Response, string) {
	t.Helper()
	resp, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestArticleRedirectsToWriter(t *testing.T) {
	for _, base := range []string{testWriterURL, testWriterURL + "/"} {
		srv, _ := newHandoffServer(t, base)
		resp, _ := getBody(t, noRedirect(), srv.URL+"/article?slug=my-piece")
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("base %q: status %d", base, resp.StatusCode)
		}
		if loc := resp.Header.Get("Location"); loc != testWriterURL+"/article?slug=my-piece" {
			t.Fatalf("base %q: Location = %q", base, loc)
		}
	}
}

func TestArticleRejectsBadSlug(t *testing.T) {
	srv, _ := newHandoffServer(t, testWriterURL)
	for _, s := range []string{"../etc", "Bad_Slug", "", "a%0d%0aSet-Cookie:x=1"} {
		resp, _ := getBody(t, noRedirect(), srv.URL+"/article?slug="+s)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("slug %q: status %d", s, resp.StatusCode)
		}
	}
}

func TestArticleWithoutWriterURL(t *testing.T) {
	srv, _ := newHandoffServer(t, "")
	resp, body := getBody(t, noRedirect(), srv.URL+"/article?slug=my-piece")
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, "SCHEFF_WRITER_URL") {
		t.Fatalf("status %d body %q", resp.StatusCode, body)
	}
}

func TestProjectPageHandsOffToWriter(t *testing.T) {
	srv, _ := newHandoffServer(t, testWriterURL)
	resp, body := getBody(t, http.DefaultClient, srv.URL+"/project?slug=my-piece")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if !strings.Contains(body, `href="`+testWriterURL+`/article?slug=my-piece"`) {
		t.Error("no link to the writer")
	}
	if !strings.Contains(body, "The body paragraph.") {
		t.Error("rendered body missing")
	}
	if !strings.Contains(body, `hx-post="/api/update-project"`) || !strings.Contains(body, `name="status"`) {
		t.Error("status picker missing")
	}
	if strings.Contains(body, `name="body"`) || strings.Contains(body, "/api/preview") {
		t.Error("inline body editor still present")
	}
	if !strings.Contains(body, "/api/attachment?") {
		t.Error("body images no longer routed through /api/attachment")
	}
}

func TestProjectPageWithoutWriterURL(t *testing.T) {
	srv, _ := newHandoffServer(t, "")
	_, body := getBody(t, http.DefaultClient, srv.URL+"/project?slug=my-piece")
	if strings.Contains(body, "/article?slug=") {
		t.Fatal("writer link shown without SCHEFF_WRITER_URL")
	}
}

func TestEditorRoutesRemoved(t *testing.T) {
	srv, rec := newHandoffServer(t, testWriterURL)
	posts := []string{"/api/transform-article", "/api/article-chat", "/api/article-chat-reset",
		"/api/add-source", "/api/remove-source", "/api/upload-attachment", "/api/preview"}
	for _, p := range posts {
		resp, err := http.PostForm(srv.URL+p, url.Values{"slug": {"my-piece"}, "message": {"hi"}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: status %d", p, resp.StatusCode)
		}
	}
	for _, p := range []string{"/api/list-revisions?slug=my-piece", "/api/load-revision?slug=my-piece&name=x"} {
		resp, _ := getBody(t, http.DefaultClient, srv.URL+p)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: status %d", p, resp.StatusCode)
		}
	}
	if rec.count() != 0 {
		t.Fatal("a removed route reached n8n")
	}
}

func TestUpdateProjectIsStatusOnly(t *testing.T) {
	srv, rec := newHandoffServer(t, testWriterURL)
	resp, err := http.PostForm(srv.URL+"/api/update-project", url.Values{"slug": {"my-piece"}, "status": {"paused"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if rec.count() != 1 {
		t.Fatalf("n8n calls = %d", rec.count())
	}
	call := rec.calls[0]
	if rec.paths[0] != "/webhook/project-update" || call["status"] != "paused" || call["slug"] != "my-piece" {
		t.Fatalf("forwarded %s %v", rec.paths[0], call)
	}
	if _, has := call["body"]; has {
		t.Fatal("body forwarded")
	}

	resp, body := postForm(t, srv.URL+"/api/update-project", url.Values{"slug": {"my-piece"}, "body": {"new text"}})
	if !strings.Contains(body, "writer") || rec.count() != 1 {
		t.Fatalf("body edit: %d %q (n8n calls %d)", resp.StatusCode, body, rec.count())
	}
}

func postForm(t *testing.T, u string, v url.Values) (*http.Response, string) {
	t.Helper()
	resp, err := http.PostForm(u, v)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestAttachmentStillServed(t *testing.T) {
	srv, _ := newHandoffServer(t, testWriterURL)
	resp, body := getBody(t, http.DefaultClient, srv.URL+"/api/attachment?slug=my-piece&name=2026-01-02-030405-0123abcd.png")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || body != string(pngBytes) {
		t.Fatalf("status %d type %q len %d", resp.StatusCode, resp.Header.Get("Content-Type"), len(body))
	}
}
