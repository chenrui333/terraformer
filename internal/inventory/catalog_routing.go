// SPDX-License-Identifier: Apache-2.0

package inventory

import "regexp"

func init() {
	Register("aws_vpn_gateway", Capability{Service: "vpn_gateway", Fields: []string{"state", "type", "amazon_side_asn"}, StateID: regexp.MustCompile(`^vgw-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_customer_gateway", Capability{Service: "customer_gateway", Fields: []string{"state", "type", "bgp_asn"}, StateID: regexp.MustCompile(`^cgw-(?:[0-9a-f]{8}|[0-9a-f]{17})$`)})
	Register("aws_vpc_endpoint_connection_notification", Capability{Service: "vpc_endpoint_service", Fields: []string{"state"}, StateID: regexp.MustCompile(`^vpce-nfn-[0-9a-f]{17}$`)})

	uuid := regexp.MustCompile(`^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	Register("aws_route53_health_check", Capability{Service: "route53", Global: true, Fields: []string{"type", "disabled", "failure_threshold", "request_interval", "port", "inverted"}, StateID: uuid})
	Register("aws_route53_query_log", Capability{Service: "route53", Global: true, StateID: uuid})
	Register("aws_route53_delegation_set", Capability{Service: "route53", Global: true, Fields: []string{"name_server_count"}, StateID: regexp.MustCompile(`^N[A-Z0-9]+$`)})

	const prefix = `^arn:aws(?:-[a-z0-9-]+)?:network-firewall:[a-z0-9-]+:[0-9]{12}:`
	const name = `/[A-Za-z0-9-]{1,128}$`
	Register("aws_networkfirewall_firewall", Capability{Service: "networkfirewall", Fields: []string{"state", "delete_protection", "firewall_policy_change_protection", "subnet_change_protection"}, StateID: regexp.MustCompile(prefix + `firewall` + name)})
	Register("aws_networkfirewall_firewall_policy", Capability{Service: "networkfirewall", Fields: []string{"state", "stateful_rule_order", "stateful_default_actions", "stateless_default_actions"}, StateID: regexp.MustCompile(prefix + `firewall-policy` + name)})
	Register("aws_networkfirewall_rule_group", Capability{Service: "networkfirewall", Fields: []string{"type"}, StateID: regexp.MustCompile(prefix + `state(?:ful|less)-rulegroup` + name)})
}
