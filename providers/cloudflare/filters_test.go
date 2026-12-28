// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

// Discovery accepts full type names, so the cleanup must know them too.
func TestFullTypeNameSelectsOneObject(t *testing.T) {
	const kind = "cloudflare_zero_trust_device_custom_profile"
	for _, filter := range []string{"zero_trust_device_custom_profile=one", kind + "=one", "Type=" + kind + ";Name=id;Value=one"} {
		g := &ZeroTrustDeviceDLPGenerator{}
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
