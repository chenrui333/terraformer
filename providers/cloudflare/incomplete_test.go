// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	"testing"

	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const refusedFeature = `{"success":false,"errors":[{"code":1,"message":"Gateway is not enabled for this zero trust account"}]}`

// pagedAPI answers the first page of every list, and the second as given.
func pagedAPI(t *testing.T, status int, second string) *cf.API {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "1" {
			_, _ = fmt.Fprint(w, `{"success":true,"result":[{"id":"one","name":"one"}],"result_info":{"page":1,"total_pages":2}}`)
			return
		}
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, second)
	}))
	t.Cleanup(server.Close)
	api, err := cf.NewWithAPIToken("test-token", cf.BaseURL(server.URL), cf.UsingRetryPolicy(0, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	return api
}

// A refusal of the second page must not pass for a feature that is not enabled.
func TestLaterPageRefusalFailsImport(t *testing.T) {
	gateway, settings := &ZeroTrustGatewayGenerator{}, &SettingsGenerator{}
	for name, load := range map[string]func(context.Context, *cf.API) error{
		"gateway": func(ctx context.Context, api *cf.API) error {
			return gateway.runZeroTrustGatewayDiscoveries([]zeroTrustGatewayDiscovery{{name: "lists", account: "account", discover: func() error {
				return gateway.appendZeroTrustListResources(ctx, api, "account")
			}}})
		},
		"account settings": func(ctx context.Context, api *cf.API) error {
			return settings.appendAccountSettingsResources(ctx, api, "account")
		},
		"security": func(ctx context.Context, api *cf.API) error {
			return new(CloudflareService).runCloudflareSecurityDiscoveries([]cloudflareSecurityDiscovery{{name: "rules", scope: "zone", discover: func() error {
				_, err := listCloudflareSecurityResources(ctx, api, "/rules")
				return err
			}}})
		},
	} {
		for _, status := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusBadRequest} {
			if err := load(t.Context(), pagedAPI(t, status, refusedFeature)); err == nil || !strings.Contains(err.Error(), "incomplete list") {
				t.Errorf("%s, HTTP %d: got %v, want an incomplete list", name, status, err)
			}
		}
	}
	if len(gateway.Resources)+len(settings.Resources) != 0 {
		t.Errorf("kept %d resources of incomplete lists", len(gateway.Resources)+len(settings.Resources))
	}
	api := pagedAPI(t, http.StatusOK, `{"success":true,"result":[{"id":"two","name":"two"}],"result_info":{"page":2,"total_pages":2}}`)
	if err := gateway.appendZeroTrustListResources(t.Context(), api, "account"); err != nil || len(gateway.Resources) != 2 {
		t.Errorf("complete list: got %d resources and %v, want 2", len(gateway.Resources), err)
	}
}

