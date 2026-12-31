// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	register("aws_vpn_gateway", "vpn_gateway", `^vgw-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "state type amazon_side_asn", 0)
	register("aws_customer_gateway", "customer_gateway", `^cgw-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "state type bgp_asn", 0)
	register("aws_vpc_endpoint_connection_notification", "vpc_endpoint_service", `^vpce-nfn-[0-9a-f]{17}$`, "state", 0)

	uuid := `^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`
	register("aws_route53_health_check", "route53", uuid, "type disabled failure_threshold request_interval port inverted", global)
	register("aws_route53_query_log", "route53", uuid, "", global)
	register("aws_route53_delegation_set", "route53", `^N[A-Z0-9]+$`, "name_server_count", global)

	const prefix = `^arn:aws(?:-[a-z0-9-]+)?:network-firewall:[a-z0-9-]+:[0-9]{12}:`
	const name = `/[A-Za-z0-9-]{1,128}$`
	register("aws_networkfirewall_firewall", "networkfirewall", prefix+`firewall`+name, "state delete_protection firewall_policy_change_protection subnet_change_protection", importByID)
	register("aws_networkfirewall_firewall_policy", "networkfirewall", prefix+`firewall-policy`+name, "state stateful_rule_order stateful_default_actions stateless_default_actions", importByID)
	register("aws_networkfirewall_rule_group", "networkfirewall", prefix+`state(?:ful|less)-rulegroup`+name, "type", 0)
}
