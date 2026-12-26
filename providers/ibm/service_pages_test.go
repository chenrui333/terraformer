// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/IBM-Cloud/bluemix-go/models"
	"github.com/IBM/continuous-delivery-go-sdk/v2/cdtoolchainv2"
	"github.com/IBM/go-sdk-core/v5/core"
	kp "github.com/IBM/keyprotect-go-client"
	dlProviderV2 "github.com/IBM/networking-go-sdk/directlinkproviderv2"
)

func TestServiceInventoryPages(t *testing.T) {
	for _, truncated := range []bool{false, true} {
		server := newPageServer(t, map[string]http.HandlerFunc{
			"/api/v1/": func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("_offset") == "" {
					jsonResponse(`{"resources":[],"next":"https://catalog.example/api/v1?_offset=1"}`)(w, r)
					return
				}
				jsonResponse(`{"resources":[{"id":"catalog","kind":"group","children":[{"name":"cloudantnosqldb","kind":"service","id":"db"}]}]}`)(w, r)
			},
			"/v2/resource_instances": func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("resource_id") != "db" {
					http.Error(w, "lost service scope", http.StatusBadRequest)
					return
				}
				if r.URL.Query().Get("start") == "" {
					jsonResponse(`{"resources":[{"id":"b"}],"next_url":"/v2/resource_instances?start=second"}`)(w, r)
					return
				}
				if truncated {
					jsonResponse(`{"resources":[],"next_url":"?limit=1"}`)(w, r)
					return
				}
				jsonResponse(`{"resources":[{"id":"a"}]}`)(w, r)
			},
		})
		t.Setenv("IBMCLOUD_RESOURCE_CATALOG_API_ENDPOINT", server.URL)
		t.Setenv("IBMCLOUD_RESOURCE_CONTROLLER_API_ENDPOINT", server.URL)
		got, err := serviceInstances(newIAMSession(t, nil), "cloudantnosqldb")
		if truncated {
			if err == nil || got != nil {
				t.Fatalf("accepted partial instance inventory: %v, %v", got, err)
			}
		} else if err != nil || len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
			t.Fatalf("service instances: %v, %v", got, err)
		}
	}
}

func TestAccessGroupPages(t *testing.T) {
	sess := newIAMSession(t, map[string]http.HandlerFunc{
		"/v2/groups": linkedPages("offset", `"groups":[{"id":"one"}]`, `"groups":[]`, `"groups":[{"id":"two"}]`),
	})
	got, err := listAccessGroups(sess, "account")
	if err != nil || len(got) != 2 || got[0].ID != "one" || got[1].ID != "two" {
		t.Fatalf("access groups: %v, %v", got, err)
	}
}

func TestSatelliteVPCScope(t *testing.T) {
	for _, fail := range []bool{false, true} {
		scoped := func(handler http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("vpc.id") != "chosen" {
					http.Error(w, "missing VPC scope", http.StatusBadRequest)
					return
				}
				handler(w, r)
			}
		}
		routes := map[string]http.HandlerFunc{
			"/vpcs": linkedPages("start", `"vpcs":[{"id":"other","name":"other"}]`, `"vpcs":[{"id":"chosen","name":"target"}]`),
			"/instances": scoped(linkedPages("start", `"instances":[]`, `"instances":[{"id":"i","name":"vm","vpc":{"id":"chosen"},"primary_network_interface":{"id":"nic"}}]`)),
			"/floating_ips": linkedPages("start", `"floating_ips":[{"id":"unused"}]`, `"floating_ips":[{"id":"ip","name":"ip","target":{"id":"nic"}}]`),
			"/security_groups": scoped(linkedPages("start", `"security_groups":[]`, `"security_groups":[{"id":"sg","name":"sg"}]`)),
			"/security_groups/sg/rules": jsonResponse(`{"rules":[{"id":"rule","protocol":"all"}]}`),
			"/subnets": scoped(linkedPages("start", `"subnets":[]`, `"subnets":[{"id":"s","name":"net","vpc":{"id":"chosen"}}]`)),
		}
		if fail {
			routes["/subnets"] = scoped(cyclingPages(`"subnets":[]`))
		}
		var g SatelliteDataPlaneGenerator
		err := g.discoverDataPlane(newInstanceGroupTestSession(t, routes), "target")
		if fail {
			requireRepeatedCursor(t, err)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		requireResources(t, g.Resources, "ibm_is_vpc chosen", "ibm_is_instance i", "ibm_is_floating_ip ip", "ibm_is_security_group sg", "ibm_is_security_group_rule sg.rule", "ibm_is_subnet s")
	}
}

