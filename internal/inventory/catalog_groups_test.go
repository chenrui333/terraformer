// SPDX-License-Identifier: Apache-2.0

package inventory

import "testing"

func TestInventoryGroupStateIdentities(t *testing.T) {
	for _, tc := range []struct{ kind, valid, wrong string }{
		{"aws_elasticache_subnet_group", "default", "arn:aws:elasticache:us-east-1:123456789012:subnetgroup:default"},
		{"aws_elasticache_subnet_group", "2024-cache", "Cache"},
		{"aws_elasticache_parameter_group", "default.redis7.cluster.on", "arn:aws:elasticache:us-east-1:123456789012:parametergroup:app"},
		{"aws_db_option_group", "default:sqlserver-se-15-00", "arn:aws:rds:us-east-1:123456789012:og:app"},
		{"aws_db_option_group", "app-20240102030405000000000001", "other:app"},
		{"aws_rds_cluster_endpoint", "app-report", "arn:aws:rds:us-east-1:123456789012:cluster-endpoint:app-report"},
		{"aws_s3_bucket_lifecycle_configuration", "MyCompany_Logs", "logs,123456789012"},
	} {
		spec, ok := Lookup(tc.kind)
		if !ok || spec.Global || !spec.StateID.MatchString(tc.valid) || spec.StateID.MatchString(tc.wrong) {
			t.Errorf("%s: want %q and not %q", tc.kind, tc.valid, tc.wrong)
		}
	}
}
