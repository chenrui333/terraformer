// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"google.golang.org/api/cloudkms/v1"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/option"
)

// Serve fixed JSON by path. Any other request fails the test.
func jsonServer(t *testing.T, responses map[string]string) []option.ClientOption {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := responses[r.URL.Path]
		switch {
		case !ok:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		case body == "":
			http.Error(w, `{"error":{"code":403,"message":"denied"}}`, http.StatusForbidden)
		default:
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, body)
		}
	}))
	t.Cleanup(server.Close)
	return []option.ClientOption{option.WithEndpoint(server.URL + "/"), option.WithoutAuthentication()}
}

func loadTestKeyRings(t *testing.T, region string, filters []string, responses map[string]string) (*KmsGenerator, error) {
	t.Helper()
	client, err := cloudkms.NewService(context.Background(), jsonServer(t, responses)...)
	if err != nil {
		t.Fatal(err)
	}
	g := &KmsGenerator{}
	g.SetProviderName("google")
	g.SetArgs(map[string]interface{}{"project": "demo", "region": compute.Region{Name: region}})
	if err := g.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	return g, g.loadKeyRings(context.Background(), client, "demo")
}

func idList(g interface{ ids() []string }) string { return strings.Join(g.ids(), " ") }

func (s *GCPService) ids() []string {
	ids := make([]string, 0, len(s.Resources))
	for _, r := range s.Resources {
		ids = append(ids, r.InstanceState.ID)
	}
	slices.Sort(ids)
	return ids
}

func TestKMSLocations(t *testing.T) {
	const root = "projects/demo/locations"
	ring := func(location, name string) string {
		return fmt.Sprintf(`{"keyRings":[{"name":"%s/%s/keyRings/%s"}]}`, root, location, name)
	}
	keys := func(ring, name string) string {
		return fmt.Sprintf(`{"cryptoKeys":[{"name":"%s/cryptoKeys/%s","labels":{"team":"a"}}]}`, ring, name)
	}
	east := root + "/us-east1/keyRings/apps"
	for _, tt := range []struct {
		name, region string
		filters      []string
		responses    map[string]string
		want         string
	}{
		{"region", "us-east1", nil, map[string]string{
			"/v1/" + root + "/us-east1/keyRings": ring("us-east1", "apps"),
			"/v1/" + east + "/cryptoKeys":        keys(east, "data"),
		}, east + " " + east + "/cryptoKeys/data"},
		{"global and multi-region", "", []string{"Type=kms_key_ring;Name=project;Value=demo"}, map[string]string{
			"/v1/" + root:                      `{"locations":[{"locationId":"global"},{"locationId":"us-east1"},{"locationId":"nam4"}]}`,
			"/v1/" + root + "/global/keyRings": ring("global", "autokey"),
			"/v1/" + root + "/nam4/keyRings":   ring("nam4", "dual"),
		}, root + "/nam4/keyRings/dual"},
		{"key in another ring", "us-east1", []string{"Type=kms_crypto_key;Name=key_ring;Value=" + root + "/us-east1/keyRings/other"}, map[string]string{
			"/v1/" + root + "/us-east1/keyRings": ring("us-east1", "apps"),
		}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g, err := loadTestKeyRings(t, tt.region, tt.filters, tt.responses)
			if err != nil {
				t.Fatal(err)
			}
			if got := idList(g); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			for _, r := range g.Resources {
				attrs := r.InstanceState.Attributes
				if r.InstanceInfo.Type == "google_kms_crypto_key" && (attrs["key_ring"] != east || attrs["name"] != "data" || attrs["labels.team"] != "a") {
					t.Fatalf("key cannot be read directly: %v", attrs)
				}
			}
		})
	}
}

// Autokey uses a plain word as the name of its ring, and so can a user.
func TestKMSAutokeyRingIsNotExpected(t *testing.T) {
	g := &KmsGenerator{}
	g.SetProviderName("google")
	g.SetArgs(map[string]interface{}{"project": "demo", "region": compute.Region{}})
	skips := &importreport.Skips{}
	g.CollectSkips(skips)
	client, err := cloudkms.NewService(t.Context(), jsonServer(t, map[string]string{
		"/v1/projects/demo/locations":                 `{"locations":[{"locationId":"global"}]}`,
		"/v1/projects/demo/locations/global/keyRings": `{"keyRings":[{"name":"projects/demo/locations/global/keyRings/autokey"}]}`,
	})...)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.loadKeyRings(t.Context(), client, "demo"); err != nil {
		t.Fatal(err)
	}
	if got := skips.All(); len(got) != 1 || got[0].Reason != importreport.ReasonOperatorInput {
		t.Errorf("counted %v", got)
	}
}

func TestKMSDiscoveryErrors(t *testing.T) {
	const root, ring = "/v1/projects/demo/locations", "projects/demo/locations/global/keyRings/apps"
	locations := `{"locations":[{"locationId":"global"}]}`
	for name, tt := range map[string]struct {
		responses map[string]string
		want      string
	}{
		"locations":      {map[string]string{root: ""}, "list kms locations"},
		"rings":          {map[string]string{root: locations, root + "/global/keyRings": ""}, "list kms key rings"},
		"keys":           {map[string]string{root: locations, root + "/global/keyRings": `{"keyRings":[{"name":"` + ring + `"}]}`, "/v1/" + ring + "/cryptoKeys": ""}, "list kms crypto keys"},
		"repeated token": {map[string]string{root: locations, root + "/global/keyRings": `{"nextPageToken":"again"}`}, "repeated page token"},
	} {
		t.Run(name, func(t *testing.T) {
			g, err := loadTestKeyRings(t, "", nil, tt.responses)
			if err == nil || !strings.Contains(err.Error(), tt.want) || len(g.Resources) != 0 {
				t.Fatalf("got %v with %d resources, want %q", err, len(g.Resources), tt.want)
			}
		})
	}
}
