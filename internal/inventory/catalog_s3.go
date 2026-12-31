// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	// As for the other bucket settings, a match by bucket name does not show
	// whether the bucket resource configures the same setting inline.
	bucket := `^[A-Za-z0-9._-]{3,255}$`
	register("aws_s3_bucket_notification", "s3", bucket, "queue_count topic_count lambda_function_count events eventbridge", 0)
	register("aws_s3_bucket_logging", "s3", bucket, "target_object_key_format target_grant_count", 0)
	register("aws_s3_bucket_cors_configuration", "s3", bucket, "rule_count allowed_methods any_origin", 0)
	register("aws_s3_bucket_object_lock_configuration", "s3", bucket, "default_retention_mode default_retention_days default_retention_years", 0)
	// S3 on Outposts uses the ARN instead, which discovery does not list.
	register("aws_s3_access_point", "s3control", `^[0-9]{12}:[a-z0-9][a-z0-9-]{1,62}$`, "network_origin cross_account_bucket block_public_acls ignore_public_acls block_public_policy restrict_public_buckets", 0)
}
