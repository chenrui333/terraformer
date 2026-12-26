// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

// State matching does not imply safe adoption: these APIs also expose
// managed defaults, shared resources, and split or inline ownership.
func init() {
	Register("aws_route_table", Capability{Service: "route_table", Fields: []string{"main", "route_count"}, StateID: lazyregexp.New(`^rtb-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_route_table_association", Capability{Service: "route_table", Fields: []string{"state"}, StateID: lazyregexp.New(`^rtbassoc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_egress_only_internet_gateway", Capability{Service: "vpc_network", Fields: []string{"attached"}, StateID: lazyregexp.New(`^eigw-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_internet_gateway", Capability{Service: "igw", Fields: []string{"attached"}, StateID: lazyregexp.New(`^igw-(?:[0-9a-f]{8}|[0-9a-f]{17})$`), ImportByID: true})
	Register("aws_eip", Capability{Service: "eip", Fields: []string{"domain"}, StateID: lazyregexp.New(`^eipalloc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_nat_gateway", Capability{Service: "nat", Fields: []string{"state", "connectivity_type", "availability_mode", "address_count"}, StateID: lazyregexp.New(`^nat-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_network_acl", Capability{Service: "nacl", Fields: []string{"default", "entry_count"}, StateID: lazyregexp.New(`^acl-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_vpc_security_group_ingress_rule", Capability{Service: "sg", Fields: []string{"protocol", "from_port", "to_port", "cidr_ipv4", "cidr_ipv6", "peering_status"}, StateID: lazyregexp.New(`^sgr-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_vpc_security_group_egress_rule", Capability{Service: "sg", Fields: []string{"protocol", "from_port", "to_port", "cidr_ipv4", "cidr_ipv6", "peering_status"}, StateID: lazyregexp.New(`^sgr-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_ec2_managed_prefix_list", Capability{Service: "vpc_network", Fields: []string{"address_family", "max_entries", "state"}, StateID: lazyregexp.New(`^pl-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_vpc_endpoint", Capability{Service: "vpc_endpoint", Fields: []string{"state", "endpoint_type", "private_dns_enabled", "service_region", "service", "ip_address_type"}, StateID: lazyregexp.New(`^vpce-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_vpc_endpoint_service", Capability{Service: "vpc_endpoint_service", Fields: []string{"state", "acceptance_required", "supported_ip_address_types"}, StateID: lazyregexp.New(`^vpce-svc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_vpc_peering_connection", Capability{Service: "vpc_peering", Fields: []string{"state"}, StateID: lazyregexp.New(`^pcx-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_ec2_transit_gateway", Capability{Service: "transit_gateway", Fields: []string{"state", "amazon_side_asn", "auto_accept_shared_attachments", "default_route_table_association", "default_route_table_propagation", "dns_support", "security_group_referencing_support", "vpn_ecmp_support"}, StateID: lazyregexp.New(`^tgw-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_ec2_transit_gateway_vpc_attachment", Capability{Service: "transit_gateway", Fields: []string{"state", "association_state"}, StateID: lazyregexp.New(`^tgw-attach-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_ram_resource_share", Capability{Service: "ram", Fields: []string{"state", "allow_external_principals", "feature_set"}, StateID: lazyregexp.New(`^arn:aws(?:-[a-z0-9-]+)?:ram:[a-z0-9-]+:[0-9]{12}:resource-share/[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)})
	Register("aws_route53_zone", Capability{Service: "route53", Global: true, Fields: []string{"private"}, StateID: lazyregexp.New(`^Z[A-Z0-9]+$`), ImportByID: true})
	// Discovery retains unusual DNS spellings. Adoption further restricts the
	// comparable subset to unambiguous fully qualified record keys.
	Register("aws_route53_record", Capability{Service: "route53", Global: true, Fields: []string{"type", "ttl", "alias", "routing_policy", "weight", "failover", "evaluate_target_health"}, StateID: lazyregexp.New(`(?s)^Z[A-Z0-9]+/.+/.+$`)})
}
