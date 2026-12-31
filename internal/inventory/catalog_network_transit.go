// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	register("aws_ec2_transit_gateway_route_table", "transit_gateway", `^tgw-rtb-[0-9a-f]{17}$`, "state default_association default_propagation", importByID)
	// The provider uses an underscore rather than the inventory slash.
	binding := `^tgw-rtb-[0-9a-f]{17}/tgw-attach-(?:[0-9a-f]{8}|[0-9a-f]{17})$`
	register("aws_ec2_transit_gateway_route", "transit_gateway", `^tgw-rtb-[0-9a-f]{17}/[0-9a-f.:]+/[0-9]+$`, "state destination_cidr", 0)
	register("aws_ec2_transit_gateway_route_table_association", "transit_gateway", binding, "state resource_type", 0)
	register("aws_ec2_transit_gateway_route_table_propagation", "transit_gateway", binding, "state resource_type", 0)
}
