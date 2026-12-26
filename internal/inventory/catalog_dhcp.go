// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	Register("aws_vpc_dhcp_options", Capability{Service: "vpc_network", Fields: []string{"domain_name", "domain_name_server_count", "amazon_provided_dns", "ntp_server_count", "netbios_name_server_count", "netbios_node_type", "ipv6_address_preferred_lease_time"}, StateID: lazyregexp.New(`^dopt-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	// The provider imports by VPC ID but records both IDs in state.
	Register("aws_vpc_dhcp_options_association", Capability{Service: "vpc_network", StateID: lazyregexp.New(`^dopt-(?:[0-9a-f]{8}|[0-9a-f]{17})-vpc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
}
