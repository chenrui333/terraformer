// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/ses"
	"github.com/chenrui333/terraformer/terraformutils"
)

var sesAllowEmptyValues = []string{"tags."}

type SesGenerator struct {
	AWSService
}

func (g *SesGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*sesSDKReader)(ses.NewFromConfig(config))

	if err := g.loadDomainIdentities(svc); err != nil {
		return err
	}
	if err := g.loadMailIdentities(svc); err != nil {
		return err
	}
	if err := g.loadTemplates(svc); err != nil {
		return err
	}
	if err := g.loadConfigurationSets(svc); err != nil {
		return err
	}
	if err := g.loadRuleSets(svc); err != nil {
		return err
	}

	return nil
}

func (g *SesGenerator) loadDomainIdentities(svc *sesSDKReader) error {
	p := ses.NewListIdentitiesPaginator(svc, &ses.ListIdentitiesInput{
		IdentityType: "Domain",
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, identity := range page.Identities {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				identity,
				identity,
				"aws_ses_domain_identity",
				"aws",
				sesAllowEmptyValues))
		}
	}
	return nil
}

func (g *SesGenerator) loadMailIdentities(svc *sesSDKReader) error {
	p := ses.NewListIdentitiesPaginator(svc, &ses.ListIdentitiesInput{
		IdentityType: "EmailAddress",
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, identity := range page.Identities {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				identity,
				identity,
				"aws_ses_email_identity",
				"aws",
				sesAllowEmptyValues))
		}
	}
	return nil
}

func (g *SesGenerator) loadTemplates(svc *sesSDKReader) error {
	templates, err := svc.ListTemplates(context.TODO(), &ses.ListTemplatesInput{})
	if err != nil {
		return err
	}

	for _, templateMetadata := range templates.TemplatesMetadata {
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			StringValue(templateMetadata.Name),
			StringValue(templateMetadata.Name),
			"aws_ses_template",
			"aws",
			sesAllowEmptyValues))
	}
	return nil
}

func (g *SesGenerator) loadConfigurationSets(svc *sesSDKReader) error {
	configurationSets, err := svc.ListConfigurationSets(context.TODO(), &ses.ListConfigurationSetsInput{})
	if err != nil {
		return err
	}

	for _, configurationSet := range configurationSets.ConfigurationSets {
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			StringValue(configurationSet.Name),
			StringValue(configurationSet.Name),
			"aws_ses_configuration_set",
			"aws",
			sesAllowEmptyValues))
	}
	return nil
}

func (g *SesGenerator) loadRuleSets(svc *sesSDKReader) error {
	ruleSets, err := svc.ListReceiptRuleSets(context.TODO(), &ses.ListReceiptRuleSetsInput{})
	if err != nil {
		return err
	}

	for _, ruleSet := range ruleSets.RuleSets {
		ruleSetName := StringValue(ruleSet.Name)
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			ruleSetName,
			ruleSetName,
			"aws_ses_receipt_rule_set",
			"aws",
			sesAllowEmptyValues))
		rules, err := svc.DescribeReceiptRuleSet(context.TODO(), &ses.DescribeReceiptRuleSetInput{
			RuleSetName: ruleSet.Name,
		})
		if err != nil {
			return err
		}
		for _, rule := range rules.Rules {
			ruleID := ruleSetName + ":" + *rule.Name
			g.Resources = append(g.Resources, terraformutils.NewResource(
				*rule.Name,
				ruleID,
				"aws_ses_receipt_rule",
				"aws",
				map[string]string{
					"name":          *rule.Name,
					"rule_set_name": ruleSetName,
				},
				sesAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}
