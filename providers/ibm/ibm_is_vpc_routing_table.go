// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"
	"strconv"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

type VPCRoutingTableGenerator struct {
	IBMService
}

func (g *VPCRoutingTableGenerator) InitResources() error {
	region := g.Args["region"].(string)
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return errMissingICAPIKey
	}
	client, err := vpcv1.NewVpcV1(&vpcv1.VpcV1Options{
		URL: GetVPCEndPoint(region),
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
			URL:    GetAuthEndPoint(),
		},
	})
	if err != nil {
		return err
	}
	options := &vpcv1.ListVpcsOptions{}
	if rg := g.Args["resource_group"].(string); rg != "" {
		id, err := GetResourceGroupID(apiKey, rg, region)
		if err != nil {
			return fmt.Errorf("fetching resource group ID: %w", err)
		}
		options.ResourceGroupID = &id
	}
	return g.discoverRoutingTables(client, options)
}

func (g *VPCRoutingTableGenerator) discoverRoutingTables(client *vpcv1.VpcV1, options *vpcv1.ListVpcsOptions) error {
	vpcs, err := listVPCs(client, options)
	if err != nil {
		return err
	}
	for i := range vpcs {
		if err := g.loadTables(client, *vpcs[i].ID); err != nil {
			return fmt.Errorf("listing routing tables for VPC %s: %w", *vpcs[i].ID, err)
		}
	}
	return nil
}

func (g *VPCRoutingTableGenerator) loadTables(client *vpcv1.VpcV1, vpcID string) error {
	tables, err := cursorPages(func(start *string) (page[vpcv1.RoutingTable], error) {
		list, _, err := client.ListVPCRoutingTables(&vpcv1.ListVPCRoutingTablesOptions{VPCID: &vpcID, Start: start})
		if err != nil || list == nil {
			return page[vpcv1.RoutingTable]{}, pageError(err)
		}
		return vpcPage(list.RoutingTables, list.Next, list.TotalCount)
	}, func(item *vpcv1.RoutingTable) *string { return item.ID })
	if err != nil {
		return err
	}
	for i := range tables {
		table := &tables[i]
		if *table.LifecycleState != vpcv1.RoutingTableLifecycleStateStableConst {
			if !*table.IsDefault {
				g.CountSkipped(stateReason(*table.LifecycleState), "ibm_is_vpc_routing_table", vpcID+"/"+*table.ID)
			}
			g.CountUnread(stateReason(*table.LifecycleState), "ibm_is_vpc_routing_table_route")
			continue
		}
		// The default table belongs to the VPC, but can contain user routes.
		if !*table.IsDefault {
			g.Resources = append(g.Resources, terraformutils.NewResource(
				vpcID+"/"+*table.ID, vpcID+"_"+*table.ID, "ibm_is_vpc_routing_table", "ibm",
				map[string]string{"vpc": vpcID}, nil, nil))
		}
		if err := g.loadRoutes(client, vpcID, *table.ID); err != nil {
			return fmt.Errorf("listing routes for table %s: %w", *table.ID, err)
		}
	}
	return nil
}

func (g *VPCRoutingTableGenerator) loadRoutes(client *vpcv1.VpcV1, vpcID, tableID string) error {
	routes, err := cursorPages(func(start *string) (page[vpcv1.Route], error) {
		list, _, err := client.ListVPCRoutingTableRoutes(&vpcv1.ListVPCRoutingTableRoutesOptions{VPCID: &vpcID, RoutingTableID: &tableID, Start: start})
		if err != nil || list == nil {
			return page[vpcv1.Route]{}, pageError(err)
		}
		return vpcPage(list.Routes, list.Next, list.TotalCount)
	}, func(item *vpcv1.Route) *string { return item.ID })
	if err != nil {
		return err
	}
	for i := range routes {
		route := &routes[i]
		if *route.Origin != vpcv1.RouteOriginUserConst || route.Creator != nil {
			continue
		}
		if *route.LifecycleState != vpcv1.RouteLifecycleStateStableConst {
			g.CountSkipped(stateReason(*route.LifecycleState), "ibm_is_vpc_routing_table_route", vpcID+"/"+tableID+"/"+*route.ID)
			continue
		}
		// The provider reads by VPC/table/route but does not restore the parent
		// fields or action. Its read also sets "Advertise" instead of "advertise".
		g.Resources = append(g.Resources, terraformutils.NewResource(
			vpcID+"/"+tableID+"/"+*route.ID, vpcID+"_"+tableID+"_"+*route.ID,
			"ibm_is_vpc_routing_table_route", "ibm", map[string]string{
				"vpc":           vpcID,
				"routing_table": tableID,
				"action":        *route.Action,
				"advertise":     strconv.FormatBool(*route.Advertise),
			}, nil, nil))
	}
	return nil
}

func (g *VPCRoutingTableGenerator) PostConvertHook() error {
	tables := make(map[string]string)
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "ibm_is_vpc_routing_table" {
			tables[r.InstanceState.ID] = r.ResourceName
		}
	}
	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "ibm_is_vpc_routing_table_route" {
			continue
		}
		attrs := r.InstanceState.Attributes
		if name, ok := tables[attrs["vpc"]+"/"+attrs["routing_table"]]; ok {
			r.Item["routing_table"] = "${ibm_is_vpc_routing_table." + name + ".routing_table}"
		}
	}
	return nil
}
