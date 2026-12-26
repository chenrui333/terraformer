// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_cloudwatch_log_group", "logs:DescribeLogGroups", inventoryLogGroups)
	registerInventory("aws_flow_log", "ec2:DescribeFlowLogs", inventoryFlowLogs)
	registerInventory("aws_backup_vault", "backup:ListBackupVaults", inventoryBackupVaults)
}

func (s dataScope) auditKey(r *inventory.Resource, field string, key *string) {
	if key == nil {
		return
	}
	ref, err := arn.Parse(*key)
	if err != nil || ref.Region != s.region || identityEncryption(r, inventory.AWSPartition(s.region), field, *key) != nil {
		s.c.Status = inventory.Incomplete
	}
}

func inventoryLogGroups(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*cloudwatchlogsSDKReader)(cloudwatchlogs.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeLogGroups(ctx, &cloudwatchlogs.DescribeLogGroupsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.LogGroups == nil {
			c.Status = inventory.Incomplete
		}
		for _, g := range p.LogGroups {
			name := aws.ToString(g.LogGroupName)
			// Arn includes the IAM wildcard; LogGroupArn does not.
			raw := strings.TrimSuffix(aws.ToString(g.Arn), ":*")
			if g.LogGroupArn != nil {
				if g.Arn != nil && raw != *g.LogGroupArn {
					c.Status = inventory.Incomplete
					continue
				}
				raw = *g.LogGroupArn
			}
			if !computeID(c.Type, name) || !seen.first(name) {
				c.Status = inventory.Incomplete
				continue
			}
			fields := map[string]string{}
			if g.LogGroupClass != "" {
				fields["log_group_class"] = string(g.LogGroupClass)
			}
			// Groups without a retention policy never expire their events.
			auditDays(fields, "retention_in_days", g.RetentionInDays)
			dataBool(fields, "deletion_protection_enabled", g.DeletionProtectionEnabled)
			managed := strings.HasPrefix(name, "/aws/") || strings.HasPrefix(name, "/aws-managed/") || g.LogGroupClass == "DELIVERY"
			r := s.observe(name, &raw, "logs", "log-group:"+name, !managed, fields)
			s.auditKey(r, "kms_key_id", g.KmsKeyId)
			inventory.SetOptional(fields, "kms_key_id", "", g.KmsKeyId == nil)
		}
		return p.NextToken, nil
	})
}

func inventoryBackupVaults(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*backupSDKReader)(backup.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListBackupVaults(ctx, &backup.ListBackupVaultsInput{NextToken: token, ByVaultType: backuptypes.VaultTypeBackupVault})
		if err != nil {
			return nil, err
		}
		if p.BackupVaultList == nil {
			c.Status = inventory.Incomplete
		}
		for _, v := range p.BackupVaultList {
			if v.VaultType != "" && v.VaultType != backuptypes.VaultTypeBackupVault {
				continue
			}
			name := aws.ToString(v.BackupVaultName)
			if strings.HasPrefix(name, "aws/") {
				continue // Service-created vaults such as aws/efs/automatic-backup-vault.
			}
			if !computeID(c.Type, name) || !seen.first(name) || v.VaultType == "" {
				c.Status = inventory.Incomplete
				continue
			}
			fields := map[string]string{}
			if v.VaultState != "" {
				fields["state"] = string(v.VaultState)
			}
			dataBool(fields, "locked", v.Locked)
			// Vault Lock enforces no bound that the listing omits.
			auditDays(fields, "min_retention_days", v.MinRetentionDays)
			auditDays(fields, "max_retention_days", v.MaxRetentionDays)
			ready := v.VaultState == backuptypes.VaultStateAvailable && name != "Default" && !strings.HasPrefix(name, "aws-")
			r := s.observe(name, v.BackupVaultArn, "backup", "backup-vault:"+name, ready, fields)
			s.auditKey(r, "kms_key_arn", v.EncryptionKeyArn)
		}
		return p.NextToken, nil
	})
}

