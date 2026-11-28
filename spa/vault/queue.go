package vault

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// QueueItem is one file in 07_Reading/queue/ (the to-read queue) or
// 07_Reading/archive/. See docs/reading.md: one file per item, and the
// folder is the state.
type QueueItem struct {
	RelPath     string
	Title       string
	URL         string
	Source      string // web | rss | newsletter | capture | brief | research
	Interest    string
	Score       int
	Validity    float64
	AddedAt     time.Time
	PublishedAt string
	People      []string
	Via         string
	Summary     string
	Bullets     []string
	// Archive only.
	ArchivedAt    time.Time
	ArchiveReason string
}

// ListReadingQueue returns the to-read queue, newest first.
func (s *Scanner) ListReadingQueue() ([]QueueItem, error) {
	return s.listQueueDir("queue")
}

func (s *Scanner) listQueueDir(sub string) ([]QueueItem, error) {
	dir := filepath.Join(s.Root, "07_Reading", sub)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []QueueItem
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		rel := "07_Reading/" + sub + "/" + e.Name()
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		it, ok := parseQueueItem(rel, string(raw))
		if !ok {
			continue
		}
		if it.AddedAt.IsZero() {
			if info, err := e.Info(); err == nil {
				it.AddedAt = info.ModTime()
			}
		}
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].AddedAt.Equal(out[j].AddedAt) {
			return out[i].AddedAt.After(out[j].AddedAt)
		}
		return out[i].Score > out[j].Score
	})
	return out, nil
}

// parseQueueItem reads the front matter + body the reading_gather
// workflow writes. Items without a URL are skipped.
func parseQueueItem(rel, raw string) (QueueItem, bool) {
	it := QueueItem{RelPath: rel}
	fmMatch := reFrontMatter.FindStringSubmatch(raw)
	body := raw
	if fmMatch != nil {
		fm := parseYAMLKV(fmMatch[1])
		uq := func(k string) string { return strings.Trim(fm[k], `"'`) }
		it.URL = uq("url")
		it.Title = uq("title")
		it.Source = uq("source")
		it.Interest = uq("interest")
		it.Score = atoi(fm["score"])
		it.Validity, _ = strconv.ParseFloat(strings.TrimSpace(fm["validity"]), 64)
		it.PublishedAt = uq("published_at")
		it.Via = uq("via")
		it.People = parseYAMLList(fm["people"])
		it.ArchiveReason = uq("archive_reason")
		if t, err := time.Parse(time.RFC3339, uq("added_at")); err == nil {
			it.AddedAt = t
		}
		if t, err := time.Parse(time.RFC3339, uq("archived_at")); err == nil {
			it.ArchivedAt = t
		}
		body = raw[len(fmMatch[0]):]
	}
	if it.URL == "" {
		return it, false
	}
	// Body: "## Title", optional summary paragraph(s), optional "- "
	// bullets, then "[Read the source ↗](url)".
	var summary []string
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == "", strings.HasPrefix(t, "[Read the source"):
		case strings.HasPrefix(t, "## "):
			if it.Title == "" {
				it.Title = strings.TrimSpace(t[3:])
			}
		case strings.HasPrefix(t, "- "):
			it.Bullets = append(it.Bullets, strings.TrimSpace(t[2:]))
		default:
			summary = append(summary, t)
		}
	}
	it.Summary = strings.Join(summary, " ")
	if it.Title == "" {
		it.Title = it.URL
	}
	return it, true
}
