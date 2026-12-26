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
	"github.com/chenrui333/terraformer/terraformutils"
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
					jsonResponse(`{"resources":[{"id":"b"}],"rows_count":1,"next_url":"/v2/resource_instances?start=second"}`)(w, r)
					return
				}
				if truncated {
					jsonResponse(`{"resources":[],"next_url":"?limit=1"}`)(w, r)
					return
				}
				jsonResponse(`{"resources":[{"id":"a"}],"rows_count":1,"next_url":""}`)(w, r)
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

func TestBluemixCountContracts(t *testing.T) {
	for _, tc := range []struct {
		name, catalog, instances string
	}{
		{"catalog ended early", `"count":2`, `"rows_count":1`},
		{"catalog page incomplete", `"resource_count":2`, `"rows_count":1`},
		{"wrong catalog offset", `"offset":1`, `"rows_count":1`},
		{"instances page incomplete", `"count":1`, `"rows_count":2`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := newPageServer(t, map[string]http.HandlerFunc{
				"/api/v1/":               jsonResponse(`{"resources":[{"kind":"service","name":"kms","id":"k"}],` + tc.catalog + `}`),
				"/v2/resource_instances": jsonResponse(`{"resources":[{"id":"a"}],` + tc.instances + `}`),
			})
			t.Setenv("IBMCLOUD_RESOURCE_CATALOG_API_ENDPOINT", server.URL)
			t.Setenv("IBMCLOUD_RESOURCE_CONTROLLER_API_ENDPOINT", server.URL)
			if got, err := serviceInstances(newIAMSession(t, nil), "kms"); err == nil || got != nil {
				t.Fatalf("accepted inconsistent counts: %v, %v", got, err)
			}
		})
	}
}

func TestRepeatedCatalogWrapper(t *testing.T) {
	server := newPageServer(t, map[string]http.HandlerFunc{
		"/api/v1/": jsonResponse(`{"count":2,"resource_count":2,"resources":[
			{"id":"object-storage-group","kind":"group","children":[{"kind":"iaas","name":"cloud-object-storage","id":"legacy"}]},
			{"id":"object-storage-group","kind":"group","children":[{"kind":"service","name":"cloud-object-storage","id":"modern"}]}
		]}`),
		"/v2/resource_instances": func(w http.ResponseWriter, r *http.Request) {
			jsonResponse(fmt.Sprintf(`{"resources":[{"id":%q}]}`, r.URL.Query().Get("resource_id")))(w, r)
		},
	})
	t.Setenv("IBMCLOUD_RESOURCE_CATALOG_API_ENDPOINT", server.URL)
	t.Setenv("IBMCLOUD_RESOURCE_CONTROLLER_API_ENDPOINT", server.URL)
	got, err := serviceInstances(newIAMSession(t, nil), "cloud-object-storage")
	if err != nil || len(got) != 2 || got[0].ID != "legacy" || got[1].ID != "modern" {
		t.Fatalf("missing service under repeated catalog group: %v, %v", got, err)
	}
}

func TestIncompleteUserDirectory(t *testing.T) {
	sess := newIAMSession(t, map[string]http.HandlerFunc{
		"/v2/accounts/account/users": jsonResponse(`{"total_results":2,"resources":[{"iam_id":"one"}]}`),
	})
	if users, err := listUsers(sess, "account"); err == nil || users != nil {
		t.Fatalf("accepted truncated directory: %v, %v", users, err)
	}
}

