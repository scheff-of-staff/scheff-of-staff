package vault

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A coding project's state and turn, for the dashboard's "your turn"
// notice (docs/coding-agent.md, "The coding page"), read from the vault
// so the dashboard never waits on the coding service.
func TestListProjects_CodingStateAndTurn(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "04_Projects")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"hub-tidy.md": "---\ntype: project\nkind: coding\ncoding_status: review\nstatus: active\ncreated: 2026-12-07T11:00:00Z\n" +
			"your_turn_since: 2026-12-07T12:30:00Z\n---\n\n# Hub: tidy\n",
		"reader-undo.md": "---\ntype: project\nkind: coding\ncoding_status: proposed\nstatus: active\ncreated: 2026-12-08T09:00:00Z\n---\n\n# Reader: Undo\n",
		"my-piece.md":    "---\ntype: project\nstatus: active\n---\n\n# My piece\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ps, err := New(root).ListProjects()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ProjectMeta{}
	for _, p := range ps {
		got[p.Slug] = p
	}
	if p := got["hub-tidy"]; p.CodingStatus != "review" || p.YourTurnSince != "2026-12-07T12:30:00Z" || p.Created != "2026-12-07T11:00:00Z" {
		t.Errorf("hub-tidy = %+v", p)
	}
	if p := got["reader-undo"]; p.CodingStatus != "proposed" || p.YourTurnSince != "" || p.Created != "2026-12-08T09:00:00Z" {
		t.Errorf("reader-undo = %+v", p)
	}
	if p := got["my-piece"]; p.CodingStatus != "" {
		t.Errorf("an ordinary project has a coding state: %+v", p)
	}
}

func TestFMTime_AcceptsAStringOrATime(t *testing.T) {
	at := time.Date(2026, 12, 7, 12, 30, 0, 0, time.UTC)
	for _, v := range []any{"2026-12-07T12:30:00Z", at} {
		if got := fmTime(map[string]any{"k": v}, "k"); got != "2026-12-07T12:30:00Z" {
			t.Errorf("fmTime(%T) = %q", v, got)
		}
	}
	if got := fmTime(map[string]any{"k": 42}, "k"); got != "" {
		t.Errorf("a number = %q", got)
	}
}

func TestCodingWaitsOnTheOperator(t *testing.T) {
	for s, want := range map[string]bool{"proposed": true, "review": true, "awaiting-input": true, "blocked": true, "failed": true,
		"approved": false, "preparing": false, "working": false, "pushing": false, "done": false, "": false} {
		if got := CodingWaitsOnOperator(s); got != want {
			t.Errorf("%q = %v", s, got)
		}
	}
}
