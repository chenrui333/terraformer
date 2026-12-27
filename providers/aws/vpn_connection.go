// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

var VpnConnectionAllowEmptyValues = []string{"tags."}

type VpnConnectionGenerator struct {
	AWSService
}

func (g *VpnConnectionGenerator) createResources(vpncs *ec2.DescribeVpnConnectionsOutput) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, vpnc := range vpncs.VpnConnections {
		if vpnc.State == types.VpnStateDeleted || vpnc.State == types.VpnStateDeleting {
			g.countState("vpn_connection", StringValue(vpnc.VpnConnectionId), string(vpnc.State))
			continue
		}
		resources = append(resources, terraformutils.NewSimpleResource(
			StringValue(vpnc.VpnConnectionId),
			StringValue(vpnc.VpnConnectionId),
			"aws_vpn_connection",
			"aws",
			VpnConnectionAllowEmptyValues,
		))
	}
	return resources
}

// PostConvertHook keeps the tunnel keys out of configuration and state. AWS
// returns them in the device configuration, where the provider reads them on
// every refresh. All three fields are computed, and the provider sends a key
// only if the configuration changes it. Leaving them out rotates nothing.
func (g *VpnConnectionGenerator) PostConvertHook() error {
	for i := range g.Resources {
		r := &g.Resources[i]
		for _, key := range []string{"customer_gateway_configuration", "tunnel1_preshared_key", "tunnel2_preshared_key"} {
			if err := r.RemoveAttribute(key); err != nil {
				return err
			}
		}
		// The provider reads these for every connection, but rejects them as
		// arguments for the other gateway types.
		if r.InstanceState.Attributes["transit_gateway_id"] == "" {
			delete(r.Item, "enable_acceleration")
		}
		if r.InstanceState.Attributes["vpn_gateway_id"] != "" {
			delete(r.Item, "tunnel_bandwidth")
		}
		// AWS omits a tunnel option that has its default value. The provider
		// reads that as 0, which none of these arguments accept.
		for _, tunnel := range []string{"tunnel1_", "tunnel2_"} {
			for _, option := range []string{
				"dpd_timeout_seconds", "phase1_lifetime_seconds", "phase2_lifetime_seconds",
				"rekey_margin_time_seconds", "replay_window_size",
			} {
				if r.Item[tunnel+option] == "0" {
					delete(r.Item, tunnel+option)
				}
			}
		}
	}
	return nil
}

// Generate TerraformResources from AWS API,
// from each vpn connection create 1 TerraformResource.
// Need VpnConnectionId as ID for terraform resource
func (g *VpnConnectionGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*ec2SDKReader)(ec2.NewFromConfig(config))
	vpncs, err := svc.DescribeVpnConnections(context.TODO(), &ec2.DescribeVpnConnectionsInput{
		Filters: []types.Filter{
			{
				Name:   aws.String("state"),
				Values: []string{"pending", "available"},
			},
		},
	})
	if err != nil {
		return err
	}
	g.Resources = g.createResources(vpncs)
	return nil
}
