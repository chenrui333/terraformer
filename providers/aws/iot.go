// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/iot"
	"github.com/chenrui333/terraformer/terraformutils"
)

var iotAllowEmptyValues = []string{"tags."}

type IotGenerator struct {
	AWSService
}

func (g *IotGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*iotSDKReader)(iot.NewFromConfig(config))

	if err := g.loadThingTypes(svc); err != nil {
		return err
	}
	if err := g.loadThings(svc); err != nil {
		return err
	}
	if err := g.loadTopicRules(svc); err != nil {
		return err
	}
	if err := g.loadRoleAliases(svc); err != nil {
		return err
	}

	return nil
}

func (g *IotGenerator) loadThingTypes(svc *iotSDKReader) error {
	seen := awsPageTokens{}
	p := iot.NewListThingTypesPaginator(svc, &iot.ListThingTypesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListThingTypes", page.NextToken, false); err != nil {
			return err
		}
		for _, thingType := range page.ThingTypes {
			g.Resources = append(g.Resources, terraformutils.NewResource(
				*thingType.ThingTypeName,
				*thingType.ThingTypeName,
				"aws_iot_thing_type",
				"aws",
				map[string]string{
					"name": *thingType.ThingTypeName,
				},
				iotAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *IotGenerator) loadThings(svc *iotSDKReader) error {
	seen := awsPageTokens{}
	p := iot.NewListThingsPaginator(svc, &iot.ListThingsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListThings", page.NextToken, false); err != nil {
			return err
		}
		for _, thing := range page.Things {
			g.Resources = append(g.Resources, terraformutils.NewResource(
				*thing.ThingName,
				*thing.ThingName,
				"aws_iot_thing",
				"aws",
				map[string]string{
					"name": *thing.ThingName,
				},
				iotAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *IotGenerator) loadTopicRules(svc *iotSDKReader) error {
	seen := awsPageTokens{}
	p := iot.NewListTopicRulesPaginator(svc, &iot.ListTopicRulesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListTopicRules", page.NextToken, false); err != nil {
			return err
		}
		for _, rule := range page.Rules {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				*rule.RuleName,
				*rule.RuleName,
				"aws_iot_topic_rule",
				"aws",
				iotAllowEmptyValues))
		}
	}
	return nil
}

func (g *IotGenerator) loadRoleAliases(svc *iotSDKReader) error {
	seen := awsPageTokens{}
	p := iot.NewListRoleAliasesPaginator(svc, &iot.ListRoleAliasesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListRoleAliases", page.NextMarker, false); err != nil {
			return err
		}
		for _, roleAlias := range page.RoleAliases {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				roleAlias,
				roleAlias,
				"aws_iot_role_alias",
				"aws",
				iotAllowEmptyValues))
		}
	}
	return nil
}

func (g *IotGenerator) PostConvertHook() error {
	// Rule SQL substitutes ${topic()} and other functions.
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}
