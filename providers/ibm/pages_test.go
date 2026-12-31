// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/IBM-Cloud/bluemix-go/models"
	"github.com/IBM/go-sdk-core/v5/core"
	tg "github.com/IBM/networking-go-sdk/transitgatewayapisv1"
)

func TestVPCInventoryPages(t *testing.T) {
	for _, tc := range []struct {
		service string
		routes  map[string]http.HandlerFunc
		want    []string
	}{
		{"ibm_is_lb", map[string]http.HandlerFunc{
			"/load_balancers": linkedPages("start", `"load_balancers":[{"id":"a","name":"a"}]`, `"load_balancers":[{"id":"b","name":"b"}]`),
		}, []string{"ibm_is_lb a", "ibm_is_lb b"}},
		{"ibm_is_ssh_key", map[string]http.HandlerFunc{
			"/keys": linkedPages("start", `"keys":[{"id":"a","name":"a"}]`, `"keys":[{"id":"b","name":"b"}]`),
		}, []string{"ibm_is_ssh_key a", "ibm_is_ssh_key b"}},
		{"ibm_is_vpc_address_prefix", map[string]http.HandlerFunc{
			"/vpcs":                      jsonResponse(`{"vpcs":[{"id":"vpc"}]}`),
			"/vpcs/vpc/address_prefixes": linkedPages("start", `"address_prefixes":[{"id":"a","name":"a"}]`, `"address_prefixes":[{"id":"b","name":"b"}]`),
		}, []string{"ibm_is_vpc_address_prefix vpc/a", "ibm_is_vpc_address_prefix vpc/b"}},
	} {
		t.Run(tc.service, func(t *testing.T) {
			requireResources(t, importVPCService(t, tc.service, tc.routes).GetResources(), tc.want...)
		})
	}
}

func TestTransitGatewayConnectionPages(t *testing.T) {
	server := newPageServer(t, map[string]http.HandlerFunc{
		"/transit_gateways": linkedPages("start",
			`"transit_gateways":[{"id":"one","name":"one"}]`, `"transit_gateways":[{"id":"two","name":"two"}]`),
		"/transit_gateways/one/connections": linkedPages("start",
			`"connections":[{"id":"a","name":"a"}]`, `"connections":[{"id":"b","name":"b"}]`),
		"/transit_gateways/two/connections": linkedPages("start", `"connections":[{"id":"c","name":"c"}]`),
	})
	client, err := tg.NewTransitGatewayApisV1(&tg.TransitGatewayApisV1Options{
		URL: server.URL, Authenticator: &core.NoAuthAuthenticator{}, Version: CreateVersionDate(),
	})
	if err != nil {
		t.Fatal(err)
	}
	var g TGGenerator
	if err := g.discoverTransitGateways(client); err != nil {
		t.Fatal(err)
	}
	requireResources(t, g.Resources,
		"ibm_tg_gateway one", "ibm_tg_connection one/a", "ibm_tg_connection one/b",
		"ibm_tg_gateway two", "ibm_tg_connection two/c",
	)
}

func TestPrivateDNSPages(t *testing.T) {
	named := func(field string) http.HandlerFunc {
		return linkedPages("offset", `"`+field+`":[{"id":"a","name":"a"}]`, `"`+field+`":[{"id":"b","name":"b"}]`)
	}
	server := newPageServer(t, map[string]http.HandlerFunc{
		"/instances/dns/dnszones":                        linkedPages("offset", `"dnszones":[{"id":"one"}]`, `"dnszones":[{"id":"two"}]`),
		"/instances/dns/dnszones/one/permitted_networks": jsonResponse(`{"permitted_networks":[{"id":"vpc"}]}`),
		"/instances/dns/dnszones/one/resource_records":   named("resource_records"),
		"/instances/dns/dnszones/one/load_balancers":     named("load_balancers"),
		"/instances/dns/monitors":                        named("monitors"),
		"/instances/dns/pools":                           named("pools"),
	})
	server.Config.Handler = throttleFirst(server.Config.Handler)
	var g privateDNSTemplateGenerator
	if err := g.addInstances(server.URL, "token", []models.ServiceInstanceV2{{ServiceInstance: models.ServiceInstance{
		MetadataType: &models.MetadataType{ID: "crn", Guid: "dns"}, Name: "dns",
	}}}); err != nil {
		t.Fatal(err)
	}
	requireResources(t, g.Resources,
		"ibm_resource_instance crn",
		"ibm_dns_zone dns/one",
		"ibm_dns_permitted_network dns/one/vpc",
		"ibm_dns_resource_record dns/one/a", "ibm_dns_resource_record dns/one/b",
		"ibm_dns_glb dns/one/a", "ibm_dns_glb dns/one/b",
		"ibm_dns_zone dns/two",
		"ibm_dns_glb_monitor dns/a", "ibm_dns_glb_monitor dns/b",
		"ibm_dns_glb_pool dns/a", "ibm_dns_glb_pool dns/b",
	)
}

