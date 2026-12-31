// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	const (
		object = `(?:[0-9a-f]{8}|[0-9a-f]{17})`
		opaque = `[0-9a-z]{8,64}`
		bucket = `[A-Za-z0-9._-]{3,255}`
		vault  = `^[A-Za-z0-9_-]{2,50}$`
		name   = `[A-Za-z0-9_-]{1,64}`
		uuid   = `^[0-9a-z]{8}(?:-[0-9a-z]{4}){3}-[0-9a-z]{12}$`
	)
	for kind, setting := range map[string]struct{ prefix, fields string }{
		// AWS documents no format, and its examples disagree with the API.
		"config":               {`(?:rslvr-[a-z]+|rdsc)-`, "autodefined_reverse"},
		"dnssec_config":        {`(?:rslvr-[a-z]+|rdsc)-`, "validation_status"},
		"firewall_config":      {`(?:rslvr-[a-z]+|rdsc)-`, "firewall_fail_open"},
		"firewall_domain_list": {`rslvr-fdl-`, "status domain_count"},
	} {
		Register("aws_route53_resolver_"+kind, Capability{Service: "route53_resolver", StateID: lazyregexp.New(`^` + setting.prefix + opaque + `$`), fields: setting.fields, ImportByID: kind == "firewall_domain_list"})
	}
	Register("aws_route53_resolver_firewall_rule", Capability{Service: "route53_resolver", StateID: lazyregexp.New(`^rslvr-frg-` + opaque + `:rslvr-[a-z]+-` + opaque + `$`),
		fields: "action priority block_response block_override_dns_type block_override_ttl confidence_threshold dns_threat_protection firewall_domain_redirection_action"})

	Register("aws_backup_vault_policy", Capability{Service: "backup", StateID: lazyregexp.New(vault), fields: "statement_count deny_statement_count any_principal"})
	Register("aws_backup_vault_notifications", Capability{Service: "backup", StateID: lazyregexp.New(vault), fields: "backup_vault_events"})

	// ListBuckets leaves out directory buckets.
	for kind, fields := range map[string]string{
		"accelerate_configuration":      "status",
		"request_payment_configuration": "payer",
		"website_configuration":         "index_document error_document redirect_all_requests routing_rule_count",
	} {
		Register("aws_s3_bucket_"+kind, Capability{Service: "s3", Partial: true, StateID: lazyregexp.New(`^` + bucket + `$`), fields: fields})
	}
	for kind, fields := range map[string]string{
		"analytics_configuration":           "filtered export_configured",
		"intelligent_tiering_configuration": "status filtered archive_access_days deep_archive_access_days",
		"inventory":                         "enabled filtered frequency included_object_versions format optional_fields",
		"metric":                            "filtered",
	} {
		Register("aws_s3_bucket_"+kind, Capability{Service: "s3", Partial: true, StateID: lazyregexp.New(`^` + bucket + `:[A-Za-z0-9._-]{1,64}$`), fields: fields})
	}

	Register("aws_cloudfront_function", Capability{Service: "cloudfront", Global: true, StateID: lazyregexp.New(`^` + name + `$`), fields: "runtime status key_value_store_count"})
	Register("aws_cloudfront_key_group", Capability{Service: "cloudfront", Global: true, StateID: lazyregexp.New(uuid), fields: "key_count"})
	Register("aws_cloudfront_key_value_store", Capability{Service: "cloudfront", Global: true, StateID: lazyregexp.New(uuid), fields: "status"})
	Register("aws_cloudfront_monitoring_subscription", Capability{Service: "cloudfront", Global: true, StateID: lazyregexp.New(`^E[A-Z0-9]{6,31}$`), fields: "realtime_metrics_subscription_status"})
	Register("aws_cloudfront_public_key", Capability{Service: "cloudfront", Global: true, StateID: lazyregexp.New(`^K[A-Z0-9]{6,31}$`), fields: "key_fingerprint"})
	Register("aws_cloudfront_realtime_log_config", Capability{Service: "cloudfront", Global: true, StateID: lazyregexp.New(`^arn:aws(?:-[a-z]+)*:cloudfront::[0-9]{12}:realtime-log-config/[A-Za-z0-9_-]{1,64}$`), fields: "sampling_rate fields endpoint_count"})

	// The key is FUNCTION or FUNCTION/QUALIFIER, as for a function URL.
	Register("aws_lambda_function_event_invoke_config", Capability{Service: "lambda", Partial: true, StateID: lazyregexp.New(`^` + name + `(?:/[A-Za-z0-9_-]{1,128})?$`),
		fields: "maximum_event_age_in_seconds maximum_retry_attempts success_destination failure_destination"})
	Register("aws_lambda_provisioned_concurrency_config", Capability{Service: "lambda", Partial: true, StateID: lazyregexp.New(`^` + name + `,[A-Za-z0-9_-]{1,128}$`),
		fields: "provisioned_concurrent_executions status"})

	Register("aws_ec2_transit_gateway_policy_table", Capability{Service: "transit_gateway", StateID: lazyregexp.New(`^tgw-ptb-` + object + `$`), fields: "state"})
	Register("aws_ec2_transit_gateway_policy_table_association", Capability{Service: "transit_gateway", StateID: lazyregexp.New(`^tgw-ptb-` + object + `_tgw-attach-` + object + `$`), fields: "state resource_type"})
	Register("aws_ec2_transit_gateway_prefix_list_reference", Capability{Service: "transit_gateway", StateID: lazyregexp.New(`^tgw-rtb-` + object + `_pl-` + object + `$`), fields: "state blackhole"})

	Register("aws_iam_saml_provider", Capability{Service: "iam", Global: true, StateID: lazyregexp.New(`^arn:aws(?:-[a-z]+)*:iam::[0-9]{12}:saml-provider/[A-Za-z0-9._-]{1,128}$`), fields: "valid_until"})

	Register("aws_db_proxy_default_target_group", Capability{Service: "rds", StateID: lazyregexp.New(`^[A-Za-z][A-Za-z0-9-]{0,62}$`),
		fields: "connection_borrow_timeout max_connections_percent max_idle_connections_percent session_pinning_filters"})
}
