package vault

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ReadingItem is one matched article inside a digest. URL is the
// stable identity — the triage workflow uses it to add/remove entries
// in the saved / discarded lists.
type ReadingItem struct {
	Title    string
	URL      string
	Interest string
	Score    int
	Bullets  []string
	Source   string // feed URL

	// State carried in the digest's front matter:
	//   saved: [url, url, ...]
	//   discarded: [url, url, ...]
	Saved     bool
	Discarded bool
}

// parseReadingItem turns one `## Title\n...` block into a ReadingItem.
// Returns false when the block is a non-item section (e.g. `## Feed errors`).
func parseReadingItem(sec string) (ReadingItem, bool) {
	item := ReadingItem{}
	lines := strings.Split(sec, "\n")
	if len(lines) == 0 {
		return item, false
	}
	item.Title = strings.TrimSpace(lines[0])
	// Non-item sections we skip:
	lower := strings.ToLower(item.Title)
	if strings.HasPrefix(lower, "feed errors") {
		return item, false
	}

	for _, ln := range lines[1:] {
		trim := strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(trim, "*Interest:*"):
			// Format: *Interest:* Foo  ·  *Relevance:* 8/10
			rest := strings.TrimPrefix(trim, "*Interest:*")
			parts := strings.SplitN(rest, "·", 2)
			item.Interest = strings.TrimSpace(parts[0])
			if len(parts) == 2 {
				rel := strings.TrimSpace(parts[1])
				rel = strings.TrimPrefix(rel, "*Relevance:*")
				rel = strings.TrimSpace(rel)
				if slash := strings.Index(rel, "/"); slash > 0 {
					rel = rel[:slash]
				}
				item.Score = atoi(strings.TrimSpace(rel))
			}
		case strings.HasPrefix(trim, "- "):
			item.Bullets = append(item.Bullets, strings.TrimSpace(strings.TrimPrefix(trim, "- ")))
		case strings.HasPrefix(trim, "[Read the source"):
			if m := reReadLink.FindStringSubmatch(trim); m != nil {
				item.URL = m[1]
				if len(m) > 2 && m[2] != "" {
					item.Source = m[2]
				}
			}
		}
	}
	if item.URL == "" {
		// No URL means the LLM-emitted section is malformed — skip
		// rather than render a Read button that goes nowhere.
		return item, false
	}
	return item, true
}

// ─── YAML-lite helpers ────────────────────────────────────────────────
// The digest's front matter is machine-generated with a fixed shape,
// so we don't need a full YAML parser. Just handle scalar `k: v` and
// bracketed lists `saved: [url, url]` / block lists (`saved:\n  - url`).

func parseYAMLKV(fm string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(fm, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		colon := strings.Index(line, ":")
		if colon <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		val := strings.TrimSpace(line[colon+1:])
		out[key] = val
	}
	return out
}

// parseYAMLList accepts `[a, b, c]` or `- a\n- b\n- c` (post-strip)
// forms. Empty / missing → nil.
func parseYAMLList(v string) []string {
	v = strings.TrimSpace(v)
	if v == "" || v == "[]" {
		return nil
	}
	// Bracketed inline: [a, b, c]
	if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
		inner := strings.TrimSuffix(strings.TrimPrefix(v, "["), "]")
		parts := strings.Split(inner, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			p = strings.Trim(p, `"'`)
			if p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	// Block form is rare (we don't emit it) but if we ever hand-edit
	// the front matter it'd be nice not to lose entries.
	var out []string
	for _, line := range strings.Split(v, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "-") {
			out = append(out, strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "-")), `"'`))
		}
	}
	return out
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// Front matter: `---\n...\n---` at the very top of the file.
var reFrontMatter = regexp.MustCompile(`(?s)\A---\n(.*?)\n---\n?`)

// Split on H2 boundaries. Capture the heading in the section that
// follows by keeping the title on the first line of each split.
var reH2Split = regexp.MustCompile(`(?m)^## `)

// [Read the source ↗](URL)  ·  <sub>SOURCE</sub>
var reReadLink = regexp.MustCompile(`\[Read the source[^\]]*\]\(([^)]+)\)(?:\s*·\s*<sub>([^<]+)</sub>)?`)

// SavedReadingItem is one entry in the 07_Reading/saved/ bucket. The
// workflow creates these when the operator hits "Save later" on a
// digest item; they persist across daily digests so a weekly review
// pass has one-item-per-file granularity.
//
// Provenance sources today:
//   - digest — front matter has source_digest set; created by
//     reading_triage from a matched digest item.
//   - capture — source="capture"; created by capture.json's link
//     auto-route.
//   - newsletter — source="newsletter"; created by scheff-reader from newsletters (reading_email.json until P4d)
//     when the LLM extracts links from a forwarded newsletter. Carries
//     SenderLabel + Reason for the /reading/saved card.
type SavedReadingItem struct {
	RelPath      string
	Title        string
	URL          string
	Interest     string
	Score        int
	SavedAt      time.Time
	SourceDigest string
	Bullets      []string

	// Source is the raw `source:` front-matter value; the card renders
	// a badge for non-digest origins so a Reading Saved sweep tells the
	// operator at a glance where each row came from.
	Source string

	// SenderLabel is the display-friendly name parsed from a
	// newsletter's From header ("TLDR" from "TLDR <dan@tldr.tech>").
	// Empty for non-newsletter rows.
	SenderLabel string

	// Reason is the LLM's one-sentence rationale for picking a link out
	// of a newsletter (or empty otherwise). Rendered as a subline on
	// the card to help the operator decide read/discard without opening
	// the URL first.
	Reason string
}

