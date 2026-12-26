// SPDX-License-Identifier: Apache-2.0

package inventory

import "regexp"

// State matching does not imply safe adoption: these APIs also expose
// managed defaults, shared resources, and split or inline ownership.
func init() {
	Register("aws_route_table", Capability{Service: "route_table", Fields: []string{"main", "route_count"}, StateID: regexp.MustCompile(`^rtb-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_route_table_association", Capability{Service: "route_table", Fields: []string{"state"}, StateID: regexp.MustCompile(`^rtbassoc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_egress_only_internet_gateway", Capability{Service: "vpc_network", StateID: regexp.MustCompile(`^eigw-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_internet_gateway", Capability{Service: "igw", StateID: regexp.MustCompile(`^igw-(?:[0-9a-f]{8}|[0-9a-f]{17})$`), ImportByID: true})
	Register("aws_eip", Capability{Service: "eip", Fields: []string{"domain"}, StateID: regexp.MustCompile(`^eipalloc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_nat_gateway", Capability{Service: "nat", Fields: []string{"state", "connectivity_type", "availability_mode", "address_count"}, StateID: regexp.MustCompile(`^nat-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_network_acl", Capability{Service: "nacl", Fields: []string{"default", "entry_count"}, StateID: regexp.MustCompile(`^acl-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_vpc_security_group_ingress_rule", Capability{Service: "sg", Fields: []string{"protocol", "from_port", "to_port", "cidr_ipv4", "cidr_ipv6", "peering_status"}, StateID: regexp.MustCompile(`^sgr-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_vpc_security_group_egress_rule", Capability{Service: "sg", Fields: []string{"protocol", "from_port", "to_port", "cidr_ipv4", "cidr_ipv6", "peering_status"}, StateID: regexp.MustCompile(`^sgr-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_ec2_managed_prefix_list", Capability{Service: "vpc_network", Fields: []string{"address_family", "max_entries", "state"}, StateID: regexp.MustCompile(`^pl-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_vpc_endpoint", Capability{Service: "vpc_endpoint", Fields: []string{"state", "endpoint_type", "private_dns_enabled", "service_region"}, StateID: regexp.MustCompile(`^vpce-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_vpc_endpoint_service", Capability{Service: "vpc_endpoint_service", Fields: []string{"state", "acceptance_required"}, StateID: regexp.MustCompile(`^vpce-svc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_vpc_peering_connection", Capability{Service: "vpc_peering", Fields: []string{"state"}, StateID: regexp.MustCompile(`^pcx-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_ec2_transit_gateway", Capability{Service: "transit_gateway", Fields: []string{"state"}, StateID: regexp.MustCompile(`^tgw-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_ec2_transit_gateway_vpc_attachment", Capability{Service: "transit_gateway", Fields: []string{"state", "association_state"}, StateID: regexp.MustCompile(`^tgw-attach-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_ram_resource_share", Capability{Service: "ram", Fields: []string{"state", "allow_external_principals", "feature_set"}, StateID: regexp.MustCompile(`^arn:aws(?:-[a-z0-9-]+)?:ram:[a-z0-9-]+:[0-9]{12}:resource-share/[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)})
	Register("aws_route53_zone", Capability{Service: "route53", Global: true, Fields: []string{"private"}, StateID: regexp.MustCompile(`^Z[A-Z0-9]+$`), ImportByID: true})
	// Discovery retains unusual DNS spellings. Adoption further restricts the
	// comparable subset to unambiguous fully qualified record keys.
	Register("aws_route53_record", Capability{Service: "route53", Global: true, Fields: []string{"type", "ttl", "alias"}, StateID: regexp.MustCompile(`(?s)^Z[A-Z0-9]+/.+/.+$`)})
}