func TestDirectLinkAndToolsPages(t *testing.T) {
	for _, bad := range []bool{false, true} {
		pages := func(field string) http.HandlerFunc {
			if bad {
				return jsonResponse(`{"` + field + `":[],"next":{"href":"?start="}}`)
			}
			return linkedPages("start", `"`+field+`":[{"id":"b","name":"shared"}]`, `"`+field+`":[]`, `"`+field+`":[{"id":"a","name":"shared"}]`)
		}
		server := newPageServer(t, map[string]http.HandlerFunc{"/gateways": pages("gateways"), "/toolchains/t/tools": pages("tools")})
		dl, err := dlProviderV2.NewDirectLinkProviderV2(&dlProviderV2.DirectLinkProviderV2Options{URL: server.URL, Authenticator: &core.NoAuthAuthenticator{}, Version: CreateVersionDate()})
		if err != nil {
			t.Fatal(err)
		}
		client, err := cdtoolchainv2.NewCdToolchainV2(&cdtoolchainv2.CdToolchainV2Options{URL: server.URL, Authenticator: &core.NoAuthAuthenticator{}})
		if err != nil {
			t.Fatal(err)
		}
		var g DLGenerator
		err = g.addProviderGateways(dl)
		tools, toolErr := listTools(client, "t")
		if bad {
			if err == nil || toolErr == nil {
				t.Fatalf("accepted malformed page: %v, %v", err, toolErr)
			}
			continue
		}
		if err != nil || toolErr != nil || len(tools) != 2 || *tools[0].ID != "a" || *tools[1].ID != "b" {
			t.Fatalf("gateways: %v; tools: %v, %v", err, tools, toolErr)
		}
		requireResources(t, g.Resources, "ibm_dl_provider_gateway a", "ibm_dl_provider_gateway b")
		if g.Resources[0].ResourceName == g.Resources[1].ResourceName {
			t.Fatal("duplicate provider gateway address")
		}
	}
}

func TestPrivateDNSInvalidOffsets(t *testing.T) {
	for _, next := range []string{`"next":{}`, `"next":{"href":"?offset=-1"}`, `"next":{"href":"?offset=0"}`, `"next":{"href":"?offset=x"}`, `"total_count":2`} {
		var g privateDNSTemplateGenerator
		server := newPageServer(t, map[string]http.HandlerFunc{"/instances/dns/dnszones": jsonResponse(`{"dnszones":[{"id":"one"}],` + next + `}`)})
		err := g.addInstances(server.URL, "token", []models.ServiceInstanceV2{{ServiceInstance: models.ServiceInstance{MetadataType: &models.MetadataType{ID: "crn", Guid: "dns"}, Name: "dns"}}})
		if err == nil {
			t.Errorf("accepted %s", next)
		}
	}
}

type overlappingKeys struct{ keyPages }

func (o overlappingKeys) GetKeys(ctx context.Context, limit, offset int) (*kp.Keys, error) {
	if offset == 0 {
		return o.keyPages.GetKeys(ctx, limit, offset)
	}
	page, err := o.keyPages.GetKeys(ctx, limit, 0)
	page.Keys = page.Keys[:1]
	return page, err
}

func TestOverlappingKeys(t *testing.T) {
	var g KPGenerator
	if err := g.addKeys(overlappingKeys{}, "kms"); err == nil {
		t.Fatal("accepted repeated key from the second page")
	}
}

func TestCISRangeApps(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusForbidden} {
		handler := func(w http.ResponseWriter, r *http.Request) {
			page := r.URL.Query().Get("page")
			if page == "2" && status != http.StatusOK {
				http.Error(w, "refused", status)
				return
			}
			if page == "3" {
				jsonResponse(`{"result":[]}`)(w, r)
				return
			}
			jsonResponse(fmt.Sprintf(`{"result":[{"id":%q}]}`, page))(w, r)
		}
		g, err := importCIS(t, "/zones/one/range/apps", handler)
		if status != http.StatusOK {
			if err == nil {
				t.Fatal("suppressed later page refusal")
			}
			continue
		}
		var apps int
		for _, r := range g.Resources {
			if r.InstanceInfo.Type == "ibm_cis_range_app" {
				apps++
			}
		}
		if err != nil || apps != 2 {
			t.Fatalf("range applications: %v, %v", resourceIDs(g.Resources), err)
		}
	}
}
