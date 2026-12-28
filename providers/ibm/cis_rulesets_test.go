// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"bytes"
	"encoding/json"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/IBM-Cloud/bluemix-go/models"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const (
	rulesetsPath = "/zones/one/rulesets"
	customRules  = `{"id":"c0","kind":"zone","phase":"http_request_firewall_custom","description":"Custom","rules":[
		{"id":"c1","version":"3","last_updated":"2025-01-01T00:00:00Z","ref":"c1","action":"block","enabled":true,"expression":"ip.src eq 192.0.2.1","description":"Block"},
		{"id":"c2","ref":"c2","action":"skip","enabled":false,"expression":"ip.src eq 192.0.2.2","logging":{"enabled":true},"action_parameters":{"ruleset":"current","products":["waf","hot"]}}]}`
	managedRules = `{"id":"m0","kind":"zone","phase":"http_request_firewall_managed","rules":[
		{"id":"m1","ref":"m1","action":"execute","enabled":true,"expression":"true","action_parameters":{"id":"owasp","version":"latest",
		"overrides":{"enabled":true,"categories":[{"category":"wordpress","enabled":false}],"rules":[{"id":"r","enabled":true,"action":"log","score_threshold":60}]}}}]}`
	rateRules = `{"id":"l0","kind":"zone","phase":"http_ratelimit","rules":[
		{"id":"l1","ref":"l1","action":"block","enabled":true,"expression":"true","ratelimit":{"characteristics":["ip.src"],"period":60,"requests_per_period":100,"mitigation_timeout":600,"requests_to_origin":false}},
		{"id":"l2","ref":"l2","action":"block","enabled":true,"expression":"true","ratelimit":{"characteristics":["ip.src"],"period":60,"score_per_period":5}}]}`
)

func result(object string) http.HandlerFunc { return jsonResponse(`{"result":` + object + `}`) }

