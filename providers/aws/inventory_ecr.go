//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	"github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_ecr_repository", "ecr:DescribeRepositories", inventoryECR)
	registerInventory("aws_ecr_lifecycle_policy", "ecr:DescribeRepositories", inventoryECR)
}

func inventoryECR(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ecrSDKReader)(ecr.NewFromConfig(cfg))
	spec, _ := inventory.Lookup(c.Type)
	partition := inventory.AWSPartition(cfg.Region)
	prefix := "arn:" + partition + ":ecr:" + cfg.Region + ":" + account + ":repository/"
	seen := make(map[string]bool)
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		page, err := client.DescribeRepositories(ctx, &ecr.DescribeRepositoriesInput{RegistryId: &account, NextToken: token})
		if err != nil {
			return nil, err
		}
		if page.Repositories == nil {
			return nil, errComputeMetadata
		}
		for _, repo := range page.Repositories {
			name := aws.ToString(repo.RepositoryName)
			if len(name) < 2 || len(name) > 256 || !spec.StateID.MatchString(name) || seen[name] || aws.ToString(repo.RegistryId) != account || aws.ToString(repo.RepositoryArn) != prefix+name {
				return nil, errComputeMetadata
			}
			seen[name] = true
			if c.Type == "aws_ecr_lifecycle_policy" {
				if err := inventoryECRLifecycle(ctx, client, c, account, name); err != nil {
					// The parent listing succeeded. A child denial cannot be
					// attributed to DescribeRepositories, even on page one.
					c.Status = inventory.Incomplete
					return nil, err
				}
				continue
			}
			config := make(map[string]string)
			if repo.ImageTagMutability != "" {
				config["image_tag_mutability"] = string(repo.ImageTagMutability)
			}
			if scan := repo.ImageScanningConfiguration; scan != nil {
				config["scan_on_push"] = strconv.FormatBool(scan.ScanOnPush)
			}
			var encryption inventory.Resource
			if enc := repo.EncryptionConfiguration; enc != nil {
				config["encryption_type"] = string(enc.EncryptionType)
				key := aws.ToString(enc.KmsKey)
				inventory.SetOptional(config, "kms_key", "", enc.EncryptionType == types.EncryptionTypeAes256)
				if ref, err := arn.Parse(key); err == nil && ref.Region != cfg.Region {
					return nil, errComputeMetadata
				}
				encryption.Config = config
				if err := identityEncryption(&encryption, partition, "kms_key", key); err != nil {
					return nil, err
				}
			}
			r := addObservation(c, account, name, name, account, false, config)
			r.Links = encryption.Links
		}
		return page.NextToken, nil
	})
}

func inventoryECRLifecycle(ctx context.Context, client *ecrSDKReader, c *inventory.Collection, account, name string) error {
	out, err := client.GetLifecyclePolicy(ctx, &ecr.GetLifecyclePolicyInput{RegistryId: &account, RepositoryName: &name})
	var absent *types.LifecyclePolicyNotFoundException
	if errors.As(err, &absent) {
		return nil
	}
	if err != nil {
		return err
	}
	if aws.ToString(out.RegistryId) != account || aws.ToString(out.RepositoryName) != name {
		return errComputeMetadata
	}
	// The API has no metadata-only projection. Ignore user descriptions,
	// image selectors and retention values; never export the document.
	var policy struct {
		Rules []struct{ RulePriority int }
	}
	if json.Unmarshal([]byte(aws.ToString(out.LifecyclePolicyText)), &policy) != nil || len(policy.Rules) == 0 {
		return errComputeMetadata
	}
	for _, rule := range policy.Rules {
		if rule.RulePriority <= 0 {
			return errComputeMetadata
		}
	}
	r := addObservation(c, account, name, name, account, false, map[string]string{"rule_count": strconv.Itoa(len(policy.Rules))})
	computeLinks(r, "repository", "aws_ecr_repository", name)
	return nil
}
