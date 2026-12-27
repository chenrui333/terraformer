// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/okta/okta-sdk-golang/v9/okta"
)

type PasswordPolicyGenerator struct {
	OktaService
}

func (g PasswordPolicyGenerator) createResources(passwordPolicyList []okta.ListPolicies200ResponseInner) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, passwordPolicy := range passwordPolicyList {
		policy, ok := oktaPolicySummaryFromListPolicy(passwordPolicy)
		if !ok {
			continue
		}
		resourceName := normalizeResourceName(policy.Name)
		resourceType := "okta_policy_password"
		if policy.Name == "Default Policy" {
			resourceType = "okta_policy_password_default"
		}
		resources = append(resources, terraformutils.NewSimpleResource(
			policy.ID,
			"policy_password_"+resourceName,
			resourceType,
			"okta",
			[]string{}))
	}
	return resources
}

func (g *PasswordPolicyGenerator) InitResources() error {
	ctx, client, e := g.Client()
	if e != nil {
		return e
	}

	output, err := getPasswordPolicies(ctx, client)
	if err != nil {
		return err
	}
	g.Resources = g.createResources(output)
	return nil
}

func getPasswordPolicies(ctx context.Context, client *okta.APIClient) ([]okta.ListPolicies200ResponseInner, error) {
	return collectPages(client.PolicyAPI.ListPolicies(ctx).Type_("PASSWORD").Execute())
}

// PostConvertHook leaves out a limit that most policies do not have.
func (g *PasswordPolicyGenerator) PostConvertHook() error {
	for _, kind := range []string{"okta_policy_password", "okta_policy_password_default"} {
		g.OmitZero(kind, "password_max_consecutive_repeating_characters")
	}
	return nil
}
