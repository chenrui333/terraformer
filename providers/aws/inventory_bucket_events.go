// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"slices"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/s3control"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_s3_bucket_notification", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory("aws_s3_bucket_logging", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory("aws_s3_bucket_cors_configuration", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory("aws_s3_bucket_object_lock_configuration", "s3:ListAllMyBuckets", inventoryDataBuckets)
	registerInventory(s3ControlAccessPointResourceType, "s3:ListAccessPoints", inventoryAccessPoints)
}

// bucketDelivery reads settings that refer to other resources. It returns no
// fields if the bucket does not have the setting.
func bucketDelivery(ctx context.Context, client *s3.Client, c *inventory.Collection, region, account, name string) (map[string]string, []inventory.Link, error) {
	if c.Type == "aws_s3_bucket_notification" {
		out, err := client.GetBucketNotificationConfiguration(ctx, &s3.GetBucketNotificationConfigurationInput{Bucket: &name, ExpectedBucketOwner: &account})
		if err != nil {
			return nil, nil, err
		}
		queues, topics, functions := out.QueueConfigurations, out.TopicConfigurations, out.LambdaFunctionConfigurations
		if len(queues)+len(topics)+len(functions) == 0 && out.EventBridgeConfiguration == nil {
			return nil, nil, nil
		}
		// Rule names and object filters stay out.
		var events []s3types.Event
		var links []inventory.Link
		add := func(rule []s3types.Event, link inventory.Link, ok bool) {
			events = append(events, rule...)
			if ok {
				links = append(links, link)
			} else {
				c.Status = inventory.Incomplete
			}
		}
		for _, v := range queues {
			link, err := messagingQueueLink(aws.ToString(v.QueueArn), region, "queue")
			add(v.Events, link, err == nil)
		}
		for _, v := range topics {
			id := aws.ToString(v.TopicArn)
			a, ok := lambdaReference(id, region)
			add(v.Events, inventory.Link{Relation: "topic", Type: "aws_sns_topic", ID: id, Account: a.AccountID, Region: a.Region}, ok && computeID("aws_sns_topic", id))
		}
		for _, v := range functions {
			a, _ := lambdaReference(aws.ToString(v.LambdaFunctionArn), region)
			function, _, ok := lambdaFunctionPath(aws.ToString(v.LambdaFunctionArn), a.Region, a.AccountID)
			add(v.Events, inventory.Link{Relation: "function", Type: "aws_lambda_function", ID: function, Account: a.AccountID, Region: a.Region}, ok)
		}
		fields := map[string]string{
			"queue_count": strconv.Itoa(len(queues)), "topic_count": strconv.Itoa(len(topics)), "lambda_function_count": strconv.Itoa(len(functions)),
			"eventbridge": strconv.FormatBool(out.EventBridgeConfiguration != nil),
		}
		inventory.SetOptional(fields, "events", dataSet(events), len(queues)+len(topics)+len(functions) == 0)
		return fields, links, nil
	}
	out, err := client.GetBucketLogging(ctx, &s3.GetBucketLoggingInput{Bucket: &name, ExpectedBucketOwner: &account})
	if err != nil || out.LoggingEnabled == nil {
		return nil, nil, err
	}
	logging := out.LoggingEnabled
	target := aws.ToString(logging.TargetBucket)
	if !computeID("aws_s3_bucket", target) {
		return nil, nil, errDataShape
	}
	fields := map[string]string{"target_grant_count": strconv.Itoa(len(logging.TargetGrants))}
	var format string
	if f := logging.TargetObjectKeyFormat; f != nil && f.SimplePrefix != nil {
		format = "simple"
	} else if f != nil && f.PartitionedPrefix != nil && f.PartitionedPrefix.PartitionDateSource != "" {
		format = "partitioned:" + string(f.PartitionedPrefix.PartitionDateSource)
	}
	inventory.SetOptional(fields, "target_object_key_format", format, logging.TargetObjectKeyFormat == nil)
	// S3 requires a target bucket in the same account and region.
	return fields, []inventory.Link{{Relation: "target", Type: "aws_s3_bucket", ID: target}}, nil
}

