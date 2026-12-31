// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_s3_bucket_versioning", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory("aws_s3_bucket_ownership_controls", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory("aws_s3_bucket_public_access_block", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory("aws_s3_bucket_policy", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory("aws_s3_bucket_lifecycle_configuration", "s3:ListAllMyBuckets", inventoryDataBuckets)
}

// A vanished bucket or a generic 404 does not establish absence of a setting.
func bucketMetadataError(err error, absent string) error {
	var api smithy.APIError
	if errors.As(err, &api) && api.ErrorCode() == absent {
		return nil
	}
	return err
}

// Rule names, prefixes and tag filters stay out. Actions count only in enabled
// rules. A rule without a known status leaves the whole configuration unknown.
func bucketLifecycleFields(out *s3.GetBucketLifecycleConfigurationOutput) map[string]string {
	if len(out.Rules) == 0 {
		return nil
	}
	enabled, expiring := 0, 0
	var classes []s3types.TransitionStorageClass
	for _, rule := range out.Rules {
		switch rule.Status {
		case s3types.ExpirationStatusEnabled:
			enabled++
		case s3types.ExpirationStatusDisabled:
			continue
		default:
			return nil
		}
		current := rule.Expiration
		if rule.NoncurrentVersionExpiration != nil || current != nil && (current.Days != nil || current.Date != nil || aws.ToBool(current.ExpiredObjectDeleteMarker)) {
			expiring++
		}
		for _, t := range rule.Transitions {
			classes = append(classes, t.StorageClass)
		}
		for _, t := range rule.NoncurrentVersionTransitions {
			classes = append(classes, t.StorageClass)
		}
	}
	fields := map[string]string{
		"rule_count":            strconv.Itoa(len(out.Rules)),
		"enabled_rule_count":    strconv.Itoa(enabled),
		"expiration_rule_count": strconv.Itoa(expiring),
	}
	inventory.SetOptional(fields, "transition_storage_classes", dataSet(classes), len(classes) == 0)
	inventory.SetOptional(fields, "transition_default_minimum_object_size", string(out.TransitionDefaultMinimumObjectSize), false)
	return fields
}

func inventoryBucketMetadata(ctx context.Context, client *s3.Client, c *inventory.Collection, region, account, name string) error {
	var fields map[string]string
	var links []inventory.Link
	switch c.Type {
	case "aws_s3_bucket_server_side_encryption_configuration":
		return dataBucketEncryption(ctx, client, c, account, name)
	case "aws_s3_bucket_versioning":
		out, err := client.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: &name, ExpectedBucketOwner: &account})
		if err != nil {
			return err
		}
		if out.Status == "" && out.MFADelete == "" {
			return nil // S3 returns an empty configuration before versioning is set.
		}
		if out.Status != "Enabled" && out.Status != "Suspended" {
			return errDataShape
		}
		fields = map[string]string{"status": string(out.Status)}
		switch out.MFADelete {
		case "Enabled", "Disabled", "":
			// S3 returns the element only once MFA delete has been configured.
			inventory.SetOptional(fields, "mfa_delete", string(out.MFADelete), true)
		default:
			return errDataShape
		}
	case "aws_s3_bucket_ownership_controls":
		out, err := client.GetBucketOwnershipControls(ctx, &s3.GetBucketOwnershipControlsInput{Bucket: &name, ExpectedBucketOwner: &account})
		if err != nil {
			return bucketMetadataError(err, "OwnershipControlsNotFoundError")
		}
		if out.OwnershipControls == nil || len(out.OwnershipControls.Rules) != 1 {
			return errDataShape
		}
		switch mode := out.OwnershipControls.Rules[0].ObjectOwnership; mode {
		case "BucketOwnerEnforced", "BucketOwnerPreferred", "ObjectWriter":
			fields = map[string]string{"object_ownership": string(mode)}
		default:
			return errDataShape
		}
	case "aws_s3_bucket_public_access_block":
		out, err := client.GetPublicAccessBlock(ctx, &s3.GetPublicAccessBlockInput{Bucket: &name, ExpectedBucketOwner: &account})
		if err != nil {
			return bucketMetadataError(err, "NoSuchPublicAccessBlockConfiguration")
		}
		block := out.PublicAccessBlockConfiguration
		if block == nil {
			return errDataShape
		}
		fields = make(map[string]string, 4)
		dataBool(fields, "block_public_acls", block.BlockPublicAcls)
		dataBool(fields, "ignore_public_acls", block.IgnorePublicAcls)
		dataBool(fields, "block_public_policy", block.BlockPublicPolicy)
		dataBool(fields, "restrict_public_buckets", block.RestrictPublicBuckets)
		if len(fields) == 0 {
			return errDataShape
		}
	case "aws_s3_bucket_policy":
		out, err := client.GetBucketPolicyStatus(ctx, &s3.GetBucketPolicyStatusInput{Bucket: &name, ExpectedBucketOwner: &account})
		if err != nil {
			return bucketMetadataError(err, "NoSuchBucketPolicy")
		}
		if out.PolicyStatus == nil || out.PolicyStatus.IsPublic == nil {
			return errDataShape
		}
		fields = make(map[string]string, 1)
		dataBool(fields, "is_public", out.PolicyStatus.IsPublic)
	case "aws_s3_bucket_lifecycle_configuration":
		out, err := client.GetBucketLifecycleConfiguration(ctx, &s3.GetBucketLifecycleConfigurationInput{Bucket: &name, ExpectedBucketOwner: &account})
		if err != nil {
			return bucketMetadataError(err, "NoSuchLifecycleConfiguration")
		}
		if fields = bucketLifecycleFields(out); fields == nil {
			return errDataShape
		}
	case "aws_s3_bucket_notification", "aws_s3_bucket_logging":
		var err error
		if fields, links, err = bucketDelivery(ctx, client, c, region, account, name); err != nil || fields == nil {
			return err
		}
	case "aws_s3_bucket_cors_configuration":
		out, err := client.GetBucketCors(ctx, &s3.GetBucketCorsInput{Bucket: &name, ExpectedBucketOwner: &account})
		if err != nil {
			return bucketMetadataError(err, "NoSuchCORSConfiguration")
		}
		if fields = bucketCORSFields(out.CORSRules); fields == nil {
			return errDataShape
		}
	case "aws_s3_bucket_object_lock_configuration":
		out, err := client.GetObjectLockConfiguration(ctx, &s3.GetObjectLockConfigurationInput{Bucket: &name, ExpectedBucketOwner: &account})
		if err != nil {
			return bucketMetadataError(err, "ObjectLockConfigurationNotFoundError")
		}
		if fields = bucketLockFields(out.ObjectLockConfiguration); fields == nil {
			return errDataShape
		}
	case "aws_s3_bucket_analytics_configuration", "aws_s3_bucket_intelligent_tiering_configuration", "aws_s3_bucket_inventory", "aws_s3_bucket_metric":
		return bucketConfigurations(ctx, client, c, account, name)
	default:
		var err error
		if fields, err = bucketSetting(ctx, client, c.Type, account, name); err != nil || fields == nil {
			return err
		}
	}
	// ExpectedBucketOwner verifies the bucket, not who manages the setting.
	r := inventory.Resource{ID: name, Name: name, Ownership: "unknown", Config: fields}
	dataLink(&r, "bucket", "aws_s3_bucket", name)
	r.Links = append(r.Links, links...)
	c.Resources = append(c.Resources, r)
	return nil
}
