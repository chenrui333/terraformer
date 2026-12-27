// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	"github.com/aws/aws-sdk-go-v2/service/wafv2/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var wafv2AllowEmptyValues = []string{"tags."}

const wafv2PageSize = 100

type Wafv2Generator struct {
	AWSService
	scope types.Scope
}

func NewWafv2CloudfrontGenerator() *Wafv2Generator {
	return &Wafv2Generator{scope: types.ScopeCloudfront}
}

func NewWafv2RegionalGenerator() *Wafv2Generator {
	return &Wafv2Generator{scope: types.ScopeRegional}
}

func (g *Wafv2Generator) wantsWAF(kinds ...string) bool {
	return selectsAWSResource(g.Filter, []string{"wafv2_"}, kinds...)
}

func (g *Wafv2Generator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	return g.loadWAF(wafv2.NewFromConfig(config))
}

func (g *Wafv2Generator) loadWAF(svc *wafv2.Client) error {
	for _, loader := range []struct {
		kinds []string
		load  func(*wafv2.Client) error
	}{
		{[]string{"wafv2_web_acl", "wafv2_web_acl_association"}, g.loadWebACL},
		{[]string{"wafv2_ip_set"}, g.loadIPSet},
		{[]string{"wafv2_regex_pattern_set"}, g.loadRegexPatternSets},
		{[]string{"wafv2_rule_group"}, g.loadWafRuleGroups},
		{[]string{"wafv2_web_acl_logging_configuration"}, g.loadWebACLLoggingConfiguration},
	} {
		if g.wantsWAF(loader.kinds...) {
			if err := loader.load(svc); err != nil {
				return err
			}
		}
	}
	return nil
}

func wafv2Pages(operation string, list func(marker *string) (*string, error)) error {
	seen := awsPageTokens{}
	var marker *string
	for {
		next, err := list(marker)
		if err != nil {
			return fmt.Errorf("%s: %w", operation, err)
		}
		if err := seen.check(operation, next, false); err != nil {
			return err
		}
		if !awsHasMorePages(next) {
			return nil
		}
		marker = next
	}
}

// The provider needs the name and scope as well as the ID to read these resources.
func (g *Wafv2Generator) addNamed(resourceType string, id, name *string) {
	identity := StringValue(id)
	if identity == "" || StringValue(name) == "" {
		return
	}
	resource := terraformutils.NewResource(
		identity,
		*name+"_"+identity[:min(8, len(identity))],
		resourceType,
		"aws",
		map[string]string{
			"name":  *name,
			"scope": string(g.scope),
		},
		wafv2AllowEmptyValues,
		map[string]interface{}{},
	)
	// The provider derives a prefix from generated names, but it conflicts with name.
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^name_prefix$")
	g.Resources = append(g.Resources, resource)
}

func (g *Wafv2Generator) loadWebACL(svc *wafv2.Client) error {
	return wafv2Pages("ListWebACLs", func(marker *string) (*string, error) {
		page, err := svc.ListWebACLs(context.TODO(), &wafv2.ListWebACLsInput{
			Scope: g.scope, NextMarker: marker, Limit: aws.Int32(wafv2PageSize)})
		if err != nil {
			return nil, err
		}
		for _, summary := range page.WebACLs {
			// Only the full web ACL says whether Firewall Manager owns it.
			acl, err := svc.GetWebACL(context.TODO(), &wafv2.GetWebACLInput{
				Id: summary.Id, Name: summary.Name, Scope: g.scope})
			var missing *types.WAFNonexistentItemException
			if errors.As(err, &missing) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("get web ACL %q: %w", StringValue(summary.Name), err)
			}
			if acl.WebACL == nil {
				return nil, fmt.Errorf("get web ACL %q: empty response", StringValue(summary.Name))
			}
			if acl.WebACL.ManagedByFirewallManager {
				log.Printf("skipping WAFv2 web ACL %s: managed by Firewall Manager", StringValue(summary.Name))
				g.CountSkipped(importreport.ReasonOwnership, "aws_wafv2_web_acl", StringValue(summary.Id))
				continue
			}
			if g.wantsWAF("wafv2_web_acl") {
				g.addNamed("aws_wafv2_web_acl", summary.Id, summary.Name)
			}
			// CloudFront distributions own their web ACL binding themselves.
			if g.scope == types.ScopeRegional && g.wantsWAF("wafv2_web_acl_association") {
				if err := g.loadWebACLAssociations(svc, summary.ARN); err != nil {
					return nil, err
				}
			}
		}
		return page.NextMarker, nil
	})
}

