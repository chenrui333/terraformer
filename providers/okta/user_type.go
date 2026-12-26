// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/okta/okta-sdk-golang/v9/okta"
)

type UserTypeGenerator struct {
	OktaService
}

func (g UserTypeGenerator) createResources(userTypeList []okta.UserType) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, userType := range userTypeList {
		resources = append(resources, terraformutils.NewSimpleResource(
			userType.GetId(),
			"usertype_"+getUserTypeName(userType),
			"okta_user_type",
			"okta",
			[]string{}))
	}
	return resources
}

func (g *UserTypeGenerator) InitResources() error {
	ctx, client, e := g.Client()
	if e != nil {
		return e
	}

	output, err := collectPages(client.UserTypeAPI.ListUserTypes(ctx).Execute())
	if err != nil {
		return err
	}

	g.Resources = g.createResources(output)
	return nil
}
