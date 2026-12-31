// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/okta/okta-sdk-golang/v9/okta"
)

type IdpOIDCGenerator struct {
	OktaService
}

func (g IdpOIDCGenerator) createResources(idpOIDCList []okta.IdentityProvider) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, idp := range idpOIDCList {
		resources = append(resources, withStatus(idp.GetId(), "idp_"+normalizeResourceName(idp.GetType()+"_"+idp.GetName()), "okta_idp_oidc", idp.GetStatus()))
	}
	return resources
}

func (g *IdpOIDCGenerator) PostConvertHook() error {
	g.skipUnknownStatus()
	return nil
}

func (g *IdpOIDCGenerator) InitResources() error {
	ctx, client, err := g.Client()
	if err != nil {
		return err
	}

	identityProviders, err := getIdpOIDC(ctx, client)
	if err != nil {
		return err
	}

	g.Resources = g.createResources(identityProviders)
	return nil
}

// Okta returns 20 identity providers unless a request asks for more.
const idpPageSize = 200

func getIdpOIDC(ctx context.Context, client *okta.APIClient) ([]okta.IdentityProvider, error) {
	return collectPages(client.IdentityProviderAPI.ListIdentityProviders(ctx).Type_("OIDC").Limit(idpPageSize).Execute())
}
