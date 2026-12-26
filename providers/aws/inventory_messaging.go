//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
	strict "sigs.k8s.io/json"
)

func init() {
	registerInventory("aws_sqs_queue", "sqs:ListQueues", inventoryQueues)
	registerInventory("aws_sns_topic", "sns:ListTopics", inventoryTopics)
	registerInventory("aws_sns_topic_subscription", "sns:ListTopics", inventoryTopics)
}

var (
	errMessagingMetadata = errors.New("missing or inconsistent messaging inventory metadata")
	queueInventoryName   = lazyregexp.New(`^(?:[A-Za-z0-9_-]{1,80}|[A-Za-z0-9_-]{1,75}\.fifo)$`)
)

func inventoryQueues(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*sqsSDKReader)(sqs.NewFromConfig(cfg))
	suffix := "amazonaws.com"
	if inventory.AWSPartition(cfg.Region) == "aws-cn" {
		suffix = "amazonaws.com.cn"
	}
	prefix := "https://sqs." + cfg.Region + "." + suffix + "/" + account + "/"
	return computeNames(ctx, c, func(token *string) ([]string, *string, error) {
		// Without MaxResults, SQS can truncate a list without a cursor.
		p, err := client.ListQueues(ctx, &sqs.ListQueuesInput{NextToken: token, MaxResults: aws.Int32(1000)})
		if err != nil {
			return nil, nil, err
		}
		return p.QueueUrls, p.NextToken, nil
	}, func(url string) error {
		name, ok := strings.CutPrefix(url, prefix)
		if !ok || !queueInventoryName.MatchString(name) {
			return errMessagingMetadata
		}
		// Never request the queue policy. SQS rejects FIFO attributes on
		// a standard queue.
		attributes := queueInventoryAttributes
		fifo := strings.HasSuffix(name, ".fifo")
		if fifo {
			attributes = append(slices.Clip(attributes), sqstypes.QueueAttributeNameContentBasedDeduplication)
		}
		p, err := client.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{QueueUrl: &url, AttributeNames: attributes})
		if err != nil {
			return err
		}
		id := p.Attributes["QueueArn"]
		if computeARN(id, "sqs", cfg.Region, account) != name {
			return errMessagingMetadata
		}
		config := map[string]string{"fifo_queue": strconv.FormatBool(fifo)}
		if !queueFields(config, p.Attributes, fifo) {
			return errMessagingMetadata
		}
		var target string
		if raw, configured := p.Attributes["RedrivePolicy"]; configured {
			var policy struct {
				Target string      `json:"deadLetterTargetArn"`
				Count  json.Number `json:"maxReceiveCount"`
			}
			if problems, err := strict.UnmarshalStrict([]byte(raw), &policy); err != nil || len(problems) > 0 {
				return errMessagingMetadata
			}
			target = policy.Target
			dlq := computeARN(target, "sqs", cfg.Region, account)
			count, err := policy.Count.Int64()
			if err != nil || count < 1 || count > 1000 || !queueInventoryName.MatchString(dlq) || dlq == name || strings.HasSuffix(dlq, ".fifo") != fifo {
				return errMessagingMetadata
			}
			config["max_receive_count"] = strconv.FormatInt(count, 10)
		} else {
			// The attribute was requested and returned only when configured.
			config["max_receive_count"] = inventory.NotSet
		}
		r := addObservation(c, account, id, name, account, false, config)
		computeLinks(r, "dead-letter-queue", "aws_sqs_queue", target)
		return nil
	})
}

var queueInventoryAttributes = []sqstypes.QueueAttributeName{
	sqstypes.QueueAttributeNameQueueArn, sqstypes.QueueAttributeNameRedrivePolicy,
	sqstypes.QueueAttributeNameVisibilityTimeout, sqstypes.QueueAttributeNameMessageRetentionPeriod,
	sqstypes.QueueAttributeNameDelaySeconds, sqstypes.QueueAttributeNameMaximumMessageSize,
	sqstypes.QueueAttributeNameReceiveMessageWaitTimeSeconds,
	sqstypes.QueueAttributeNameKmsMasterKeyId, sqstypes.QueueAttributeNameSqsManagedSseEnabled,
}

