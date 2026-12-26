// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_s3_bucket_versioning", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory("aws_s3_bucket_ownership_controls", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory("aws_s3_bucket_public_access_block", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory("aws_s3_bucket_policy", "s3:ListAllMyBuckets", inventoryDataBuckets)
}

// A vanished bucket or a generic 404 does not establish absence of a setting.
func bucketMetadataError(err error, absent string) error {
	var api smithy.APIError
	if errors.As(err, &api) && api.ErrorCode() == absent {
		return nil
	}
	return err
}

func inventoryBucketMetadata(ctx context.Context, client *s3.Client, c *inventory.Collection, account, name string) error {
	var fields map[string]string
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
	default:
		return errDataShape
	}
	// ExpectedBucketOwner verifies the bucket, not who manages the setting.
	r := inventory.Resource{ID: name, Name: name, Ownership: "unknown", Config: fields}
	dataLink(&r, "bucket", "aws_s3_bucket", name)
	c.Resources = append(c.Resources, r)
	return nil
}
