// SPDX-License-Identifier: Apache-2.0

package inventory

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
		var set flags
		if kind == "firewall_domain_list" {
			set = importByID
		}
		register("aws_route53_resolver_"+kind, "route53_resolver", `^`+setting.prefix+opaque+`$`, setting.fields, set)
	}
	register("aws_route53_resolver_firewall_rule", "route53_resolver", `^rslvr-frg-`+opaque+`:rslvr-[a-z]+-`+opaque+`$`, "action priority block_response block_override_dns_type block_override_ttl confidence_threshold dns_threat_protection firewall_domain_redirection_action", 0)

	register("aws_backup_vault_policy", "backup", vault, "statement_count deny_statement_count any_principal", 0)
	register("aws_backup_vault_notifications", "backup", vault, "backup_vault_events", 0)

	// ListBuckets leaves out directory buckets.
	for kind, fields := range map[string]string{
		"accelerate_configuration":      "status",
		"request_payment_configuration": "payer",
		"website_configuration":         "index_document error_document redirect_all_requests routing_rule_count",
	} {
		register("aws_s3_bucket_"+kind, "s3", `^`+bucket+`$`, fields, partial)
	}
	for kind, fields := range map[string]string{
		"analytics_configuration":           "filtered export_configured",
		"intelligent_tiering_configuration": "status filtered archive_access_days deep_archive_access_days",
		"inventory":                         "enabled filtered frequency included_object_versions format optional_fields",
		"metric":                            "filtered",
	} {
		register("aws_s3_bucket_"+kind, "s3", `^`+bucket+`:[A-Za-z0-9._-]{1,64}$`, fields, partial)
	}

	register("aws_cloudfront_function", "cloudfront", `^`+name+`$`, "runtime status key_value_store_count", global)
	register("aws_cloudfront_key_group", "cloudfront", uuid, "key_count", global)
	register("aws_cloudfront_key_value_store", "cloudfront", uuid, "status", global)
	register("aws_cloudfront_monitoring_subscription", "cloudfront", `^E[A-Z0-9]{6,31}$`, "realtime_metrics_subscription_status", global)
	register("aws_cloudfront_public_key", "cloudfront", `^K[A-Z0-9]{6,31}$`, "key_fingerprint", global)
	register("aws_cloudfront_realtime_log_config", "cloudfront", `^arn:aws(?:-[a-z]+)*:cloudfront::[0-9]{12}:realtime-log-config/[A-Za-z0-9_-]{1,64}$`, "sampling_rate fields endpoint_count", global)

	// The key is FUNCTION or FUNCTION/QUALIFIER, as for a function URL.
	register("aws_lambda_function_event_invoke_config", "lambda", `^`+name+`(?:/[A-Za-z0-9_-]{1,128})?$`, "maximum_event_age_in_seconds maximum_retry_attempts success_destination failure_destination", partial)
	register("aws_lambda_provisioned_concurrency_config", "lambda", `^`+name+`,[A-Za-z0-9_-]{1,128}$`, "provisioned_concurrent_executions status", partial)

	register("aws_ec2_transit_gateway_policy_table", "transit_gateway", `^tgw-ptb-`+object+`$`, "state", 0)
	register("aws_ec2_transit_gateway_policy_table_association", "transit_gateway", `^tgw-ptb-`+object+`_tgw-attach-`+object+`$`, "state resource_type", 0)
	register("aws_ec2_transit_gateway_prefix_list_reference", "transit_gateway", `^tgw-rtb-`+object+`_pl-`+object+`$`, "state blackhole", 0)

	register("aws_iam_saml_provider", "iam", `^arn:aws(?:-[a-z]+)*:iam::[0-9]{12}:saml-provider/[A-Za-z0-9._-]{1,128}$`, "valid_until", global)

	register("aws_db_proxy_default_target_group", "rds", `^[A-Za-z][A-Za-z0-9-]{0,62}$`, "connection_borrow_timeout max_connections_percent max_idle_connections_percent session_pinning_filters", 0)
}
