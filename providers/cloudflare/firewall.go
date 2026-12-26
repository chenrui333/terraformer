// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"context"
	"fmt"
	"log"
	"strings"

	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
	"github.com/chenrui333/terraformer/terraformutils"
)

type FirewallGenerator struct {
	CloudflareService
}

func (*FirewallGenerator) createZoneLockdownsResources(api *cf.API, zoneID, zoneName string) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}

	zonelockdowns, _, err := api.ListZoneLockdowns(context.Background(), cf.ZoneIdentifier(zoneID), cf.LockdownListParams{})
	if err != nil {
		return resources, err
	}
	for _, zonelockdown := range zonelockdowns {
		resource := terraformutils.NewResource(
			zonelockdown.ID,
			fmt.Sprintf("%s_%s", zoneName, zonelockdown.ID),
			"cloudflare_zone_lockdown",
			"cloudflare",
			map[string]string{
				"zone_id": zoneID,
				"zone":    zoneName,
			},
			[]string{},
			map[string]interface{}{},
		)
		setCloudflareImportID(&resource, zoneID+"/"+zonelockdown.ID)
		resources = append(resources, resource)
	}

	return resources, nil
}

func (g *FirewallGenerator) createAccountAccessRuleResources(api *cf.API, accountID string) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	rules, err := api.ListAccountAccessRules(context.Background(), accountID, cf.AccessRule{}, 1)
	if err != nil {
		return resources, err
	}

	totalPages := rules.TotalPages
	for _, rule := range rules.Result {
		resource := terraformutils.NewResource(
			rule.ID,
			cloudflareResourceName("accounts", accountID, rule.ID),
			"cloudflare_access_rule",
			"cloudflare",
			map[string]string{"account_id": accountID},
			[]string{},
			map[string]interface{}{},
		)
		setCloudflareImportID(&resource, "accounts/"+accountID+"/"+rule.ID)
		resources = append(resources, resource)
	}

	for page := 2; page <= totalPages; page++ {
		rules, err := api.ListAccountAccessRules(context.Background(), accountID, cf.AccessRule{}, page)
		if err != nil {
			return resources, err
		}
		for _, rule := range rules.Result {
			resource := terraformutils.NewResource(
				rule.ID,
				cloudflareResourceName("accounts", accountID, rule.ID),
				"cloudflare_access_rule",
				"cloudflare",
				map[string]string{"account_id": accountID},
				[]string{},
				map[string]interface{}{},
			)
			setCloudflareImportID(&resource, "accounts/"+accountID+"/"+rule.ID)
			resources = append(resources, resource)
		}
	}

	return resources, nil
}

func (*FirewallGenerator) createZoneAccessRuleResources(api *cf.API, zoneID, zoneName string) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	rules, err := api.ListZoneAccessRules(context.Background(), zoneID, cf.AccessRule{}, 1)
	if err != nil {
		return resources, err
	}

	totalPages := rules.TotalPages
	for _, r := range rules.Result {
		if strings.Compare(r.Scope.Type, "organization") != 0 {
			resource := terraformutils.NewResource(
				r.ID,
				fmt.Sprintf("%s_%s", zoneName, r.ID),
				"cloudflare_access_rule",
				"cloudflare",
				map[string]string{
					"zone_id": zoneID,
				},
				[]string{},
				map[string]interface{}{},
			)
			setCloudflareImportID(&resource, "zones/"+zoneID+"/"+r.ID)
			resources = append(resources, resource)
		}
	}

	for page := 2; page <= totalPages; page++ {
		rules, err := api.ListZoneAccessRules(context.Background(), zoneID, cf.AccessRule{}, page)
		if err != nil {
			return resources, err
		}
		for _, r := range rules.Result {
			if strings.Compare(r.Scope.Type, "organization") != 0 {
				resource := terraformutils.NewResource(
					r.ID,
					fmt.Sprintf("%s_%s", zoneName, r.ID),
					"cloudflare_access_rule",
					"cloudflare",
					map[string]string{
						"zone_id": zoneID,
					},
					[]string{},
					map[string]interface{}{},
				)
				setCloudflareImportID(&resource, "zones/"+zoneID+"/"+r.ID)
				resources = append(resources, resource)
			}
		}
	}

	return resources, nil
}

func (g *FirewallGenerator) InitResources() error {
	api, err := g.initializeAPI()
	if err != nil {
		return err
	}
	log.Println("cloudflare: firewall imports access rules and zone lockdowns; use --resources=ruleset for WAF custom rules and rate limiting rules")

	accountID := g.accountID()
	if accountID != "" {
		resources, err := g.createAccountAccessRuleResources(api, accountID)
		if err != nil {
			return err
		}
		g.Resources = append(g.Resources, resources...)
	}

	zones, err := scopedZones(context.Background(), api, accountID)
	if err != nil {
		return err
	}

	funcs := []func(*cf.API, string, string) ([]terraformutils.Resource, error){
		g.createZoneAccessRuleResources,
		g.createZoneLockdownsResources,
	}

	for _, zone := range zones {
		for _, f := range funcs {
			tmpRes, err := f(api, zone.ID, zone.Name)
			if err != nil {
				return err
			}
			g.Resources = append(g.Resources, tmpRes...)
		}
	}

	return nil
}

func (g *FirewallGenerator) PostConvertHook() error {
	for i, resourceRecord := range g.Resources {
		// If Zone Name exists, delete ZoneID
		if _, zoneIDExist := resourceRecord.Item["zone_id"]; zoneIDExist {
			delete(g.Resources[i].Item, "zone")
		}
	}

	return nil
}
