// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	const id = `[0-9a-z]{8,64}$`
	resolver := func(kind string, pattern string, fields string) {
		Register("aws_route53_resolver_"+kind, Capability{Service: "route53_resolver", StateID: lazyregexp.New(`^` + pattern + id), fields: fields,
			ImportByID: kind == "firewall_rule_group" || kind == "query_log_config"})
	}
	resolver("endpoint", `rslvr-[a-z]+-`, "status direction resolver_endpoint_type protocols ip_address_count rni_enhanced_metrics_enabled target_name_server_metrics_enabled")
	resolver("query_log_config", `rqlc-`, "status destination_service share_status")
	resolver("query_log_config_association", `rqlca-`, "status")
	resolver("firewall_rule_group", `rslvr-frg-`, "status rule_count share_status")
	resolver("firewall_rule_group_association", `rslvr-frgassoc-`, "status priority mutation_protection")
	// AWS creates rules and associations with descriptive IDs. The importer
	// skips them, but rules and VPCs still refer to them.
	Register("aws_route53_resolver_rule", Capability{Service: "route53_resolver", StateID: lazyregexp.New(`^rslvr-(?:rr-` + id + `|autodefined-rr-[0-9a-z-]+$)`),
		fields: "status rule_type domain_name target_count share_status"})
	Register("aws_route53_resolver_rule_association", Capability{Service: "route53_resolver", StateID: lazyregexp.New(`^rslvr-(?:rrassoc-` + id + `|autodefined-assoc-[0-9a-z-]+$)`),
		fields: "status"})
}
