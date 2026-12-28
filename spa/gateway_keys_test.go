package main

// The dashboard's own gateway keys (docs/security.md, "Dashboard usage
// pages"): SPA_LITELLM_KEY embeds search queries and SPA_USAGE_KEY reads
// the spend log. Compose passes them bare and the dashboard adds
// LiteLLM's "sk-". The gateway's master key is never read here.

import (
	"strings"
	"testing"

	"github.com/scheff-of-staff/scheff-of-staff/spa/usage"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestGatewayKeys_EachFromItsOwnVariable(t *testing.T) {
	search, use := gatewayKeys(envOf(map[string]string{
		"SPA_LITELLM_KEY": "search0123", "SPA_USAGE_KEY": "usage0123", "LITELLM_MASTER_KEY": "master0123",
	}))
	if search != "sk-search0123" || use != "sk-usage0123" {
		t.Fatalf("gatewayKeys = %q, %q; want sk-search0123, sk-usage0123", search, use)
	}
}

func TestGatewayKeys_NeverTheMasterKey(t *testing.T) {
	search, use := gatewayKeys(envOf(map[string]string{"LITELLM_MASTER_KEY": "master0123"}))
	if search != "" || use != "" {
		t.Fatalf("with only the master key set, gatewayKeys = %q, %q; want both empty", search, use)
	}
}

func TestGatewayKey_AddsThePrefixOnce(t *testing.T) {
	for in, want := range map[string]string{"": "", "abc": "sk-abc", "sk-abc": "sk-abc"} {
		if got := gatewayKey(in); got != want {
			t.Errorf("gatewayKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUsageErrText_NamesTheUsageKey(t *testing.T) {
	none := usageErrText(usage.ErrNoKey)
	if !strings.Contains(none, "SPA_USAGE_KEY") {
		t.Errorf("no-key text doesn't name SPA_USAGE_KEY: %q", none)
	}
	for _, code := range []int{401, 403} {
		refused := usageErrText(&usage.StatusError{Code: code})
		if !strings.Contains(refused, "SPA_USAGE_KEY") || !strings.Contains(refused, "make litellm-keys") {
			t.Errorf("refused text (%d) should say how to register SPA_USAGE_KEY: %q", code, refused)
		}
	}
}
