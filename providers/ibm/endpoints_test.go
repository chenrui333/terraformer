// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"strings"
	"testing"

	"github.com/IBM/continuous-delivery-go-sdk/v2/cdtoolchainv2"
	"github.com/IBM/go-sdk-core/v5/core"
)

func TestToolchainEndpoint(t *testing.T) {
	const variable = "IBMCLOUD_TOOLCHAIN_ENDPOINT"
	for _, tc := range []struct{ name, region, provider, sdk, want, err string }{
		{name: "default region", region: "us-south", want: "https://api.us-south.devops.cloud.ibm.com/toolchain/v2"},
		{name: "other region", region: "eu-de", want: "https://api.eu-de.devops.cloud.ibm.com/toolchain/v2"},
		{name: "new region", region: "new-region", err: variable},
		{name: "new region with provider variable", region: "new-region", provider: "https://a.example.test", sdk: "https://b.example.test", want: "https://a.example.test"},
		{name: "SDK variable", region: "eu-de", sdk: "https://b.example.test", want: "https://b.example.test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(variable, tc.provider)
			t.Setenv("CD_TOOLCHAIN_URL", tc.sdk)
			client, err := cdtoolchainv2.NewCdToolchainV2UsingExternalConfig(&cdtoolchainv2.CdToolchainV2Options{Authenticator: &core.NoAuthAuthenticator{}})
			if err != nil {
				t.Fatal(err)
			}
			err = useRegion(client, variable, cdtoolchainv2.DefaultServiceURL, tc.region, cdtoolchainv2.GetServiceURLForRegion)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("got %v", err)
				}
				return
			}
			if err != nil || client.GetServiceURL() != tc.want {
				t.Errorf("got %s, %v", client.GetServiceURL(), err)
			}
		})
	}
}
