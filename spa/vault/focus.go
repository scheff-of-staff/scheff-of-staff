package vault

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FocusPayload is the parsed form of a *-focus.json file produced by
// the morning_brief workflow's Format Brief node. It carries the
// LLM's cockpit output — the one-line "today's focus" + a ranked
// focus_items list + 3 reading_picks — and is the primary content
// the dashboard renders. Absence of this file is a valid state (no
// brief has been regenerated with the priority model yet); handlers
// fall back gracefully.
type FocusPayload struct {
	// SourceRelPath is the vault-relative path of the -focus.json file
	// itself, e.g. "05_Briefs/2026-07-15-063003-focus.json". Useful for
	// debug/regenerate UX.
	SourceRelPath string

	// Created is the ISO-8601 timestamp the brief was generated at.
	Created string `json:"created"`

	// BriefFile is the paired -morning-brief.md filename (same
	// timestamp stem). The dashboard uses this to link "read the full
	// brief" without a second file lookup.
	BriefFile string `json:"brief_file"`

	// TodayLine is the one-sentence summary rendered in the dashboard
	// masthead. Trimmed to 200 chars in the workflow.
	TodayLine string `json:"today_line"`

	FocusItems   []FocusItem   `json:"focus_items"`
	ReadingPicks []ReadingPick `json:"reading_picks"`
}

// FocusItem is one row in the dashboard's focus section — the LLM's
// pick of "what to attend to today" across captures, emails, saved
// reading, and touched projects. source_type dictates which badge
// and which action link the template renders.
type FocusItem struct {
	Title      string `json:"title"`
	Why        string `json:"why"`
	SourceType string `json:"source_type"` // capture | email | reading | project
	SourceRef  string `json:"source_ref"`  // relative path or full URL
	Score      int    `json:"score"`
}

// ReadingPick is one of the 3 reading items the LLM surfaces onto
// the dashboard from the last 30 recent saves. Distinct type from
// SavedReadingItem because it carries the LLM's contextual "why
// this fits TODAY" — not the same as the item's original saved-reason.
type ReadingPick struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Why     string `json:"why"`
	SavedAt string `json:"saved_at"`
	RelPath string `json:"rel_path"`
}

// LatestFocus reads the newest *-focus.json in 05_Briefs/ and returns
// its parsed payload. Returns nil, nil when no focus file exists yet
// (first-day state — dashboard falls back to a simpler view). Errors
// on filesystem or JSON-decode failure so the handler can log and
// still fall back gracefully.
func (s *Scanner) LatestFocus() (*FocusPayload, error) {
	dir := filepath.Join(s.Root, "05_Briefs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil //nolint:nilnil // no briefs yet is not an error
		}
		return nil, err
	}
	var candidates []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), "-focus.json") {
			continue
		}
		candidates = append(candidates, e.Name())
	}
	if len(candidates) == 0 {
		return nil, nil //nolint:nilnil // legitimate "no data yet" signal
	}
	// Filenames start with the shared timestamp stem, so lexicographic
	// sort orders by time.
	sort.Strings(candidates)
	newest := candidates[len(candidates)-1]
	abs := filepath.Join(dir, newest)
	raw, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	var p FocusPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	p.SourceRelPath = "05_Briefs/" + newest
	return &p, nil
}
