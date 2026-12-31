// SPDX-License-Identifier: Apache-2.0

package inventory

// An importable key does not imply safe adoption: these APIs also expose
// managed defaults, shared resources, and split or inline ownership.
func init() {
	register("aws_route_table", "route_table", `^rtb-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "main route_count", importByID)
	register("aws_route_table_association", "route_table", `^rtbassoc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "state", 0)
	register("aws_egress_only_internet_gateway", "vpc_network", `^eigw-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "attached", importByID)
	register("aws_internet_gateway", "igw", `^igw-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "attached", importByID)
	register("aws_eip", "eip", `^eipalloc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "domain", 0)
	register("aws_nat_gateway", "nat", `^nat-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "state connectivity_type availability_mode address_count", importByID)
	register("aws_network_acl", "nacl", `^acl-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "default entry_count", importByID)
	register("aws_vpc_security_group_ingress_rule", "sg", `^sgr-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "protocol from_port to_port cidr_ipv4 cidr_ipv6 peering_status", 0)
	register("aws_vpc_security_group_egress_rule", "sg", `^sgr-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "protocol from_port to_port cidr_ipv4 cidr_ipv6 peering_status", 0)
	register("aws_ec2_managed_prefix_list", "vpc_network", `^pl-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "address_family max_entries state", importByID)
	register("aws_vpc_endpoint", "vpc_endpoint", `^vpce-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "state endpoint_type private_dns_enabled service_region service ip_address_type", importByID)
	register("aws_vpc_endpoint_service", "vpc_endpoint_service", `^vpce-svc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "state acceptance_required supported_ip_address_types", importByID)
	register("aws_vpc_peering_connection", "vpc_peering", `^pcx-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "state", importByID)
	register("aws_ec2_transit_gateway", "transit_gateway", `^tgw-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "state amazon_side_asn auto_accept_shared_attachments default_route_table_association default_route_table_propagation dns_support security_group_referencing_support vpn_ecmp_support", importByID)
	register("aws_ec2_transit_gateway_vpc_attachment", "transit_gateway", `^tgw-attach-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "state association_state", importByID)
	register("aws_ram_resource_share", "ram", `^arn:aws(?:-[a-z0-9-]+)?:ram:[a-z0-9-]+:[0-9]{12}:resource-share/[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`, "state allow_external_principals feature_set", 0)
	register("aws_route53_zone", "route53", `^Z[A-Z0-9]+$`, "private", global|importByID)
	// Discovery retains unusual DNS spellings. Adoption further restricts the
	// comparable subset to unambiguous fully qualified record keys.
	register("aws_route53_record", "route53", `(?s)^Z[A-Z0-9]+/.+/.+$`, "type ttl alias routing_policy weight failover evaluate_target_health", global)
}
