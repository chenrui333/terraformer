// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"google.golang.org/api/option"
	"google.golang.org/api/run/v2"
)

func TestCloudRunScopedDiscovery(t *testing.T) {
	ctx := context.Background()
	const id = "projects/demo/locations/us-central1/services/orders"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/"+id {
			t.Errorf("unexpected service lookup %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"name":%q,"terminalCondition":{"state":"CONDITION_SUCCEEDED"},"template":{"containers":[{"image":"gcr.io/demo/app:1"}]}}`, id)
	}))
	t.Cleanup(server.Close)
	client, err := run.NewService(ctx, option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	g := CloudRunGenerator{}
	g.SetProviderName("google")
	if err := g.ParseFilters([]string{"cloud_run_v2_service=projects/demo/locations/europe-west1/services/orders:" + id}); err != nil {
		t.Fatal(err)
	}
	if err := g.loadRunServices(ctx, client, "demo", "us-central1"); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != id || g.Resources[0].InstanceState.Attributes["location"] != "us-central1" {
		t.Fatalf("unexpected regional inventory: %v", g.Resources)
	}
	for _, path := range []string{"env.987.value", "startup_probe.0.http_get.0.http_headers.0.value", "args.1", "command.0"} {
		attrs := g.Resources[0].InstanceState.Attributes
		key := "template.0.containers.0." + path
		attrs[key] = "runtime-literal"
		if err := g.PostConvertHook(); err == nil {
			t.Errorf("accepted unsafe input added between discovery and refresh at %s", path)
		}
		delete(attrs, key)
	}
}
