// SPDX-License-Identifier: Apache-2.0
package xenorchestra

import (
	"log"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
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
			log.Printf("Skipping Xen Orchestra ACL %q: missing ID, subject or object", acl.Id)
			g.CountObjects(importreport.ReasonIncompleteDiscovery, "xenorchestra_acl", 1)
			continue
		}
		switch acl.Action {
		case "admin", "operator", "viewer":
		default:
			log.Printf("Skipping Xen Orchestra ACL %q: unsupported action %q", acl.Id, acl.Action)
			g.CountSkipped(importreport.ReasonUnsupported, "xenorchestra_acl", acl.Id)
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
