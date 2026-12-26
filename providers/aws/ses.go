// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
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

// A receipt rule's ID is its name, which is unique only within its rule set.
// The default cleanup would keep one of two rules with the same name.
func (g *SesGenerator) InitialCleanup() {
	g.Resources = awsFilterResources(g.Filter, g.Resources, true)
}

func (g *SesGenerator) PostRefreshCleanup() {
	g.Resources = awsFilterResources(g.Filter, g.Resources, false)
}

func (g *SesGenerator) loadDomainIdentities(svc *sesSDKReader) error {
	seen := awsPageTokens{}
	p := ses.NewListIdentitiesPaginator(svc, &ses.ListIdentitiesInput{
		IdentityType: "Domain",
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListIdentities", page.NextToken, false); err != nil {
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
	seen := awsPageTokens{}
	p := ses.NewListIdentitiesPaginator(svc, &ses.ListIdentitiesInput{
		IdentityType: "EmailAddress",
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListIdentities", page.NextToken, false); err != nil {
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
	// The default page holds 10 templates, and SES allows one call per second.
	input := &ses.ListTemplatesInput{MaxItems: aws.Int32(100)}
	seen := awsPageTokens{}
	for {
		page, err := svc.ListTemplates(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("ListTemplates", page.NextToken, false); err != nil {
			return err
		}
		for _, templateMetadata := range page.TemplatesMetadata {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				StringValue(templateMetadata.Name),
				StringValue(templateMetadata.Name),
				"aws_ses_template",
				"aws",
				sesAllowEmptyValues))
		}
		if !awsHasMorePages(page.NextToken) {
			return nil
		}
		input.NextToken = page.NextToken
	}
}

func (g *SesGenerator) loadConfigurationSets(svc *sesSDKReader) error {
	input := &ses.ListConfigurationSetsInput{}
	seen := awsPageTokens{}
	for {
		page, err := svc.ListConfigurationSets(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("ListConfigurationSets", page.NextToken, false); err != nil {
			return err
		}
		for _, configurationSet := range page.ConfigurationSets {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				StringValue(configurationSet.Name),
				StringValue(configurationSet.Name),
				"aws_ses_configuration_set",
				"aws",
				sesAllowEmptyValues))
		}
		if !awsHasMorePages(page.NextToken) {
			return nil
		}
		input.NextToken = page.NextToken
	}
}

func (g *SesGenerator) loadRuleSets(svc *sesSDKReader) error {
	input := &ses.ListReceiptRuleSetsInput{}
	seen := awsPageTokens{}
	for {
		page, err := svc.ListReceiptRuleSets(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("ListReceiptRuleSets", page.NextToken, false); err != nil {
			return err
		}
		for _, ruleSet := range page.RuleSets {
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
		if !awsHasMorePages(page.NextToken) {
			return nil
		}
		input.NextToken = page.NextToken
	}
}
