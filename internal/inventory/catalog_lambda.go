// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	const function = `[A-Za-z0-9_-]{1,64}`
	// Lambda reserves all-digit qualifiers for versions.
	const alias = `[0-9]*[A-Za-z_-][A-Za-z0-9_-]*`
	register("aws_lambda_event_source_mapping", "lambda", `^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`, "state event_source function_qualifier batch_size maximum_batching_window_in_seconds maximum_retry_attempts maximum_record_age_in_seconds bisect_batch_on_function_error parallelization_factor tumbling_window_in_seconds maximum_concurrency function_response_types starting_position", importByID)
	// Alias import takes function/alias but provider state records the ARN.
	register("aws_lambda_alias", "lambda", `^arn:aws[a-z0-9-]*:lambda:[a-z0-9-]+:[0-9]{12}:function:`+function+`:`+alias+`$`, "function_version additional_version_weights", partial)
	register("aws_lambda_function_url", "lambda", `^`+function+`(?:/`+alias+`)?$`, "authorization_type invoke_mode cors_configured", partial)
	register("aws_ecs_cluster_capacity_providers", "ecs", `^[A-Za-z0-9_-]{1,255}$`, "capacity_providers default_capacity_provider_strategy", 0)
}