func refuse(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"errors":[{"message":"canary refused"}]}`))
	}
}

// importRulesets discovers one instance with one domain that has a WAF package.
func importRulesets(t *testing.T, filters []string, routes map[string]http.HandlerFunc) (*CISGenerator, []importreport.Skip, error) {
	t.Helper()
	var instance models.ServiceInstanceV2
	instance.Name = "cis"
	all := map[string]http.HandlerFunc{}
	maps.Copy(all, routes)
	server := newCISServer(t, instance.Crn.String(), map[string][]string{
		"/zones":                           {`{"id":"one"}`},
		"/zones/one/firewall/waf/packages": {`{"id":"a"}`},
	}, map[string]string{
		"/zones/one/firewall/waf/packages/a": `{"id":"a","action_mode":"block","sensitivity":"high"}`,
	}, all)
	skips := &importreport.Skips{}
	g := &CISGenerator{}
	g.ProviderName = "ibm"
	g.CollectSkips(skips)
	if err := g.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	err := g.addInstances(server.URL, "token", []models.ServiceInstanceV2{instance})
	return g, slices.DeleteFunc(skips.All(), func(skip importreport.Skip) bool { return skip.Type == "ibm_cis_routing" }), err
}

func ofTypes(resources []terraformutils.Resource, types ...string) map[string]terraformutils.Resource {
	found := map[string]terraformutils.Resource{}
	for _, r := range resources {
		if slices.Contains(types, r.InstanceInfo.Type) {
			id, _, _ := strings.Cut(r.InstanceState.ID, ":one:")
			found[strings.TrimPrefix(r.InstanceInfo.Type, "ibm_cis_")+" "+id] = r
		}
	}
	return found
}

var rulesetTypes = []string{"ibm_cis_ruleset", "ibm_cis_ruleset_entrypoint_version", "ibm_cis_ruleset_rule"}

func TestCISRulesets(t *testing.T) {
	custom := `{"id":"u0","kind":"custom","phase":"http_request_firewall_custom","rules":[{"id":"u1","ref":"u1","action":"log","enabled":true,"expression":"false"}]}`
	g, skips, err := importRulesets(t, nil, map[string]http.HandlerFunc{
		// The instance lists its own entry point, and a domain can repeat it.
		"/rulesets":    result(`[{"id":"d0","kind":"root"},{"id":"owasp","kind":"managed"}]`),
		"/rulesets/d0": result(`{"id":"d0","kind":"root","phase":"ddos_l7","rules":[{"id":"d1","ref":"d1","action":"execute","enabled":true,"expression":"true","action_parameters":{"id":"ddos"}}]}`),
		rulesetsPath: func(w http.ResponseWriter, r *http.Request) {
			switch cursor := r.URL.Query().Get("cursor"); cursor {
			case "":
				jsonResponse(`{"result":[{"id":"d0","kind":"root"},{"id":"owasp","kind":"managed"},{"id":"c0","kind":"zone"},{"id":"m0","kind":"zone"}],"result_info":{"cursors":{"after":"next"}}}`)(w, r)
			case "next":
				jsonResponse(`{"result":[{"id":"l0","kind":"zone"},{"id":"u0","kind":"custom"},{"id":"e0","kind":"zone"}],"result_info":{"cursors":{}}}`)(w, r)
			default:
				t.Errorf("unexpected cursor %s", cursor)
			}
		},
		rulesetsPath + "/c0": result(customRules),
		rulesetsPath + "/m0": result(managedRules),
		rulesetsPath + "/l0": result(rateRules),
		rulesetsPath + "/u0": result(custom),
		rulesetsPath + "/e0": result(`{"id":"e0","kind":"zone","phase":"http_request_origin","rules":[]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	found := ofTypes(g.Resources, rulesetTypes...)
	want := map[string]map[string]string{
		"ruleset_entrypoint_version http_request_firewall_custom": {
			"domain_id": "one", "phase": "http_request_firewall_custom", "rulesets.#": "1", "rulesets.0.description": "Custom", "rulesets.0.rules.#": "2",
			"rulesets.0.rules.0.id": "c1", "rulesets.0.rules.0.ref": "c1", "rulesets.0.rules.0.action": "block", "rulesets.0.rules.0.enabled": "true",
			"rulesets.0.rules.0.expression": "ip.src eq 192.0.2.1", "rulesets.0.rules.0.description": "Block",
			"rulesets.0.rules.1.id": "c2", "rulesets.0.rules.1.ref": "c2", "rulesets.0.rules.1.action": "skip", "rulesets.0.rules.1.enabled": "false",
			"rulesets.0.rules.1.expression": "ip.src eq 192.0.2.2", "rulesets.0.rules.1.action_parameters.#": "1",
			"rulesets.0.rules.1.action_parameters.0.ruleset":    "current",
			"rulesets.0.rules.1.action_parameters.0.products.#": "2",
			"rulesets.0.rules.1.action_parameters.0.products.0": "waf",
			"rulesets.0.rules.1.action_parameters.0.products.1": "hot",
		},
		"ruleset_rule l1:l0": {
			"domain_id": "one", "ruleset_id": "l0", "rule.#": "1", "rule.0.id": "l1", "rule.0.ref": "l1", "rule.0.action": "block", "rule.0.enabled": "true",
			"rule.0.expression": "true", "rule.0.rate_limit.#": "1", "rule.0.rate_limit.0.characteristics.#": "1", "rule.0.rate_limit.0.characteristics.0": "ip.src",
			"rule.0.rate_limit.0.period": "60", "rule.0.rate_limit.0.requests_per_period": "100", "rule.0.rate_limit.0.mitigation_timeout": "600",
		},
		"ruleset_entrypoint_version http_request_firewall_managed": nil,
		"ruleset u0": nil,
		"ruleset_entrypoint_version ddos_l7::" + models.ServiceInstanceV2{}.Crn.String(): nil,
	}
	if got, names := slices.Sorted(maps.Keys(found)), slices.Sorted(maps.Keys(want)); !slices.Equal(got, names) {
		t.Fatalf("got  %q\nwant %q", got, names)
	}
	for name, attributes := range want {
		got := maps.Clone(found[name].InstanceState.Attributes)
		delete(got, "cis_id")
		if attributes != nil && !maps.Equal(got, attributes) {
			t.Errorf("%s: got %v", name, got)
		}
	}
	managed := found["ruleset_entrypoint_version http_request_firewall_managed"].InstanceState.Attributes
	const overrides = "rulesets.0.rules.0.action_parameters.0.overrides.0."
	for key, value := range map[string]string{
		"enabled": "true", "categories.0.category": "wordpress", "categories.0.enabled": "false", "override_rules.0.rule_id": "r", "override_rules.0.score_threshold": "60",
	} {
		if managed[overrides+key] != value {
			t.Errorf("%s = %q, want %q", key, managed[overrides+key], value)
		}
	}
	entry := found["ruleset_entrypoint_version http_request_firewall_custom"]
	if entry.ResourceName != "tfer--http_request_firewall_custom_one" {
		t.Errorf("got address %s", entry.InstanceInfo.Id)
	}
	if deps := entry.AdditionalFields["depends_on"].([]string); len(deps) != 2 || !strings.HasPrefix(deps[1], "ibm_cis_domain.") {
		t.Errorf("got dependencies %v", deps)
	}
	if want := []importreport.Skip{
		{Reason: importreport.ReasonProviderManaged, Type: "ibm_cis_ruleset", Objects: 2},
		{Reason: importreport.ReasonUnsupported, Type: "ibm_cis_ruleset_rule", Objects: 1},
	}; !slices.Equal(skips, want) {
		t.Errorf("counted %v, want %v", skips, want)
	}
}

