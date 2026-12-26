// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	const name = `[a-zA-Z0-9_+=,.@-]`
	// Neither name can contain the separator, so the provider's ID is exact.
	Register("aws_iam_role_policy", Capability{Service: "iam", Global: true, Fields: []string{"role"}, StateID: lazyregexp.New(`^` + name + `{1,64}:` + name + `{1,128}$`)})

	id := lazyregexp.New(`^[A-Z0-9]+$`)
	Register("aws_cloudfront_distribution", Capability{Service: "cloudfront", Global: true, StateID: id, Fields: []string{"status", "enabled", "price_class", "http_version", "is_ipv6_enabled", "staging", "web_acl_name"}})
	Register("aws_cloudfront_origin_access_control", Capability{Service: "cloudfront", Global: true, StateID: id, Fields: []string{"origin_access_control_origin_type", "signing_behavior", "signing_protocol"}})
	Register("aws_cloudfront_cache_policy", Capability{Service: "cloudfront", Global: true, StateID: lazyregexp.New(`^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`), Fields: []string{"min_ttl", "default_ttl", "max_ttl", "enable_accept_encoding_gzip", "enable_accept_encoding_brotli", "cookie_behavior", "header_behavior", "query_string_behavior"}})
}
