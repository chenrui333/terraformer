// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	const name = `[a-zA-Z0-9_+=,.@-]`
	// Neither name can contain the separator, so the provider's ID is exact.
	register("aws_iam_role_policy", "iam", `^`+name+`{1,64}:`+name+`{1,128}$`, "role", global)

	for _, entity := range []string{"user", "group"} {
		length := "64"
		if entity == "group" {
			length = "128"
		}
		entityName := `^` + name + `{1,` + length + `}`
		register("aws_iam_"+entity, "iam", entityName+`$`, "path", global)
		register("aws_iam_"+entity+"_policy", "iam", entityName+`:`+name+`{1,128}$`, entity, global)
	}

	id := `^[A-Z0-9]+$`
	register("aws_cloudfront_distribution", "cloudfront", id, "status enabled price_class http_version is_ipv6_enabled staging web_acl_name", global)
	register("aws_cloudfront_origin_access_control", "cloudfront", id, "origin_access_control_origin_type signing_behavior signing_protocol", global)
	policy := `^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`
	register("aws_cloudfront_origin_request_policy", "cloudfront", policy, "cookie_behavior header_behavior query_string_behavior", global)
	register("aws_cloudfront_response_headers_policy", "cloudfront", policy, "cors_configured cors_allow_credentials cors_max_age_seconds security_headers frame_option hsts_max_age_seconds server_timing_enabled custom_header_count removed_header_count", global)
	register("aws_cloudfront_cache_policy", "cloudfront", policy, "min_ttl default_ttl max_ttl enable_accept_encoding_gzip enable_accept_encoding_brotli cookie_behavior header_behavior query_string_behavior", global)
}
