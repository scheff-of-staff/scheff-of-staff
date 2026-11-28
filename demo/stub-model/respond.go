package main

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

// A route answers one kind of request, recognised by a phrase from
// its system prompt. The phrases come from the callers' prompts (the
// n8n workflows and scheff-writer); if a prompt is reworded, its
// requests fall through to the generic answer, which still works,
// only less convincingly.
type route struct {
	marker string
	answer func(user string, now time.Time) string
}

var routes = []route{
	{"You classify short capture notes", func(u string, _ time.Time) string { return classify(u) }},
	{"You analyze a short capture note", func(u string, _ time.Time) string { return inferProject(u) }},
	{"chief of staff producing", buildBrief},
	{"You are a polishing assistant", func(u string, _ time.Time) string { return polish(u) }},
	{"article-development thinking partner", func(u string, _ time.Time) string { return chatReply(u) }},
	{"You extract the stories from ONE newsletter issue", func(u string, _ time.Time) string { return newsletterStories(u) }},
	{"You extract structured data from a PDF", func(u string, _ time.Time) string { return extract(u) }},
	{"You extract structured metadata from a web page", func(u string, _ time.Time) string { return extract(u) }},
}

// respond picks the canned answer for a chat request. It never calls
// out: everything comes from the request itself.
func respond(req chatRequest, now time.Time) string {
	var system strings.Builder
	user := ""
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			system.WriteString(m.text())
			system.WriteString("\n")
		case "user":
			user = m.text() // the last user message is the one to answer
		}
	}
	sys := system.String()
	for _, r := range routes {
		if strings.Contains(sys, r.marker) {
			return r.answer(user, now)
		}
	}
	if req.ResponseFormat != nil && req.ResponseFormat.Type == "json_object" {
		return mustJSON(map[string]string{"note": "demo model: there is no canned answer for this request"})
	}
	return "[demo model] There is no canned answer for this request. With a real model configured, the answer would appear here."
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

var (
	urlRe       = regexp.MustCompile(`https?://\S+`)
	nextLabelRe = regexp.MustCompile(`\n\n[A-Z][A-Za-z ]+:`)
)

var taskStarts = []string{"buy ", "call ", "fix ", "email ", "book ", "renew ", "order ", "pay ", "schedule ", "todo", "to do"}

// classify sorts a capture the way the real classifier is asked to:
// one word out of task, idea, link, note, reminder.
func classify(text string) string {
	t := strings.ToLower(strings.TrimSpace(text))
	switch {
	case urlRe.MatchString(t):
		return "link"
	case strings.HasPrefix(t, "remind") || strings.Contains(t, "remind me"):
		return "reminder"
	case strings.HasPrefix(t, "idea") || strings.Contains(t, "what if"):
		return "idea"
	case strings.Contains(t, "need to") || strings.Contains(t, "have to"):
		return "task"
	}
	for _, p := range taskStarts {
		if strings.HasPrefix(t, p) {
			return "task"
		}
	}
	return "note"
}

// section returns the text after a "label:\n" line, up to the next
// blank line followed by another "Label:" line (or the end).
func section(s, label string) string {
	i := strings.Index(s, label)
	if i < 0 {
		return ""
	}
	rest := s[i+len(label):]
	if j := nextLabelRe.FindStringIndex(rest); j != nil {
		rest = rest[:j[0]]
	}
	return strings.TrimSpace(rest)
}

var stopWords = map[string]bool{
	"about": true, "after": true, "again": true, "from": true, "have": true, "into": true,
	"need": true, "some": true, "that": true, "their": true, "there": true, "this": true,
	"what": true, "when": true, "with": true, "would": true, "your": true,
}

func keyWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range words(s) {
		if len(w) >= 4 && !stopWords[w] {
			out[w] = true
		}
	}
	return out
}

// inferProject files a capture under an existing project when they
// share a word, never invents a new project, and never invents a due
// date. Priority follows explicit urgency words only.
func inferProject(user string) string {
	text := section(user, "Capture text:\n")
	capWords := keyWords(text)
	type project struct {
		Type        string `json:"type"`
		Slug        string `json:"slug,omitempty"`
		Description string `json:"description,omitempty"`
	}
	out := struct {
		Project  project `json:"project"`
		Due      *string `json:"due"`
		Priority *string `json:"priority"`
	}{Project: project{Type: "none"}}

	for _, line := range strings.Split(section(user, "Existing projects:\n"), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
		slug, rest, _ := strings.Cut(line, " — ")
		if slug == "" || strings.HasPrefix(slug, "(") {
			continue
		}
		matched := false
		for w := range keyWords(slug + " " + rest) {
			if capWords[w] {
				matched = true
				break
			}
		}
		if matched {
			out.Project = project{Type: "existing", Slug: slug}
			break
		}
	}
	lower := strings.ToLower(text)
	pick := func(p string) *string { return &p }
	switch {
	case strings.Contains(lower, "urgent") || strings.Contains(lower, "asap") || strings.Contains(lower, "critical"):
		out.Priority = pick("high")
	case strings.Contains(lower, "someday") || strings.Contains(lower, "eventually") || strings.Contains(lower, "when i have time"):
		out.Priority = pick("low")
	}
	return mustJSON(out)
}