// ListSavedReading walks 07_Reading/saved/ and returns every saved
// item, sorted by SavedAt descending (newest first). Empty result
// when the directory doesn't exist yet (nothing has been saved).
func (s *Scanner) ListSavedReading() ([]SavedReadingItem, error) {
	dir := filepath.Join(s.Root, "07_Reading", "saved")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]SavedReadingItem, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		rel := "07_Reading/saved/" + e.Name()
		item, ok := s.readSavedReadingItem(rel)
		if !ok {
			continue
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SavedAt.After(out[j].SavedAt) })
	return out, nil
}

func (s *Scanner) readSavedReadingItem(relPath string) (SavedReadingItem, bool) {
	abs, err := s.safeJoin(relPath)
	if err != nil {
		return SavedReadingItem{}, false
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return SavedReadingItem{}, false
	}
	item := SavedReadingItem{RelPath: relPath}

	// Fallback mtime for SavedAt.
	if info, err := os.Stat(abs); err == nil {
		item.SavedAt = info.ModTime()
	}

	body := string(raw)
	if fmMatch := reFrontMatter.FindStringSubmatch(body); fmMatch != nil {
		fm := parseYAMLKV(fmMatch[1])
		if v := fm["url"]; v != "" {
			item.URL = strings.Trim(v, `"'`)
		}
		if v := fm["interest"]; v != "" {
			item.Interest = strings.Trim(v, `"'`)
		}
		item.Score = atoi(fm["score"])
		item.SourceDigest = strings.Trim(fm["source_digest"], `"'`)
		item.Source = strings.Trim(fm["source"], `"'`)
		item.Reason = strings.Trim(fm["reason"], `"'`)
		item.SenderLabel = senderDisplayName(strings.Trim(fm["source_email_from"], `"'`))
		if v := fm["saved_at"]; v != "" {
			if t, err := time.Parse(time.RFC3339, strings.Trim(v, `"'`)); err == nil {
				item.SavedAt = t
			}
		}
		body = body[len(fmMatch[0]):]
	}

	// The saved file mirrors the "## Title\n\n*Interest:* ... — [Read
	// the source ↗](URL)" structure from the digest, so we can reuse
	// parseReadingItem here (title from the H2, bullets, URL).
	// Sections split on `## `, but the file has only one item, so
	// there's a single entry.
	sections := reH2Split.Split(body, -1)
	if len(sections) > 1 {
		// First split is the empty prefix before the H2; the H2 body
		// is at index 1.
		parsed, ok := parseReadingItem(strings.TrimSpace(sections[1]))
		if ok {
			item.Title = parsed.Title
			item.Bullets = parsed.Bullets
			if item.URL == "" {
				item.URL = parsed.URL
			}
			if item.Interest == "" {
				item.Interest = parsed.Interest
			}
			if item.Score == 0 {
				item.Score = parsed.Score
			}
		}
	}
	if item.URL == "" {
		return item, false
	}
	return item, true
}

var reBulletLine = regexp.MustCompile(`^\s*[-*]\s+(.+?)\s*$`)

// senderDisplayName pulls the display half out of an RFC-2822-style
// From header ("TLDR <dan@tldr.tech>" → "TLDR"). Falls back to the
// email local-part when no display name is set ("<dan@tldr.tech>"
// → "dan@tldr.tech"), and to the raw string if neither shape matches.
// Empty in → empty out.
func senderDisplayName(from string) string {
	s := strings.TrimSpace(from)
	if s == "" {
		return ""
	}
	if i := strings.Index(s, "<"); i > 0 {
		name := strings.TrimSpace(s[:i])
		name = strings.Trim(name, `"'`)
		if name != "" {
			return name
		}
	}
	if i := strings.Index(s, "<"); i >= 0 {
		if j := strings.Index(s[i:], ">"); j > 0 {
			return strings.TrimSpace(s[i+1 : i+j])
		}
	}
	return s
}

// SavedReadingURLs returns the set of URLs currently living in
// 07_Reading/saved/, keyed for O(1) lookup. Used by the Today-page
// brief renderer to decorate anchors whose href already sits in the
// bucket with a "Saved" pill — the operator sees at a glance which
// brief links have already been persisted and which are ephemeral.
//
// Cheap enough to call on every page render: front matter is read
// once per file (first 2KB), no LLM or network. Order of the returned
// set is unspecified.
func (s *Scanner) SavedReadingURLs() map[string]bool {
	dir := filepath.Join(s.Root, "07_Reading", "saved")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return map[string]bool{}
	}
	out := make(map[string]bool, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		abs := filepath.Join(dir, e.Name())
		raw, err := os.ReadFile(abs)
		if err != nil {
			continue
		}
		head := raw
		if len(head) > 2048 {
			head = head[:2048]
		}
		if fmMatch := reFrontMatter.FindStringSubmatch(string(head)); fmMatch != nil {
			fm := parseYAMLKV(fmMatch[1])
			if v := strings.Trim(fm["url"], `"'`); v != "" {
				out[v] = true
			}
		}
	}
	return out
}
