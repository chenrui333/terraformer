// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"fmt"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/appservice/armappservice/v6"
)

type AppServiceGenerator struct {
	AzureService
}

func (g *AppServiceGenerator) InitResources() error {
	ctx := context.Background()
	subscription, group, credential, options := g.getClientArgs()
	client, err := armappservice.NewWebAppsClient(subscription, credential, options)
	if err != nil {
		return err
	}
	plans, err := armappservice.NewPlansClient(subscription, credential, options)
	if err != nil {
		return err
	}
	planTypes := make(map[string]string)
	linux := g.selectedType("linux_web_app", "linux_web_app", "windows_web_app")
	windows := g.selectedType("windows_web_app", "linux_web_app", "windows_web_app")
	appendSites := func(sites []*armappservice.Site) error {
		for _, site := range sites {
			if !isWebApp(site.Kind) {
				continue
			}
			// Site and plan can live in differently permissioned groups. Check
			// both possible OS selections before accessing any service plan.
			wantLinux := linux && g.selectedID("linux_web_app", *site.ID)
			wantWindows := windows && g.selectedID("windows_web_app", *site.ID)
			if !wantLinux && !wantWindows {
				continue
			}
			if skip, err := g.skipManaged(*site.ID, g.selectedKinds("linux_web_app", "windows_web_app")...); err != nil {
				return err
			} else if skip {
				continue
			}
			if site.Properties == nil || site.Properties.ServerFarmID == nil {
				return fmt.Errorf("web app %q has no service plan ID", *site.Name)
			}
			// Both AzureRM custom importers test the *plan* kind, not the
			// site's kind. Shared plans may reside in another resource group.
			planID := *site.Properties.ServerFarmID
			kind, ok := planTypes[planID]
			if !ok {
				id, err := arm.ParseResourceID(planID)
				if err != nil || !strings.EqualFold(id.SubscriptionID, subscription) || !strings.EqualFold(id.ResourceType.String(), "Microsoft.Web/serverfarms") {
					return fmt.Errorf("invalid or out-of-subscription service plan for web app %q", *site.Name)
				}
				plan, err := plans.Get(ctx, id.ResourceGroupName, id.Name, nil)
				if err != nil {
					return err
				}
				if plan.Kind == nil || *plan.Kind == "" {
					return fmt.Errorf("service plan %q has no kind", id.Name)
				}
				kind = "azurerm_windows_web_app"
				if strings.Contains(strings.ToLower(*plan.Kind), "linux") {
					kind = "azurerm_linux_web_app"
				}
				planTypes[planID] = kind
			}
			if (kind == "azurerm_linux_web_app" && wantLinux) || (kind == "azurerm_windows_web_app" && wantWindows) {
				g.AppendSimpleResource(*site.ID, *site.Name, kind)
			}
		}
		return nil
	}
	if group != "" {
		pager := client.NewListByResourceGroupPager(group, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return err
			}
			if err := appendSites(page.Value); err != nil {
				return err
			}
		}
	} else {
		pager := client.NewListPager(nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return err
			}
			if err := appendSites(page.Value); err != nil {
				return err
			}
		}
	}
	return nil
}

func isWebApp(kind *string) bool {
	if kind == nil {
		return false
	}
	app := false
	for part := range strings.SplitSeq(strings.ToLower(*kind), ",") {
		switch strings.TrimSpace(part) {
		case "app":
			app = true
		case "linux", "windows", "container", "hyperv":
		default:
			return false
		}
	}
	return app
}

func (g *AppServiceGenerator) PostConvertHook() error {
	for _, kind := range []string{"azurerm_linux_web_app", "azurerm_windows_web_app"} {
		g.OmitZero(kind, "site_config.health_check_eviction_time_in_min")
	}
	for _, r := range g.Resources {
		// Azure returns this name for the default, but AzureRM accepts only an ID.
		if r.Item["key_vault_reference_identity_id"] == "SystemAssigned" {
			delete(r.Item, "key_vault_reference_identity_id")
		}
	}
	return nil
}
