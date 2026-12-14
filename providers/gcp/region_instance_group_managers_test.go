// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"google.golang.org/api/compute/v1"
)

func TestGCPRegionInstanceGroupDiagnostics(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "data source") || !strings.Contains(err.Error(), "regionInstanceGroupManagers") || strings.Contains(err.Error(), "private-value") {
			t.Errorf("want data source diagnostic and manager guidance without filter values, got %v", err)
		}
	}
	for _, variant := range []string{"", "beta"} {
		p := GCPProvider{providerType: variant}
		if _, ok := p.GetSupportedService()["regionInstanceGroups"]; ok {
			t.Error("wildcard discovery includes a data source")
		}
		services := []string{"instanceGroups", "instanceGroupManagers", "regionInstanceGroupManagers"}
		for _, name := range services {
			if err := p.InitService(name, false); err != nil {
				t.Fatal(err)
			}
		}
		check(p.InitService("regionInstanceGroups", false))
		if p.GetService() != nil {
			t.Fatal("failed selection retained the previous manager")
		}
		check(p.ValidateFilters(nil, []string{"networks", "regionInstanceGroups"}))
		for _, raw := range []string{"compute_region_instance_group=private-value", "Type=google_compute_region_instance_group;Name=name;Value=private-value", "regionInstanceGroups=private-value"} {
			check(p.ValidateFilters([]string{"compute_instance_group=web", raw}, services))
		}
		check(p.ValidateImportPlan(map[string][]terraformutils.Resource{"regionInstanceGroups": nil}))
		group := terraformutils.NewSimpleResource("web", "web", "google_compute_region_instance_group", p.GetName(), nil)
		check(p.ValidateImportPlan(map[string][]terraformutils.Resource{"regionInstanceGroupManagers": {group}}))
	}
}

func TestGCPRegionInstanceGroupManagers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/projects/demo/regions/us-central1/instanceGroupManagers" {
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		switch r.URL.Query().Get("pageToken") {
		case "":
			fmt.Fprint(w, `{"items":[{"name":"other"}],"nextPageToken":"next"}`)
		case "next":
			fmt.Fprint(w, `{"items":[{"name":"web"}]}`)
		default:
			http.Error(w, "unexpected page", http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	ctx := context.Background()
	client := newTestComputeService(ctx, t, server.URL+"/")
	for _, variant := range []string{"", "beta"} {
		p := GCPProvider{providerType: variant, projectName: "demo", region: compute.Region{Name: "us-central1"}}
		if err := p.InitService("regionInstanceGroupManagers", false); err != nil {
			t.Fatal(err)
		}
		service := p.GetService()
		g := service.(*GCPFacade).service.(*RegionInstanceGroupManagersGenerator)
		rows, err := g.createResources(ctx, client.RegionInstanceGroupManagers.List("demo", "us-central1"))
		if err != nil || len(rows) != 2 {
			t.Fatalf("manager discovery: %v, %v", rows, err)
		}
		for _, raw := range []string{"compute_region_instance_group_manager=web", "google_compute_region_instance_group_manager=web", "Name=id;Value=web"} {
			if err := p.ValidateFilters([]string{raw}, []string{service.GetName()}); err != nil {
				t.Fatal(err)
			}
			if err := service.ParseFilters([]string{raw}); err != nil {
				t.Fatal(err)
			}
			service.SetResources(append([]terraformutils.Resource(nil), rows...))
			service.InitialCleanup()
			got := service.GetResources()
			if len(got) != 1 || got[0].InstanceState.ID != "web" || got[0].Provider != p.GetName() || got[0].InstanceInfo.Type != "google_compute_region_instance_group_manager" {
				t.Fatalf("%s %s: wrong managers: %v", p.GetName(), raw, got)
			}
			if wait := got[0].InstanceState.Attributes["wait_for_instances"]; wait != "false" {
				t.Errorf("direct refresh would plan a wait_for_instances change: got %q", wait)
			}
			if id := got[0].InstanceState.Meta["import_id"]; id != "projects/demo/regions/us-central1/instanceGroupManagers/web" {
				t.Errorf("wrong fallback import ID: %v", id)
			}
			if err := p.ValidateImportPlan(map[string][]terraformutils.Resource{service.GetName(): got}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestGCPManagerConnections(t *testing.T) {
	p := GCPProvider{}
	template := terraformutils.NewSimpleResource("tpl", "tpl", "google_compute_instance_template", "google", nil)
	template.InstanceState.Attributes["self_link"] = "template-url"
	for service, typ := range map[string]string{
		"instanceGroupManagers":       "google_compute_instance_group_manager",
		"regionInstanceGroupManagers": "google_compute_region_instance_group_manager",
	} {
		version := map[string]interface{}{"instance_template": "template-url"}
		manager := terraformutils.NewSimpleResource("web", "web", typ, "google", nil)
		manager.Item = map[string]interface{}{"version": []interface{}{version}}
		manager.InstanceState.Attributes["instance_group"] = "group-url"
		backend := map[string]interface{}{"group": "group-url"}
		terraformutils.ConnectServices(map[string][]terraformutils.Resource{
			service:             {manager},
			"instanceTemplates": {template},
			"backendServices":   {{Item: map[string]interface{}{"backend": []interface{}{backend}}}},
		}, true, p.GetResourceConnections())
		if version["instance_template"] != "${data.terraform_remote_state.instanceTemplates.outputs.google_compute_instance_template_"+template.ResourceName+"_self_link}" ||
			backend["group"] != "${data.terraform_remote_state."+service+".outputs."+manager.InstanceInfo.Type+"_"+manager.ResourceName+"_instance_group}" {
			t.Errorf("%s lost template or group reference: %v, %v", service, version, backend)
		}
	}
}
