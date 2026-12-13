// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"google.golang.org/api/option"
	"google.golang.org/api/storage/v1"
)

func TestGCSLegacyOwnership(t *testing.T) {
	p := GCPProvider{}
	for _, typ := range []string{"storage_bucket_iam_binding", "storage_bucket_iam_policy", "storage_bucket_acl", "storage_default_object_acl", "storage_bucket_iam_member"} {
		for _, prefix := range []string{"", "google_"} {
			filters := []string{"Type=storage_bucket_iam_member;Name=role;Value=roles/storage.objectViewer", prefix + typ + "=bucket-only"}
			if err := p.ValidateFilters(filters, []string{"gcs"}); err == nil || !strings.Contains(err.Error(), "docs/gcp.md") {
				t.Errorf("accepted legacy filter %s: %v", typ, err)
			}
		}
		legacy := terraformutils.NewSimpleResource("bucket-only", "bucket-only", "google_"+typ, "google", nil)
		if err := p.ValidateImportPlan(map[string][]terraformutils.Resource{"gcs": {legacy}}); err == nil {
			t.Errorf("accepted legacy plan for %s", typ)
		}
	}
}

func TestGCSScopedDiscovery(t *testing.T) {
	var otherCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/b":
			fmt.Fprint(w, `{"items":[{"name":"demo"},{"name":"other"}]}`)
		case "/b/other/iam":
			otherCalls.Add(1)
			fmt.Fprint(w, `{"bindings":[]}`)
		case "/b/demo/iam":
			fmt.Fprint(w, `{"bindings":[{"role":"projects/demo/roles/custom","members":["principal://iam.googleapis.com/Pool/Subject","user:a@example.org","user:a@example.org"]}]}`)
		default:
			t.Errorf("requested unrelated API %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	ctx := context.Background()
	client, err := storage.NewService(ctx, option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	const id = "b/demo/projects/demo/roles/custom/principal://iam.googleapis.com/Pool/Subject"
	for _, provider := range []string{"google", "google-beta"} {
		g := GcsGenerator{}
		g.SetProviderName(provider)
		g.SetArgs(map[string]interface{}{"project": "demo"})
		for _, tt := range []struct{ filter, want string }{
			{"storage_bucket=demo", "demo"},
			{"google_storage_bucket_iam_member='" + id + "'", id},
			{"Type=storage_bucket_iam_member;Name=member;Value='user:a@example.org'", "b/demo/projects/demo/roles/custom/user:a@example.org"},
		} {
			if err := g.ParseFilters([]string{tt.filter}); err != nil {
				t.Fatal(err)
			}
			g.Resources, err = g.createBucketsResources(ctx, client)
			if err != nil {
				t.Fatal(err)
			}
			g.InitialCleanup()
			g.PostRefreshCleanup()
			if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != tt.want {
				t.Errorf("%s %s: got %v", provider, tt.filter, g.Resources)
			}
		}
	}
	if got := otherCalls.Load(); got != 2 {
		t.Errorf("expected only the two member-name scans to query other bucket IAM; got %d calls", got)
	}
}

func TestGCSAmbiguousCondition(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"version":3,"bindings":[
			{"role":"roles/storage.admin","members":["user:a@example.org"],"condition":{"title":"same","expression":"true"}},
			{"role":"roles/storage.admin","members":["user:a@example.org"],"condition":{"title":"same","expression":"false"}}
		]}`)
	}))
	t.Cleanup(server.Close)
	ctx := context.Background()
	client, err := storage.NewService(ctx, option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	g := GcsGenerator{}
	resources, err := g.createBucketIAMResources(ctx, client, &storage.Bucket{Name: "demo"})
	if err == nil || !strings.Contains(err.Error(), "ambiguous") || len(resources) != 0 {
		t.Fatalf("expected ambiguous grants to fail discovery, got %v, %v", resources, err)
	}
}