func TestSharedInstanceAddresses(t *testing.T) {
	cos, kp := COSGenerator{}, KPGenerator{}
	makeInventory := func() map[string][]terraformutils.Resource {
		return map[string][]terraformutils.Resource{
			"ibm_cos": {cos.loadCOS("cos-id", "Shared"), cos.loadCOS("unique-id", "distinct")},
			"ibm_kp":  {kp.loadKP("key-id", "shared")},
		}
	}
	var provider IBMProvider
	before := makeInventory()
	bucket := terraformutils.NewSimpleResource("bucket", "bucket", "ibm_cos_bucket", "ibm", nil)
	bucket.Item = map[string]interface{}{"resource_instance_id": "${" + before["ibm_cos"][0].InstanceInfo.Id + ".id}"}
	before["ibm_cos"] = append(before["ibm_cos"], bucket)
	got := provider.PostProcessImportResources(before)
	cosInstance, keyInstance := got["ibm_cos"][0], got["ibm_kp"][0]
	if cosInstance.ResourceName == keyInstance.ResourceName || cosInstance.InstanceInfo.Id == keyInstance.InstanceInfo.Id {
		t.Fatal("COS and Key Protect share one Terraform address")
	}
	if got["ibm_cos"][2].Item["resource_instance_id"] != "${"+cosInstance.InstanceInfo.Id+".id}" {
		t.Fatal("bucket still references the colliding instance")
	}
	if got["ibm_cos"][1].ResourceName != terraformutils.TfSanitize("distinct") {
		t.Fatal("renamed a unique resource instance")
	}
	again := provider.PostProcessImportResources(makeInventory())
	if again["ibm_cos"][0].ResourceName != cosInstance.ResourceName || again["ibm_kp"][0].ResourceName != keyInstance.ResourceName {
		t.Fatal("unstable cross-service qualification")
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
			"/vpcs":                     linkedPages("start", `"vpcs":[{"id":"other","name":"other"}]`, `"vpcs":[{"id":"chosen","name":"target"}]`),
			"/instances":                scoped(linkedPages("start", `"instances":[]`, `"instances":[{"id":"i","name":"vm","vpc":{"id":"chosen"},"primary_network_interface":{"id":"nic"}}]`)),
			"/floating_ips":             linkedPages("start", `"floating_ips":[{"id":"unused"}]`, `"floating_ips":[{"id":"ip","name":"ip","target":{"id":"nic"}}]`),
			"/security_groups":          scoped(linkedPages("start", `"security_groups":[]`, `"security_groups":[{"id":"sg","name":"sg"}]`)),
			"/security_groups/sg/rules": jsonResponse(`{"rules":[{"id":"rule","protocol":"all"},{"id":"individual","protocol":"gre"},{"id":"combined","protocol":"icmp_tcp_udp"},{"id":"any","protocol":"any"}]}`),
			"/subnets":                  scoped(linkedPages("start", `"subnets":[]`, `"subnets":[{"id":"s","name":"net","vpc":{"id":"chosen"}}]`)),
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
		requireResources(t, g.Resources, "ibm_is_vpc chosen", "ibm_is_instance i", "ibm_is_floating_ip ip", "ibm_is_security_group sg",
			"ibm_is_security_group_rule sg.rule", "ibm_is_security_group_rule sg.individual",
			"ibm_is_security_group_rule sg.combined", "ibm_is_security_group_rule sg.any", "ibm_is_subnet s")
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

func TestCISSharedScriptRoutes(t *testing.T) {
	g, err := importCIS(t, "/workers/scripts", jsonResponse(`{"result":[{"script":"shared","routes":[{"id":"one","script":"shared"},{"id":"two","script":"shared"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var action string
	var triggers int
	for _, r := range g.Resources {
		switch r.InstanceInfo.Type {
		case "ibm_cis_edge_functions_action":
			if action != "" {
				t.Fatal("one action emitted per route")
			}
			action = r.InstanceInfo.Id
		case "ibm_cis_edge_functions_trigger":
			triggers++
			deps := r.AdditionalFields["depends_on"].([]string)
			if action == "" || deps[len(deps)-1] != action {
				t.Fatalf("trigger dependencies %v, want %s", deps, action)
			}
		}
	}
	if triggers != 2 {
		t.Fatalf("got %d triggers for the shared script", triggers)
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