// An update sends the whole rule. If the provider cannot send a field, the
// rule must not become a resource.
func TestCISRuleSupport(t *testing.T) {
	for _, tc := range []struct {
		name, rule     string
		nested, single bool
	}{
		{"plain", `"action":"block"`, true, true},
		{"skip with a log", `"action":"skip","logging":{"enabled":true}`, true, true},
		{"skip without a log", `"action":"skip","logging":{"enabled":false}`, false, false},
		{"rate limit", `"action":"block","ratelimit":{"period":10}`, false, true},
		{"rate limit at the origin", `"action":"block","ratelimit":{"requests_to_origin":true}`, false, false},
		{"skipped rules", `"action":"skip","action_parameters":{"rules":{"b":["2"],"a":["1"]}}`, false, true},
		{"pinned version", `"action":"execute","action_parameters":{"id":"a","version":"7"}`, false, true},
		{"origin", `"action":"route","action_parameters":{"host_header":"canary"}`, false, false},
		{"unknown field", `"action":"block","exposed_credential_check":{}`, false, false},
		{"unset override", `"action":"execute","action_parameters":{"overrides":{"categories":[{"category":"a","action":"log"}]}}`, false, false},
		{"disabled by default", `"action":"execute","action_parameters":{"overrides":{"enabled":false}}`, false, false},
		{"sensitivity", `"action":"execute","action_parameters":{"overrides":{"rules":[{"id":"a","enabled":true,"sensitivity_level":"low"}]}}`, false, false},
		{"response", `"action":"block","action_parameters":{"response":{"status_code":403,"content":"no","content_type":"text/plain"}}`, true, true},
	} {
		ruleset := cisRuleset{ID: "x", Rules: []json.RawMessage{json.RawMessage(`{"id":"a","expression":"true",` + tc.rule + `}`)}}
		if err := ruleset.decode(); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		rule := &ruleset.rules[0]
		if nested, single := rule.write(flatBlock{map[string]string{}, ""}, true), rule.supported; nested != tc.nested || single != tc.single {
			t.Errorf("%s: in a ruleset %t, as a rule %t", tc.name, nested, single)
		}
		if rule.ID != "a" || rule.Expression != "true" {
			t.Errorf("%s: lost its identity: %+v", tc.name, rule)
		}
	}
	noID := cisRuleset{ID: "x", Rules: []json.RawMessage{json.RawMessage(`{"action":"block"}`)}}
	if err := noID.decode(); err == nil {
		t.Error("accepted a rule without an ID")
	}
}

// CIS shows each custom rule as a filter too.
func TestCISFiltersAndRulesetsShareNoRule(t *testing.T) {
	entry := "ruleset_entrypoint_version http_request_firewall_custom"
	for _, tc := range []struct {
		name    string
		filters []string
		want    []string
		skipped importreport.Skip
	}{
		{"default", nil, []string{"filter old", entry}, importreport.Skip{Reason: importreport.ReasonDuplicate, Type: "ibm_cis_filter", Objects: 1}},
		{"filter selected", []string{"cis_filter='f1:one:" + models.ServiceInstanceV2{}.Crn.String() + "'"}, []string{"filter f1", "filter old", "ruleset_rule c2:c0"},
			importreport.Skip{Reason: importreport.ReasonDuplicate, Type: "ibm_cis_ruleset_rule", Objects: 1}},
	} {
		g, skips, err := importRulesets(t, tc.filters, map[string]http.HandlerFunc{
			rulesetsPath:         result(`[{"id":"c0","kind":"zone"}]`),
			rulesetsPath + "/c0": result(customRules),
			"/zones/one/filters": result(`[{"id":"f1","expression":"ip.src eq 192.0.2.1"},{"id":"old","expression":"ip.src eq 192.0.2.9"}]`),
		})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := slices.Sorted(maps.Keys(ofTypes(g.Resources, append([]string{"ibm_cis_filter"}, rulesetTypes...)...))); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		if !slices.Equal(skips, []importreport.Skip{tc.skipped}) {
			t.Errorf("%s: counted %v", tc.name, skips)
		}
	}
}

