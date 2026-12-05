package vault

import (
	"os"
	"path/filepath"
	"testing"
)

func TestItemByRelPath(t *testing.T) {
	root := t.TempDir()
	rel := "00_Inbox/2026-11-30-one.md"
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("---\nstatus: done\n---\n\n# One thing\n\nFirst line of the body.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(root)

	it, err := s.ItemByRelPath(rel)
	if err != nil {
		t.Fatal(err)
	}
	if it.RelPath != rel || it.Title != "One thing" || it.Excerpt != "First line of the body." {
		t.Errorf("got %+v", it)
	}
	if CaptureStatus(it.FrontMatter) != "done" || it.ModTime.IsZero() {
		t.Errorf("front matter or mtime missing: %+v", it)
	}

	for _, bad := range []string{"../etc/passwd.md", "/abs.md", "00_Inbox/missing.md", "_templates/x.md", "00_Inbox/x.txt"} {
		if _, err := s.ItemByRelPath(bad); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}
