// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/okta/okta-sdk-golang/v9/okta"
)

type UserGenerator struct {
	OktaService
}

func (g UserGenerator) createResources(userList []okta.User) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, user := range userList {
		resources = append(resources, terraformutils.NewSimpleResource(
			user.GetId(),
			"user_"+user.GetId(),
			"okta_user",
			"okta",
			[]string{}))
	}
	return resources
}

func (g *UserGenerator) InitResources() error {
	ctx, client, err := g.Client()
	if err != nil {
		return err
	}

	output, err := collectPages(client.UserAPI.ListUsers(ctx).Execute())
	if err != nil {
		return err
	}

	g.Resources = g.createResources(output)
	return nil
}
