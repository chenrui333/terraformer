// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

func TestIncompleteInventory(t *testing.T) {
	const item = `"vpcs":[{"id":"one","name":"first"}]`
	for name, handler := range map[string]http.HandlerFunc{
		"missing start":   jsonResponse(`{` + item + `,"next":{"href":"/vpcs?limit=1"}}`),
		"missing href":    jsonResponse(`{` + item + `,"next":{}}`),
		"invalid query":   jsonResponse(`{` + item + `,"next":{"href":"/vpcs?start=%zz"}}`),
		"empty token":     jsonResponse(`{` + item + `,"next":{"href":"?start=%20"}}`),
		"ambiguous token": jsonResponse(`{` + item + `,"next":{"href":"?start=a&start=b"}}`),
		"early end":       jsonResponse(`{` + item + `,"total_count":2}`),
		"later early end": linkedPages("start", item+`,"total_count":2`, `"vpcs":[]`),
		"overlap":         linkedPages("start", item, item),
		"total changed":   linkedPages("start", item+`,"total_count":3`, `"vpcs":[{"id":"two","name":"second"}],"total_count":2`),
		"later failure": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Has("start") {
				http.Error(w, "refused", http.StatusForbidden)
				return
			}
			jsonResponse(`{`+item+`,"next":{"href":"?start=two"}}`)(w, r)
		},
	} {
		t.Run(name, func(t *testing.T) {
			service, err := tryVPCService(t, "ibm_is_vpc", map[string]http.HandlerFunc{"/vpcs": handler})
			if err == nil || len(service.GetResources()) != 0 {
				t.Fatalf("incomplete VPC inventory: got %v, err = %v", resourceIDs(service.GetResources()), err)
			}
		})
	}
}

func TestVPCInventoryOrder(t *testing.T) {
	for _, tc := range []struct{ service, path, field string }{
		{"vpc", "vpcs", "vpcs"}, {"image", "images", "images"},
		{"floating_ip", "floating_ips", "floating_ips"}, {"volume", "volumes", "volumes"},
		{"flow_log", "flow_log_collectors", "flow_log_collectors"}, {"network_acl", "network_acls", "network_acls"},
		{"public_gateway", "public_gateways", "public_gateways"}, {"security_group", "security_groups", "security_groups"},
		{"instance", "instances", "instances"}, {"instance_template", "instance/templates", "templates"},
		{"vpn_gateway", "vpn_gateways", "vpn_gateways"}, {"ike_policy", "ike_policies", "ike_policies"},
		{"ipsec_policy", "ipsec_policies", "ipsec_policies"}, {"ssh_key", "keys", "keys"}, {"lb", "load_balancers", "load_balancers"},
	} {
		t.Run(tc.service, func(t *testing.T) {
			service := "ibm_is_" + tc.service
			page := func(id string) string {
				return fmt.Sprintf(`%q:[{"id":%q,"name":"shared","target":{"id":"target"}}],"total_count":2`, tc.field, id)
			}
			var names map[string]string
			for _, ids := range [][2]string{{"b", "a"}, {"a", "b"}} {
				got := importVPCService(t, service, map[string]http.HandlerFunc{
					"/" + tc.path: linkedPages("start", page(ids[0]), `"`+tc.field+`":[]`, page(ids[1])),
				}).GetResources()
				requireResources(t, got, service+" a", service+" b")
				current := addressesByID(t, got)
				if got[0].ResourceName == got[1].ResourceName || names != nil && !maps.Equal(names, current) {
					t.Fatalf("colliding or unstable addresses: %v, %v", names, current)
				}
				names = current
			}
		})
	}
}

