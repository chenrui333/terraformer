// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// route is an attribute of complete objects, not a set of nested blocks.
// Keep unused destination and target strings returned by the provider.
var rtbAllowEmptyValues = []string{"tags.", `^route\.[0-9]+\.[a-z_0-9]+$`}

type RouteTableGenerator struct {
	AWSService
}

func (g *RouteTableGenerator) PostConvertHook() error {
	for _, resource := range g.Resources {
		if resource.InstanceInfo.Type != "aws_route_table" {
			continue
		}
		delete(resource.Item, "tags_all")
		// Object keys must be present, but an empty CIDR fails validation.
		// Null means absent in configuration; leave refreshed state alone.
		routes, _ := resource.Item["route"].([]interface{})
		for _, item := range routes {
			route := item.(map[string]interface{})
			for field, value := range route {
				if value == "" {
					route[field] = nil
				}
			}
		}
	}
	return nil
}

func (g *RouteTableGenerator) createResourcesFromTables(tables []types.RouteTable, accountID string) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, table := range tables {
		// Participants in a shared VPC can see, but not manage, its owner's tables.
		if StringValue(table.OwnerId) != accountID {
			g.countForeign("route_table", StringValue(table.RouteTableId))
			continue
		}
		resources = append(resources, terraformutils.NewSimpleResource(
			StringValue(table.RouteTableId),
			StringValue(table.RouteTableId),
			"aws_route_table",
			"aws",
			rtbAllowEmptyValues,
		))

		for _, assoc := range table.Associations {
			// EC2 doesn't expose the original main table needed to undo a replacement.
			if (assoc.Main != nil && *assoc.Main) || StringValue(assoc.RouteTableAssociationId) == "" {
				continue
			}
			if state := assoc.AssociationState; state != nil && state.State != types.RouteTableAssociationStateCodeAssociated {
				g.countUnready(false, "aws_route_table_association", StringValue(assoc.RouteTableAssociationId), awsStateReason(string(state.State)))
				continue
			}
			if v := assoc.SubnetId; StringValue(v) != "" {
				resources = append(resources, terraformutils.NewResource(
					StringValue(assoc.RouteTableAssociationId),
					StringValue(v),
					"aws_route_table_association",
					"aws",
					map[string]string{
						"subnet_id":      StringValue(v),
						"route_table_id": StringValue(table.RouteTableId),
					},
					rtbAllowEmptyValues,
					map[string]interface{}{},
				))
			} else if v := assoc.GatewayId; StringValue(v) != "" {
				resources = append(resources, terraformutils.NewResource(
					StringValue(assoc.RouteTableAssociationId),
					StringValue(v),
					"aws_route_table_association",
					"aws",
					map[string]string{
						"gateway_id":     StringValue(v),
						"route_table_id": StringValue(table.RouteTableId),
					},
					rtbAllowEmptyValues,
					map[string]interface{}{},
				))
			}
		}
	}
	return resources
}

func (g *RouteTableGenerator) createRouteTablesResources(svc *ec2SDKReader, accountID string) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	seen := awsPageTokens{}
	p := ec2.NewDescribeRouteTablesPaginator(svc, &ec2.DescribeRouteTablesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, fmt.Errorf("describe route tables: %w", err)
		}
		if err := seen.check("DescribeRouteTables", page.NextToken, false); err != nil {
			return nil, err
		}
		resources = append(resources, g.createResourcesFromTables(page.RouteTables, accountID)...)
	}
	return resources, nil
}

// Generate TerraformResources from AWS API,
// create terraform resource for each route tables
func (g *RouteTableGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	account, err := g.getAccountNumber(config)
	if err != nil {
		return err
	}
	accountID := StringValue(account)
	if accountID == "" {
		return fmt.Errorf("missing account ID for route table discovery")
	}
	svc := (*ec2SDKReader)(ec2.NewFromConfig(config))

	resources, err := g.createRouteTablesResources(svc, accountID)
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}
