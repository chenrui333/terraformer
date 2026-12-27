// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var cloudFormationAllowEmptyValues = []string{"tags."}

type CloudFormationGenerator struct {
	AWSService
}

func (g *CloudFormationGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*cloudformationSDKReader)(cloudformation.NewFromConfig(config))
	seen := awsPageTokens{}
	p := cloudformation.NewListStacksPaginator(svc, &cloudformation.ListStacksInput{})
	for p.HasMorePages() {
		page, e := p.NextPage(context.TODO())
		if e != nil {
			return e
		}
		if err := seen.check("ListStacks", page.NextToken, false); err != nil {
			return err
		}
		for _, stackSummary := range page.StackSummaries {
			if stackSummary.StackStatus == types.StackStatusDeleteComplete {
				g.countUnready(false, "aws_cloudformation_stack", StringValue(stackSummary.StackId), importreport.ReasonDeleted)
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				*stackSummary.StackId,
				*stackSummary.StackName,
				"aws_cloudformation_stack",
				"aws",
				cloudFormationAllowEmptyValues,
			))
		}
	}
	return g.addStackSets(svc)
}

func (g *CloudFormationGenerator) addStackSets(svc *cloudformationSDKReader) error {
	seen := awsPageTokens{}
	p := cloudformation.NewListStackSetsPaginator(svc, &cloudformation.ListStackSetsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListStackSets", page.NextToken, false); err != nil {
			return err
		}
		for _, stackSetSummary := range page.Summaries {
			if stackSetSummary.Status == types.StackSetStatusDeleted {
				g.countUnready(false, "aws_cloudformation_stack_set", StringValue(stackSetSummary.StackSetId), importreport.ReasonDeleted)
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				*stackSetSummary.StackSetId,
				*stackSetSummary.StackSetName,
				"aws_cloudformation_stack_set",
				"aws",
				cloudFormationAllowEmptyValues,
			))
			if err := g.addStackInstances(svc, stackSetSummary.StackSetName); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *CloudFormationGenerator) addStackInstances(svc *cloudformationSDKReader, stackSet *string) error {
	seen := awsPageTokens{}
	p := cloudformation.NewListStackInstancesPaginator(svc, &cloudformation.ListStackInstancesInput{StackSetName: stackSet})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListStackInstances", page.NextToken, false); err != nil {
			return err
		}
		for _, instance := range page.Summaries {
			id := StringValue(instance.StackSetId) + "," + StringValue(instance.Account) + "," + StringValue(instance.Region)
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				id,
				"aws_cloudformation_stack_set_instance",
				"aws",
				cloudFormationAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *CloudFormationGenerator) PostConvertHook() error {
	for i := range g.Resources {
		resource := &g.Resources[i]
		switch resource.InstanceInfo.Type {
		case "aws_cloudformation_stack":
			delete(resource.Item, "outputs")
			if templateBody, ok := resource.InstanceState.Attributes["template_body"]; ok {
				resource.Item["template_body"] = g.escapeAwsInterpolation(templateBody)
			}
		case "aws_cloudformation_stack_set":
			// The provider reads both roles of service-managed stack sets too,
			// but rejects them next to auto_deployment. Only the execution role
			// is computed, so it can stay in state without planning a change.
			if resource.Item["auto_deployment"] != nil {
				delete(resource.Item, "execution_role_name")
				if err := resource.RemoveAttribute("administration_role_arn"); err != nil {
					return err
				}
			}
		case "aws_cloudformation_stack_set_instance":
			// The provider reads both names of this argument, but rejects a
			// configuration with both. Older providers know only region.
			if resource.Item["stack_set_instance_region"] != nil {
				delete(resource.Item, "region")
			}
		}
	}
	return nil
}
