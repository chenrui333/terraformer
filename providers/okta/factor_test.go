// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/okta/terraform-provider-okta/sdk"
)

func TestTOTPProfileKeepsItsAlgorithm(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/org/factors" {
			writeOktaJSON(t, w, []map[string]any{{"id": "hotp", "factorType": "token:hotp", "provider": "CUSTOM", "status": "ACTIVE"}})
			return
		}
		writeOktaJSON(t, w, []map[string]any{{"id": "profile-1", "name": "Example", "settings": map[string]any{
			"timeBased": true, "otpLength": 8, "timeStep": 30, "acceptableAdjacentIntervals": 5, "encoding": "base64", "hmacAlgorithm": "HMacSHA256",
		}}})
	}))
	defer server.Close()
	client := newTestOktaSupplement(t, server)

	factors, _, err := getListFactors(t.Context(), client)
	if err != nil {
		t.Fatal(err)
	}
	resources, err := FactorGenerator{}.createResources(t.Context(), factors, client)
	if err != nil {
		t.Fatal(err)
	}
	if len(resources) != 2 || resources[1].InstanceInfo.Type != "okta_factor_totp" || resources[1].InstanceState.ID != "profile-1" {
		t.Fatalf("got %d resources, want the factor and its profile", len(resources))
	}
	for field, want := range map[string]any{
		"name": "Example", "otp_length": 8, "time_step": 30, "clock_drift_interval": 5,
		"shared_secret_encoding": "base64", "hmac_algorithm": "HMacSHA256",
	} {
		if got := resources[1].AdditionalFields[field]; got != want {
			t.Errorf("%s = %#v, want %#v", field, got, want)
		}
	}
}

func newTestOktaSupplement(t *testing.T, server *httptest.Server) *sdk.APISupplement {
	t.Helper()
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	// The SDK accepts only HTTPS organization URLs.
	_, client, err := sdk.NewClient(t.Context(), sdk.WithOrgUrl("https://example.okta.com"), sdk.WithToken("test-token"), sdk.WithCache(false),
		sdk.WithHttpClientPtr(&http.Client{Transport: oktaRedirect{target}}))
	if err != nil {
		t.Fatal(err)
	}
	return &sdk.APISupplement{RequestExecutor: client.CloneRequestExecutor()}
}

type oktaRedirect struct{ target *url.URL }

func (o oktaRedirect) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = o.target.Scheme, o.target.Host
	return http.DefaultTransport.RoundTrip(r)
}
