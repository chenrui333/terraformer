// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_backup_vault_policy", "backup:ListBackupVaults", inventoryVaultSettings)
	registerInventory("aws_backup_vault_notifications", "backup:ListBackupVaults", inventoryVaultSettings)
	for _, kind := range []string{"accelerate_configuration", "request_payment_configuration", "website_configuration",
		"analytics_configuration", "intelligent_tiering_configuration", "inventory", "metric"} {
		registerInventory("aws_s3_bucket_"+kind, "s3:ListAllMyBuckets", inventoryDataBuckets)
	}
}

func inventoryVaultSettings(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*backupSDKReader)(backup.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		// Every kind of vault can have a policy and notifications.
		p, err := client.ListBackupVaults(ctx, &backup.ListBackupVaultsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.BackupVaultList == nil {
			return nil, errDataShape
		}
		for i := range p.BackupVaultList {
			vault := &p.BackupVaultList[i]
			name := aws.ToString(vault.BackupVaultName)
			if strings.HasPrefix(name, "aws/") {
				continue // AWS manages this vault.
			}
			// Check the vault first: an answer that it has no such setting
			// proves nothing about the vault of another account or region.
			if !computeID(c.Type, name) || !seen.first(name) || vault.VaultType == "" || computeARN(aws.ToString(vault.BackupVaultArn), "backup", cfg.Region, account) != "backup-vault:"+name {
				c.Status = inventory.Incomplete
				continue
			}
			read := vaultPolicyFields
			if c.Type == "aws_backup_vault_notifications" {
				read = vaultNotificationFields
			}
			fields, topic, err := read(ctx, client, vault)
			if err != nil {
				if err := sharedChildError(c, err); err != nil {
					return nil, err
				}
				continue
			}
			if fields == nil {
				continue
			}
			// The owner is as uncertain as that of the vault.
			ready := name != "Default" && !strings.HasPrefix(name, "aws-")
			r := s.observe(name, vault.BackupVaultArn, "backup", "backup-vault:"+name, ready, fields)
			switch vault.VaultType {
			case backuptypes.VaultTypeBackupVault:
				dataLink(r, "vault", "aws_backup_vault", name)
			case backuptypes.VaultTypeLogicallyAirGappedBackupVault:
				dataLink(r, "vault", "aws_backup_logically_air_gapped_vault", name)
			}
			if topic != "" {
				a, ok := lambdaReference(topic, cfg.Region)
				if !ok || !computeID("aws_sns_topic", topic) {
					c.Status = inventory.Incomplete
					continue
				}
				r.Links = append(r.Links, inventory.Link{Relation: "topic", Type: "aws_sns_topic", ID: topic, Account: a.AccountID, Region: a.Region})
			}
		}
		return p.NextToken, nil
	})
}

// sameVault checks the vault that an answer names. The ARN is optional.
func sameVault(vault *backuptypes.BackupVaultListMember, name, raw *string) bool {
	return aws.ToString(name) == *vault.BackupVaultName && (raw == nil || *raw == *vault.BackupVaultArn)
}

func vaultPolicyFields(ctx context.Context, client *backupSDKReader, vault *backuptypes.BackupVaultListMember) (map[string]string, string, error) {
	out, err := client.GetBackupVaultAccessPolicy(ctx, &backup.GetBackupVaultAccessPolicyInput{BackupVaultName: vault.BackupVaultName})
	if err != nil {
		if backupResourceMissing(err) {
			err = nil
		}
		return nil, "", err
	}
	if !sameVault(vault, out.BackupVaultName, out.BackupVaultArn) {
		return nil, "", errDataShape
	}
	fields := policyFields(aws.ToString(out.Policy))
	if fields == nil {
		return nil, "", errDataShape
	}
	return fields, "", nil
}

func vaultNotificationFields(ctx context.Context, client *backupSDKReader, vault *backuptypes.BackupVaultListMember) (map[string]string, string, error) {
	out, err := client.GetBackupVaultNotifications(ctx, &backup.GetBackupVaultNotificationsInput{BackupVaultName: vault.BackupVaultName})
	if err != nil {
		if backupResourceMissing(err) {
			err = nil
		}
		return nil, "", err
	}
	// AWS reports a vault without notifications as not found, so anything less
	// than a topic with events is not an answer.
	events, topic := dataSet(out.BackupVaultEvents), aws.ToString(out.SNSTopicArn)
	if !sameVault(vault, out.BackupVaultName, out.BackupVaultArn) || events == "" || topic == "" {
		return nil, "", errDataShape
	}
	return map[string]string{"backup_vault_events": events}, topic, nil
}