// CIS upgraded the old rate limits to rules. Nothing links the two forms, so
// one of them owns all rate limits of a domain.
func TestCISRateLimitsHaveOneOwner(t *testing.T) {
	const limits = `{"result":[{"id":"old"}],"result_info":{"page":1,"per_page":100,"count":1,"total_count":1}}`
	unsupported := strings.Replace(rateRules, `"requests_to_origin":false`, `"requests_to_origin":true`, 1)
	id := "old:one:" + models.ServiceInstanceV2{}.Crn.String()
	duplicate := func(kind string, objects int) importreport.Skip {
		return importreport.Skip{Reason: importreport.ReasonDuplicate, Type: kind, Objects: objects}
	}
	lost := importreport.Skip{Reason: importreport.ReasonUnsupported, Type: "ibm_cis_ruleset_rule", Objects: 1}
	for _, tc := range []struct {
		name, ruleset, filter string
		want                  []string
		skips                 []importreport.Skip
	}{
		{"default", rateRules, "", []string{"ruleset_rule l1:l0"}, []importreport.Skip{duplicate("ibm_cis_rate_limit", 1), lost}},
		{"selected", rateRules, "cis_rate_limit='" + id + "'", []string{"rate_limit old"}, []importreport.Skip{duplicate("ibm_cis_ruleset_rule", 2)}},
		{"selected without a type", rateRules, "Name=id;Value='" + id + "'", []string{"rate_limit old"}, nil},
		{"empty", `{"id":"l0","kind":"zone","phase":"http_ratelimit","rules":[]}`, "", []string{"rate_limit old"},
			[]importreport.Skip{{Reason: importreport.ReasonProviderManaged, Type: "ibm_cis_ruleset", Objects: 1}}},
		{"unsupported", unsupported, "", []string{"rate_limit old"}, []importreport.Skip{{Reason: importreport.ReasonUnsupported, Type: "ibm_cis_ruleset_rule", Objects: 2}}},
	} {
		var filters []string
		if tc.filter != "" {
			filters = []string{tc.filter}
		}
		g, skips, err := importRulesets(t, filters, map[string]http.HandlerFunc{
			rulesetsPath:             result(`[{"id":"l0","kind":"zone"}]`),
			rulesetsPath + "/l0":     result(tc.ruleset),
			"/zones/one/rate_limits": jsonResponse(limits),
		})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := slices.Sorted(maps.Keys(ofTypes(g.Resources, append([]string{"ibm_cis_rate_limit"}, rulesetTypes...)...))); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		if !slices.Equal(skips, tc.skips) {
			t.Errorf("%s: counted %v, want %v", tc.name, skips, tc.skips)
		}
	}
}

// The configuration cannot show an empty block, so the state must not have one.
func TestCISRuleWithoutEmptyBlocks(t *testing.T) {
	for _, parameters := range []string{`{}`, `{"overrides":{}}`, `{"response":{}}`, `{"version":"latest"}`} {
		ruleset := cisRuleset{ID: "x", Rules: []json.RawMessage{json.RawMessage(`{"id":"a","expression":"true","action":"block","action_parameters":` + parameters + `}`)}}
		if err := ruleset.decode(); err != nil {
			t.Fatal(err)
		}
		attributes := map[string]string{}
		if !ruleset.rules[0].write(flatBlock{attributes, ""}, true) {
			t.Errorf("%s: refused", parameters)
		}
		for name, value := range attributes {
			if strings.HasPrefix(name, "action_parameters") {
				t.Errorf("%s: wrote %s = %s", parameters, name, value)
			}
		}
	}
}

