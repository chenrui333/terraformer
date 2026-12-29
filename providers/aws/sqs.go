// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

var sqsAllowEmptyValues = []string{"tags."}

type SqsGenerator struct {
	AWSService
}

type sqsQueueAttributeResource struct {
	attributeName sqstypes.QueueAttributeName
	attributeKey  string
	resourceType  string
	serviceName   string
}

var sqsQueueAttributeResources = []sqsQueueAttributeResource{
	{
		attributeName: sqstypes.QueueAttributeNamePolicy,
		attributeKey:  "policy",
		resourceType:  "aws_sqs_queue_policy",
		serviceName:   "sqs_queue_policy",
	},
	{
		attributeName: sqstypes.QueueAttributeNameRedrivePolicy,
		attributeKey:  "redrive_policy",
		resourceType:  "aws_sqs_queue_redrive_policy",
		serviceName:   "sqs_queue_redrive_policy",
	},
	{
		attributeName: sqstypes.QueueAttributeNameRedriveAllowPolicy,
		attributeKey:  "redrive_allow_policy",
		resourceType:  "aws_sqs_queue_redrive_allow_policy",
		serviceName:   "sqs_queue_redrive_allow_policy",
	},
}

func (g *SqsGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*sqsSDKReader)(sqs.NewFromConfig(config))

	// SQS omits NextToken unless MaxResults is set, even with the SDK paginator.
	input := &sqs.ListQueuesInput{MaxResults: aws.Int32(1000)}
	if prefix, ok := os.LookupEnv("SQS_PREFIX"); ok {
		input.QueueNamePrefix = aws.String(prefix)
	}

	p := sqs.NewListQueuesPaginator(svc, input)
	seen := awsPageTokens{}
	var resources []terraformutils.Resource
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListQueues", page.NextToken, false); err != nil {
			return err
		}
		for _, queueURL := range page.QueueUrls {
			queueName := arnLastSegment(queueURL, "/")
			queueResource := newSqsQueueResource(queueURL, queueName)
			start := len(resources)
			if g.shouldAppendQueueResource(queueResource) {
				resources = append(resources, queueResource)
			}
			if !g.shouldLoadQueueAttributeResources(queueResource) {
				continue
			}
			if err := g.addQueueAttributeResources(svc, &resources, queueURL, queueName); err != nil {
				if sqsQueueMissing(err) {
					resources = resources[:start]
					continue
				}
				return fmt.Errorf("SQS queue %q: %w", queueURL, err)
			}
		}
	}
	g.Resources = resources
	return nil
}

func newSqsQueueResource(queueURL, queueName string) terraformutils.Resource {
	resource := terraformutils.NewSimpleResource(
		queueURL,
		queueName,
		"aws_sqs_queue",
		"aws",
		sqsAllowEmptyValues,
	)
	// Provider read derives a prefix from generated names, but accepts only name.
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^name_prefix$")
	return resource
}

func newSqsQueueAttributeResource(queueURL, queueName, value string, resource sqsQueueAttributeResource) terraformutils.Resource {
	return terraformutils.NewResource(
		queueURL,
		queueName,
		resource.resourceType,
		"aws",
		map[string]string{
			"queue_url":           queueURL,
			resource.attributeKey: value,
		},
		sqsAllowEmptyValues,
		map[string]interface{}{},
	)
}

func (g *SqsGenerator) addQueueAttributeResources(svc *sqsSDKReader, resources *[]terraformutils.Resource, queueURL, queueName string) error {
	output, err := svc.GetQueueAttributes(context.TODO(), &sqs.GetQueueAttributesInput{
		AttributeNames: []sqstypes.QueueAttributeName{
			sqstypes.QueueAttributeNamePolicy,
			sqstypes.QueueAttributeNameRedrivePolicy,
			sqstypes.QueueAttributeNameRedriveAllowPolicy,
		},
		QueueUrl: aws.String(queueURL),
	})
	if err != nil {
		return err
	}
	if output == nil || len(output.Attributes) == 0 {
		return nil
	}

	for _, resource := range sqsQueueAttributeResources {
		value := output.Attributes[string(resource.attributeName)]
		if !sqsQueueAttributeConfigured(value) {
			continue
		}
		queueAttributeResource := newSqsQueueAttributeResource(queueURL, queueName, value, resource)
		if !g.shouldAppendQueueAttributeResource(resource, queueAttributeResource) {
			continue
		}
		*resources = append(*resources, queueAttributeResource)
	}

	return nil
}

func (g *SqsGenerator) shouldAppendQueueResource(queueResource terraformutils.Resource) bool {
	if !g.queueMatchesInitialIDFilters(queueResource) {
		return false
	}
	if g.hasTypedSqsChildFilter() && !g.hasTypedFilterFor("sqs_queue") && !g.hasUntypedIDFilter() {
		return false
	}
	return true
}

func (g *SqsGenerator) shouldLoadQueueAttributeResources(queueResource terraformutils.Resource) bool {
	matches := g.queueMatchesInitialIDFilters(queueResource)
	if !g.hasTypedSqsChildFilter() {
		return matches && !g.hasTypedNonIDQueueFilter()
	}
	// The ID of a child selects it, even if its queue is not selected.
	return (matches || g.hasTypedSqsChildIDFilter()) && g.queueMatchesAnySqsChildInitialFilter(queueResource)
}

