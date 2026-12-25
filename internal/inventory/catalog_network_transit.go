// SPDX-License-Identifier: Apache-2.0

package inventory

import "regexp"

func init() {
	Register("aws_ec2_transit_gateway_route_table", Capability{Service: "transit_gateway", Fields: []string{"state", "default_association", "default_propagation"}, StateID: regexp.MustCompile(`^tgw-rtb-[0-9a-f]{17}$`)})
	// These child keys identify observations, not provider state or import IDs.
	Register("aws_ec2_transit_gateway_route", Capability{Service: "transit_gateway", Fields: []string{"state", "destination_cidr"}})
	Register("aws_ec2_transit_gateway_route_table_association", Capability{Service: "transit_gateway", Fields: []string{"state", "resource_type"}})
	Register("aws_ec2_transit_gateway_route_table_propagation", Capability{Service: "transit_gateway", Fields: []string{"state", "resource_type"}})
}