func inventoryFlowLogs(ctx context.Context, cfg aws.Config, _ string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeFlowLogs(ctx, &ec2.DescribeFlowLogsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.FlowLogs == nil {
			c.Status = inventory.Incomplete
		}
		for _, f := range p.FlowLogs {
			id := aws.ToString(f.FlowLogId)
			if !computeID(c.Type, id) || !seen.first(id) {
				c.Status = inventory.Incomplete
				continue
			}
			// EC2 does not identify the flow log owner. Neither the source
			// network nor the delivery role proves ownership of the log.
			fields := map[string]string{}
			r := inventory.Resource{ID: id, Ownership: "unknown", Evidence: []string{"owner-unverified"}, Config: fields}
			if f.FlowLogStatus != nil {
				fields["status"] = *f.FlowLogStatus
			}
			// Transit gateway logs do not support a traffic type.
			inventory.SetOptional(fields, "traffic_type", string(f.TrafficType), strings.HasPrefix(aws.ToString(f.ResourceId), "tgw-"))
			if f.MaxAggregationInterval != nil {
				fields["max_aggregation_interval"] = strconv.Itoa(int(*f.MaxAggregationInterval))
			}
			for _, kind := range []string{"aws_vpc", "aws_subnet", "aws_ec2_transit_gateway"} {
				if source := aws.ToString(f.ResourceId); computeID(kind, source) {
					r.Links = append(r.Links, inventory.Link{Relation: "source", Type: kind, ID: source, Inferred: true})
					break
				}
			}
			for _, role := range []struct{ relation, raw string }{
				{"delivery-role", aws.ToString(f.DeliverLogsPermissionArn)},
				{"cross-account-role", aws.ToString(f.DeliverCrossAccountRole)},
			} {
				if role.raw == "" {
					continue
				}
				link, err := computePrincipal(role.relation, role.raw, cfg.Region, "")
				if err != nil {
					c.Status = inventory.Incomplete
					continue
				}
				r.Links = append(r.Links, link)
			}
			if !auditDestination(&r, &f, cfg.Region) {
				c.Status = inventory.Incomplete
			}
			c.Resources = append(c.Resources, r)
		}
		return p.NextToken, nil
	})
}

func auditDays[T int32 | int64](fields map[string]string, field string, days *T) {
	fields[field] = inventory.NotSet
	if days != nil {
		fields[field] = strconv.FormatInt(int64(*days), 10)
	}
}

func auditDestination(r *inventory.Resource, f *types.FlowLog, region string) bool {
	if f.LogDestinationType != "" {
		r.Config["log_destination_type"] = string(f.LogDestinationType)
		if f.LogDestinationType != types.LogDestinationTypeS3 {
			r.Config["destination_bucket"] = inventory.NotSet
		}
	}
	name := aws.ToString(f.LogGroupName)
	if f.LogDestination == nil && (f.LogDestinationType == "cloud-watch-logs" || f.LogDestinationType == "") && computeID("aws_cloudwatch_log_group", name) {
		r.Links = append(r.Links, inventory.Link{Relation: "destination", Type: "aws_cloudwatch_log_group", ID: name, Inferred: true})
		return true
	}
	a, err := arn.Parse(aws.ToString(f.LogDestination))
	if err != nil || a.Partition != inventory.AWSPartition(region) {
		return false
	}
	switch f.LogDestinationType {
	case "cloud-watch-logs", "":
		group, ok := strings.CutPrefix(strings.TrimSuffix(a.Resource, ":*"), "log-group:")
		if !ok || a.Service != "logs" || a.Region != region || !validDataAccount(a.AccountID) || !computeID("aws_cloudwatch_log_group", group) || name != "" && name != group {
			return false
		}
		r.Links = append(r.Links, inventory.Link{Relation: "destination", Type: "aws_cloudwatch_log_group", ID: group, Account: a.AccountID, Region: region})
	case "s3":
		// A bucket ARN carries neither region nor account. Do not create
		// a local ownership edge or expose the object prefix.
		bucket, _, _ := strings.Cut(a.Resource, "/")
		if a.Service != "s3" || a.Region != "" || a.AccountID != "" || !computeID("aws_s3_bucket", bucket) || name != "" {
			return false
		}
		r.Config["destination_bucket"] = bucket
	case "kinesis-data-firehose":
		return a.Service == "firehose" && a.Region == region && validDataAccount(a.AccountID) && strings.HasPrefix(a.Resource, "deliverystream/") && name == ""
	default:
		return false
	}
	return true
}
