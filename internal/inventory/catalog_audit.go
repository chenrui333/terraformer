// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	// hashicorp/aws 6.75.0 reads groups and standard vaults by name and
	// flow logs by FlowLogId. None of these observations proposes import.
	Register("aws_cloudwatch_log_group", Capability{Service: "logs", StateID: lazyregexp.New(`^[a-zA-Z0-9_./#-]{1,512}$`), Fields: []string{"log_group_class", "retention_in_days", "deletion_protection_enabled", "kms_key_id"}})
	Register("aws_flow_log", Capability{Service: "vpc_network", StateID: lazyregexp.New(`^fl-(?:[0-9a-f]{8}|[0-9a-f]{17})$`), Fields: []string{"status", "traffic_type", "log_destination_type", "destination_bucket", "max_aggregation_interval"}})
	Register("aws_backup_vault", Capability{Service: "backup", StateID: lazyregexp.New(`^[A-Za-z0-9_-]{2,50}$`), Fields: []string{"state", "locked", "min_retention_days", "max_retention_days", "kms_key_arn"}})
}
