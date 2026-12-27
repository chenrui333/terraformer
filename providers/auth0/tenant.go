// SPDX-License-Identifier: Apache-2.0

package auth0

import (
	"context"
	"encoding/base64"

	"github.com/auth0/go-auth0/v3/management"
	"github.com/chenrui333/terraformer/terraformutils"
)

var (
	TenantAllowEmptyValues = []string{}
)

type TenantGenerator struct {
	Auth0Service
}

func (g TenantGenerator) createResources(tenant *management.GetTenantSettingsResponseContent) []terraformutils.Resource {
	resources := []terraformutils.Resource{}
	resourceName := base64.StdEncoding.EncodeToString([]byte(tenant.String()))
	resources = append(resources, terraformutils.NewSimpleResource(
		resourceName,
		resourceName,
		"auth0_tenant",
		"auth0",
		TenantAllowEmptyValues,
	))
	return resources
}

func (g *TenantGenerator) InitResources() error {
	m, err := g.generateClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	Tenant, err := m.Tenants.Settings.Get(ctx, &management.GetTenantSettingsRequestParameters{})
	if err != nil {
		return err
	}
	g.Resources = g.createResources(Tenant)
	return nil
}

// PostConvertHook leaves out token quotas without a limit for the day or hour.
func (g *TenantGenerator) PostConvertHook() error {
	for _, quota := range []string{"clients", "organizations"} {
		block := "default_token_quota." + quota + ".client_credentials."
		g.OmitZero("auth0_tenant", block+"per_day", block+"per_hour")
	}
	return nil
}
