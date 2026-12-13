// SPDX-License-Identifier: Apache-2.0
package xenorchestra

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/ddelnano/terraform-provider-xenorchestra/client"
)

type AclGenerator struct { //nolint
	XenorchestraService
}

func (g AclGenerator) createResources(acls []client.Acl) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, acl := range acls {
		// Vates refreshes by ID but requires all three fields in configuration.
		if acl.Id == "" || acl.Subject == "" || acl.Object == "" {
			continue
		}
		switch acl.Action {
		case "admin", "operator", "viewer":
		default:
			continue
		}
		resources = append(resources, terraformutils.NewSimpleResource(
			acl.Id,
			acl.Id,
			"xenorchestra_acl",
			"xenorchestra",
			[]string{}))
	}
	return resources
}

func (g *AclGenerator) InitResources() error {
	client, err := g.generateClient()
	if err != nil {
		return err
	}
	acls, err := client.GetAcls()

	if err != nil {
		return err
	}
	g.Resources = g.createResources(acls)
	return nil
}
