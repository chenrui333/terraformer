// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/okta/okta-sdk-golang/v9/okta"
)

type IdpSocialGenerator struct {
	OktaService
}

func (g IdpSocialGenerator) createResources(idpSocialList []okta.IdentityProvider) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, idp := range idpSocialList {
		resources = append(resources, withStatus(idp.GetId(), "idp_"+normalizeResourceName(idp.GetType()+"_"+idp.GetName()), "okta_idp_social", idp.GetStatus()))
	}
	return resources
}

func (g *IdpSocialGenerator) PostConvertHook() error {
	g.skipUnknownStatus()
	return nil
}

// Generate Terraform Resources from Okta API,
func (g *IdpSocialGenerator) InitResources() error {
	ctx, client, err := g.Client()
	if err != nil {
		return err
	}

	identityProviders, err := getIdpSocials(ctx, client)
	if err != nil {
		return err
	}

	g.Resources = g.createResources(identityProviders)
	return nil
}

func getIdpSocials(ctx context.Context, client *okta.APIClient) ([]okta.IdentityProvider, error) {
	idpSocialTypes := []string{"APPLE", "FACEBOOK", "GOOGLE", "LINKEDIN", "MICROSOFT"}
	var allIDPSocials []okta.IdentityProvider

	for _, idpSocialType := range idpSocialTypes {
		output, err := collectPages(client.IdentityProviderAPI.ListIdentityProviders(ctx).Type_(idpSocialType).Limit(idpPageSize).Execute())
		if err != nil {
			return nil, err
		}

		allIDPSocials = append(allIDPSocials, output...)
	}

	return allIDPSocials, nil
}
