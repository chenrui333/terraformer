// SPDX-License-Identifier: Apache-2.0

package auth0

import (
	"context"
	"slices"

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

	// Auth0 creates one application for the tenant itself.
	list = slices.DeleteFunc(list, func(client *management.Client) bool {
		if client == nil || !client.GetGlobal() {
			return false
		}
		g.CountSkipped(importreport.ReasonProviderManaged, "auth0_client", client.GetClientID())
		return true
	})

	resources, err := g.createResources(list)
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}

func (g *ClientGenerator) PostConvertHook() error {
	g.OmitZero("auth0_client", "token_quota.client_credentials.per_day", "token_quota.client_credentials.per_hour")
	return nil
}
