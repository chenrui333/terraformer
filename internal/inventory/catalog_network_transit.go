// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	Register("aws_ec2_transit_gateway_route_table", Capability{Service: "transit_gateway", fields: "state default_association default_propagation", StateID: lazyregexp.New(`^tgw-rtb-[0-9a-f]{17}$`), ImportByID: true})
	// The provider uses an underscore rather than the inventory slash.
	binding := lazyregexp.New(`^tgw-rtb-[0-9a-f]{17}/tgw-attach-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)
	Register("aws_ec2_transit_gateway_route", Capability{Service: "transit_gateway", fields: "state destination_cidr", StateID: lazyregexp.New(`^tgw-rtb-[0-9a-f]{17}/[0-9a-f.:]+/[0-9]+$`)})
	Register("aws_ec2_transit_gateway_route_table_association", Capability{Service: "transit_gateway", fields: "state resource_type", StateID: binding})
	Register("aws_ec2_transit_gateway_route_table_propagation", Capability{Service: "transit_gateway", fields: "state resource_type", StateID: binding})
}
