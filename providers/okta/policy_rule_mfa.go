// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/okta/terraform-provider-okta/sdk"
)

type MFAPolicyRuleGenerator struct {
	OktaService
}

func (g MFAPolicyRuleGenerator) createResources(mfaPolicyRuleList []sdk.SdkPolicyRule, policyID string, policyName string) []terraformutils.Resource {
	var resources []terraformutils.Resource

	for _, policyRule := range mfaPolicyRuleList {
		resources = append(resources, terraformutils.NewResource(
			policyRule.Id,
			"policyrule_mfa_"+normalizeResourceName(policyName+"_"+policyRule.Name),
			"okta_policy_rule_mfa",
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

func (g *MFAPolicyRuleGenerator) InitResources() error {
	var resources []terraformutils.Resource

	ctx, client, e := g.Client()
	if e != nil {
		return e
	}

	mfaPolicies, err := getMFAPolicies(ctx, client)
	if err != nil {
		return err
	}

	ctx, rules, err := g.APISupplementClient()
	if err != nil {
		return err
	}

	for _, policy := range mfaPolicies {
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
