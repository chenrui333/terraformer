// SPDX-License-Identifier: Apache-2.0

package inventory

import "testing"

func TestInventoryDataStateIdentities(t *testing.T) {
	for _, tc := range []struct {
		kind, valid, wrong string
		direct             bool
	}{
		{"aws_opensearch_domain", "arn:aws:es:us-east-1:123456789012:domain/app", "app", false},
		{"aws_rds_cluster_instance", "app-node-1", "arn:aws:rds:us-east-1:123456789012:db:app-node-1", true},
		{"aws_dms_replication_subnet_group", "app_nets.v2", "app/nets", true},
		{"aws_dms_replication_subnet_group", "2app_nets.v2", "app nets", true},
		{"aws_dms_replication_config", "arn:aws:dms:us-east-1:123456789012:replication-config:ABC", "config-one", false},
		{"aws_s3_bucket_replication_configuration", "app-bucket", "arn:aws:s3:::app-bucket", false},
		{"aws_s3_bucket", "MyCompany_Logs", "logs/private", true},
		{"aws_s3_bucket_replication_configuration", "MyCompany_Logs", "arn:aws:s3:::MyCompany_Logs", false},
		{"aws_dynamodb_table", "Data.V1", "arn:aws:dynamodb:us-east-1:123456789012:table/Data.V1", true},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			spec, ok := Lookup(tc.kind)
			if !ok || spec.Global || spec.StateID == nil || !spec.StateID.MatchString(tc.valid) || spec.StateID.MatchString(tc.wrong) || spec.ImportByID != tc.direct {
				t.Fatal("unsafe state matching or import identity")
			}
		})
	}
}