// policyFields describes a resource policy without its principals, actions or
// conditions. It returns nil for a document that it cannot read.
func policyFields(document string) map[string]string {
	var policy struct{ Statement json.RawMessage }
	if json.Unmarshal([]byte(document), &policy) != nil || len(policy.Statement) == 0 {
		return nil
	}
	if policy.Statement[0] == '{' {
		policy.Statement = append(append([]byte{'['}, policy.Statement...), ']')
	}
	var statements []struct {
		Effect    string
		Principal json.RawMessage
	}
	if json.Unmarshal(policy.Statement, &statements) != nil || len(statements) == 0 {
		return nil
	}
	denied, open := 0, false
	for _, s := range statements {
		switch s.Effect {
		case "Deny":
			denied++
		case "Allow":
			var principal struct{ AWS any }
			if string(s.Principal) == `"*"` {
				open = true
			} else if json.Unmarshal(s.Principal, &principal) == nil {
				list, _ := principal.AWS.([]any)
				for _, value := range append(list, principal.AWS) {
					open = open || value == "*"
				}
			}
		default:
			return nil
		}
	}
	return map[string]string{"statement_count": strconv.Itoa(len(statements)), "deny_statement_count": strconv.Itoa(denied), "any_principal": strconv.FormatBool(open)}
}

// bucketSetting returns no fields if the bucket does not have the setting.
func bucketSetting(ctx context.Context, client *s3.Client, kind, account, name string) (map[string]string, error) {
	fields := map[string]string{}
	switch kind {
	case "aws_s3_bucket_accelerate_configuration":
		out, err := client.GetBucketAccelerateConfiguration(ctx, &s3.GetBucketAccelerateConfigurationInput{Bucket: &name, ExpectedBucketOwner: &account})
		if err != nil || out.Status == "" {
			return nil, err // S3 returns no status before acceleration is set.
		}
		fields["status"] = string(out.Status)
	case "aws_s3_bucket_request_payment_configuration":
		out, err := client.GetBucketRequestPayment(ctx, &s3.GetBucketRequestPaymentInput{Bucket: &name, ExpectedBucketOwner: &account})
		if err != nil {
			return nil, err
		}
		if out.Payer == "" {
			return nil, errDataShape
		}
		fields["payer"] = string(out.Payer)
	case "aws_s3_bucket_website_configuration":
		out, err := client.GetBucketWebsite(ctx, &s3.GetBucketWebsiteInput{Bucket: &name, ExpectedBucketOwner: &account})
		if err != nil {
			return nil, bucketMetadataError(err, "NoSuchWebsiteConfiguration")
		}
		var index, failure string
		if out.IndexDocument != nil {
			index = aws.ToString(out.IndexDocument.Suffix)
		}
		if out.ErrorDocument != nil {
			failure = aws.ToString(out.ErrorDocument.Key)
		}
		redirect := out.RedirectAllRequestsTo != nil
		if index == "" && !redirect {
			return nil, errDataShape
		}
		inventory.SetOptional(fields, "index_document", index, redirect)
		inventory.SetOptional(fields, "error_document", failure, out.ErrorDocument == nil)
		// The target host stays out.
		fields["redirect_all_requests"] = strconv.FormatBool(redirect)
		fields["routing_rule_count"] = strconv.Itoa(len(out.RoutingRules))
	default:
		return nil, errDataShape
	}
	return fields, nil
}