// The key ID selects the encryption mode and is not recorded.
func queueFields(config, attributes map[string]string, fifo bool) bool {
	for field, name := range map[string]sqstypes.QueueAttributeName{
		"visibility_timeout_seconds": sqstypes.QueueAttributeNameVisibilityTimeout,
		"message_retention_seconds":  sqstypes.QueueAttributeNameMessageRetentionPeriod,
		"delay_seconds":              sqstypes.QueueAttributeNameDelaySeconds,
		"max_message_size":           sqstypes.QueueAttributeNameMaximumMessageSize,
		"receive_wait_time_seconds":  sqstypes.QueueAttributeNameReceiveMessageWaitTimeSeconds,
	} {
		if raw, ok := attributes[string(name)]; ok {
			n, err := strconv.ParseUint(raw, 10, 32)
			if err != nil {
				return false
			}
			config[field] = strconv.FormatUint(n, 10)
		}
	}
	managed := attributes[string(sqstypes.QueueAttributeNameSqsManagedSseEnabled)]
	mode := ""
	switch {
	case attributes[string(sqstypes.QueueAttributeNameKmsMasterKeyId)] != "":
		mode = "SSE-KMS"
	case managed == "true":
		mode = "SSE-SQS"
	}
	inventory.SetOptional(config, "encryption", mode, managed == "false")
	switch dedup := attributes[string(sqstypes.QueueAttributeNameContentBasedDeduplication)]; dedup {
	case "true", "false", "":
		inventory.SetOptional(config, "content_based_deduplication", dedup, !fifo)
	default:
		return false
	}
	return true
}

// A subscription or rule can point outside the source account or region.
// Never use a generic ARN check to copy arbitrary endpoint strings.
func messagingQueueLink(raw, region, relation string) (inventory.Link, error) {
	a, err := arn.Parse(raw)
	if err != nil || a.Service != "sqs" || a.Partition != inventory.AWSPartition(region) || inventory.AWSPartition(a.Region) != a.Partition || !accountNumber.MatchString(a.AccountID) || !queueInventoryName.MatchString(a.Resource) {
		return inventory.Link{}, errMessagingMetadata
	}
	return inventory.Link{Type: "aws_sqs_queue", ID: raw, Account: a.AccountID, Region: a.Region, Relation: relation}, nil
}

func inventoryTopics(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := sns.NewFromConfig(cfg)
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListTopics(ctx, &sns.ListTopicsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.Topics == nil {
			return nil, errMessagingMetadata
		}
		for _, topic := range p.Topics {
			id := aws.ToString(topic.TopicArn)
			name := computeARN(id, "sns", cfg.Region, account)
			if name == "" || !computeID("aws_sns_topic", id) || !seen.first(id) {
				return nil, errMessagingMetadata
			}
			if c.Type == "aws_sns_topic" {
				addObservation(c, account, id, name, account, false, map[string]string{"fifo_topic": strconv.FormatBool(strings.HasSuffix(name, ".fifo"))})
			} else if err := inventorySubscriptions(ctx, client, c, account, cfg.Region, id); err != nil {
				c.Status = inventory.Incomplete
				return nil, err
			}
		}
		return p.NextToken, nil
	})
}

func inventorySubscriptions(ctx context.Context, client *sns.Client, c *inventory.Collection, account, region, topic string) error {
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListSubscriptionsByTopic(ctx, &sns.ListSubscriptionsByTopicInput{TopicArn: &topic, NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.Subscriptions == nil {
			return nil, errMessagingMetadata
		}
		for _, sub := range p.Subscriptions {
			id, owner := aws.ToString(sub.SubscriptionArn), aws.ToString(sub.Owner)
			if id == "PendingConfirmation" || id == "Deleted" {
				continue
			}
			if aws.ToString(sub.TopicArn) != topic || !strings.HasPrefix(id, topic+":") || !computeID(c.Type, id) || !seen.first(id) || !accountNumber.MatchString(owner) {
				return nil, errMessagingMetadata
			}
			links := []inventory.Link{{Relation: "topic", Type: "aws_sns_topic", ID: topic, Account: account, Region: region}}
			protocol := aws.ToString(sub.Protocol)
			switch protocol {
			case "sqs":
				queue, err := messagingQueueLink(aws.ToString(sub.Endpoint), region, "queue")
				if err != nil {
					return nil, err
				}
				links = append(links, queue)
			case "http", "https", "email", "email-json", "sms", "application", "lambda", "firehose":
				// The endpoint can contain credentials or personal data.
			default:
				return nil, errMessagingMetadata
			}
			r := addObservation(c, account, id, "", owner, false, map[string]string{"protocol": protocol})
			r.Links = links
		}
		return p.NextToken, nil
	})
}