func (g *Wafv2Generator) loadWebACLAssociations(svc *wafv2.Client, webACLArn *string) error {
	for _, resourceType := range types.ResourceType("").Values() {
		// Amplify applications accept only global web ACLs.
		if strings.HasPrefix(string(resourceType), string(types.ResourceTypeAmplify)) {
			continue
		}
		//listcheck:allow error web ACLs cannot protect a kind of resource that the region lacks
		output, err := svc.ListResourcesForWebACL(context.TODO(),
			&wafv2.ListResourcesForWebACLInput{WebACLArn: webACLArn, ResourceType: resourceType})
		if wafv2ResourceTypeUnavailable(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("list %s resources for web ACL: %w", resourceType, err)
		}
		for _, resource := range output.ResourceArns {
			g.Resources = append(g.Resources, terraformutils.NewResource(
				StringValue(webACLArn)+","+resource,
				resource,
				"aws_wafv2_web_acl_association",
				"aws",
				map[string]string{
					"resource_arn": resource,
					"web_acl_arn":  StringValue(webACLArn),
				},
				wafv2AllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

// WAF rejects the resource type itself where that service is not offered.
func wafv2ResourceTypeUnavailable(err error) bool {
	var invalid *types.WAFInvalidParameterException
	return errors.As(err, &invalid) && invalid.Field == types.ParameterExceptionFieldResourceType
}

func (g *Wafv2Generator) loadIPSet(svc *wafv2.Client) error {
	return wafv2Pages("ListIPSets", func(marker *string) (*string, error) {
		page, err := svc.ListIPSets(context.TODO(), &wafv2.ListIPSetsInput{
			Scope: g.scope, NextMarker: marker, Limit: aws.Int32(wafv2PageSize)})
		if err != nil {
			return nil, err
		}
		for _, set := range page.IPSets {
			g.addNamed("aws_wafv2_ip_set", set.Id, set.Name)
		}
		return page.NextMarker, nil
	})
}

func (g *Wafv2Generator) loadRegexPatternSets(svc *wafv2.Client) error {
	return wafv2Pages("ListRegexPatternSets", func(marker *string) (*string, error) {
		page, err := svc.ListRegexPatternSets(context.TODO(), &wafv2.ListRegexPatternSetsInput{
			Scope: g.scope, NextMarker: marker, Limit: aws.Int32(wafv2PageSize)})
		if err != nil {
			return nil, err
		}
		for _, set := range page.RegexPatternSets {
			g.addNamed("aws_wafv2_regex_pattern_set", set.Id, set.Name)
		}
		return page.NextMarker, nil
	})
}

func (g *Wafv2Generator) loadWafRuleGroups(svc *wafv2.Client) error {
	return wafv2Pages("ListRuleGroups", func(marker *string) (*string, error) {
		page, err := svc.ListRuleGroups(context.TODO(), &wafv2.ListRuleGroupsInput{
			Scope: g.scope, NextMarker: marker, Limit: aws.Int32(wafv2PageSize)})
		if err != nil {
			return nil, err
		}
		for _, group := range page.RuleGroups {
			g.addNamed("aws_wafv2_rule_group", group.Id, group.Name)
		}
		return page.NextMarker, nil
	})
}

func (g *Wafv2Generator) loadWebACLLoggingConfiguration(svc *wafv2.Client) error {
	return wafv2Pages("ListLoggingConfigurations", func(marker *string) (*string, error) {
		page, err := svc.ListLoggingConfigurations(context.TODO(), &wafv2.ListLoggingConfigurationsInput{
			Scope: g.scope, NextMarker: marker, Limit: aws.Int32(wafv2PageSize)})
		if err != nil {
			return nil, err
		}
		for _, config := range page.LoggingConfigurations {
			resourceArn := StringValue(config.ResourceArn)
			if resourceArn == "" || config.ManagedByFirewallManager {
				g.countForeign("wafv2_web_acl_logging_configuration", resourceArn)
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				resourceArn,
				resourceArn,
				"aws_wafv2_web_acl_logging_configuration",
				"aws",
				map[string]string{
					"resource_arn": resourceArn,
				},
				wafv2AllowEmptyValues,
				map[string]interface{}{},
			))
		}
		return page.NextMarker, nil
	})
}

func (g *Wafv2Generator) PostConvertHook() error {
	for i := range g.Resources {
		if err := restoreAWSBlocks(&g.Resources[i]); err != nil {
			return err
		}
	}
	// Match strings such as ${jndi: are literals.
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}
