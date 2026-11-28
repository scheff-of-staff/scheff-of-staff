package vault

import (
	"os"
	"path/filepath"
	"testing"
)

const queueFixture = `---
kind: reading-item
url: "https://a.example/post"
title: "Heat pumps below −20 °C"
source: web
interest: "Cold-weather camping and gear"
score: 8
validity: 0.75
added_at: 2026-11-15T06:30:00.000Z
published_at: ""
people: ["Jane Doe"]
via: direct
---

## Heat pumps below −20 °C

A summary of the piece, in two sentences.
Second line.

- bullet one

[Read the source ↗](https://a.example/post)
`

func TestListReadingQueue(t *testing.T) {
	root := t.TempDir()
	q := filepath.Join(root, "07_Reading", "queue")
	_ = os.MkdirAll(q, 0o755)
	_ = os.WriteFile(filepath.Join(q, "x.md"), []byte(queueFixture), 0o644)
	_ = os.WriteFile(filepath.Join(q, "nourl.md"), []byte("---\nkind: reading-item\n---\n## No url\n"), 0o644)
	s := New(root)

	items, err := s.ListReadingQueue()
	if err != nil || len(items) != 1 {
		t.Fatalf("queue = %v %v", items, err)
	}
	it := items[0]
	if it.Title != "Heat pumps below −20 °C" || it.Source != "web" || it.Score != 8 || it.Validity != 0.75 ||
		it.Interest != "Cold-weather camping and gear" || len(it.People) != 1 || it.AddedAt.IsZero() {
		t.Fatalf("item = %+v", it)
	}
	if it.Summary != "A summary of the piece, in two sentences. Second line." || len(it.Bullets) != 1 {
		t.Fatalf("summary/bullets = %q %v", it.Summary, it.Bullets)
	}
}
