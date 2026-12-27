// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"log"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type LogAnalyticsGenerator struct {
	AzureService
}

const workspaceShape = "Microsoft.OperationalInsights/workspaces/*"

func (g *LogAnalyticsGenerator) InitResources() error {
	api, err := g.inventory("Microsoft.OperationalInsights/workspaces", "2023-09-01")
	if err != nil {
		return err
	}
	g.shapeFilters(workspaceShape, "log_analytics_workspace")
	return walkARM(api, api.collection(api.group), nil, func(item armItem[struct{}]) error {
		id, err := armShape(item.ID, workspaceShape)
		if err != nil {
			return err
		}
		// Azure Monitor and Defender for Cloud create one of these per region
		// and create it again when it is missing.
		if strings.HasPrefix(strings.ToLower(item.Name), "defaultworkspace-"+strings.ToLower(api.subscription)+"-") &&
			!g.selectsExactly("log_analytics_workspace", id) {
			log.Printf("Skipping Azure default workspace %s; select its ID to import it", item.Name)
			g.CountSkipped(importreport.ReasonProviderManaged, "azurerm_log_analytics_workspace", id)
			return nil
		}
		if skip, err := g.skipManaged(id, "log_analytics_workspace"); skip || err != nil {
			return err
		}
		g.appendARM("log_analytics_workspace", id, item.Name)
		return nil
	})
}
