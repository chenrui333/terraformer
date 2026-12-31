// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	const id = `[0-9a-z]{8,64}$`
	resolver := func(kind string, pattern string, fields string) {
		var set flags
		if kind == "firewall_rule_group" || kind == "query_log_config" {
			set = importByID
		}
		register("aws_route53_resolver_"+kind, "route53_resolver", `^`+pattern+id, fields, set)
	}
	resolver("endpoint", `rslvr-[a-z]+-`, "status direction resolver_endpoint_type protocols ip_address_count rni_enhanced_metrics_enabled target_name_server_metrics_enabled")
	resolver("query_log_config", `rqlc-`, "status destination_service share_status")
	resolver("query_log_config_association", `rqlca-`, "status")
	resolver("firewall_rule_group", `rslvr-frg-`, "status rule_count share_status")
	resolver("firewall_rule_group_association", `rslvr-frgassoc-`, "status priority mutation_protection")
	// AWS creates rules and associations with descriptive IDs. The importer
	// skips them, but rules and VPCs still refer to them.
	register("aws_route53_resolver_rule", "route53_resolver", `^rslvr-(?:rr-`+id+`|autodefined-rr-[0-9a-z-]+$)`, "status rule_type domain_name target_count share_status", 0)
	register("aws_route53_resolver_rule_association", "route53_resolver", `^rslvr-(?:rrassoc-`+id+`|autodefined-assoc-[0-9a-z-]+$)`, "status", 0)
}
