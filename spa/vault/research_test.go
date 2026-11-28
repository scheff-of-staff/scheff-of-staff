package vault

import (
	"reflect"
	"testing"
)

// Research-project front-matter accessors (docs/research-network.md
// §4.1). These are the contract between the research_create workflow
// (writer), the future runner (writer), and the SPA (reader) — so the
// shapes below are pinned, including the two seed-list encodings the
// YAML front-matter parser may hand us.

func TestProjectKind(t *testing.T) {
	cases := []struct {
		name string
		fm   map[string]any
		want string
	}{
		{"missing", map[string]any{}, ""},
		{"nil value", map[string]any{"kind": nil}, ""},
		{"non-string", map[string]any{"kind": 42}, ""},
		{"research", map[string]any{"kind": "research"}, "research"},
		{"case + whitespace normalised", map[string]any{"kind": "  Research "}, "research"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ProjectKind(c.fm); got != c.want {
				t.Fatalf("ProjectKind() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestResearchStatusAndLevel(t *testing.T) {
	fm := map[string]any{
		"kind":            "research",
		"research_status": "Awaiting-Input",
		"level":           "DEEP",
	}
	if got := ResearchStatus(fm); got != "awaiting-input" {
		t.Fatalf("ResearchStatus() = %q", got)
	}
	if got := ResearchLevel(fm); got != "deep" {
		t.Fatalf("ResearchLevel() = %q", got)
	}
	if got := ResearchStatus(map[string]any{}); got != "" {
		t.Fatalf("ResearchStatus(empty) = %q, want empty", got)
	}
}

func TestResearchFromFrontMatter_NonResearchIsNil(t *testing.T) {
	fm := map[string]any{"type": "project", "status": "active"}
	if info := ResearchFromFrontMatter(fm); info != nil {
		t.Fatalf("expected nil for non-research project, got %+v", info)
	}
}

func TestResearchFromFrontMatter_InlineSeedList(t *testing.T) {
	// The intake workflow writes seeds in inline-bracket form. Depending
	// on the front-matter parser this may arrive as the raw string.
	fm := map[string]any{
		"kind":            "research",
		"research_status": "requested",
		"level":           "standard",
		"budget_usd":      "3",
		"spend_usd":       "0",
		"directive":       "Compare entanglement-swapping protocols for metro-scale networks.",
		"seeds":           `["https://a.example/one", "https://b.example/two"]`,
	}
	info := ResearchFromFrontMatter(fm)
	if info == nil {
		t.Fatal("expected ResearchInfo, got nil")
	}
	want := &ResearchInfo{
		Status:    "requested",
		Level:     "standard",
		BudgetUSD: "3",
		SpendUSD:  "0",
		Directive: "Compare entanglement-swapping protocols for metro-scale networks.",
		Seeds:     []string{"https://a.example/one", "https://b.example/two"},
	}
	if !reflect.DeepEqual(info, want) {
		t.Fatalf("ResearchFromFrontMatter() =\n%+v\nwant\n%+v", info, want)
	}
}

func TestResearchFromFrontMatter_ParsedSeedList(t *testing.T) {
	// If the parser decodes the YAML list natively we get []any.
	fm := map[string]any{
		"kind":  "research",
		"seeds": []any{"https://a.example/one", "  ", 7, "https://b.example/two"},
	}
	info := ResearchFromFrontMatter(fm)
	if info == nil {
		t.Fatal("expected ResearchInfo, got nil")
	}
	want := []string{"https://a.example/one", "https://b.example/two"}
	if !reflect.DeepEqual(info.Seeds, want) {
		t.Fatalf("Seeds = %v, want %v", info.Seeds, want)
	}
}

func TestResearchFromFrontMatter_DirectiveKeepsCase(t *testing.T) {
	fm := map[string]any{"kind": "research", "directive": "  Why does CRISPR off-target?  "}
	info := ResearchFromFrontMatter(fm)
	if info == nil || info.Directive != "Why does CRISPR off-target?" {
		t.Fatalf("Directive = %q", info.Directive)
	}
}

func TestResearchFromFrontMatter_ReportFields(t *testing.T) {
	fm := map[string]any{
		"kind": "research", "research_status": "done",
		"report": "04_Projects/m/research/report.md", "findings_count": "7", "sources_count": 12,
	}
	info := ResearchFromFrontMatter(fm)
	if info.ReportPath != "04_Projects/m/research/report.md" || info.FindingsCount != "7" {
		t.Fatalf("got %+v", info)
	}
	// The runner writes counts unquoted, so YAML hands us an int.
	if info.SourcesCount != "12" {
		t.Fatalf("SourcesCount = %q", info.SourcesCount)
	}
	for _, bad := range []string{"../../etc/passwd", "/etc/passwd", "04_Projects/../secrets.md"} {
		fm["report"] = bad
		if got := ResearchFromFrontMatter(fm).ReportPath; got != "" {
			t.Fatalf("report path %q should be rejected, got %q", bad, got)
		}
	}
}

func TestResearchFromFrontMatter_NumericBudget(t *testing.T) {
	// Intake writes `budget_usd: 3` / `spend_usd: 0.0123` unquoted.
	info := ResearchFromFrontMatter(map[string]any{"kind": "research", "budget_usd": 3, "spend_usd": 0.0123})
	if info.BudgetUSD != "3" || info.SpendUSD != "0.0123" {
		t.Fatalf("budget/spend = %q / %q", info.BudgetUSD, info.SpendUSD)
	}
}

func TestResearchFromFrontMatter_Validation(t *testing.T) {
	// YAML parsers hand `validated: true` back as a bool and counts as ints.
	info := ResearchFromFrontMatter(map[string]any{"kind": "research", "validated": true, "validation_score": 7,
		"findings_validated": 6, "findings_disputed": 2, "findings_rejected": 1})
	if !info.Validated || info.ValidationScore != "7" || info.FindingsValidated != "6" || info.FindingsDisputed != "2" || info.FindingsRejected != "1" {
		t.Fatalf("got %+v", info)
	}
	if ResearchFromFrontMatter(map[string]any{"kind": "research", "validated": false}).Validated {
		t.Fatal("validated: false must read as false")
	}
}
