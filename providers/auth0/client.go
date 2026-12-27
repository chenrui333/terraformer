// SPDX-License-Identifier: Apache-2.0

package auth0

import (
	"context"

	"github.com/auth0/go-auth0/v3/management"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var (
	ClientAllowEmptyValues = []string{}
)

type ClientGenerator struct {
	Auth0Service
}

func (g ClientGenerator) createResources(clients []*management.Client) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	for _, client := range clients {
		if client == nil {
			return nil, auth0MissingResource("auth0_client")
		}
		resourceName, err := auth0RequiredString("auth0_client", "client_id", client.ClientID)
		if err != nil {
			return nil, err
		}
		resources = append(resources, terraformutils.NewSimpleResource(
			resourceName,
			auth0ResourceName(client.Name, resourceName),
			"auth0_client",
			"auth0",
			ClientAllowEmptyValues,
		))
	}
	return resources, nil
}

func (g *ClientGenerator) InitResources() error {
	m, err := g.generateClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	page, err := m.Clients.List(ctx, &management.ListClientsRequestParameters{})
	if err != nil {
		return err
	}
	list, err := auth0PageResults(ctx, page)
	if err != nil {
		return err
	}

	resources, err := g.createResources(list)
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}

// Auth0 returns add-on credentials in plain text. An update without one would
// replace the add-on settings and remove it.
func (g *ClientGenerator) PostConvertHook() error {
	g.OmitZero("auth0_client", "token_quota.client_credentials.per_day", "token_quota.client_credentials.per_hour")
	return g.SkipRefreshed(importreport.ReasonCredential, "auth0_client", "an add-on credential would be written to configuration and state", terraformutils.HoldsAny(
		"addons.azure_blob.storage_access_key",
		"addons.azure_sb.sas_key",
		"addons.firebase.private_key",
		"addons.firebase.private_key_id",
		"addons.firebase.secret",
		"addons.layer.key_id",
		"addons.layer.private_key",
		"addons.sap_api.service_password",
		"addons.wams.master_key",
	))
}
