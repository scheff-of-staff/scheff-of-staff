package vault

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The Projects page orders by what moved last and shows how many
// captures are still open on each project. Both come from the vault:
// the project note's own change time, and its linked captures.

func writeAged(t *testing.T, root, rel, content string, age time.Duration) time.Time {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age).Truncate(time.Second)
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
	return at
}

func TestListProjects_CarriesTheNotesChangeTime(t *testing.T) {
	root := t.TempDir()
	want := writeAged(t, root, "04_Projects/alpha.md", "---\ntype: project\nstatus: active\n---\n\n# Alpha\n", 72*time.Hour)
	ps, err := New(root).ListProjects()
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 1 || !ps[0].ModTime.Equal(want) {
		t.Fatalf("ModTime = %v, want %v (%+v)", ps[0].ModTime, want, ps)
	}
}

func TestCapturesPerProject_CountsOpenAndFindsTheNewest(t *testing.T) {
	root := t.TempDir()
	capture := func(extra string) string {
		return "---\ntype: capture\ncategory: task\n" + extra + "---\n\n# A capture\n"
	}
	writeAged(t, root, "00_Inbox/a.md", capture("status: open\nproject_resolved: alpha\n"), 5*time.Hour)
	writeAged(t, root, "00_Inbox/b.md", capture("project_resolved: alpha\n"), 9*time.Hour) // no status = open
	newest := writeAged(t, root, "00_Inbox/c.md", capture("status: done\nproject_resolved: alpha\n"), time.Hour)
	writeAged(t, root, "00_Inbox/d.md", capture("status: deferred\nproject_resolved: alpha\n"), 2*time.Hour)
	onlyDone := writeAged(t, root, "00_Inbox/e.md", capture("status: done\nproject_resolved: bravo\n"), 3*time.Hour)
	writeAged(t, root, "00_Inbox/f.md", capture("status: open\n"), time.Minute)                         // not linked
	writeAged(t, root, "00_Inbox/g.md", capture("status: open\nproject_resolved: null\n"), time.Minute) // not linked

	got, err := New(root).CapturesPerProject()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want alpha and bravo only, got %+v", got)
	}
	if a := got["alpha"]; a.Open != 2 || !a.Latest.Equal(newest) {
		t.Errorf("alpha = %+v, want 2 open and latest %v", a, newest)
	}
	if b := got["bravo"]; b.Open != 0 || !b.Latest.Equal(onlyDone) {
		t.Errorf("bravo = %+v, want 0 open and latest %v", b, onlyDone)
	}
}

func TestCapturesPerProject_NoInboxIsNoCaptures(t *testing.T) {
	got, err := New(t.TempDir()).CapturesPerProject()
	if err != nil || len(got) != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}
