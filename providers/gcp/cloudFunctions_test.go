// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"google.golang.org/api/cloudfunctions/v2"
	"google.golang.org/api/option"
)

func TestCreateCloudFunctionsResourcesReturnsListError(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "{\"error\":{\"message\":\"service unavailable\"}}", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)

	cloudFunctionsService := newTestCloudFunctionsService(ctx, t, server.URL+"/")
	_, err := (CloudFunctionsGenerator{}).createCloudFunctionsResources(ctx, cloudFunctionsService.Projects.Locations.Functions.List("projects/test-project/locations/us-central1"))
	if err == nil {
		t.Fatal("expected cloud functions gen1 list error")
	}
	if !strings.Contains(err.Error(), "list cloud functions gen1") {
		t.Fatalf("expected wrapped cloud functions gen1 list error, got %q", err)
	}
}

func TestCreateCloudFunctions2ndGenResourcesReturnsListError(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "{\"error\":{\"message\":\"service unavailable\"}}", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)

	cloudFunctionsService := newTestCloudFunctionsService(ctx, t, server.URL+"/")
	_, err := (CloudFunctionsGenerator{}).createCloudFunctions2ndGenResources(ctx, cloudFunctionsService.Projects.Locations.Functions.List("projects/test-project/locations/us-central1"))
	if err == nil {
		t.Fatal("expected cloud functions gen2 list error")
	}
	if !strings.Contains(err.Error(), "list cloud functions gen2") {
		t.Fatalf("expected wrapped cloud functions gen2 list error, got %q", err)
	}
}

func newTestCloudFunctionsService(ctx context.Context, t *testing.T, endpoint string) *cloudfunctions.Service {
	t.Helper()

	cloudFunctionsService, err := cloudfunctions.NewService(ctx, option.WithEndpoint(endpoint), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	return cloudFunctionsService
}

func TestSecondGenerationUpdatePolicyWithoutArguments(t *testing.T) {
	for count, want := range map[string]any{"1": []any{map[string]any{}}, "0": nil} {
		r := terraformutils.NewSimpleResource("orders", "orders", "google_cloudfunctions2_function", "google", nil)
		r.InstanceState.Attributes["build_config.0.on_deploy_update_policy.#"] = count
		build := map[string]any{"runtime": "go125"}
		r.Item = map[string]any{"name": "orders", "build_config": []any{build}}
		g := &CloudFunctionsGenerator{}
		g.Resources = []terraformutils.Resource{r}
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if got := build["on_deploy_update_policy"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s blocks: got %v, want %v", count, got, want)
		}
	}
}

func TestCloudFunctionUpdatePolicyWithoutArguments(t *testing.T) {
	for count, want := range map[string]any{"1": []any{map[string]any{}}, "0": nil} {
		r := terraformutils.NewSimpleResource("orders", "orders", "google_cloudfunctions_function", "google", nil)
		r.InstanceState.Attributes["on_deploy_update_policy.#"] = count
		r.Item = map[string]any{"name": "orders"}
		g := &CloudFunctionsGenerator{}
		g.Resources = []terraformutils.Resource{r}
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if got := g.Resources[0].Item["on_deploy_update_policy"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s blocks: got %v, want %v", count, got, want)
		}
	}
}
