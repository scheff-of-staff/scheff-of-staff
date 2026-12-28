package main

import "strings"

// gatewayKeys are the dashboard's two gateway keys, each from its own
// variable (docs/security.md, "Dashboard usage pages"): SPA_LITELLM_KEY
// may only embed search queries, SPA_USAGE_KEY may only read the spend
// log and the tag totals, as a view-only user. make litellm-keys
// registers both. The gateway's master key is never read here.
func gatewayKeys(getenv func(string) string) (search, usage string) {
	return gatewayKey(getenv("SPA_LITELLM_KEY")), gatewayKey(getenv("SPA_USAGE_KEY"))
}

// gatewayKey puts LiteLLM's "sk-" in front of a key compose passes bare
// (as the secrets store keeps it); empty stays empty, so a missing key
// reads as missing rather than as a wrong one.
func gatewayKey(v string) string {
	if v == "" || strings.HasPrefix(v, "sk-") {
		return v
	}
	return "sk-" + v
}
