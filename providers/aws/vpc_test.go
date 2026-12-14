// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/zclconf/go-cty/cty"
)

func TestVPCPostConvertHookIPv6Netmask(t *testing.T) {
	const mask = "ipv6_netmask_length"
	typ := cty.Object(map[string]cty.Type{mask: cty.Number, "ipv6_ipam_pool_id": cty.String, "ipv6_cidr_block": cty.String})
	for _, tc := range []struct {
		name  string
		attrs map[string]string
		want  string
	}{
		{"IPv4 only", map[string]string{mask: "0"}, ""},
		{"explicit CIDR", map[string]string{mask: "0", "ipv6_ipam_pool_id": "ipam-pool-123", "ipv6_cidr_block": "2001:db8::/56"}, ""},
		{"IPAM allocation", map[string]string{mask: "56", "ipv6_ipam_pool_id": "ipam-pool-123"}, "56"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vpc := terraformutils.NewResource("vpc-123", "example", "aws_vpc", "aws", tc.attrs, nil, nil)
			if err := vpc.ParseTFstate(terraformutils.NewFlatmapParser(tc.attrs, nil, nil), typ); err != nil {
				t.Fatal(err)
			}
			original := tc.attrs[mask]
			var generator VpcGenerator
			generator.Resources = []terraformutils.Resource{vpc}
			if err := generator.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			got := generator.Resources[0]
			if value, present := got.Item[mask]; present != (tc.want != "") || present && value != tc.want {
				t.Errorf("unexpected IPv6 netmask in config: %v", got.Item)
			}
			for key, value := range tc.attrs {
				if key != mask && got.Item[key] != value {
					t.Errorf("lost %s in config: %v", key, got.Item)
				}
			}
			if got.InstanceState.Attributes[mask] != original {
				t.Error("changed provider state")
			}
		})
	}
}
