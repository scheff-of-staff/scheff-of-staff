package main

import (
	"net/http"
	"testing"
)

// Contracts 0.13: the writer, the reader, the dashboard's search and the
// n8n workflows label their calls too, so the pages name their labels in
// words and no longer say who doesn't label.

func TestUsageValueName_EveryPackagesLabels(t *testing.T) {
	for _, tc := range []struct{ key, value, want string }{
		{"service", "orchestrator", "n8n workflows"},
		{"kind", "writing", "Writing"},
		{"kind", "voice", "Voice builder"},
		{"kind", "reading", "Reading"},
		{"kind", "search", "Search"},
		{"kind", "capture", "Captures"},
		{"kind", "mail", "Mail summaries"},
		{"kind", "brief", "Morning brief"},
		{"stage", "classify", "classify"},          // stages keep their own words
		{"kind", "something-new", "something-new"}, // so does a value without a name
	} {
		if got := usageValueName(tc.key, tc.value); got != tc.want {
			t.Errorf("usageValueName(%q, %q) = %q, want %q", tc.key, tc.value, got, tc.want)
		}
	}
}

func TestUsagePages_SayEveryPackageLabels(t *testing.T) {
	g := &usageGateway{totals: usageTotals()}
	srv := usageServer(t, g, "sk-test")
	code, body := usageGet(t, srv.URL+"/usage", false)
	if code != http.StatusOK {
		t.Fatalf("HTTP %d", code)
	}
	help := pageBody(t, srv.URL+"/help")
	for _, page := range []string{body, help} {
		mustNotContain(t, page, "label theirs yet")
		mustContain(t, page, "the coding agent, the writer, the reader, the dashboard's search and the n8n workflows",
			"Calls from before a package labelled them")
	}
}