func TestCISRefusalsSkipOneType(t *testing.T) {
	const packages, groups, filters = "/zones/one/firewall/waf/packages", "/zones/one/firewall/waf/packages/a/groups", "/zones/one/filters"
	migrated := map[string]http.HandlerFunc{rulesetsPath: result(`[{"id":"m0","kind":"zone"}]`), rulesetsPath + "/m0": result(managedRules)}
	for _, tc := range []struct {
		name, path string
		status     int
		routes     map[string]http.HandlerFunc
		filter     string
		skip       importreport.Skip // empty if the import must stop
	}{
		{name: "refused packages", path: packages, status: 403, skip: importreport.Skip{Reason: importreport.ReasonPermission, Type: "ibm_cis_waf_package", Lists: 1}},
		{name: "migrated packages", path: packages, status: 400, routes: migrated, skip: importreport.Skip{Reason: importreport.ReasonUnavailable, Type: "ibm_cis_waf_package", Lists: 1}},
		{name: "migrated with a denial", path: packages, status: 403, routes: migrated, skip: importreport.Skip{Reason: importreport.ReasonUnavailable, Type: "ibm_cis_waf_package", Lists: 1}},
		{name: "one package", path: packages + "/a", status: 404, skip: importreport.Skip{Reason: importreport.ReasonUnavailable, Type: "ibm_cis_waf_package", Lists: 1}},
		{name: "refused groups", path: groups, status: 403, skip: importreport.Skip{Reason: importreport.ReasonPermission, Type: "ibm_cis_waf_group", Lists: 1}},
		{name: "ended filters", path: filters, status: 410, skip: importreport.Skip{Reason: importreport.ReasonUnavailable, Type: "ibm_cis_filter", Lists: 1}},
		{name: "rejected filters", path: filters, status: 400, skip: importreport.Skip{Reason: importreport.ReasonIncompleteDiscovery, Type: "ibm_cis_filter", Lists: 1}},
		{name: "refused rulesets", path: rulesetsPath, status: 403, skip: importreport.Skip{Reason: importreport.ReasonPermission, Type: "ibm_cis_ruleset", Lists: 1}},
		{name: "refused instance rulesets", path: "/rulesets", status: 403, skip: importreport.Skip{Reason: importreport.ReasonPermission, Type: "ibm_cis_ruleset", Lists: 1}},
		{name: "selected packages", path: packages, status: 403, filter: "cis_waf_package=a"},
		{name: "selected groups", path: packages, status: 403, filter: "cis_waf_group=a"},
		{name: "selected rules", path: rulesetsPath, status: 403, filter: "cis_ruleset_rule=a"},
		{name: "expired session", path: packages, status: 401},
		{name: "throttled", path: packages, status: 429},
		{name: "broken service", path: filters, status: 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			routes := map[string]http.HandlerFunc{tc.path: refuse(tc.status)}
			maps.Copy(routes, tc.routes)
			var selected []string
			if tc.filter != "" {
				selected = []string{tc.filter}
			}
			g, skips, err := importRulesets(t, selected, routes)
			if tc.skip == (importreport.Skip{}) {
				if err == nil {
					t.Fatal("the refusal did not stop the import")
				}
				return
			}
			if err != nil || !slices.Contains(skips, tc.skip) {
				t.Fatalf("counted %v, error %v", skips, err)
			}
			if len(ofTypes(g.Resources, "ibm_cis_tls_settings", "ibm_cis_domain")) != 2 {
				t.Error("lost the rest of the domain")
			}
		})
	}
	// An unfinished list says nothing about what exists.
	later := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cursor") != "" {
			refuse(403)(w, r)
			return
		}
		jsonResponse(`{"result":[],"result_info":{"cursors":{"after":"next"}}}`)(w, r)
	}
	for _, handler := range []http.HandlerFunc{later, jsonResponse(`null`), jsonResponse(`{"result":[{"kind":"zone"}]}`)} {
		if _, _, err := importRulesets(t, nil, map[string]http.HandlerFunc{rulesetsPath: handler}); err == nil {
			t.Error("accepted an incomplete list of rulesets")
		}
	}
}

func TestCISRulesetWarning(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	for _, tc := range []struct {
		types []string
		want  int
	}{
		{[]string{"ibm_cis", "ibm_cis_domain", "ibm_cis_filter"}, 0},
		{[]string{"ibm_cis_ruleset"}, 1},
		{[]string{"ibm_cis_ruleset_rule"}, 1},
		{[]string{"ibm_cis_domain", "ibm_cis_ruleset_entrypoint_version", "ibm_cis_ruleset_entrypoint_version", "ibm_cis_ruleset"}, 1},
	} {
		logs.Reset()
		g := &CISGenerator{}
		for _, kind := range tc.types {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource("id", "name", kind, "ibm", nil))
		}
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(logs.String(), "[WARN]"); got != tc.want {
			t.Errorf("%v: got %d warnings, want %d: %s", tc.types, got, tc.want, logs.String())
		}
	}
}