func TestSettingsReportFeaturesOutsidePlan(t *testing.T) {
	for _, tc := range []struct {
		status  int
		message string
		skips   []importreport.Skip
		fails   bool
	}{
		{http.StatusForbidden, "not entitled to this feature", []importreport.Skip{{Reason: importreport.ReasonUnavailable, Type: "cloudflare_argo_smart_routing", Lists: 1}}, false},
		{http.StatusNotFound, "no such setting", nil, false},
		{http.StatusForbidden, "Authentication error", nil, true},
		{http.StatusInternalServerError, "internal error", nil, true},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if strings.HasSuffix(r.URL.Path, "/argo/smart_routing") {
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprintf(w, `{"success":false,"errors":[{"code":1,"message":%q}]}`, tc.message)
				return
			}
			if id := path.Base(r.URL.Path); strings.HasSuffix(r.URL.Path, "/settings/"+id) {
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{"id": id, "value": "on"}}) // Every zone has these.
				return
			}
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"success":false,"errors":[{"code":1,"message":"no such setting"}]}`)
		}))
		api, err := cf.NewWithAPIToken("test-token", cf.BaseURL(server.URL), cf.UsingRetryPolicy(0, 0, 0))
		if err != nil {
			t.Fatal(err)
		}
		g, skips := &SettingsGenerator{}, &importreport.Skips{}
		g.CollectSkips(skips)
		err = g.appendZoneSettingsResources(t.Context(), api, cf.Zone{ID: "zone", Name: "example.com"})
		server.Close()
		if (err != nil) != tc.fails || !slices.Equal(skips.All(), tc.skips) {
			t.Errorf("HTTP %d %s: got skips %v and %v, want %v and failure %t", tc.status, tc.message, skips.All(), err, tc.skips, tc.fails)
		}
	}
}

// One parent answered, so the next refusal is not about the whole feature.
func TestRefusalAfterFoundResourcesFails(t *testing.T) {
	var resources []terraformutils.Resource
	discover := func() error {
		resources = append(resources, terraformutils.Resource{})
		return testCloudflareForbiddenError("feature is not available")
	}
	for name, err := range map[string]error{
		"certificates": new(CloudflareService).runCloudflareCertificateDiscoveries([]cloudflareCertificateDiscovery{{resources: &resources, discover: discover}}),
		"media":        new(CloudflareService).runCloudflareMediaPlatformDiscoveries([]cloudflareMediaPlatformDiscovery{{resources: &resources, discover: discover}}),
		"network edge": new(CloudflareService).runCloudflareNetworkEdgeDiscoveries([]cloudflareNetworkEdgeDiscovery{{resources: &resources, discover: discover}}),
		"device DLP":   new(CloudflareService).runZeroTrustDeviceDLPDiscoveries([]zeroTrustDeviceDLPDiscovery{{resources: &resources, discover: discover}}, nil),
	} {
		if err == nil || errors.Is(err, errCloudflareIncomplete) {
			t.Errorf("%s: got %v, want the refusal", name, err)
		}
	}
	if len(resources) != 0 {
		t.Errorf("kept %d partial resources", len(resources))
	}
}

// The server may return less than the page size that the request asks for.
func TestVirtualNetworksOfShortPages(t *testing.T) {
	g := &TunnelGenerator{}
	api := pagedAPI(t, http.StatusOK, `{"success":true,"result":[{"id":"two","name":"two"}],"result_info":{"page":2,"total_pages":2}}`)
	if err := g.appendTunnelVirtualNetworkResources(t.Context(), api, "account"); err != nil || len(g.Resources) != 2 {
		t.Errorf("got %d networks and %v, want 2", len(g.Resources), err)
	}
}

// Each certificate authority is asked on its own, so a refusal of one says
// nothing about the others.
func TestRefusedCertificateAuthorityKeepsOthers(t *testing.T) {
	for _, tc := range []struct {
		message string
		skips   []importreport.Skip
		fails   bool
	}{
		{"zone is not entitled to this certificate", []importreport.Skip{{Reason: importreport.ReasonUnavailable, Lists: 1}}, false},
		{"Authentication error", nil, true},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("mtls_certificate_id") == "refused" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = fmt.Fprintf(w, `{"success":false,"errors":[{"code":1,"message":%q}]}`, tc.message)
				return
			}
			_, _ = fmt.Fprint(w, `{"success":true,"result":{"hostnames":["api.example.com"]}}`)
		}))
		api, err := cf.NewWithAPIToken("test-token", cf.BaseURL(server.URL), cf.UsingRetryPolicy(0, 0, 0))
		if err != nil {
			t.Fatal(err)
		}
		g, skips := &CertificatesGenerator{}, &importreport.Skips{}
		g.CollectSkips(skips)
		err = g.runCloudflareCertificateDiscoveries([]cloudflareCertificateDiscovery{{resources: &g.Resources, discover: func() error {
			return g.appendCertificateAuthorityHostnameAssociationsResources(t.Context(), api, cf.Zone{ID: "zone", Name: "example.com"},
				[]cf.MTLSCertificate{{ID: "refused", CA: true}, {ID: "allowed", CA: true}})
		}}})
		server.Close()
		want := 2 // the managed and the allowed authority
		if tc.fails {
			want = 0
		}
		if (err != nil) != tc.fails || len(g.Resources) != want || !slices.Equal(skips.All(), tc.skips) {
			t.Errorf("%s: got %d resources, skips %v and %v, want %d, %v and failure %t", tc.message, len(g.Resources), skips.All(), err, want, tc.skips, tc.fails)
		}
	}
}
