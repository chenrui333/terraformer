package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type ShareGenerator struct {
	Service
}

func (g *ShareGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	resourceType := "ionoscloud_share"

	groups, _, err := cloudAPIClient.UserManagementApi.UmGroupsGet(context.TODO()).Depth(1).Execute()
	if err != nil {
		return err
	}
	if groups.Items == nil {
		log.Printf("[WARNING] expected a response containing groups but received 'nil' instead.")
		g.CountUnread(importreport.ReasonIncompleteDiscovery, "")
		return nil
	}
	for _, group := range *groups.Items {
		shares, _, err := cloudAPIClient.UserManagementApi.UmGroupsSharesGet(context.TODO(), *group.Id).Execute()
		if err != nil {
			return err
		}
		if shares.Items == nil {
			log.Printf("[WARNING] expected a response containing shares but received 'nil' instead, skipping search for group with ID: %s", *group.Id)
			g.CountUnread(importreport.ReasonIncompleteDiscovery, "")
			continue
		}
		for _, share := range *shares.Items {
			g.Resources = append(g.Resources, terraformutils.NewResource(
				*share.Id,
				*share.Id,
				resourceType,
				helpers.Ionos,
				map[string]string{helpers.GroupID: *group.Id, helpers.ResourceID: *share.Id},
				[]string{},
				map[string]interface{}{}))
		}
	}
	return nil
}
