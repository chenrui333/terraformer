package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type GroupGenerator struct {
	Service
}

func (g *GroupGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	resourceType := "ionoscloud_group"

	groupResponse, _, err := cloudAPIClient.UserManagementApi.UmGroupsGet(context.TODO()).Depth(1).Execute()
	if err != nil {
		return err
	}
	if groupResponse.Items == nil {
		log.Printf("[WARNING] expected a response containing groups but received 'nil' instead.")
		g.CountUnread(importreport.ReasonIncompleteDiscovery, "")
		return nil
	}
	groups := *groupResponse.Items
	for _, group := range groups {
		if group.Properties == nil || group.Properties.Name == nil {
			log.Printf(
				"[WARNING] 'nil' values in the response for group with ID %v, skipping this resource.\n",
				*group.Id)
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			*group.Id,
			*group.Properties.Name+"-"+*group.Id,
			resourceType,
			helpers.Ionos,
			map[string]string{},
			[]string{},
			map[string]interface{}{}))
	}
	return nil
}
