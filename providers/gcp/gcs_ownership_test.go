// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/zclconf/go-cty/cty"
	"google.golang.org/api/option"
	"google.golang.org/api/storage/v1"
)

func TestGCSMemberOwnership(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/b":
			fmt.Fprint(w, `{"items":[{"name":"demo","iamConfiguration":{"uniformBucketLevelAccess":{"enabled":true}}},{"name":"other","acl":[{"role":"OWNER","entity":"project-owners-123"}]}]}`)
		case "/b/demo/iam":
			if r.URL.Query().Get("optionsRequestedPolicyVersion") != "3" {
				t.Error("IAM discovery must request policy version 3 to preserve conditions")
			}
			fmt.Fprint(w, `{"version":3,"bindings":[
				{"role":"roles/storage.objectViewer","members":["user:A@example.org","user:b@example.org","deleted:user:x@example.org?uid=42"]},
				{"role":"roles/storage.objectCreator","members":["user:a@example.org"]},
				{"role":"roles/storage.objectViewer","members":["user:a@example.org"],"condition":{"title":"temp","description":"grant ${literal}","expression":"request.time < timestamp(\"2030-01-01T00:00:00Z\")"}}
			]}`)
		case "/b/other/iam":
			fmt.Fprint(w, `{"bindings":[{"role":"roles/storage.legacyBucketOwner","members":["projectOwner:demo"]},{"role":"roles/storage.objectViewer","members":["user:a@example.org"]}]}`)
		case "/b/demo/notificationConfigs":
			fmt.Fprint(w, `{"items":[{"id":"7"}]}`)
		case "/b/other/notificationConfigs":
			fmt.Fprint(w, `{}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	ctx := context.Background()
	client, err := storage.NewService(ctx, option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	g := GcsGenerator{}
	g.SetProviderName("google")
	g.SetArgs(map[string]interface{}{"project": "demo"})
	g.Resources, err = g.createBucketsResources(ctx, client)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"b/demo/roles/storage.objectViewer/user:a@example.org":                                                                        true,
		"b/demo/roles/storage.objectViewer/user:b@example.org":                                                                        true,
		"b/demo/roles/storage.objectCreator/user:a@example.org":                                                                       true,
		`b/demo/roles/storage.objectViewer/user:a@example.org/temp/grant ${literal}/request.time < timestamp("2030-01-01T00:00:00Z")`: true,
		"b/other/roles/storage.objectViewer/user:a@example.org":                                                                       true,
	}
	memberType := cty.Object(map[string]cty.Type{
		"bucket": cty.String, "member": cty.String, "role": cty.String,
		"condition": cty.List(cty.Object(map[string]cty.Type{"title": cty.String, "description": cty.String, "expression": cty.String})),
	})
	var members []terraformutils.Resource
	var bucketCount, notificationCount int
	for _, r := range g.Resources {
		switch r.InstanceInfo.Type {
		case "google_storage_bucket":
			bucketCount++
		case "google_storage_notification":
			notificationCount++
		case "google_storage_bucket_iam_member":
			if !want[r.InstanceState.ID] {
				t.Fatalf("unexpected or duplicate IAM member %s", r.InstanceState.ID)
			}
			delete(want, r.InstanceState.ID)
			if r.InstanceState.Attributes["condition.#"] == "1" && r.InstanceState.Meta["import_id"] != "b/demo roles/storage.objectViewer user:a@example.org temp" {
				t.Fatal("missing conditional IAM import fallback")
			}
			if err := r.ParseTFstate(terraformutils.NewFlatmapParser(r.InstanceState.Attributes, nil, nil), memberType); err != nil {
				t.Fatal(err)
			}
			members = append(members, r)
		default:
			t.Fatalf("unexpected authority: %s", r.InstanceInfo.Type)
		}
	}
	if len(want) != 0 || bucketCount != 2 || notificationCount != 1 {
		t.Fatalf("missing %v, got %d buckets and %d notifications", want, bucketCount, notificationCount)
	}
	g.Resources = members
	if err := g.ParseFilters([]string{"Type=storage_bucket_iam_member;Name=role;Value=roles/storage.objectViewer:roles/storage.objectCreator"}); err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	g.PostRefreshCleanup()
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if err := (GCPProvider{}).ValidateImportPlan(map[string][]terraformutils.Resource{"gcs": g.Resources}); err != nil {
		t.Fatal(err)
	}
	hcl, err := terraformutils.HclPrintResource(g.Resources, nil, "hcl", true)
	if err != nil {
		t.Fatal(err)
	}
	state, err := terraformutils.PrintTfState(g.Resources)
	if err != nil {
		t.Fatal(err)
	}
	var parsed terraformutils.TfStateV4
	if err := json.Unmarshal(state, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Resources) != 5 || strings.Count(string(hcl), `resource "google_storage_bucket_iam_member"`) != 5 || !strings.Contains(string(hcl), "grant $${literal}") {
		t.Fatalf("lost member or condition: %s", hcl)
	}
	for _, r := range parsed.Resources {
		if strings.Count(string(hcl), `"`+r.Name+`"`) != 1 {
			t.Errorf("missing or duplicate HCL address %s", r.Name)
		}
	}
	for _, r := range g.Resources {
		if r.InstanceState.Attributes["condition.#"] == "1" {
			delete(r.Item, "condition")
			if err := (GCPProvider{}).ValidateImportPlan(map[string][]terraformutils.Resource{"gcs": {r}}); err == nil {
				t.Fatal("lost IAM condition allowed an unconditional grant")
			}
		}
	}
}
