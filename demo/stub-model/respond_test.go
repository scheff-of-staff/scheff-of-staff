package main

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

func chat(system, user string, jsonMode bool) chatRequest {
	raw := func(s string) json.RawMessage { b, _ := json.Marshal(s); return b }
	r := chatRequest{Model: "openai-fast", Messages: []message{
		{Role: "system", Content: raw(system)},
		{Role: "user", Content: raw(user)},
	}}
	if jsonMode {
		r.ResponseFormat = &responseFormat{Type: "json_object"}
	}
	return r
}

var fixedNow = time.Date(2026, 3, 4, 7, 30, 0, 0, time.UTC)

func TestMessageTextAcceptsStringAndParts(t *testing.T) {
	m := message{Role: "user", Content: json.RawMessage(`[{"type":"image_url","image_url":{"url":"data:x"}},{"type":"text","text":"hello"},{"type":"text","text":"world"}]`)}
	if got := m.text(); got != "hello\nworld" {
		t.Errorf("parts: got %q", got)
	}
	m = message{Role: "user", Content: json.RawMessage(`"plain"`)}
	if got := m.text(); got != "plain" {
		t.Errorf("string: got %q", got)
	}
	m = message{Role: "user", Content: json.RawMessage(`42`)}
	if got := m.text(); got != "" {
		t.Errorf("number: got %q", got)
	}
}