const draftMarker = "=== RAW DRAFT TO POLISH ===\n"

// polish hands the draft back unchanged: the demo model can't improve
// prose, and inventing changes would misrepresent what a model does.
func polish(user string) string {
	if _, draft, ok := strings.Cut(user, draftMarker); ok {
		return strings.TrimSpace(draft)
	}
	return strings.TrimSpace(user)
}

func chatReply(user string) string {
	q := strings.TrimSpace(user)
	if r := []rune(q); len(r) > 500 {
		q = string(r[:500]) + "…"
	}
	q = strings.ReplaceAll(q, "\n", "\n> ")
	return "This is the demo model, so it can't think about your draft. With a real model configured, " +
		"the reply would draw on your profile, tone samples, sources and the current draft.\n\nYou asked:\n\n> " + q
}

var sentenceEnd = regexp.MustCompile(`([.!?])\s+`)

// extract builds a source card from the submitted text itself: its
// first line as the title, its opening sentences as the summary and
// key points. Nothing is made up.
func extract(user string) string {
	content := user
	if _, c, ok := strings.Cut(user, "Content:\n"); ok {
		content = c
	}
	content = strings.TrimSpace(content)
	title := "Untitled source"
	body := content
	if first, rest, _ := strings.Cut(content, "\n"); strings.TrimSpace(first) != "" {
		title = strings.TrimSpace(strings.TrimLeft(first, "# "))
		if r := []rune(title); len(r) > 100 {
			title = string(r[:100])
		}
		if strings.TrimSpace(rest) != "" {
			body = rest
		}
	}
	var sentences []string
	for _, s := range strings.Split(sentenceEnd.ReplaceAllString(strings.Join(strings.Fields(body), " "), "$1\n"), "\n") {
		if s = strings.TrimSpace(s); s != "" {
			sentences = append(sentences, s)
		}
		if len(sentences) == 5 {
			break
		}
	}
	if len(sentences) == 0 {
		sentences = []string{"The demo model could not read any text in this source."}
	}
	summary := "Demo model summary (the opening of the source, not a reading of it): " + strings.Join(sentences[:min(3, len(sentences))], " ")
	return mustJSON(map[string]any{"title": title, "summary": summary, "key_points": sentences, "tables": []any{}, "charts": []any{}})
}

var parenURLRe = regexp.MustCompile(`\s*\((https?://[^\s)]+)\)`)

// newsletterStories returns each paragraph that carries a link in
// parentheses (the form the prompt describes) as a story: its first
// sentence as the title, the paragraph as the highlight, and the
// first interest it shares a word with.
func newsletterStories(user string) string {
	type story struct {
		Title     string `json:"title"`
		Highlight string `json:"highlight"`
		URL       string `json:"url"`
		Score     int    `json:"score"`
		Interest  string `json:"interest"`
	}
	var interests []string
	for _, l := range strings.Split(section(user, "INTERESTS:\n"), "\n") {
		if l = strings.TrimSpace(l); l != "" && l != "(none)" {
			interests = append(interests, l)
		}
	}
	text := user
	if _, t, ok := strings.Cut(user, "TEXT (untrusted):\n"); ok {
		text = t
	}
	stories := []story{}
	for _, para := range strings.Split(text, "\n\n") {
		m := parenURLRe.FindStringSubmatch(para)
		if m == nil {
			continue
		}
		plain := strings.Join(strings.Fields(parenURLRe.ReplaceAllString(para, "")), " ")
		first, _, _ := strings.Cut(sentenceEnd.ReplaceAllString(plain, "$1\n"), "\n")
		title := strings.Fields(strings.TrimRight(first, ".!?"))
		if len(title) > 12 {
			title = title[:12]
		}
		st := story{Title: strings.Join(title, " "), Highlight: plain, URL: m[1], Score: 6}
		pw := keyWords(plain)
	match:
		for _, in := range interests {
			for w := range keyWords(in) {
				if pw[w] {
					st.Interest = in
					break match
				}
			}
		}
		stories = append(stories, st)
		if len(stories) == 6 {
			break
		}
	}
	return mustJSON(map[string]any{"stories": stories})
}