// bucketConfigurations reads the settings of which a bucket can have several.
// Prefixes and tags of their filters stay out.
func bucketConfigurations(ctx context.Context, client *s3.Client, c *inventory.Collection, account, bucket string) error {
	seen := computeSeen{}
	add := func(id *string, fields map[string]string) {
		key := bucket + ":" + aws.ToString(id)
		if !computeID(c.Type, key) || !seen.first(key) {
			c.Status = inventory.Incomplete
			return
		}
		r := inventory.Resource{ID: key, Name: aws.ToString(id), Ownership: "unknown", Config: fields}
		dataLink(&r, "bucket", "aws_s3_bucket", bucket)
		c.Resources = append(c.Resources, r)
	}
	// S3 always says whether there is another page, and names it.
	next := func(truncated *bool, token *string) (*string, error) {
		if truncated == nil || *truncated != (aws.ToString(token) != "") {
			return nil, errDataShape
		}
		return token, nil
	}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		switch c.Type {
		case "aws_s3_bucket_analytics_configuration":
			p, err := client.ListBucketAnalyticsConfigurations(ctx, &s3.ListBucketAnalyticsConfigurationsInput{Bucket: &bucket, ExpectedBucketOwner: &account, ContinuationToken: token})
			if err != nil {
				return nil, err
			}
			for i := range p.AnalyticsConfigurationList {
				v := &p.AnalyticsConfigurationList[i]
				add(v.Id, map[string]string{"filtered": strconv.FormatBool(v.Filter != nil), "export_configured": strconv.FormatBool(v.StorageClassAnalysis != nil && v.StorageClassAnalysis.DataExport != nil)})
			}
			return next(p.IsTruncated, p.NextContinuationToken)
		case "aws_s3_bucket_intelligent_tiering_configuration":
			p, err := client.ListBucketIntelligentTieringConfigurations(ctx, &s3.ListBucketIntelligentTieringConfigurationsInput{Bucket: &bucket, ExpectedBucketOwner: &account, ContinuationToken: token})
			if err != nil {
				return nil, err
			}
			for i := range p.IntelligentTieringConfigurationList {
				v := &p.IntelligentTieringConfigurationList[i]
				fields := map[string]string{"filtered": strconv.FormatBool(v.Filter != nil)}
				inventory.SetOptional(fields, "status", string(v.Status), false)
				var archive, deep *int32
				for _, tier := range v.Tierings {
					switch tier.AccessTier {
					case s3types.IntelligentTieringAccessTierArchiveAccess:
						archive = tier.Days
					case s3types.IntelligentTieringAccessTierDeepArchiveAccess:
						deep = tier.Days
					default:
						c.Status = inventory.Incomplete
					}
				}
				dataInt(fields, "archive_access_days", archive, true)
				dataInt(fields, "deep_archive_access_days", deep, true)
				add(v.Id, fields)
			}
			return next(p.IsTruncated, p.NextContinuationToken)
		case "aws_s3_bucket_inventory":
			p, err := client.ListBucketInventoryConfigurations(ctx, &s3.ListBucketInventoryConfigurationsInput{Bucket: &bucket, ExpectedBucketOwner: &account, ContinuationToken: token})
			if err != nil {
				return nil, err
			}
			for i := range p.InventoryConfigurationList {
				v := &p.InventoryConfigurationList[i]
				fields := map[string]string{"filtered": strconv.FormatBool(v.Filter != nil)}
				dataBool(fields, "enabled", v.IsEnabled)
				inventory.SetOptional(fields, "included_object_versions", string(v.IncludedObjectVersions), false)
				inventory.SetOptional(fields, "optional_fields", dataSet(v.OptionalFields), len(v.OptionalFields) == 0)
				if v.Schedule != nil {
					inventory.SetOptional(fields, "frequency", string(v.Schedule.Frequency), false)
				}
				if v.Destination != nil && v.Destination.S3BucketDestination != nil {
					inventory.SetOptional(fields, "format", string(v.Destination.S3BucketDestination.Format), false)
				}
				add(v.Id, fields)
			}
			return next(p.IsTruncated, p.NextContinuationToken)
		case "aws_s3_bucket_metric":
			p, err := client.ListBucketMetricsConfigurations(ctx, &s3.ListBucketMetricsConfigurationsInput{Bucket: &bucket, ExpectedBucketOwner: &account, ContinuationToken: token})
			if err != nil {
				return nil, err
			}
			for i := range p.MetricsConfigurationList {
				v := &p.MetricsConfigurationList[i]
				add(v.Id, map[string]string{"filtered": strconv.FormatBool(v.Filter != nil)})
			}
			return next(p.IsTruncated, p.NextContinuationToken)
		}
		return nil, errDataShape
	})
}
