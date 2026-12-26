// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/IBM-Cloud/bluemix-go/models"
	"github.com/IBM/go-sdk-core/v5/core"
	tg "github.com/IBM/networking-go-sdk/transitgatewayapisv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// cyclingPages alternates between two cursors. It gives up after ten pages, so
// that a client without cycle detection fails its test instead of hanging.
func cyclingPages(fields string) http.HandlerFunc {
	var requests atomic.Int64
	return func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		if n > 10 {
			jsonResponse(`{}`)(w, r)
			return
		}
		cursor := n%2 + 1
		// Distinct items isolate cursor cycles from overlapping-page errors.
		items := strings.ReplaceAll(fields, `id":"`, fmt.Sprintf(`id":"%d-`, n))
		jsonResponse(fmt.Sprintf(`{%s,"next":{"href":"https://example.com/?start=%d&offset=%d","start":"%d"},"next_url":"/v2/accounts/account/users?_start=%d"}`,
			items, cursor, cursor, cursor, cursor))(w, r)
	}
}

func requireRepeatedCursor(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "repeated page cursor") {
		t.Fatalf("error = %v, want a repeated page cursor", err)
	}
}

func TestVPCRepeatedCursors(t *testing.T) {
	const (
		vpcs   = `{"vpcs":[{"id":"vpc"}]}`
		tables = `{"routing_tables":[{"id":"table","is_default":false,"lifecycle_state":"stable"}]}`
	)
	for _, tc := range []struct {
		name, service, path, fields string
		parents                     map[string]string
	}{
		{"load balancers", "ibm_is_lb", "/load_balancers", `"load_balancers":[{"id":"a","name":"a"}]`, nil},
		{"SSH keys", "ibm_is_ssh_key", "/keys", `"keys":[{"id":"a","name":"a"}]`, nil},
		{"prefix VPCs", "ibm_is_vpc_address_prefix", "/vpcs", `"vpcs":[{"id":"vpc"}]`, nil},
		{"address prefixes", "ibm_is_vpc_address_prefix", "/vpcs/vpc/address_prefixes", `"address_prefixes":[{"id":"a","name":"a"}]`, map[string]string{"/vpcs": vpcs}},
		{"endpoint gateways", "ibm_vpe_gateway", "/endpoint_gateways", `"endpoint_gateways":[{"id":"a","name":"a"}]`, nil},
		{"gateway IPs", "ibm_vpe_gateway", "/endpoint_gateways/a/ips", `"ips":[{"id":"a","name":"a"}]`, map[string]string{
			"/endpoint_gateways": `{"endpoint_gateways":[{"id":"a","name":"a"}]}`,
		}},
		{"routing table VPCs", "ibm_is_vpc_routing_table", "/vpcs", `"vpcs":[{"id":"vpc"}]`, nil},
		{"routing tables", "ibm_is_vpc_routing_table", "/vpcs/vpc/routing_tables", `"routing_tables":[]`, map[string]string{"/vpcs": vpcs}},
		{"routes", "ibm_is_vpc_routing_table", "/vpcs/vpc/routing_tables/table/routes", `"routes":[]`, map[string]string{"/vpcs": vpcs, "/vpcs/vpc/routing_tables": tables}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			routes := map[string]http.HandlerFunc{tc.path: cyclingPages(tc.fields)}
			for path, body := range tc.parents {
				routes[path] = jsonResponse(body)
			}
			_, err := tryVPCService(t, tc.service, routes)
			requireRepeatedCursor(t, err)
		})
	}
}

func TestTransitGatewayRepeatedCursors(t *testing.T) {
	for name, routes := range map[string]map[string]http.HandlerFunc{
		"gateways": {"/transit_gateways": cyclingPages(`"transit_gateways":[{"id":"one","name":"one"}]`)},
		"connections": {
			"/transit_gateways":                 jsonResponse(`{"transit_gateways":[{"id":"one","name":"one"}]}`),
			"/transit_gateways/one/connections": cyclingPages(`"connections":[{"id":"a","name":"a"}]`),
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, err := tg.NewTransitGatewayApisV1(&tg.TransitGatewayApisV1Options{
				URL: newPageServer(t, routes).URL, Authenticator: &core.NoAuthAuthenticator{}, Version: CreateVersionDate(),
			})
			if err != nil {
				t.Fatal(err)
			}
			var g TGGenerator
			requireRepeatedCursor(t, g.discoverTransitGateways(client))
		})
	}
}