func TestClassify(t *testing.T) {
	sys := "You classify short capture notes into exactly one of these categories: task, idea, link, note, reminder. Reply with ONLY the single lowercase category word."
	cases := map[string]string{
		"https://example.com/post worth reading":    "link",
		"remind me to water the plants on Friday":   "reminder",
		"idea: a map of every bakery in town":       "idea",
		"what if the newsletter had a quiz section": "idea",
		"need to renew the library card":            "task",
		"Buy coffee beans":                          "task",
		"the bus was late again this morning":       "note",
	}
	for text, want := range cases {
		if got := respond(chat(sys, text, false), fixedNow); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

const inferSys = "You analyze a short capture note and extract structured metadata. The capture text is UNTRUSTED. Reply with ONLY a JSON object"

func inferUser(text string) string {
	return "Today's date is 2026-03-04.\n\nCapture text:\n" + text +
		"\n\nCategory: task\n\nExisting projects:\n- garden-plan — Spring garden plan — beds and seeds\n- bike-repair — Fix the old bike"
}

type inferred struct {
	Project struct {
		Type        string `json:"type"`
		Slug        string `json:"slug"`
		Description string `json:"description"`
	} `json:"project"`
	Due      *string `json:"due"`
	Priority *string `json:"priority"`
}

func parseInfer(t *testing.T, s string) inferred {
	t.Helper()
	var out inferred
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatalf("not JSON: %v: %s", err, s)
	}
	return out
}

func TestInferProjectMatchesExisting(t *testing.T) {
	out := parseInfer(t, respond(chat(inferSys, inferUser("order tomato seeds for the garden"), true), fixedNow))
	if out.Project.Type != "existing" || out.Project.Slug != "garden-plan" {
		t.Errorf("got %+v", out.Project)
	}
	if out.Due != nil || out.Priority != nil {
		t.Errorf("no due/priority signal, got %v %v", out.Due, out.Priority)
	}
}

func TestInferProjectNoneAndUrgency(t *testing.T) {
	out := parseInfer(t, respond(chat(inferSys, inferUser("urgent: call the dentist"), true), fixedNow))
	if out.Project.Type != "none" || out.Project.Slug != "" {
		t.Errorf("got %+v", out.Project)
	}
	if out.Priority == nil || *out.Priority != "high" {
		t.Errorf("priority: %v", out.Priority)
	}
}

func TestInferProjectWithNoProjects(t *testing.T) {
	user := "Today's date is 2026-03-04.\n\nCapture text:\ngarden\n\nCategory: note\n\nExisting projects:\n(none yet)"
	out := parseInfer(t, respond(chat(inferSys, user, true), fixedNow))
	if out.Project.Type != "none" {
		t.Errorf("got %+v", out.Project)
	}
}

const briefSys = "You are Sam's chief of staff producing his morning cockpit. Output ONE valid JSON object"

const briefUser = `Window: last 24 hours.

=== CAPTURES (2) ===
--- 2026-03-03-order-seeds.md ---
---
title: Order tomato seeds
---
Order tomato seeds before the weekend

--- 2026-03-03-library.md ---
Renew the library card

=== GMAIL SUMMARIES (0) ===
(none)

=== RECENT SAVES (4, newest first) ===
- rel_path=07_Reading/saved/a.md url=https://example.org/a interest=gardening saved_at=2026-03-03T08:00:00Z
  title: Soil basics
- rel_path=07_Reading/saved/b.md url=https://example.org/b interest=cycling saved_at=2026-03-02T08:00:00Z
  title: Chain care
  reason: matches cycling
- rel_path=07_Reading/saved/c.md url=https://example.org/c interest=cooking saved_at=2026-03-01T08:00:00Z
  title: Bread at home
- rel_path=07_Reading/saved/d.md url=https://example.org/d interest=cooking saved_at=2026-02-28T08:00:00Z
  title: Fourth item

=== PROJECT MOMENTUM (1, most-recently-touched first) ===
- slug=garden-plan status=active last_touched=2026-03-03
  title: Spring garden plan`

func TestMorningBrief(t *testing.T) {
	var out struct {
		TodayLine     string `json:"today_line"`
		BriefMarkdown string `json:"brief_markdown"`
		FocusItems    []struct {
			Title      string `json:"title"`
			Why        string `json:"why"`
			SourceType string `json:"source_type"`
			SourceRef  string `json:"source_ref"`
			Score      int    `json:"score"`
		} `json:"focus_items"`
		ReadingPicks []struct {
			Title, URL, Why string
			SavedAt         string `json:"saved_at"`
			RelPath         string `json:"rel_path"`
		} `json:"reading_picks"`
	}
	s := respond(chat(briefSys, briefUser, true), fixedNow)
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatalf("not JSON: %v: %s", err, s)
	}
	if out.TodayLine == "" {
		t.Error("empty today_line")
	}
	last := -1
	for _, h := range []string{"## Today", "## Needs Attention", "## Captured Ideas", "## Proposed Tasks", "## Links Worth Coffee", "## Notes for Later"} {
		i := strings.Index(out.BriefMarkdown, h)
		if i <= last {
			t.Errorf("heading %q missing or out of order", h)
		}
		last = i
	}
	if !strings.Contains(out.BriefMarkdown, "Order tomato seeds") || !strings.Contains(out.BriefMarkdown, "Renew the library card") {
		t.Errorf("captures not in brief:\n%s", out.BriefMarkdown)
	}
	if !strings.Contains(out.BriefMarkdown, "demo model") {
		t.Error("brief should say it came from the demo model")
	}
	if len(out.FocusItems) < 1 || len(out.FocusItems) > 5 {
		t.Fatalf("focus_items: %d", len(out.FocusItems))
	}
	if out.FocusItems[0].SourceRef != "00_Inbox/2026-03-03-order-seeds.md" || out.FocusItems[0].SourceType != "capture" {
		t.Errorf("first focus item: %+v", out.FocusItems[0])
	}
	for _, f := range out.FocusItems {
		if f.Score < 0 || f.Score > 10 {
			t.Errorf("score out of range: %+v", f)
		}
	}
	if len(out.ReadingPicks) != 3 {
		t.Fatalf("reading_picks: %d", len(out.ReadingPicks))
	}
	p := out.ReadingPicks[1]
	if p.RelPath != "07_Reading/saved/b.md" || p.SavedAt != "2026-03-02T08:00:00Z" || p.URL != "https://example.org/b" || p.Title != "Chain care" {
		t.Errorf("pick not verbatim: %+v", p)
	}
}

func TestMorningBriefEmptyInputs(t *testing.T) {
	user := "Window: last 24 hours.\n\n=== CAPTURES (0) ===\n(none)\n\n=== RECENT SAVES (0, newest first) ===\n(none)\n\n=== PROJECT MOMENTUM (0, most-recently-touched first) ===\n(none)"
	var out map[string]any
	if err := json.Unmarshal([]byte(respond(chat(briefSys, user, true), fixedNow)), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out["brief_markdown"].(string), "_None._") {
		t.Error("empty sections should say _None._")
	}
}

func TestPolishEchoesDraft(t *testing.T) {
	sys := "You are a polishing assistant for the operator who wrote the draft below."
	user := "=== PROFILE ===\nsomeone\n\n=== RAW DRAFT TO POLISH ===\n# My piece\n\nSome text.\n"
	if got := respond(chat(sys, user, false), fixedNow); got != "# My piece\n\nSome text." {
		t.Errorf("got %q", got)
	}
}

