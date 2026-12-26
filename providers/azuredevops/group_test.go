// SPDX-License-Identifier: Apache-2.0

package azuredevops

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

const azureDevOpsLocations = `{"count":3,"value":[
	{"id":"e81700f7-3be2-46de-8624-2eb35882fcaa","area":"Location","resourceName":"ResourceAreas","routeTemplate":"_apis/{resource}/{areaId}","minVersion":"1.0","maxVersion":"7.1","resourceVersion":1,"releasedVersion":"0.0"},
	{"id":"ebbe6af8-0b91-4c13-8cf1-777c14858188","area":"Graph","resourceName":"Groups","routeTemplate":"_apis/{area}/{resource}","minVersion":"4.0","maxVersion":"7.1","resourceVersion":1,"releasedVersion":"0.0"},
	{"id":"603fe2ac-9723-48b9-88ad-09305aa6c6e1","area":"core","resourceName":"projects","routeTemplate":"_apis/{resource}","minVersion":"1.0","maxVersion":"7.1","resourceVersion":1,"releasedVersion":"7.0"},
	{"id":"225f7195-f9c7-4d14-ab28-a83f7ff77e1f","area":"git","resourceName":"repositories","routeTemplate":"_apis/{area}/{resource}","minVersion":"1.0","maxVersion":"7.1","resourceVersion":1,"releasedVersion":"7.0"}]}`

// importAzureDevOps runs discovery against pages keyed by continuation token.
// A page is a JSON array and, after a |, the token of the next page.
func importAzureDevOps(t *testing.T, service, filter string, pages map[string]string) ([]terraformutils.Resource, error) {
	t.Helper()
	requested := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodOptions {
			_, _ = w.Write([]byte(azureDevOpsLocations))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/ResourceAreas") {
			// The SDK then uses the organization URL for every area.
			_, _ = w.Write([]byte(`{"count":0,"value":[]}`))
			return
		}
		token := r.URL.Query().Get("continuationToken")
		page, ok := pages[token]
		if requested[token]++; requested[token] > 1 {
			t.Errorf("page %q was requested again", token)
			ok = false
		}
		if !ok {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"denied"}`))
			return
		}
		items, next, _ := strings.Cut(page, "|")
		if next != "" {
			w.Header().Set("X-MS-ContinuationToken", next)
		}
		_, _ = strings.NewReader(`{"value":` + items + `}`).WriteTo(w)
	}))
	defer server.Close()

	p := &AzureDevOpsProvider{organizationURL: server.URL, personalAccessToken: "test-token"}
	if err := p.InitService(service, false); err != nil {
		t.Fatal(err)
	}
	if filter != "" {
		if err := p.Service.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
	}
	err := p.Service.InitResources()
	p.Service.InitialCleanup()
	return p.Service.GetResources(), err
}

func TestGroupPages(t *testing.T) {
	const first = `[{"descriptor":"vssgp.1","displayName":"One"}]|second`
	for name, tc := range map[string]struct {
		pages   map[string]string
		want    int
		wantErr bool
	}{
		"empty":          {map[string]string{"": `[]`}, 0, false},
		"single":         {map[string]string{"": `[{"descriptor":"vssgp.1","displayName":"One"}]`}, 1, false},
		"two":            {map[string]string{"": first, "second": `[{"descriptor":"vssgp.2","displayName":"Two"}]`}, 2, false},
		"repeated token": {map[string]string{"": first, "second": `[]|second`}, 0, true},
		"denied":         {map[string]string{"": first}, 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			resources, err := importAzureDevOps(t, "group", "", tc.pages)
			if (err != nil) != tc.wantErr || !tc.wantErr && len(resources) != tc.want {
				t.Fatalf("got %d groups, error %v", len(resources), err)
			}
		})
	}
}

func TestGroupWithoutDisplayName(t *testing.T) {
	resources, err := importAzureDevOps(t, "group", "", map[string]string{"": `[{"descriptor":"vssgp.1"}]`})
	if err != nil || len(resources) != 1 || resources[0].ResourceName != terraformutils.TfSanitize("vssgp.1") {
		t.Fatalf("got %v, %v; want an address from the descriptor", resources, err)
	}
	if _, err := importAzureDevOps(t, "group", "", map[string]string{"": `[{"displayName":"One"}]`}); err == nil {
		t.Fatal("a group without a descriptor was accepted")
	}
}

// Projects reuse group names, and a repository name is unique per project.
func TestSameNameInTwoProjects(t *testing.T) {
	for _, tc := range []struct{ service, first, second, page string }{
		{"group", "vssgp.blue", "vssgp.green", `[
			{"descriptor":"vssgp.blue","displayName":"Contributors"},
			{"descriptor":"vssgp.green","displayName":"Contributors"},
			{"descriptor":"vssgp.readers","displayName":"Readers"}]`},
		{"git_repository", "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222", `[
			{"id":"11111111-1111-1111-1111-111111111111","name":"Contributors"},
			{"id":"22222222-2222-2222-2222-222222222222","name":"Contributors"},
			{"id":"33333333-3333-3333-3333-333333333333","name":"Readers"}]`},
	} {
		t.Run(tc.service, func(t *testing.T) {
			pages := map[string]string{"": tc.page}
			addresses := func(filter string) map[string]string {
				resources, err := importAzureDevOps(t, tc.service, filter, pages)
				if err != nil {
					t.Fatal(err)
				}
				byID := map[string]string{}
				for _, r := range resources {
					if r.InstanceInfo.Id != r.InstanceInfo.Type+"."+r.ResourceName {
						t.Errorf("address %q does not match name %q", r.InstanceInfo.Id, r.ResourceName)
					}
					byID[r.InstanceState.ID] = r.ResourceName
				}
				return byID
			}
			all := addresses("")
			if len(all) != 3 || all[tc.first] == all[tc.second] {
				t.Fatalf("addresses = %v, want three distinct ones", all)
			}
			plain := terraformutils.TfSanitize("Contributors")
			for id, name := range all {
				if collides := id == tc.first || id == tc.second; collides != (name != terraformutils.TfSanitize("Readers")) || collides && !strings.HasPrefix(name, plain+"-") {
					t.Errorf("%s has address %s", id, name)
				}
			}
			if again := addresses(""); again[tc.first] != all[tc.first] || again[tc.second] != all[tc.second] {
				t.Error("addresses changed between imports")
			}
			// Selected alone, the object keeps the address it always had.
			if one := addresses(tc.service + "=" + tc.first); len(one) != 1 || one[tc.first] != plain {
				t.Errorf("filtered import = %v, want only %s", one, plain)
			}
		})
	}
}