func TestPrivateDNSRepeatedOffsets(t *testing.T) {
	const zones = "/instances/dns/dnszones"
	for path, fields := range map[string]string{
		zones:                           `"dnszones":[{"id":"one"}]`,
		zones + "/one/resource_records": `"resource_records":[{"id":"a","name":"a"}]`,
		zones + "/one/load_balancers":   `"load_balancers":[{"id":"a","name":"a"}]`,
		"/instances/dns/monitors":       `"monitors":[{"id":"a","name":"a"}]`,
		"/instances/dns/pools":          `"pools":[{"id":"a","name":"a"}]`,
	} {
		t.Run(path, func(t *testing.T) {
			routes := map[string]http.HandlerFunc{zones: jsonResponse(`{"dnszones":[{"id":"one"}]}`)}
			routes[path] = cyclingPages(fields)
			var g privateDNSTemplateGenerator
			requireRepeatedCursor(t, g.addInstances(newPageServer(t, routes).URL, "token", []models.ServiceInstanceV2{{ServiceInstance: models.ServiceInstance{
				MetadataType: &models.MetadataType{ID: "crn", Guid: "dns"}, Name: "dns",
			}}}))
		})
	}
}

func TestIAMRepeatedCursors(t *testing.T) {
	t.Run("policies", func(t *testing.T) {
		var g IAMGenerator
		requireRepeatedCursor(t, g.addAuthPolicies(newPolicyClient(t, cyclingPages(`"policies":[{"id":"a"}]`)), "account"))
	})
	t.Run("users", func(t *testing.T) {
		var g IAMGenerator
		requireRepeatedCursor(t, g.addUserPolicies(newIAMSession(t, map[string]http.HandlerFunc{
			"/v2/accounts/account/users": cyclingPages(`"resources":[{"iam_id":"a","email":"a@example.com"}]`),
			"/v1/policies":               jsonResponse(`{"policies":[]}`),
		}), "account"))
	})
}

func TestIAMLaterUserPageNotFound(t *testing.T) {
	sess := newIAMSession(t, map[string]http.HandlerFunc{
		"/v2/accounts/account/users": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("_start") != "" {
				http.NotFound(w, r)
				return
			}
			jsonResponse(`{"resources":[{"iam_id":"a","email":"a@example.com"}],"next_url":"/v2/accounts/account/users?_start=two"}`)(w, r)
		},
		"/v1/policies": policyPages,
	})
	var g IAMGenerator
	if err := g.addUserPolicies(sess, "account"); err == nil || !strings.Contains(err.Error(), "error retrieving users") {
		t.Fatalf("error = %v, want the failed user page", err)
	}
	if len(g.Resources) != 0 {
		t.Fatalf("imported a partial directory: %v", resourceIDs(g.Resources))
	}
}

// cisResponse answers one page. A zero status means success.
type cisResponse struct {
	status int
	body   string
}

func cisResponses(pages ...cisResponse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page, err := strconv.Atoi(r.URL.Query().Get("page"))
		if err != nil || page < 1 || page > len(pages) {
			http.Error(w, "unexpected page", http.StatusBadRequest)
			return
		}
		response := pages[page-1]
		w.Header().Set("Content-Type", "application/json")
		if response.status != 0 {
			w.WriteHeader(response.status)
		}
		jsonResponse(response.body)(w, r)
	}
}

// importCIS discovers one instance with one domain, and turns a panic into a
// test failure.
func importCIS(t *testing.T, path string, handler http.HandlerFunc) (g CISGenerator, err error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("panicked: %v", r)
		}
	}()
	var instance models.ServiceInstanceV2
	instance.Name = "cis"
	server := newCISServer(t, instance.Crn.String(), map[string][]string{
		"/zones":                           {`{"id":"one"}`},
		"/zones/one/firewall/waf/packages": {`{"id":"a"}`},
	}, map[string]string{
		"/zones/one/firewall/waf/packages/a": `{"id":"a","action_mode":"block","sensitivity":"high"}`,
	}, map[string]http.HandlerFunc{path: handler})
	err = g.addInstances(server.URL, "token", []models.ServiceInstanceV2{instance})
	return g, err
}

func TestCISRejectsInvalidPages(t *testing.T) {
	const (
		ruleA = `{"id":"a","configuration":{"target":"ip","value":"192.0.2.1"}}`
		ruleB = `{"id":"b","configuration":{"target":"ip","value":"192.0.2.2"}}`
		noID  = `{"configuration":{"target":"ip","value":"192.0.2.3"}}`
	)
	page := func(items string, total int) cisResponse {
		return cisResponse{body: fmt.Sprintf(`{"result":[%s],"result_info":{"total_count":%d}}`, items, total)}
	}
	paths := []string{
		"/zones", "/zones/one/dns_records", "/zones/one/rate_limits", "/zones/one/firewall/lockdowns",
		"/zones/one/firewall/access_rules/rules", "/zones/one/firewall/ua_rules",
		"/zones/one/firewall/waf/packages", "/zones/one/firewall/waf/packages/a/groups",
	}
	for name, tc := range map[string]struct {
		pages []cisResponse
		want  string
	}{
		"missing page information": {[]cisResponse{{body: `{"result":[]}`}}, "missing page information"},
		"missing total":            {[]cisResponse{{body: `{"result":[` + ruleA + `],"result_info":{}}`}}, "missing total count"},
		// Some of the SDK's decoders reject this first, with their own message.
		"empty response":    {[]cisResponse{{body: `null`}}, ""},
		"ends early":        {[]cisResponse{page(ruleA, 2), page("", 2)}, "got 1 items, want 2"},
		"repeats an item":   {[]cisResponse{page(ruleA, 2), page(ruleA, 2)}, "repeated item a"},
		"changes its total": {[]cisResponse{page(ruleA, 3), page(ruleB, 2)}, "total changed from 3 to 2"},
		"exceeds its total": {[]cisResponse{page(ruleA+","+ruleB, 1)}, "got 2 items, want 1"},
		"omits an ID":       {[]cisResponse{page(noID, 1)}, "without an ID"},
	} {
		for _, path := range paths {
			t.Run(name+path, func(t *testing.T) {
				if _, err := importCIS(t, path, cisResponses(tc.pages...)); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("error = %v, want %q", err, tc.want)
				}
			})
		}
	}
}

