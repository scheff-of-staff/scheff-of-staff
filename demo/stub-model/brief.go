package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// The morning brief workflow sends its inputs as labelled blocks
// ("=== CAPTURES (n) ===", "=== RECENT SAVES …", …). The demo model
// lays them out under the six required headings without judging them,
// and says so in the brief.

var (
	blockRe   = regexp.MustCompile(`(?m)^=== ([A-Z ]+?) \(.*\) ===$`)
	captureRe = regexp.MustCompile(`(?m)^--- (\S+\.md) ---$`)
	saveRe    = regexp.MustCompile(`^- rel_path=(\S*) url=(\S*) interest=(.*?) saved_at=(\S*)$`)
	projectRe = regexp.MustCompile(`^- slug=(\S+) status=(\S*) last_touched=(\S*)$`)
)

type capture struct{ file, title string }
type save struct{ relPath, url, savedAt, title string }
type momentum struct{ slug, title string }

// blocks splits the user message into its labelled blocks.
func blocks(user string) map[string]string {
	out := map[string]string{}
	idx := blockRe.FindAllStringSubmatchIndex(user, -1)
	for i, m := range idx {
		end := len(user)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		out[user[m[2]:m[3]]] = strings.TrimSpace(user[m[1]:end])
	}
	return out
}

func parseCaptures(s string) []capture {
	var out []capture
	idx := captureRe.FindAllStringSubmatchIndex(s, -1)
	for i, m := range idx {
		end := len(s)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		out = append(out, capture{file: s[m[2]:m[3]], title: captureTitle(s[m[1]:end])})
	}
	return out
}

// captureTitle is the front-matter title, or else the first body line.
func captureTitle(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	start := 0
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			l := strings.TrimSpace(lines[i])
			if l == "---" {
				start = i + 1
				break
			}
			if t, ok := strings.CutPrefix(l, "title:"); ok && strings.TrimSpace(t) != "" {
				return clip(strings.Trim(strings.TrimSpace(t), `"'`), 80)
			}
		}
	}
	for _, l := range lines[start:] {
		if l = strings.TrimSpace(strings.TrimLeft(l, "# ")); l != "" {
			return clip(l, 80)
		}
	}
	return "(empty capture)"
}

func parseSaves(s string) []save {
	var out []save
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		m := saveRe.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		sv := save{relPath: m[1], url: m[2], savedAt: m[4]}
		if i+1 < len(lines) {
			if t, ok := strings.CutPrefix(strings.TrimSpace(lines[i+1]), "title:"); ok {
				sv.title = strings.TrimSpace(t)
			}
		}
		out = append(out, sv)
	}
	return out
}

func parseMomentum(s string) []momentum {
	var out []momentum
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		m := projectRe.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		p := momentum{slug: m[1], title: m[1]}
		if i+1 < len(lines) {
			if t, ok := strings.CutPrefix(strings.TrimSpace(lines[i+1]), "title:"); ok {
				p.title = strings.TrimSpace(t)
			}
		}
		out = append(out, p)
	}
	return out
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func bullets(items []string) string {
	if len(items) == 0 {
		return "_None._"
	}
	return "- " + strings.Join(items, "\n- ")
}

func buildBrief(user string, now time.Time) string {
	b := blocks(user)
	caps := parseCaptures(b["CAPTURES"])
	saves := parseSaves(b["RECENT SAVES"])
	projects := parseMomentum(b["PROJECT MOMENTUM"])

	var today, ideas, links, active []string
	today = append(today, "_Written by the demo model: it lays out your inputs, it doesn't weigh them. Configure a real model for a real brief._")
	for _, p := range projects {
		active = append(active, p.title)
	}
	if len(active) > 0 {
		today = append(today, "Active projects: "+strings.Join(active, ", "))
	}
	for _, c := range caps {
		ideas = append(ideas, fmt.Sprintf("%s (`00_Inbox/%s`)", c.title, c.file))
	}
	for _, s := range saves[:min(3, len(saves))] {
		links = append(links, fmt.Sprintf("[%s](%s)", s.title, s.url))
	}
	var tasks []string
	if len(caps) > 0 {
		tasks = append(tasks, fmt.Sprintf("Triage the %d new capture(s) in the inbox", len(caps)))
	}

	md := strings.Join([]string{
		"## Today\n" + strings.Join(today, "\n\n"),
		"## Needs Attention\n_None._",
		"## Captured Ideas\n" + bullets(ideas),
		"## Proposed Tasks\n" + bullets(tasks),
		"## Links Worth Coffee\n" + bullets(links),
		"## Notes for Later\n_None._",
	}, "\n\n")

	focus := []map[string]any{}
	for i, c := range caps {
		if len(focus) == 5 {
			break
		}
		focus = append(focus, map[string]any{
			"title": c.title, "why": "A new capture from the last day.",
			"source_type": "capture", "source_ref": "00_Inbox/" + c.file, "score": max(3, 7-i),
		})
	}
	for i, p := range projects {
		if len(focus) == 5 {
			break
		}
		focus = append(focus, map[string]any{
			"title": p.title, "why": "Recently active project.",
			"source_type": "project", "source_ref": "04_Projects/" + p.slug + ".md", "score": max(2, 5-i),
		})
	}
	picks := []map[string]string{}
	for _, s := range saves[:min(3, len(saves))] {
		picks = append(picks, map[string]string{
			"title": s.title, "url": s.url, "why": "One of your most recent saves.",
			"saved_at": s.savedAt, "rel_path": s.relPath,
		})
	}
	line := fmt.Sprintf("%s: %d capture(s), %d recent save(s), %d active project(s), laid out by the demo model.",
		now.Format("Monday 2 January"), len(caps), len(saves), len(projects))
	return mustJSON(map[string]any{
		"today_line":     clip(line, 200),
		"brief_markdown": md,
		"focus_items":    focus,
		"reading_picks":  picks,
	})
}
