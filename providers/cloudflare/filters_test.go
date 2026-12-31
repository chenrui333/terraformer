// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// Discovery accepts full type names, so the cleanup must know them too.
func TestFullTypeNameSelectsOneObject(t *testing.T) {
	const kind = "cloudflare_zero_trust_device_custom_profile"
	for _, filter := range []string{"zero_trust_device_custom_profile=one", kind + "=one", "Type=" + kind + ";Name=id;Value=one"} {
		g := &ZeroTrustDeviceDLPGenerator{}
		g.SetProviderName("cloudflare")
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		if err := g.runZeroTrustDeviceDLPDiscoveries([]zeroTrustDeviceDLPDiscovery{{name: "profiles", resourceTypes: []string{kind}, resources: &g.Resources, discover: func() error {
			for _, id := range []string{"one", "two"} {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(id, id, kind, "cloudflare", nil))
			}
			return nil
		}}}, g.Filter); err != nil {
			t.Fatal(err)
		}
		g.InitialCleanup()
		if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "one" {
			t.Errorf("%s: kept %d objects", filter, len(g.Resources))
		}
	}
}

// A filter for a zone says nothing about devices.
func TestFilterForAnotherServiceKeepsDevices(t *testing.T) {
	const kind = "cloudflare_zero_trust_device_custom_profile"
	for filter, want := range map[string]int{"cloudflare_zone=x": 1, "zone=x": 1, "zero_trust_dlp_settings=x": 0} {
		g := &ZeroTrustDeviceDLPGenerator{}
		g.SetProviderName("cloudflare")
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		if err := g.runZeroTrustDeviceDLPDiscoveries([]zeroTrustDeviceDLPDiscovery{
			{name: "profiles", resourceTypes: []string{kind}, resources: &g.Resources, discover: func() error {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource("one", "one", kind, "cloudflare", nil))
				return nil
			}},
			{name: "settings", resourceTypes: []string{"cloudflare_zero_trust_dlp_settings"}, resources: &g.Resources, discover: func() error { return nil }},
		}, g.Filter); err != nil {
			t.Fatal(err)
		}
		if len(g.Resources) != want {
			t.Errorf("%s: got %d profiles, want %d", filter, len(g.Resources), want)
		}
	}
}

// The import ID of an object names its account or zone, too.
func TestScopedImportIDSelectsOneObject(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/accounts/account-123/devices/policies":
			_, _ = io.WriteString(w, `{"success":true,"result":[{"policy_id":"one","name":"One"},{"policy_id":"two","name":"Two"}]}`)
		case strings.HasSuffix(r.URL.Path, "/settings/min_tls_version"):
			_, _ = io.WriteString(w, `{"success":true,"result":{"id":"min_tls_version","editable":true,"modified_on":"2026-05-17T12:00:00Z","value":"1.2"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"success":false,"errors":[{"code":1000,"message":"not found"}]}`)
		}
	}))
	defer server.Close()
	api, err := cf.NewWithAPIToken("token", cf.BaseURL(server.URL), cf.UsingRetryPolicy(0, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	check := func(g terraformutils.ServiceGenerator, filter, want string, discover func() error) {
		t.Helper()
		var skips importreport.Skips
		g.CollectSkips(&skips)
		g.SetProviderName("cloudflare")
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		found := terraformutils.NewFilterCheck([]string{filter}, g)
		if err := discover(); err != nil {
			t.Fatal(err)
		}
		found.Discovered(g, &skips)
		g.InitialCleanup()
		if got := g.GetResources(); len(got) != 1 || got[0].InstanceState.ID != want || !found.Requests()[0].Found {
			t.Errorf("%s: kept %d objects, want %s", filter, len(got), want)
		}
	}
	devices := &ZeroTrustDeviceDLPGenerator{}
	check(devices, "cloudflare_zero_trust_device_custom_profile=account-123/one", "one", func() error {
		return devices.appendDeviceCustomProfileResources(t.Context(), api, "account-123")
	})
	settings := &SettingsGenerator{}
	check(settings, "zone_setting=zone-1/min_tls_version", "min_tls_version", func() error {
		for _, zone := range []string{"zone-1", "zone-2"} {
			if err := settings.appendZoneSettingResources(t.Context(), api, cf.Zone{ID: zone, Name: zone + ".example"}); err != nil {
				return err
			}
		}
		return nil
	})
}
