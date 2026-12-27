// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	const function = `[A-Za-z0-9_-]{1,64}`
	// Lambda reserves all-digit qualifiers for versions.
	const alias = `[0-9]*[A-Za-z_-][A-Za-z0-9_-]*`
	Register("aws_lambda_event_source_mapping", Capability{Service: "lambda", Fields: []string{"state", "event_source", "function_qualifier", "batch_size", "maximum_batching_window_in_seconds",
		"maximum_retry_attempts", "maximum_record_age_in_seconds", "bisect_batch_on_function_error", "parallelization_factor", "tumbling_window_in_seconds", "maximum_concurrency",
		"function_response_types", "starting_position"}, StateID: lazyregexp.New(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)})
	// Alias import takes function/alias but provider state records the ARN.
	Register("aws_lambda_alias", Capability{Service: "lambda", Counted: true, Fields: []string{"function_version", "additional_version_weights"}, StateID: lazyregexp.New(`^arn:aws[a-z0-9-]*:lambda:[a-z0-9-]+:[0-9]{12}:function:` + function + `:` + alias + `$`)})
	Register("aws_lambda_function_url", Capability{Service: "lambda", Counted: true, Fields: []string{"authorization_type", "invoke_mode", "cors_configured"}, StateID: lazyregexp.New(`^` + function + `(?:/` + alias + `)?$`)})
	Register("aws_ecs_cluster_capacity_providers", Capability{Service: "ecs", Fields: []string{"capacity_providers", "default_capacity_provider_strategy"}, StateID: lazyregexp.New(`^[A-Za-z0-9_-]{1,255}$`)})
}
