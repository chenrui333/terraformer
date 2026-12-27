// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	// As for the other bucket settings, a match by bucket name does not show
	// whether the bucket resource configures the same setting inline.
	bucket := lazyregexp.New(`^[A-Za-z0-9._-]{3,255}$`)
	Register("aws_s3_bucket_notification", Capability{Service: "s3", StateID: bucket, Fields: []string{"queue_count", "topic_count", "lambda_function_count", "events", "eventbridge"}})
	Register("aws_s3_bucket_logging", Capability{Service: "s3", StateID: bucket, Fields: []string{"target_object_key_format", "target_grant_count"}})
	Register("aws_s3_bucket_cors_configuration", Capability{Service: "s3", StateID: bucket, Fields: []string{"rule_count", "allowed_methods", "any_origin"}})
	Register("aws_s3_bucket_object_lock_configuration", Capability{Service: "s3", StateID: bucket, Fields: []string{"default_retention_mode", "default_retention_days", "default_retention_years"}})
	// S3 on Outposts uses the ARN instead, which discovery does not list.
	Register("aws_s3_access_point", Capability{Service: "s3control", StateID: lazyregexp.New(`^[0-9]{12}:[a-z0-9][a-z0-9-]{1,62}$`),
		Fields: []string{"network_origin", "cross_account_bucket", "block_public_acls", "ignore_public_acls", "block_public_policy", "restrict_public_buckets"}})
}