func TestNestedSubnetPages(t *testing.T) {
	routes := map[string]http.HandlerFunc{
		"/vpcs": linkedPages("start", `"vpcs":[{"id":"west"}]`, `"vpcs":[{"id":"east"}]`),
		"/subnets": func(w http.ResponseWriter, r *http.Request) {
			vpc := r.URL.Query().Get("vpc.id")
			if vpc != "west" && vpc != "east" {
				http.Error(w, "missing VPC scope", http.StatusBadRequest)
				return
			}
			linkedPages("start", `"subnets":[]`, fmt.Sprintf(`"subnets":[{"id":"%s-net","name":"shared","vpc":{"id":%q}}]`, vpc, vpc))(w, r)
		},
	}
	got := importVPCService(t, "ibm_is_subnet", routes).GetResources()
	requireResources(t, got, "ibm_is_subnet east-net", "ibm_is_subnet west-net")
	if got[0].ResourceName == got[1].ResourceName {
		t.Fatal("subnet names collided across parent VPCs")
	}
	routes["/subnets"] = cyclingPages(`"subnets":[]`)
	_, err := tryVPCService(t, "ibm_is_subnet", routes)
	requireRepeatedCursor(t, err)
}

func TestInstanceGroupCursorCycles(t *testing.T) {
	for _, tokens := range [][]string{{"a", "a"}, {"a", "b", "c", "a"}} {
		var calls atomic.Int32
		client := newInstanceGroupTestSession(t, map[string]http.HandlerFunc{
			instanceGroupsPath: func(w http.ResponseWriter, r *http.Request) {
				i := int(calls.Add(1)) - 1
				if i >= len(tokens) {
					http.Error(w, "followed a cycle", http.StatusBadRequest)
					return
				}
				jsonResponse(fmt.Sprintf(`{"instance_groups":[],"next":{"href":"?start=%s"}}`, tokens[i]))(w, r)
			},
		})
		requireRepeatedCursor(t, runInstanceGroups(t, &InstanceGroupGenerator{}, client))
	}
}

func TestInstanceGroupPagesAndDependencies(t *testing.T) {
	var first []string
	for _, ids := range [][2]string{{"b", "a"}, {"a", "b"}} {
		page := func(id string) string {
			return fmt.Sprintf(`"instance_groups":[{"id":%q,"name":"same","managers":[{"id":"m"}]}]`, id)
		}
		routes := map[string]http.HandlerFunc{instanceGroupsPath: linkedPages("start", page(ids[0]), page(ids[1]))}
		for _, id := range ids {
			path := instanceGroupsPath + "/" + id + "/managers/m"
			routes[path] = jsonResponse(`{"id":"m","name":"manager","policies":[{"id":"p"}]}`)
			routes[path+"/policies/p"] = jsonResponse(`{"id":"p","name":"policy"}`)
		}
		var g InstanceGroupGenerator
		if err := runInstanceGroups(t, &g, newInstanceGroupTestSession(t, routes)); err != nil {
			t.Fatal(err)
		}
		var current []string
		byID := map[string]terraformutils.Resource{}
		for _, r := range g.Resources {
			byID[r.InstanceState.ID] = r
			current = append(current, r.InstanceInfo.Id)
		}
		if len(byID) != 6 || first != nil && !slices.Equal(current, first) {
			t.Fatalf("unexpected instance groups: %v, %v", first, current)
		}
		for _, suffix := range []string{"", "/m", "/m/p"} {
			if byID["a"+suffix].ResourceName == byID["b"+suffix].ResourceName {
				t.Fatalf("colliding labels for %q", suffix)
			}
		}
		for _, id := range ids {
			want := []string{byID[id].InstanceInfo.Id, byID[id+"/m"].InstanceInfo.Id}
			if deps := byID[id+"/m/p"].AdditionalFields["depends_on"].([]string); !slices.Equal(deps, want) {
				t.Fatalf("policy dependencies = %v, want %v", deps, want)
			}
		}
		first = current
	}
}

func TestEmptyInventory(t *testing.T) {
	g := importVPCService(t, "ibm_is_vpc", map[string]http.HandlerFunc{"/vpcs": jsonResponse(`{"vpcs":[],"total_count":0}`)})
	requireResources(t, g.GetResources())
}
