package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
)

type TargetGroupGenerator struct {
	Service
}

func (g *TargetGroupGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	resourceType := "ionoscloud_target_group"

	targetGroupResponse, _, err := cloudAPIClient.TargetGroupsApi.TargetgroupsGet(context.TODO()).Depth(1).Execute()
	if err != nil {
		return err
	}
	if targetGroupResponse.Items == nil {
		log.Printf("[WARNING] expected a response containing target groups but received 'nil' instead.")
		return nil
	}
	targetGroups := *targetGroupResponse.Items
	for _, targetGroup := range targetGroups {
		if targetGroup.Properties == nil || targetGroup.Properties.Name == nil {
			log.Printf(
				"[WARNING] 'nil' values in the response for target group with ID %v, skipping this resource.\n",
				*targetGroup.Id)
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			*targetGroup.Id,
			*targetGroup.Properties.Name+"-"+*targetGroup.Id,
			resourceType,
			helpers.Ionos,
			map[string]string{},
			[]string{},
			map[string]interface{}{}))
	}
	return nil
}

// PostConvertHook leaves out a health check without retries.
func (g *TargetGroupGenerator) PostConvertHook() error {
	g.OmitZero("ionoscloud_target_group", "health_check.retries")
	return nil
}
