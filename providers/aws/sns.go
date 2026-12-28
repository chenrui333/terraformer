// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"reflect"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/internal/credentials"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const (
	snsTopicResourceType             = "aws_sns_topic"
	snsTopicDataProtectionPolicyType = "aws_sns_topic_data_protection_policy"
	snsTopicPolicyResourceType       = "aws_sns_topic_policy"
	snsTopicSubscriptionResourceType = "aws_sns_topic_subscription"
	snsTopicAttributeOwner           = "Owner"
	snsTopicAttributePolicy          = "Policy"
	snsTopicAttributeTopicARN        = "TopicArn"
	snsTopicPolicyName               = "topic_policy"
	snsTopicDataProtectionPolicyName = "data_protection_policy"
)

var snsAllowEmptyValues = []string{"tags."}

type SnsGenerator struct {
	AWSService
}

func (g *SnsGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := sns.NewFromConfig(config)
	p := sns.NewListTopicsPaginator(svc, &sns.ListTopicsInput{})
	seen := awsPageTokens{}
	var resources []terraformutils.Resource
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListTopics", page.NextToken, false); err != nil {
			return err
		}
		for _, topic := range page.Topics {
			topicARN := StringValue(topic.TopicArn)
			load, self := selectAWSParent(g.Filter, "sns_topic", "sns_topic_", topicARN, ":")
			if topicARN == "" || !load {
				continue
			}
			topicResources, err := g.loadTopic(svc, topicARN)
			if err != nil {
				var notFound *snstypes.NotFoundException
				if errors.As(err, &notFound) {
					continue // Deleted since it was listed.
				}
				return err
			}
			if !self {
				topicResources = keepAWSFilteredTypes(g.Filter, topicResources)
			}
			resources = append(resources, topicResources...)
		}
	}
	g.Resources = resources
	return nil
}

func (g *SnsGenerator) loadTopic(svc *sns.Client, topicARN string) ([]terraformutils.Resource, error) {
	topicName := arnLastSegment(topicARN, ":")
	topic := terraformutils.NewSimpleResource(topicARN, topicName, snsTopicResourceType, "aws", snsAllowEmptyValues)
	// Provider read derives a prefix from generated names, but accepts only name.
	topic.IgnoreKeys = append(topic.IgnoreKeys, "^name_prefix$")
	resources := []terraformutils.Resource{topic}
	policies, err := g.loadTopicPolicies(svc, topicARN, topicName)
	if err != nil {
		return nil, err
	}
	resources = append(resources, policies...)

	p := sns.NewListSubscriptionsByTopicPaginator(svc, &sns.ListSubscriptionsByTopicInput{TopicArn: &topicARN})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, fmt.Errorf("list SNS subscriptions for topic %s: %w", topicARN, err)
		}
		if err := seen.check("ListSubscriptionsByTopic", page.NextToken, false); err != nil {
			return nil, err
		}
		for _, subscription := range page.Subscriptions {
			// A subscription has no ARN before it is confirmed. SNS masks
			// passwords, so endpoints that look the same can be different.
			name := ""
			if arn := StringValue(subscription.SubscriptionArn); strings.HasPrefix(arn, "arn:") {
				name = arn
			}
			if endpoint := StringValue(subscription.Endpoint); endpoint != "" && !credentials.URL(endpoint) {
				name = strings.Join([]string{topicARN, StringValue(subscription.Owner), StringValue(subscription.Protocol), endpoint}, "\x00")
			}
			resource, reason := newSNSSubscriptionResource(topicARN, subscription)
			if reason != "" {
				g.countObject(reason, snsTopicSubscriptionResourceType, StringValue(subscription.SubscriptionArn), name)
				continue
			}
			g.foundObject(snsTopicSubscriptionResourceType, name, resource.InstanceState.ID)
			resources = append(resources, resource)
		}
	}
	return resources, nil
}