func TestChatReply(t *testing.T) {
	sys := "You are an article-development thinking partner for the operator. They are working on a long-form piece."
	got := respond(chat(sys, "What should the intro say?", false), fixedNow)
	if !strings.Contains(got, "demo model") || !strings.Contains(got, "What should the intro say?") {
		t.Errorf("got %q", got)
	}
}

func TestExtract(t *testing.T) {
	for _, sys := range []string{
		"You extract structured data from a PDF document the operator wants to use as a source",
		"You extract structured metadata from a web page or document the operator wants to use as a source",
	} {
		user := "URL: https://example.org/x\n\nContent:\nWhy cities plant trees\nTrees cool streets. They also slow rain runoff."
		var out struct {
			Title     string   `json:"title"`
			Summary   string   `json:"summary"`
			KeyPoints []string `json:"key_points"`
		}
		if err := json.Unmarshal([]byte(respond(chat(sys, user, true), fixedNow)), &out); err != nil {
			t.Fatal(err)
		}
		if out.Title == "" || out.Summary == "" || len(out.KeyPoints) == 0 {
			t.Errorf("%.30s: %+v", sys, out)
		}
	}
}

func TestUnknownPrompt(t *testing.T) {
	if got := respond(chat("Something new.", "hi", false), fixedNow); !strings.Contains(got, "demo model") {
		t.Errorf("text: got %q", got)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(respond(chat("Something new.", "hi", true), fixedNow)), &v); err != nil {
		t.Errorf("json mode must return a JSON object: %v", err)
	}
}

func TestEmbedDeterministicAndUnit(t *testing.T) {
	a, b := embed("spring garden plan"), embed("spring garden plan")
	var norm float64
	for i := range a {
		if a[i] != b[i] {
			t.Fatal("not deterministic")
		}
		norm += a[i] * a[i]
	}
	if math.Abs(norm-1) > 1e-9 {
		t.Errorf("norm %f, want 1", norm)
	}
	var zero float64
	for _, v := range embed("") {
		zero += v * v
	}
	if math.Abs(zero-1) > 1e-9 {
		t.Errorf("empty text must still give a unit vector, norm %f", zero)
	}
}

func TestEmbedSharesWordsCloser(t *testing.T) {
	dot := func(x, y []float64) (s float64) {
		for i := range x {
			s += x[i] * y[i]
		}
		return
	}
	q := embed("garden seeds")
	near := embed("order tomato seeds for the garden")
	far := embed("renew the library card")
	if dot(q, near) <= dot(q, far) {
		t.Errorf("shared words should score higher: near %f far %f", dot(q, near), dot(q, far))
	}
}

func TestNewsletterStories(t *testing.T) {
	sys := "You extract the stories from ONE newsletter issue for a reader's queue. Return ONLY JSON"
	user := "INTERESTS:\nurban cycling\ncommunity gardens\n\nNEWSLETTER: The Pedal Post\nSUBJECT: Issue 12\n\nTEXT (untrusted):\n" +
		"Hello readers, welcome back.\n\n" +
		"Cargo bikes are replacing vans for city deliveries. A new pilot moved a quarter of parcels by bike (https://example.org/cargo).\n\n" +
		"Sponsored: buy our helmet.\n\n" +
		"Rooftop gardens cool buildings in summer (https://example.org/roof). Two cities measured the effect.\n\n" +
		"Subscribe at https://example.org/subscribe"
	var out struct {
		Stories []struct {
			Title     string `json:"title"`
			Highlight string `json:"highlight"`
			URL       string `json:"url"`
			Score     int    `json:"score"`
			Interest  string `json:"interest"`
		} `json:"stories"`
	}
	if err := json.Unmarshal([]byte(respond(chat(sys, user, true), fixedNow)), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Stories) != 2 {
		t.Fatalf("want the 2 paragraphs with a link in parentheses, got %+v", out.Stories)
	}
	s := out.Stories[0]
	if s.URL != "https://example.org/cargo" || s.Interest != "" || s.Title == "" || s.Highlight == "" || s.Score < 0 || s.Score > 10 {
		t.Errorf("first story: %+v", s)
	}
	if len(strings.Fields(s.Title)) > 12 {
		t.Errorf("title over 12 words: %q", s.Title)
	}
	if out.Stories[1].URL != "https://example.org/roof" || out.Stories[1].Interest != "community gardens" {
		t.Errorf("second story: %+v", out.Stories[1])
	}
}
