// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

// Core scans use the same ARN-only key projection as extended data scans.
// Short IDs do not establish a key's account or region.
func dataKey(r *inventory.Resource, relation string, raw *string) {
	a, err := arn.Parse(aws.ToString(raw))
	if err != nil || a.Service != "kms" || a.Region == "" || inventory.AWSPartition(a.Region) != a.Partition || !validDataAccount(a.AccountID) {
		return
	}
	kind, id := "aws_kms_key", strings.TrimPrefix(a.Resource, "key/")
	if strings.HasPrefix(a.Resource, "alias/") {
		kind = "aws_kms_alias"
	} else if id == a.Resource {
		return
	}
	spec, _ := inventory.Lookup(kind)
	if spec.StateID.MatchString(id) {
		r.Links = append(r.Links, inventory.Link{Type: kind, ID: id, Relation: relation, Account: a.AccountID, Region: a.Region})
	}
}

func validDataAccount(id string) bool { return len(id) == 12 && strings.Trim(id, "0123456789") == "" }

func dataLink(r *inventory.Resource, relation, kind, id string) {
	if id != "" && r.Ownership != "external" {
		// Shared-network references identify resources but not their owner.
		inferred := kind == "aws_vpc" || kind == "aws_subnet" || kind == "aws_security_group"
		r.Links = append(r.Links, inventory.Link{Type: kind, Relation: relation, ID: id, Inferred: inferred})
	}
}

// RDS describes the whole instance or cluster. A storage limit, serverless
// range or log export that a successful response omits is not configured.
func dataInstanceFields(fields map[string]string, v *rdstypes.DBInstance) {
	dataInt(fields, "backup_retention_period", v.BackupRetentionPeriod, false)
	dataBool(fields, "deletion_protection", v.DeletionProtection)
	dataBool(fields, "publicly_accessible", v.PubliclyAccessible)
	dataBool(fields, "auto_minor_version_upgrade", v.AutoMinorVersionUpgrade)
	dataBool(fields, "iam_database_authentication_enabled", v.IAMDatabaseAuthenticationEnabled)
	// Storage autoscaling grows the allocation, so only its limit is a setting.
	if v.MaxAllocatedStorage != nil {
		fields["allocated_storage"] = inventory.NotSet
	} else {
		dataInt(fields, "allocated_storage", v.AllocatedStorage, false)
	}
	dataInt(fields, "max_allocated_storage", v.MaxAllocatedStorage, true)
	storage := aws.ToString(v.StorageType)
	dataInt(fields, "iops", v.Iops, storage == "gp2" || storage == "standard" || strings.HasPrefix(storage, "aurora"))
	inventory.SetOptional(fields, "network_type", aws.ToString(v.NetworkType), false)
	inventory.SetOptional(fields, "enabled_log_exports", dataSet(v.EnabledCloudwatchLogsExports), len(v.EnabledCloudwatchLogsExports) == 0)
}

func dataClusterFields(fields map[string]string, v *rdstypes.DBCluster) {
	dataInt(fields, "backup_retention_period", v.BackupRetentionPeriod, false)
	dataBool(fields, "deletion_protection", v.DeletionProtection)
	dataBool(fields, "iam_database_authentication_enabled", v.IAMDatabaseAuthenticationEnabled)
	inventory.SetOptional(fields, "engine_mode", aws.ToString(v.EngineMode), false)
	// Aurora returns only the I/O-Optimized type, never the standard one.
	inventory.SetOptional(fields, "storage_type", aws.ToString(v.StorageType), strings.HasPrefix(aws.ToString(v.Engine), "aurora"))
	inventory.SetOptional(fields, "enabled_log_exports", dataSet(v.EnabledCloudwatchLogsExports), len(v.EnabledCloudwatchLogsExports) == 0)
	var scaling rdstypes.ServerlessV2ScalingConfigurationInfo
	if v.ServerlessV2ScalingConfiguration != nil {
		scaling = *v.ServerlessV2ScalingConfiguration
	}
	dataFloat(fields, "serverless_min_capacity", scaling.MinCapacity, v.ServerlessV2ScalingConfiguration == nil)
	dataFloat(fields, "serverless_max_capacity", scaling.MaxCapacity, v.ServerlessV2ScalingConfiguration == nil)
}

func dataInstanceLinks(r *inventory.Resource, v *rdstypes.DBInstance) {
	if r == nil || r.Ownership == "external" {
		return
	}
	storageInstanceReplication(r, v)
	for _, g := range v.DBParameterGroups {
		dataLink(r, "parameter-group", "aws_db_parameter_group", aws.ToString(g.DBParameterGroupName))
	}
	for _, g := range v.OptionGroupMemberships {
		dataLink(r, "option-group", "aws_db_option_group", aws.ToString(g.OptionGroupName))
	}
	if v.DBSubnetGroup != nil {
		dataLink(r, "subnet-group", "aws_db_subnet_group", aws.ToString(v.DBSubnetGroup.DBSubnetGroupName))
	}
	for _, g := range v.VpcSecurityGroups {
		dataLink(r, "security-group", "aws_security_group", aws.ToString(g.VpcSecurityGroupId))
	}
	dataKey(r, "encryption-key", v.KmsKeyId)
}

func dataClusterLinks(r *inventory.Resource, v *rdstypes.DBCluster) {
	if r.Ownership == "external" {
		return
	}
	dataKey(r, "encryption-key", v.KmsKeyId)
	storageClusterReplication(r, v)
	for _, g := range v.DBClusterOptionGroupMemberships {
		dataLink(r, "option-group", "aws_db_option_group", aws.ToString(g.DBClusterOptionGroupName))
	}
	// Multi-AZ DB cluster members are not aws_rds_cluster_instance resources.
	switch aws.ToString(v.Engine) {
	case "aurora", "aurora-mysql", "aurora-postgresql":
		for _, member := range v.DBClusterMembers {
			relation := "member"
			if member.IsClusterWriter != nil {
				relation = "reader"
				if *member.IsClusterWriter {
					relation = "writer"
				}
			}
			dataLink(r, relation, "aws_rds_cluster_instance", aws.ToString(member.DBInstanceIdentifier))
		}
	}
}
