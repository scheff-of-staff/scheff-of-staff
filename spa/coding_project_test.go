package main

// C2, first change (docs/coding-agent.md, "The coding page"): a coding
// project is not a piece of writing. Its request is the record of what
// ran, and its slug names the agent's branch (coder/<slug>) and its run,
// so the project page offers neither "Edit in writer" nor "Rename slug"
// for kind: coding, and the rename endpoint refuses one outright.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const codingFixture = "---\ntype: project\nkind: coding\ncoding_status: review\ntitle: \"Reader: Undo on a collapsed card\"\n" +
	"status: active\nrepo: scheff-of-staff/scheff-reader\nbase: main\nbranch: coder/reader-undo\n---\n\n" +
	"# Reader: Undo on a collapsed card\n\n## Request\n\nAdd an Undo affordance after a card is collapsed.\n\n## Log\n\n- 2026-12-07T10:00:00Z — coder: proposed · form\n"

// withCodingProject builds the dashboard (as newHandoffServer does, plus
// a rename token) over a vault holding an ordinary project, "my-piece",
// and a coding project, "reader-undo". It returns the base URL, the vault
// root and the recording fake n8n.
func withCodingProject(t *testing.T, writer string) (string, string, *n8nRecorder) {
	t.Helper()
	root := t.TempDir()
	proj := filepath.Join(root, "04_Projects")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"my-piece.md": projectFixture, "reader-undo.md": codingFixture} {
		if err := os.WriteFile(filepath.Join(proj, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rec := &n8nRecorder{}
	n8n := httptest.NewServer(http.HandlerFunc(rec.handler))
	t.Cleanup(n8n.Close)
	prev := writerURL
	writerURL = writer
	t.Cleanup(func() { writerURL = prev })
	a := newApp(root, n8n.URL, "", "", "", "", "project-update-tok", "project-rename-tok", "",
		"http://127.0.0.1:1", "", "openai-embed", "http://127.0.0.1:1")
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	return srv.URL, root, rec
}

func TestCodingProjectPageHasNoWriterOrRename(t *testing.T) {
	base, _, _ := withCodingProject(t, testWriterURL)
	resp, body := getBody(t, http.DefaultClient, base+"/project?slug=reader-undo")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if !strings.Contains(body, "Add an Undo affordance") {
		t.Error("the request is no longer shown")
	}
	if strings.Contains(body, "/article?slug=reader-undo") {
		t.Error("a coding project links to the writer")
	}
	if strings.Contains(body, "/api/rename-project") {
		t.Error("a coding project offers Rename slug")
	}
	if !strings.Contains(body, "coding task") {
		t.Error("the page doesn't say why the controls are missing")
	}
}

func TestOrdinaryProjectKeepsWriterAndRename(t *testing.T) {
	base, _, _ := withCodingProject(t, testWriterURL)
	_, body := getBody(t, http.DefaultClient, base+"/project?slug=my-piece")
	if !strings.Contains(body, `href="`+testWriterURL+`/article?slug=my-piece"`) {
		t.Error("an ordinary project lost its writer link")
	}
	if !strings.Contains(body, `hx-post="/api/rename-project"`) {
		t.Error("an ordinary project lost Rename slug")
	}
}

func TestRenameRefusesACodingProject(t *testing.T) {
	base, root, rec := withCodingProject(t, testWriterURL)
	_, body := postForm(t, base+"/api/rename-project", url.Values{"old_slug": {"reader-undo"}, "new_slug": {"reader-undo-2"}})
	if rec.count() != 0 {
		t.Fatal("the rename of a coding project reached n8n")
	}
	if !strings.Contains(body, "coding task") {
		t.Errorf("no reason given: %q", body)
	}
	if _, err := os.Stat(filepath.Join(root, "04_Projects", "reader-undo.md")); err != nil {
		t.Fatal("the coding project file moved")
	}
}

func TestRenameStillForwardsAnOrdinaryProject(t *testing.T) {
	base, _, rec := withCodingProject(t, testWriterURL)
	postForm(t, base+"/api/rename-project", url.Values{"old_slug": {"my-piece"}, "new_slug": {"my-piece-2"}})
	if rec.count() != 1 || rec.paths[0] != "/webhook/project-rename" {
		t.Fatalf("n8n calls %d %v", rec.count(), rec.paths)
	}
}
