// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"strings"
	"testing"

	"google.golang.org/api/cloudfunctions/v2"
	"google.golang.org/api/redis/v1"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// A location that Google cannot reach is reported beside a successful, but
// incomplete, list. Only a complete list without objects is an empty import.
func TestUnreachableLocations(t *testing.T) {
	const parent = "projects/demo/locations/us-central1"
	services := map[string]func(*testing.T, string) ([]terraformutils.Resource, error){}
	functions := func(t *testing.T, body string) (CloudFunctionsGenerator, *cloudfunctions.ProjectsLocationsFunctionsListCall) {
		client, err := cloudfunctions.NewService(t.Context(), jsonServer(t, map[string]string{"/v2/" + parent + "/functions": body})...)
		if err != nil {
			t.Fatal(err)
		}
		g := CloudFunctionsGenerator{}
		globalArgs(&g, "us-central1")
		return g, client.Projects.Locations.Functions.List(parent)
	}
	services["functions"] = func(t *testing.T, body string) ([]terraformutils.Resource, error) {
		g, list := functions(t, body)
		return g.createCloudFunctionsResources(t.Context(), list)
	}
	services["functions gen2"] = func(t *testing.T, body string) ([]terraformutils.Resource, error) {
		g, list := functions(t, strings.ReplaceAll(body, "GEN_1", "GEN_2"))
		return g.createCloudFunctions2ndGenResources(t.Context(), list)
	}
	services["instances"] = func(t *testing.T, body string) ([]terraformutils.Resource, error) {
		client, err := redis.NewService(t.Context(), jsonServer(t, map[string]string{"/v1/" + parent + "/instances": body})...)
		if err != nil {
			t.Fatal(err)
		}
		g := MemoryStoreGenerator{}
		globalArgs(&g, "us-central1")
		return g.createResources(t.Context(), client.Projects.Locations.Instances.List(parent))
	}
	for name, list := range services {
		t.Run(name, func(t *testing.T) {
			collection, _, _ := strings.Cut(name, " ")
			items := `"` + collection + `":[{"name":"` + parent + `/` + collection + `/app","environment":"GEN_1"}]`
			for _, body := range []string{`{"unreachable":["us-central1"]}`, `{` + items + `,"unreachable":["` + parent + `"]}`} {
				rows, err := list(t, body)
				if err == nil || len(rows) != 0 || !strings.Contains(importreport.ProviderFailure("discovery", err).Error(), "retry the import") {
					t.Errorf("%s: partial inventory succeeded with %v: %v", body, resourceIDs(rows), err)
				}
			}
			if rows, err := list(t, `{`+items+`,"nextPageToken":"again"}`); err == nil || !strings.Contains(err.Error(), "repeated page token") {
				t.Errorf("repeated token returned %v: %v", resourceIDs(rows), err)
			}
			if rows, err := list(t, `{`+items+`}`); err != nil || len(rows) != 1 {
				t.Errorf("complete inventory returned %v: %v", resourceIDs(rows), err)
			}
			if rows, err := list(t, `{}`); err != nil || len(rows) != 0 {
				t.Errorf("empty inventory returned %v: %v", resourceIDs(rows), err)
			}
		})
	}
}