// Origins and headers stay out. They can name internal hosts.
func bucketCORSFields(rules []s3types.CORSRule) map[string]string {
	if len(rules) == 0 {
		return nil
	}
	var methods []string
	open := false
	for _, rule := range rules {
		methods = append(methods, rule.AllowedMethods...)
		open = open || slices.Contains(rule.AllowedOrigins, "*")
	}
	fields := map[string]string{"rule_count": strconv.Itoa(len(rules)), "any_origin": strconv.FormatBool(open)}
	inventory.SetOptional(fields, "allowed_methods", dataSet(methods), false)
	return fields
}

func bucketLockFields(lock *s3types.ObjectLockConfiguration) map[string]string {
	if lock == nil || lock.ObjectLockEnabled == "" {
		return nil
	}
	fields := map[string]string{}
	var retention s3types.DefaultRetention
	if lock.Rule != nil && lock.Rule.DefaultRetention != nil {
		retention = *lock.Rule.DefaultRetention
	}
	inventory.SetOptional(fields, "default_retention_mode", string(retention.Mode), lock.Rule == nil)
	// A rule has a period in days or in years, never both.
	dataInt(fields, "default_retention_days", retention.Days, lock.Rule == nil || retention.Years != nil)
	dataInt(fields, "default_retention_years", retention.Years, lock.Rule == nil || retention.Days != nil)
	return fields
}

func inventoryAccessPoints(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*s3controlSDKReader)(s3control.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListAccessPoints(ctx, &s3control.ListAccessPointsInput{AccountId: &account, NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.AccessPointList == nil {
			return nil, errDataShape
		}
		for i := range p.AccessPointList {
			v := &p.AccessPointList[i]
			name := aws.ToString(v.Name)
			id := account + ":" + name
			if computeARN(aws.ToString(v.AccessPointArn), "s3", cfg.Region, account) != "accesspoint/"+name || !computeID(c.Type, id) || !seen.first(id) {
				c.Status = inventory.Incomplete
				continue
			}
			fields := map[string]string{}
			inventory.SetOptional(fields, "network_origin", string(v.NetworkOrigin), false)
			r := addObservation(c, account, id, name, account, false, fields)
			// The bucket can belong to another account, in the same region.
			if owner := aws.ToString(v.BucketAccountId); validDataAccount(owner) && computeID("aws_s3_bucket", aws.ToString(v.Bucket)) {
				fields["cross_account_bucket"] = strconv.FormatBool(owner != account)
				r.Links = append(r.Links, inventory.Link{Relation: "bucket", Type: "aws_s3_bucket", ID: *v.Bucket, Account: owner})
			} else {
				c.Status = inventory.Incomplete
			}
			if v.VpcConfiguration != nil {
				dataLink(r, "vpc", "aws_vpc", aws.ToString(v.VpcConfiguration.VpcId))
			}
			if err := accessPointBlock(ctx, client, account, name, fields); err != nil {
				c.Status = inventory.Incomplete
				if !awsDenied(err) || awsCredentialRefreshFailed(err) {
					return nil, err
				}
			}
		}
		return p.NextToken, nil
	})
}

// The detail names the endpoints but not the policy, which is a separate read.
func accessPointBlock(ctx context.Context, client *s3controlSDKReader, account, name string, fields map[string]string) error {
	out, err := client.GetAccessPoint(ctx, &s3control.GetAccessPointInput{AccountId: &account, Name: &name})
	if err != nil {
		return err
	}
	block := out.PublicAccessBlockConfiguration
	if block == nil || aws.ToString(out.Name) != name {
		return errDataShape
	}
	dataBool(fields, "block_public_acls", block.BlockPublicAcls)
	dataBool(fields, "ignore_public_acls", block.IgnorePublicAcls)
	dataBool(fields, "block_public_policy", block.BlockPublicPolicy)
	dataBool(fields, "restrict_public_buckets", block.RestrictPublicBuckets)
	return nil
}