// newCISServer serves one item per numbered page unless a route overrides the
// path, and refuses smart routing as lower CIS plans do.
func newCISServer(t *testing.T, crn string, lists map[string][]string, objects map[string]string, routes map[string]http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/v1/"+crn)
		if route, ok := routes[path]; ok {
			route(w, r)
			return
		}
		if strings.HasSuffix(path, "/smart_routing") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"errors":[{"message":"plan does not include routing"}]}`))
			return
		}
		if object, ok := objects[path]; ok {
			jsonResponse(`{"result":`+object+`}`)(w, r)
			return
		}
		page := 1
		if value := r.URL.Query().Get("page"); value != "" {
			page, _ = strconv.Atoi(value)
		}
		items, item := lists[path], ""
		if page >= 1 && page <= len(items) {
			item = items[page-1]
		}
		jsonResponse(fmt.Sprintf(`{"result":[%s],"result_info":{"page":%d,"per_page":1,"count":%d,"total_count":%d}}`, item, page, min(1, len(items)), len(items)))(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestCISPagesAndLoadBalancers(t *testing.T) {
	var instance models.ServiceInstanceV2
	instance.Name = "cis"
	crn := instance.Crn.String()
	ids := []string{`{"id":"a"}`, `{"id":"b"}`}
	rules := []string{`{"id":"a","configuration":{"target":"ip","value":"192.0.2.1"}}`, `{"id":"b","configuration":{"target":"ip","value":"192.0.2.2"}}`}
	agents := []string{`{"id":"a","configuration":{"target":"ua","value":"one"}}`, `{"id":"b","configuration":{"target":"ua","value":"two"}}`}
	server := newCISServer(t, crn, map[string][]string{
		"/zones":                                    {`{"id":"one"}`, `{"id":"two"}`},
		"/zones/one/dns_records":                    ids,
		"/zones/one/rate_limits":                    ids,
		"/zones/one/firewall/lockdowns":             ids,
		"/zones/one/firewall/access_rules/rules":    rules,
		"/zones/one/firewall/ua_rules":              agents,
		"/zones/one/firewall/waf/packages":          ids,
		"/zones/one/firewall/waf/packages/a/groups": ids,
		"/zones/one/load_balancers":                 {`{"id":"a"}`},
		// This zone has a load balancer but no DNS records.
		"/zones/two/load_balancers": {`{"id":"b"}`},
	}, map[string]string{
		"/zones/one/firewall/waf/packages/a": `{"id":"a","action_mode":"block","sensitivity":"high"}`,
		"/zones/one/firewall/waf/packages/b": `{"id":"b","action_mode":"block","sensitivity":"high"}`,
	}, nil)
	server.Config.Handler = throttleFirst(server.Config.Handler)
	var g CISGenerator
	if err := g.addInstances(server.URL, "token", []models.ServiceInstanceV2{instance}); err != nil {
		t.Fatal(err)
	}

	// Every domain has these without a list of its own.
	derived := []string{"ibm_cis ", "ibm_cis_domain_settings ", "ibm_cis_cache_settings ", "ibm_cis_tls_settings "}
	got := slices.DeleteFunc(resourceIDs(g.Resources), func(id string) bool {
		return slices.ContainsFunc(derived, func(prefix string) bool { return strings.HasPrefix(id, prefix) })
	})
	slices.Sort(got)
	want := []string{
		"ibm_cis_domain one:", "ibm_cis_domain two:",
		"ibm_cis_dns_record a:one:", "ibm_cis_dns_record b:one:",
		"ibm_cis_rate_limit a:one:", "ibm_cis_rate_limit b:one:",
		"ibm_cis_firewall lockdowns:a:one:", "ibm_cis_firewall lockdowns:b:one:",
		"ibm_cis_firewall access_rules:a:one:", "ibm_cis_firewall access_rules:b:one:",
		"ibm_cis_firewall ua_rules:a:one:", "ibm_cis_firewall ua_rules:b:one:",
		"ibm_cis_waf_package a:one:", "ibm_cis_waf_package b:one:",
		"ibm_cis_waf_group a:a:one:", "ibm_cis_waf_group b:a:one:",
		"ibm_cis_global_load_balancer a:one:", "ibm_cis_global_load_balancer b:two:",
	}
	for i := range want {
		want[i] += crn
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("discovered:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
