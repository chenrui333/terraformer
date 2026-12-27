// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"net/http"
	"strings"
	"testing"
)

func TestFirewallImportsWithoutRetiredAPIs(t *testing.T) {
	t.Setenv("CLOUDFLARE_API_TOKEN", "fixture-token")
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "")
	original := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = original })
	http.DefaultClient = &http.Client{Transport: zoneTransport(func(w http.ResponseWriter, req *http.Request) {
		switch strings.TrimPrefix(req.URL.Path, "/client/v4") {
		case "/zones":
			writeCloudflareSecurityTestResponse(t, w, []any{map[string]any{"id": "zone", "name": "example.test"}}, nil)
		case "/zones/zone/firewall/access_rules/rules":
			writeCloudflareSecurityTestResponse(t, w, []any{map[string]any{"id": "access", "scope": map[string]string{"type": "zone"}}}, nil)
		case "/zones/zone/firewall/lockdowns":
			writeCloudflareSecurityTestResponse(t, w, []any{map[string]any{"id": "lockdown"}}, nil)
		default:
			w.WriteHeader(http.StatusGone)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10020,"message":"firewallrules.api.deprecated"}]}`))
		}
	})}
	g := (&CloudflareProvider{}).GetSupportedService()["firewall"]
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range g.GetResources() {
		got[r.InstanceInfo.Type] = r.InstanceState.ID
	}
	if len(got) != 2 || got["cloudflare_access_rule"] != "access" || got["cloudflare_zone_lockdown"] != "lockdown" {
		t.Fatalf("unexpected firewall resources: %v", got)
	}
}

func TestRetiredFirewallFiltersPointToRulesets(t *testing.T) {
	p := &CloudflareProvider{}
	for _, filter := range []string{
		"cloudflare_filter=private", "Type=firewall_rule;Name=id;Value=private", "rate_limit=private",
	} {
		err := p.ValidateFilters([]string{"cloudflare_access_rule=rule", filter}, []string{"firewall"})
		if err == nil || !strings.Contains(err.Error(), "cloudflare_ruleset") || strings.Contains(err.Error(), "private") {
			t.Errorf("%s: expected a pointer to cloudflare_ruleset without the value, got %v", filter, err)
		}
	}
	if err := p.ValidateFilters([]string{"cloudflare_access_rule=rule"}, []string{"firewall"}); err != nil {
		t.Fatal(err)
	}
}

// The API can list the rules of the user and the account under every zone.
func TestZoneAccessRulesExcludeInheritedRules(t *testing.T) {
	api := newCloudflareSecurityTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rules []any
		for _, scope := range []string{"zone", "user", "organization"} {
			rules = append(rules, map[string]any{"id": scope + r.URL.Query().Get("page"), "scope": map[string]string{"type": scope}})
		}
		writeCloudflareSecurityTestResponse(t, w, rules, map[string]int{"page": 1, "per_page": 3, "total_pages": 2})
	}))
	rules, err := (&FirewallGenerator{}).createZoneAccessRuleResources(api, "zone", "example.test")
	if err != nil || len(rules) != 2 || rules[0].InstanceState.ID != "zone1" || rules[1].InstanceState.ID != "zone2" {
		t.Errorf("imported %d rules, want the zone's own rule of each page: %v", len(rules), err)
	}
}
