// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/okta/terraform-provider-okta/sdk"
)

type PasswordPolicyRuleGenerator struct {
	OktaService
}

func (g PasswordPolicyRuleGenerator) createResources(passwordPolicyRuleList []sdk.SdkPolicyRule, policyID string, policyName string) []terraformutils.Resource {
	var resources []terraformutils.Resource

	for _, policyRule := range passwordPolicyRuleList {
		resources = append(resources, terraformutils.NewResource(
			policyRule.Id,
			"policyrule_password_"+normalizeResourceName(policyName+"_"+policyRule.Name),
			"okta_policy_rule_password",
			"okta",
			map[string]string{
				"policy_id": policyID,
			},
			[]string{},
			map[string]interface{}{},
		))
	}

	return resources
}

func (g *PasswordPolicyRuleGenerator) InitResources() error {
	var resources []terraformutils.Resource

	ctx, client, e := g.Client()
	if e != nil {
		return e
	}

	passwordPolicies, err := getPasswordPolicies(ctx, client)
	if err != nil {
		return err
	}

	ctx, rules, err := g.APISupplementClient()
	if err != nil {
		return err
	}

	for _, policy := range passwordPolicies {
		policySummary, ok := oktaPolicySummaryFromListPolicy(policy)
		if !ok {
			continue
		}
		output, err := listPolicyRules(ctx, rules, policySummary.ID)
		if err != nil {
			return err
		}

		resources = append(resources, g.createResources(output, policySummary.ID, policySummary.Name)...)
	}

	g.Resources = resources
	return nil
}
