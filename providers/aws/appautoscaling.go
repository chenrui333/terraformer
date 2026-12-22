// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/applicationautoscaling"
	"github.com/aws/aws-sdk-go-v2/service/applicationautoscaling/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

var appAutoscalingAllowEmptyValues = []string{"tags."}

type AppAutoscalingGenerator struct {
	AWSService
}

type appAutoscalingReader interface {
	applicationautoscaling.DescribeScalableTargetsAPIClient
	applicationautoscaling.DescribeScalingPoliciesAPIClient
}

func (g *AppAutoscalingGenerator) InitResources() error {
	config, err := g.generateConfig()
	if err != nil {
		return err
	}
	return g.discover((*applicationautoscalingSDKReader)(applicationautoscaling.NewFromConfig(config)))
}

func (g *AppAutoscalingGenerator) discover(svc appAutoscalingReader) error {
	// Both list operations are scoped to a single service namespace.
	for _, namespace := range types.ServiceNamespace("").Values() {
		if g.wants("appautoscaling_target", namespace) {
			if err := eachScalableTarget(svc, namespace, g.addTarget); err != nil {
				return fmt.Errorf("discovering %s scalable targets: %w", namespace, err)
			}
		}
		if g.wants("appautoscaling_policy", namespace) {
			if err := g.loadPolicies(svc, namespace); err != nil {
				return fmt.Errorf("discovering %s scaling policies: %w", namespace, err)
			}
		}
	}
	return nil
}

func (g *AppAutoscalingGenerator) wants(kind string, namespace types.ServiceNamespace) bool {
	return awsWantsTypes(g.Filter, "appautoscaling_", kind) &&
		awsParentFilterAllows(g.Filter, kind, "service_namespace", string(namespace))
}

func eachScalableTarget(svc applicationautoscaling.DescribeScalableTargetsAPIClient, namespace types.ServiceNamespace, visit func(types.ScalableTarget)) error {
	seen := awsPageTokens{}
	p := applicationautoscaling.NewDescribeScalableTargetsPaginator(svc, &applicationautoscaling.DescribeScalableTargetsInput{ServiceNamespace: namespace})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeScalableTargets", page.NextToken, false); err != nil {
			return err
		}
		for _, target := range page.ScalableTargets {
			visit(target)
		}
	}
	return nil
}

func (g *AppAutoscalingGenerator) addTarget(target types.ScalableTarget) {
	resourceID := StringValue(target.ResourceId)
	if resourceID == "" || target.ScalableDimension == "" {
		return
	}
	id := appAutoscalingImportID(target.ServiceNamespace, resourceID, target.ScalableDimension)
	g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewSimpleResource(
		id, id, "aws_appautoscaling_target", "aws", appAutoscalingAllowEmptyValues,
	), id))
}

func (g *AppAutoscalingGenerator) loadPolicies(svc applicationautoscaling.DescribeScalingPoliciesAPIClient, namespace types.ServiceNamespace) error {
	seen := awsPageTokens{}
	p := applicationautoscaling.NewDescribeScalingPoliciesPaginator(svc, &applicationautoscaling.DescribeScalingPoliciesInput{ServiceNamespace: namespace})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeScalingPolicies", page.NextToken, false); err != nil {
			return err
		}
		for _, policy := range page.ScalingPolicies {
			g.addPolicy(policy)
		}
	}
	return nil
}

func (g *AppAutoscalingGenerator) addPolicy(policy types.ScalingPolicy) {
	name, resourceID := StringValue(policy.PolicyName), StringValue(policy.ResourceId)
	if name == "" || resourceID == "" || policy.ScalableDimension == "" {
		return
	}
	id := appAutoscalingImportID(policy.ServiceNamespace, resourceID, policy.ScalableDimension, name)
	resource := terraformutils.NewResource(id, id, "aws_appautoscaling_policy", "aws", map[string]string{
		"name":               name,
		"resource_id":        resourceID,
		"scalable_dimension": string(policy.ScalableDimension),
		"service_namespace":  string(policy.ServiceNamespace),
	}, appAutoscalingAllowEmptyValues, map[string]interface{}{})
	switch policy.ServiceNamespace {
	case types.ServiceNamespaceDynamodb, types.ServiceNamespaceKafka:
		// The importer parses these resource IDs from the left.
		resource = awsImportFirst(resource, id)
	default:
		if strings.Contains(name, "/") {
			// The importer would split this name, but Read needs only the
			// seeded fields. InitialCleanup assigns the native ID.
			break
		}
		resource = awsImportFirst(resource, id)
	}
	g.Resources = append(g.Resources, resource)
}

func appAutoscalingImportID(namespace types.ServiceNamespace, resourceID string, dimension types.ScalableDimension, name ...string) string {
	return strings.Join(append([]string{string(namespace), resourceID, string(dimension)}, name...), "/")
}

// Native IDs repeat: a table's read and write targets share its resource ID.
func (g *AppAutoscalingGenerator) InitialCleanup() {
	g.Resources = awsFilterResources(g.Filter, g.Resources, true)
	for i := range g.Resources {
		if state := g.Resources[i].InstanceState; state.Meta == nil {
			state.ID = state.Attributes["name"]
		}
	}
}

func (g *AppAutoscalingGenerator) PostRefreshCleanup() {
	g.Resources = awsFilterResources(g.Filter, g.Resources, false)
}

func (g *AppAutoscalingGenerator) PostConvertHook() error {
	for i := range g.Resources {
		// AWS assigns the service-linked role and may replace it.
		if role, _ := g.Resources[i].Item["role_arn"].(string); strings.Contains(role, ":role/aws-service-role/") {
			delete(g.Resources[i].Item, "role_arn")
		}
	}
	terraformutils.EscapeResourceLiterals(g.Resources)
	removeComputedTags(g.Resources)
	return nil
}
