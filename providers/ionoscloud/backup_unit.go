package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type BackupUnitGenerator struct {
	Service
}

func (g *BackupUnitGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	resourceType := "ionoscloud_backup_unit"

	backupUnitResponse, _, err := cloudAPIClient.BackupUnitsApi.BackupunitsGet(context.TODO()).Depth(1).Execute()
	if err != nil {
		return err
	}
	if backupUnitResponse.Items == nil {
		log.Printf("[WARNING] expected a response containing backup units but received 'nil' instead.")
		g.CountUnread(importreport.ReasonIncompleteDiscovery, "")
		return nil
	}
	backupUnits := *backupUnitResponse.Items
	for _, backupUnit := range backupUnits {
		if backupUnit.Properties == nil || backupUnit.Properties.Name == nil {
			log.Printf(
				"[WARNING] 'nil' values in the response for backup unit with ID %v, skipping this resource.\n",
				*backupUnit.Id)
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			*backupUnit.Id,
			*backupUnit.Properties.Name+"-"+*backupUnit.Id,
			resourceType,
			helpers.Ionos,
			map[string]string{},
			[]string{},
			map[string]interface{}{}))
	}
	return nil
}