// newSNSSubscriptionResource returns a reason instead of a resource that cannot
// be imported.
func newSNSSubscriptionResource(topicARN string, subscription snstypes.Subscription) (terraformutils.Resource, importreport.Reason) {
	subscriptionARN := StringValue(subscription.SubscriptionArn)
	// Unconfirmed and deleted subscriptions have a status in place of an ARN.
	if !strings.HasPrefix(subscriptionARN, "arn:") {
		if subscriptionARN == "Deleted" {
			return terraformutils.Resource{}, importreport.ReasonDeleted
		}
		return terraformutils.Resource{}, importreport.ReasonNotReady
	}
	// A topic also lists subscriptions owned by other accounts. Only their
	// owner can read or manage them.
	if owner := StringValue(subscription.Owner); owner != "" && owner != snsTopicAccount(topicARN) {
		return terraformutils.Resource{}, importreport.ReasonOwnership
	}
	switch StringValue(subscription.Protocol) {
	case "email", "email-json":
		// Recreating these needs the recipient to confirm again.
		return terraformutils.Resource{}, importreport.ReasonUnsupported
	case "http", "https":
		// SNS masks a password in the URL, and the endpoint would otherwise
		// publish webhook keys in configuration and state.
		if credentials.URL(StringValue(subscription.Endpoint)) {
			log.Printf("skipping SNS subscription %s: endpoint may contain a credential", subscriptionARN)
			return terraformutils.Resource{}, importreport.ReasonCredential
		}
	}
	return terraformutils.NewResource(
		subscriptionARN,
		"subscription-"+arnLastSegment(subscriptionARN, ":"),
		snsTopicSubscriptionResourceType,
		"aws",
		map[string]string{
			// Provider defaults that its read does not populate.
			"confirmation_timeout_in_minutes": "1",
			"endpoint_auto_confirms":          "false",
		},
		snsAllowEmptyValues,
		map[string]interface{}{},
	), ""
}

func snsTopicAccount(topicARN string) string {
	parts := strings.SplitN(topicARN, ":", 6)
	if len(parts) != 6 {
		return ""
	}
	return parts[4]
}

func (g *SnsGenerator) loadTopicPolicies(svc *sns.Client, topicARN, topicName string) ([]terraformutils.Resource, error) {
	attributes, err := svc.GetTopicAttributes(context.TODO(), &sns.GetTopicAttributesInput{
		TopicArn: &topicARN,
	})
	if err != nil {
		return nil, fmt.Errorf("get SNS topic attributes for %s: %w", topicARN, err)
	}
	var resources []terraformutils.Resource
	if resource, ok := newSNSTopicPolicyResource(topicARN, topicName, attributes); ok {
		resources = append(resources, resource)
	}

	if !snsTopicSupportsDataProtectionPolicy(topicName) {
		return resources, nil
	}
	//listcheck:allow error topics cannot have this policy in partitions without data protection
	dataProtectionPolicy, err := svc.GetDataProtectionPolicy(context.TODO(), &sns.GetDataProtectionPolicyInput{
		ResourceArn: &topicARN,
	})
	if err != nil {
		if snsDataProtectionPolicyNotFound(err) || snsDataProtectionPolicyUnsupported(err) {
			return resources, nil
		}
		return nil, fmt.Errorf("get SNS topic data protection policy for %s: %w", topicARN, err)
	}
	if resource, ok := newSNSTopicDataProtectionPolicyResource(topicARN, topicName, dataProtectionPolicy); ok {
		resources = append(resources, resource)
	}
	return resources, nil
}

