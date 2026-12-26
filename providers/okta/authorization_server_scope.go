// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/okta/okta-sdk-golang/v9/okta"
)

type AuthorizationServerScopeGenerator struct {
	OktaService
}

func (g AuthorizationServerScopeGenerator) createResources(authorizationServerScopeList []okta.OAuth2Scope, authorizationServerID string, authorizationServerName string) []terraformutils.Resource {
	var resources []terraformutils.Resource

	for _, authorizationServerScope := range authorizationServerScopeList {
		resources = append(resources, terraformutils.NewResource(
			authorizationServerScope.GetId(),
			normalizeResourceName("auth_server_"+authorizationServerName+"_scope_"+authorizationServerScope.GetName()),
			"okta_auth_server_scope",
			"okta",
			map[string]string{
				"auth_server_id": authorizationServerID,
			},
			[]string{},
			map[string]interface{}{},
		))
	}
	return resources
}

func (g *AuthorizationServerScopeGenerator) InitResources() error {
	var resources []terraformutils.Resource
	ctx, client, e := g.Client()
	if e != nil {
		return e
	}

	authorizationServers, err := getAuthorizationServers(ctx, client)
	if err != nil {
		return err
	}

	for _, authorizationServer := range authorizationServers {
		output, err := getAuthorizationServerScopes(ctx, client, authorizationServer.GetId())
		if err != nil {
			return err
		}

		resources = append(resources, g.createResources(output, authorizationServer.GetId(), authorizationServer.GetName())...)
	}

	g.Resources = resources
	return nil
}

func getAuthorizationServerScopes(ctx context.Context, client *okta.APIClient, authorizationServerID string) ([]okta.OAuth2Scope, error) {
	return collectPages(client.AuthorizationServerScopesAPI.ListOAuth2Scopes(ctx, authorizationServerID).Execute())
}
