// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	register("aws_vpc_dhcp_options", "vpc_network", `^dopt-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "domain_name domain_name_server_count amazon_provided_dns ntp_server_count netbios_name_server_count netbios_node_type ipv6_address_preferred_lease_time", importByID)
	// The provider imports by VPC ID but records both IDs in state.
	register("aws_vpc_dhcp_options_association", "vpc_network", `^dopt-(?:[0-9a-f]{8}|[0-9a-f]{17})-vpc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "", 0)
}