func newSNSTopicPolicyResource(topicARN, topicName string, output *sns.GetTopicAttributesOutput) (terraformutils.Resource, bool) {
	if topicARN == "" || output == nil || output.Attributes == nil {
		return terraformutils.Resource{}, false
	}
	policy := output.Attributes[snsTopicAttributePolicy]
	if policy == "" || snsDefaultTopicPolicy(topicARN, policy) {
		return terraformutils.Resource{}, false
	}
	attributes := map[string]string{
		"arn":    output.Attributes[snsTopicAttributeTopicARN],
		"policy": policy,
	}
	if attributes["arn"] == "" {
		attributes["arn"] = topicARN
	}
	if owner := output.Attributes[snsTopicAttributeOwner]; owner != "" {
		attributes["owner"] = owner
	}
	return terraformutils.NewResource(
		snsTopicPolicyImportID(topicARN),
		snsResourceName(snsTopicPolicyName, topicName, topicARN),
		snsTopicPolicyResourceType,
		"aws",
		attributes,
		snsAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newSNSTopicDataProtectionPolicyResource(topicARN, topicName string, output *sns.GetDataProtectionPolicyOutput) (terraformutils.Resource, bool) {
	if topicARN == "" || output == nil || StringValue(output.DataProtectionPolicy) == "" {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		snsTopicDataProtectionPolicyImportID(topicARN),
		snsResourceName(snsTopicDataProtectionPolicyName, topicName, topicARN),
		snsTopicDataProtectionPolicyType,
		"aws",
		map[string]string{
			"arn":    topicARN,
			"policy": StringValue(output.DataProtectionPolicy),
		},
		snsAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func snsTopicPolicyImportID(topicARN string) string {
	return topicARN
}

func snsTopicDataProtectionPolicyImportID(topicARN string) string {
	return topicARN
}

func snsResourceName(parts ...string) string {
	return resourceNameWithLengthPrefixes(parts...)
}

func snsDataProtectionPolicyNotFound(err error) bool {
	var notFound *snstypes.NotFoundException
	if errors.As(err, &notFound) {
		return true
	}
	var resourceNotFound *snstypes.ResourceNotFoundException
	if errors.As(err, &resourceNotFound) {
		return true
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NotFound", "NotFoundException", "ResourceNotFoundException":
			return true
		}
	}
	return false
}

// Some partitions do not implement data protection. Denied reads are errors.
func snsDataProtectionPolicyUnsupported(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "InvalidAction", "UnknownOperationException", "UnsupportedOperation", "UnsupportedOperationException":
			return true
		}
	}
	return false
}

// snsDefaultTopicPolicy recognizes the policy AWS gives every topic, which the
// provider also restores when a topic policy resource is destroyed. Edited
// policies often keep its IDs, so compare the whole document.
func snsDefaultTopicPolicy(topicARN, policy string) bool {
	var document struct {
		Version   string
		ID        string `json:"Id"`
		Statement []struct {
			Sid       string
			Effect    string
			Principal map[string]string
			Action    []string
			Resource  string
			Condition map[string]map[string]string
		}
	}
	decoder := json.NewDecoder(strings.NewReader(policy))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil || document.Version != "2008-10-17" ||
		document.ID != "__default_policy_ID" || len(document.Statement) != 1 {
		return false
	}
	statement := document.Statement[0]
	actions := map[string]bool{}
	for _, action := range statement.Action {
		// Older topics also allow SNS:Receive.
		if action != "SNS:Receive" {
			actions[action] = true
		}
	}
	return statement.Sid == "__default_statement_ID" && statement.Effect == "Allow" && statement.Resource == topicARN &&
		maps.Equal(statement.Principal, map[string]string{"AWS": "*"}) &&
		reflect.DeepEqual(statement.Condition, map[string]map[string]string{
			"StringEquals": {"AWS:SourceOwner": snsTopicAccount(topicARN)},
		}) &&
		maps.Equal(actions, map[string]bool{
			"SNS:GetTopicAttributes": true, "SNS:SetTopicAttributes": true, "SNS:AddPermission": true,
			"SNS:RemovePermission": true, "SNS:DeleteTopic": true, "SNS:Subscribe": true,
			"SNS:ListSubscriptionsByTopic": true, "SNS:Publish": true,
		})
}

func snsTopicSupportsDataProtectionPolicy(topicName string) bool {
	return !strings.HasSuffix(topicName, ".fifo")
}

// PostConvertHook for add policy json as heredoc
func (g *SnsGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	splitPolicyTopicARNs := snsSplitTopicPolicyARNs(g.Resources)
	for i, resource := range g.Resources {
		if resource.InstanceInfo == nil {
			continue
		}
		switch resource.InstanceInfo.Type {
		case snsTopicResourceType:
			deleteZeroArguments(resource.Item, "maximum_message_size", "signature_version")
			if resource.InstanceState != nil && (splitPolicyTopicARNs[resource.InstanceState.ID] ||
				snsDefaultTopicPolicy(resource.InstanceState.ID, resource.InstanceState.Attributes["policy"])) {
				delete(g.Resources[i].Item, "policy")
			}
			g.wrapSNSPolicyField(i, "policy")
		case snsTopicPolicyResourceType, snsTopicDataProtectionPolicyType:
			g.wrapSNSPolicyField(i, "policy")
		}
	}
	return nil
}

func (g *SnsGenerator) wrapSNSPolicyField(resourceIndex int, field string) {
	val, ok := g.Resources[resourceIndex].Item[field].(string)
	if !ok || val == "" {
		return
	}
	g.Resources[resourceIndex].Item[field] = fmt.Sprintf(`<<POLICY
%s
POLICY`, val)
}

func snsSplitTopicPolicyARNs(resources []terraformutils.Resource) map[string]bool {
	arns := map[string]bool{}
	for _, resource := range resources {
		if resource.InstanceInfo == nil || resource.InstanceInfo.Type != snsTopicPolicyResourceType || resource.InstanceState == nil {
			continue
		}
		arns[resource.InstanceState.ID] = true
	}
	return arns
}