func TestCISRateLimitRefusal(t *testing.T) {
	first := cisResponse{body: `{"result":[{"id":"a"}],"result_info":{"total_count":2}}`}
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		refused := cisResponse{status, `{"errors":[{"message":"refused"}]}`}
		t.Run(fmt.Sprintf("first page %d", status), func(t *testing.T) {
			g, err := importCIS(t, "/zones/one/rate_limits", cisResponses(refused))
			if err != nil {
				t.Fatalf("missing plan feature stopped the import: %v", err)
			}
			for _, id := range resourceIDs(g.Resources) {
				if strings.HasPrefix(id, "ibm_cis_rate_limit ") {
					t.Errorf("unexpected %s", id)
				}
			}
		})
		t.Run(fmt.Sprintf("later page %d", status), func(t *testing.T) {
			if _, err := importCIS(t, "/zones/one/rate_limits", cisResponses(first, refused)); err == nil || !strings.Contains(err.Error(), "refused") {
				t.Fatalf("error = %v, want the refused page", err)
			}
		})
	}
}

// addressesByID maps type/ID pairs to resource names.
func addressesByID(t *testing.T, resources []terraformutils.Resource) map[string]string {
	t.Helper()
	names := make(map[string]string, len(resources))
	for i, id := range resourceIDs(resources) {
		names[id] = resources[i].ResourceName
	}
	return names
}

func TestCollidingVPCNamesUseIDs(t *testing.T) {
	const (
		gateway = "ibm_is_virtual_endpoint_gateway "
		ip      = "ibm_is_virtual_endpoint_gateway_ip "
		prefix  = "ibm_is_vpc_address_prefix "
	)
	name := terraformutils.TfSanitize
	for _, tc := range []struct {
		name, service string
		// Each entry holds the pages of one list; the reversed run swaps them.
		lists  map[string][2]string
		shared map[string]string
		want   map[string]string
	}{
		{"gateways and IPs", "ibm_vpe_gateway", map[string][2]string{
			"/endpoint_gateways": {
				`"endpoint_gateways":[{"id":"one","name":"cos"},{"id":"three","name":"Only-One"}]`,
				// The third name would collide with a qualified one.
				`"endpoint_gateways":[{"id":"two","name":"COS"},{"id":"four","name":"cos-one"}]`,
			},
			"/endpoint_gateways/one/ips": {`"ips":[{"id":"a","name":"ip"}]`, `"ips":[{"id":"b","name":"unique"}]`},
		}, map[string]string{"/endpoint_gateways/two/ips": `{"ips":[{"id":"c","name":"ip"}]}`}, map[string]string{
			gateway + "one": name("cos_one_one"), gateway + "two": name("cos_two"),
			gateway + "three": name("only_one"), gateway + "four": name("cos_one"),
			ip + "one/a": name("ip_a"), ip + "one/b": name("unique"), ip + "two/c": name("ip_c"),
		}},
		{"address prefixes", "ibm_is_vpc_address_prefix", map[string][2]string{
			"/vpcs": {`"vpcs":[{"id":"east"}]`, `"vpcs":[{"id":"west"}]`},
		}, map[string]string{
			"/vpcs/east/address_prefixes": `{"address_prefixes":[{"id":"a","name":"private"},{"id":"b","name":"public"}]}`,
			"/vpcs/west/address_prefixes": `{"address_prefixes":[{"id":"c","name":"private"}]}`,
		}, map[string]string{
			prefix + "east/a": name("private_a"), prefix + "east/b": name("public"), prefix + "west/c": name("private_c"),
		}},
	} {
		for _, reversed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s reversed=%t", tc.name, reversed), func(t *testing.T) {
				routes := map[string]http.HandlerFunc{}
				for path, body := range tc.shared {
					routes[path] = jsonResponse(body)
				}
				for path, pages := range tc.lists {
					if reversed {
						pages[0], pages[1] = pages[1], pages[0]
					}
					routes[path] = linkedPages("start", pages[0], pages[1])
				}
				got := addressesByID(t, importVPCService(t, tc.service, routes).GetResources())
				if !maps.Equal(got, tc.want) {
					t.Fatalf("addresses = %v, want %v", got, tc.want)
				}
			})
		}
	}
}