func (g *SqsGenerator) shouldAppendQueueAttributeResource(resource sqsQueueAttributeResource, queueAttributeResource terraformutils.Resource) bool {
	if !g.hasTypedSqsChildFilter() {
		return true
	}

	hasTypedResourceFilter := false
	for _, filter := range g.Filter {
		if filter.ServiceName == "" || !filter.IsApplicable(resource.serviceName) {
			continue
		}
		hasTypedResourceFilter = true
		if !filter.Filter(queueAttributeResource) {
			return false
		}
	}
	return hasTypedResourceFilter
}

func (g *SqsGenerator) queueMatchesInitialIDFilters(queueResource terraformutils.Resource) bool {
	for _, filter := range g.Filter {
		if filter.FieldPath != "id" || !filter.IsApplicable("sqs_queue") {
			continue
		}
		if !filter.Filter(queueResource) {
			return false
		}
	}
	return true
}

func (g *SqsGenerator) queueMatchesAnySqsChildInitialFilter(queueResource terraformutils.Resource) bool {
	for _, resource := range sqsQueueAttributeResources {
		childResource := newSqsQueueAttributeResource(queueResource.InstanceState.ID, queueResource.ResourceName, "", resource)
		childHasFilter := false
		childMatches := true
		for _, filter := range g.Filter {
			if filter.ServiceName == "" || !filter.IsApplicable(resource.serviceName) {
				continue
			}
			childHasFilter = true
			if filter.FieldPath != "id" {
				return true
			}
			if !filter.Filter(childResource) {
				childMatches = false
				break
			}
		}
		if childHasFilter && childMatches {
			return true
		}
	}
	return false
}

func (g *SqsGenerator) hasTypedSqsChildFilter() bool {
	for _, resource := range sqsQueueAttributeResources {
		if g.hasTypedFilterFor(resource.serviceName) {
			return true
		}
	}
	return false
}

func (g *SqsGenerator) hasTypedFilterFor(serviceName string) bool {
	for _, filter := range g.Filter {
		if filter.ServiceName == serviceName {
			return true
		}
	}
	return false
}

func (g *SqsGenerator) hasTypedSqsChildIDFilter() bool {
	return slices.ContainsFunc(sqsQueueAttributeResources, func(resource sqsQueueAttributeResource) bool {
		return len(awsTypedIDFilterValues(g.Filter, resource.serviceName)) != 0
	})
}

func (g *SqsGenerator) hasTypedNonIDQueueFilter() bool {
	for _, filter := range g.Filter {
		if filter.ServiceName == "sqs_queue" && filter.FieldPath != "id" {
			return true
		}
	}
	return false
}

func (g *SqsGenerator) hasUntypedIDFilter() bool {
	for _, filter := range g.Filter {
		if filter.ServiceName == "" && filter.FieldPath == "id" {
			return true
		}
	}
	return false
}

// PostConvertHook for add policy json as heredoc
func (g *SqsGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	splitAttributesByQueueURL := g.sqsSplitAttributesByQueueURL()

	for i, resource := range g.Resources {
		switch resource.InstanceInfo.Type {
		case "aws_sqs_queue":
			for attributeKey := range splitAttributesByQueueURL[resource.InstanceState.ID] {
				delete(g.Resources[i].Item, attributeKey)
			}
			g.wrapSqsJSONField(i, "policy")
		case "aws_sqs_queue_policy":
			g.wrapSqsJSONField(i, "policy")
		case "aws_sqs_queue_redrive_policy":
			g.wrapSqsJSONField(i, "redrive_policy")
		case "aws_sqs_queue_redrive_allow_policy":
			g.wrapSqsJSONField(i, "redrive_allow_policy")
		}
	}
	return nil
}

func (g *SqsGenerator) sqsSplitAttributesByQueueURL() map[string]map[string]struct{} {
	attributesByQueueURL := map[string]map[string]struct{}{}
	for _, resource := range g.Resources {
		var attributeKey string
		switch resource.InstanceInfo.Type {
		case "aws_sqs_queue_policy":
			attributeKey = "policy"
		case "aws_sqs_queue_redrive_policy":
			attributeKey = "redrive_policy"
		case "aws_sqs_queue_redrive_allow_policy":
			attributeKey = "redrive_allow_policy"
		default:
			continue
		}

		queueURL := resource.InstanceState.ID
		if queueURL == "" {
			continue
		}
		if _, ok := attributesByQueueURL[queueURL]; !ok {
			attributesByQueueURL[queueURL] = map[string]struct{}{}
		}
		attributesByQueueURL[queueURL][attributeKey] = struct{}{}
	}
	return attributesByQueueURL
}

func (g *SqsGenerator) wrapSqsJSONField(resourceIndex int, field string) {
	value, ok := g.Resources[resourceIndex].Item[field].(string)
	if !ok || value == "" {
		return
	}
	g.Resources[resourceIndex].Item[field] = fmt.Sprintf("<<POLICY\n%s\nPOLICY", value)
}

func sqsQueueAttributeConfigured(value string) bool {
	return value != ""
}

func sqsQueueMissing(err error) bool {
	var notFound *sqstypes.QueueDoesNotExist
	return errors.As(err, &notFound)
}
